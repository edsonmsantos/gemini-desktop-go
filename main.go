//go:build !wails

package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/bridge"
	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/license"
	"geminidesktop-go/internal/logger"
	"geminidesktop-go/internal/mcpserver"
	"geminidesktop-go/internal/mcptelegram"
	"geminidesktop-go/internal/server"
	"geminidesktop-go/internal/store"
	"geminidesktop-go/internal/updater"
	"path/filepath"
)

func init() {
	signal.Ignore(syscall.SIGPIPE)
}

func main() {
	// Subcomando MCP stdio: expõe o browser-bridge ou Telegram ao agy sem abrir a UI.
	if len(os.Args) > 1 && os.Args[1] == "mcp-bridge" {
		mcpserver.Run(os.Args[2:])
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "mcp-telegram" {
		mcptelegram.Run(updater.AppVersion)
		return
	}

	if _, err := logger.Init(updater.AppVersion); err != nil {
		log.Printf("[logger] aviso: falha ao inicializar logging em arquivo: %v", err)
	}

	// Guard do modo helper de atualização
	if updater.HandleCLIUpdate(os.Args[1:]) {
		return
	}
	if self, err := updater.SelfPath(); err == nil {
		_ = updater.RecoverInterrupted(self)
		defer updater.DeleteStaleBackup(self)
	}

	var (
		portFlag    int
		cliPathFlag string
		cwdFlag     string
	)

	// Subcomando ou flags diretas
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}

	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	fs.IntVar(&portFlag, "port", 0, "Porta para o servidor HTTP local (padrão: 8399 ou valor do config.json)")
	fs.StringVar(&cliPathFlag, "cli-path", "", "Caminho customizado para o executável do Gemini CLI")
	fs.StringVar(&cwdFlag, "cwd", "", "Diretório de trabalho padrão")
	_ = fs.Parse(args)

	cfg, err := config.LoadOrInit("")
	if err != nil {
		log.Printf("[aviso] Não foi possível carregar config.json: %v (usando defaults)", err)
		cfg = config.DefaultConfig()
	}

	port := cfg.Port
	if portFlag > 0 {
		port = portFlag
	}

	agentCmd := cfg.Agent.Command
	agentArgs := cfg.Agent.Args
	if cliPathFlag != "" {
		agentCmd = cliPathFlag
		agentArgs = nil
	}

	defaultCWD := cfg.DefaultCWD
	if cwdFlag != "" {
		defaultCWD = cwdFlag
	}

	log.Printf("[GeminiDesktop] Inicializando cliente ACP com agente %s...", agentCmd)
	client, err := acp.NewClient(acp.ClientConfig{
		BinaryPath: agentCmd,
		Args:       agentArgs,
		AutoAuth:   true,
	})
	if err != nil {
		log.Fatalf("[erro] Falha ao iniciar processo ACP: %v", err)
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	initRes, err := client.Initialize(ctx)
	cancel()
	if err != nil {
		log.Printf("[aviso] Handshake inicial ACP retornou erro (o processo tentará re-conectar na primeira sessão): %v", err)
	} else {
		log.Printf("[GeminiDesktop] ACP conectado: protocolVersion=%d agent=%v", initRes.ProtocolVersion, initRes.AgentInfo)
	}

	log.Printf("[GeminiDesktop] Inicializando banco SQLite...")
	st, err := store.NewStore("")
	if err != nil {
		log.Fatalf("[erro] Falha ao inicializar banco de dados SQLite: %v", err)
	}
	defer st.Close()

	srv := server.NewServerV2(client, defaultCWD, nil, st)
	// Fecha os turnos que ficaram abertos por um crash/queda do app: reaplica o
	// que estava na fila em memória, marca a interrupção e avisa o usuário.
	if n, err := server.RecoverInterruptedTurns(st); err != nil {
		log.Printf("[aviso] recuperação de turnos interrompidos: %v", err)
	} else if n > 0 {
		log.Printf("[GeminiDesktop] %d turno(s) interrompido(s) recuperado(s)", n)
	}
	srv.SetTempWorkspacesDir(cfg.GetTempWorkspacesDir())
	srv.SetNotificationsEnabled(cfg.NotificationsEnabled())
	srv.SetNativeDynamicMCP(cfg.NativeDynamicMCPEnabled())
	srv.SetTurnTimeout(cfg.TurnTimeout())
	srv.SetAgentBinary(agentCmd)
	srv.SetPort(port)
	srv.SetBrowserBridge(cfg.GetBrowserBridgePort(), cfg.GetBrowserBridgeTokenPath())

	// G1: Gera token efêmero de sessão também no modo serve (evita API aberta sem autenticação)
	sessionToken := server.GenerateSessionToken()
	srv.SetSessionToken(sessionToken)
	if err := srv.WriteRuntimeInfo(); err != nil {
		log.Printf("[runtime] aviso ao gravar runtime.json: %v", err)
	}
	defer srv.RemoveRuntimeInfo()
	if home, err := os.UserHomeDir(); err == nil {
		srv.SetScreenshotsBaseDir(filepath.Join(home, ".geminidesktop", "screenshots"))
		srv.SetUserSkillsDir(filepath.Join(home, ".agents", "skills"))
	}
	if cfg.BrowserBridgeUpdateBaseURL != "" {
		srv.SetBrowserBridgeUpdateBaseURL(cfg.BrowserBridgeUpdateBaseURL)
	}
	srv.SetDeveloperMode(cfg.IsDeveloperMode())
	srv.SetUpdateChannel(cfg.GetUpdateChannel())
	srv.SetDefaultExecutionMode(cfg.GetDefaultExecutionMode())
	srv.ConfigureEngine(cfg)

	var licenseVerifier *license.Verifier
	if cfg.LicenseRequired() {
		licenseVerifier = license.New(license.Options{
			BaseURL:           cfg.GetLicenseBaseURL(),
			IdentityWithToken: license.IdentityWithTokenForBinary(cfg.Agent.Command),
			IsGoogleAgent:     srv.IsGoogleEngine,
		})
		srv.SetLicenseVerifier(licenseVerifier)
	}
	// Telemetria de saúde (heartbeat + erros anonimizados); opt-out em Configurações.
	srv.StartTelemetry(cfg, licenseVerifier)
	srv.EnsureBrowserBridgeMCP()
	srv.SyncSharedMCP(context.Background())

	stopBridge, err := bridge.StartInProcess(cfg)
	if err != nil {
		log.Printf("[bridge] aviso ao iniciar daemon in-process: %v", err)
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// Graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	go func() {
		log.Printf("[GeminiDesktop] Servidor API headless ativo em http://%s", addr)
		log.Printf("[GeminiDesktop] Autenticação obrigatória. X-Gemini-Token: %s", sessionToken)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("[erro] Falha no servidor HTTP: %v", err)
		}
	}()

	if licenseVerifier != nil {
		go func() {
			verifyCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			state := licenseVerifier.Verify(verifyCtx)
			cancel()
			if state.Blocked() {
				log.Printf("[license] acesso bloqueado: %s (%s)", state.Reason, state.Email)
			}
			// Licença com Tokens Stivetec + motor nunca escolhido: adota
			// native:stivetec como padrão (idempotente; falha é silenciosa).
			if state.Licensed {
				srv.EnsureDefaultEngineForLicense(context.Background())
			}

			ticker := time.NewTicker(4 * time.Hour)
			defer ticker.Stop()
			for {
				select {
				case <-sigCh:
					return
				case <-ticker.C:
					rCtx, rCancel := context.WithTimeout(context.Background(), 15*time.Second)
					rState := licenseVerifier.Refresh(rCtx)
					rCancel()
					srv.BroadcastLicenseStatus(rState)
					if rState.Licensed {
						srv.EnsureDefaultEngineForLicense(context.Background())
					}
				}
			}
		}()
	}

	// Verificação periódica de atualizações (primeira ~5s após o startup e
	// depois a cada 4h). O binário baixado fica guardado para ser aplicado no
	// encerramento — o helper destacado espera este PID sair para fazer o swap.
	var (
		updateMu      sync.Mutex
		downloadedBin string
	)
	updateDone := make(chan struct{})

	if cfg.AutoUpdateEnabled() {
		go func() {
			checkAndDownload := func() {
				rawURL := updater.ResolveBaseURL(cfg.GetUpdateBaseURL())
				if rawURL == "" {
					return
				}
				channel := "stable"
				if srv != nil {
					channel = srv.GetUpdateChannel()
				}
				checkCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				info, err := updater.CheckUpdateWithChannel(checkCtx, rawURL, updater.AppVersion, channel)
				cancel()
				if err != nil {
					log.Printf("[updater] aviso: falha ao consultar atualizações: %v", err)
					return
				}
				if info == nil {
					log.Printf("[updater] aplicação já está na versão mais recente (%s)", updater.AppVersion)
					return
				}
				log.Printf("[updater] nova versão disponível: %s (atual: %s). Acesse: %s", info.Version, updater.AppVersion, info.URL)

				dlCtx, dlCancel := context.WithTimeout(context.Background(), 10*time.Minute)
				newBin, dlErr := updater.DownloadUpdate(dlCtx, info, updater.UpdatesDir())
				dlCancel()
				if dlErr != nil {
					log.Printf("[updater] aviso: falha ao baixar atualização %s: %v", info.Version, dlErr)
					return
				}
				updateMu.Lock()
				downloadedBin = newBin
				updateMu.Unlock()
				log.Printf("[updater] versão %s pronta para instalação em %s", info.Version, newBin)
			}

			select {
			case <-updateDone:
				return
			case <-time.After(5 * time.Second):
			}
			checkAndDownload()

			ticker := time.NewTicker(4 * time.Hour)
			defer ticker.Stop()
			for {
				select {
				case <-updateDone:
					return
				case <-ticker.C:
					checkAndDownload()
				}
			}
		}()
	}

	<-sigCh
	log.Println("[GeminiDesktop] Encerrando servidor e liberando recursos...")
	close(updateDone)

	// Aplica a atualização baixada, se houver (política: só na saída, nunca
	// reinicia sozinho — o relançamento é feito pelo helper).
	updateMu.Lock()
	newBin := downloadedBin
	downloadedBin = ""
	updateMu.Unlock()
	if newBin != "" {
		if self, err := updater.SelfPath(); err != nil {
			log.Printf("[updater] falha ao resolver executável para aplicar atualização: %v", err)
		} else if err := updater.SpawnApplyAndQuit(self, newBin); err != nil {
			log.Printf("[updater] falha ao agendar aplicação da atualização: %v", err)
		} else {
			log.Printf("[updater] atualização de %s será aplicada após o encerramento", newBin)
		}
	}
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer shutdownCancel()
	_ = httpServer.Shutdown(shutdownCtx)
	_ = client.Close()
	if stopBridge != nil {
		stopBridge()
	}
	log.Println("[GeminiDesktop] Encerrado.")
}
