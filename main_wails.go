//go:build wails

package main

import (
	"context"
	"embed"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	stdRuntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"fyne.io/systray"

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

	"github.com/pkg/browser"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var appIcon []byte

//go:embed build/windows/icon.ico
var appIconIco []byte

// AppConfigResponse expõe detalhes da configuração para a UI
type AppConfigResponse struct {
	Port          int    `json:"port"`
	BaseURL       string `json:"baseUrl"`
	Agent         string `json:"agent"`
	Token         string `json:"token"`
	DeveloperMode bool   `json:"developerMode"`
	UpdateChannel string `json:"updateChannel"`
}

// App encapsula o estado para o runtime do Wails
type App struct {
	ctx                  context.Context
	client               *acp.Client
	store                *store.Store
	server               *server.Server
	httpServer           *http.Server
	port                 int
	sessionToken         string
	licenseVerifier      *license.Verifier
	cfg                  *config.Config
	bridgeStop           func()
	trayStop             func()
	updateMu             sync.Mutex
	downloadedUpdatePath string
	// Guarda de concorrência: ticker, foco e checagem manual nunca se sobrepõem.
	checkingUpdate atomic.Bool
	// lastAutoCheck alimenta o throttle das checagens automáticas (10 min).
	lastAutoCheck time.Time
	// applyOnQuit indica que o download já feito deve ser aplicado no encerramento.
	applyOnQuit bool
	// notifiedVersions evita repetir a notificação desktop da mesma versão por sessão.
	notifiedVersions map[string]bool
	// trayUpdateCh sinaliza ao loop do tray que há versão pronta (buffer 1).
	trayUpdateCh chan string
}

// NewApp cria uma nova instância de App Wails
func NewApp() *App {
	return &App{
		notifiedVersions: make(map[string]bool),
		trayUpdateCh:     make(chan string, 1),
	}
}

// Quit encerra a aplicação completamente (sobrepondo o HideWindowOnClose)
func (a *App) Quit() {
	if a.ctx != nil {
		wailsRuntime.Quit(a.ctx)
	}
}

// trayQuit encerra completamente a partir do menu da bandeja. Agenda a
// remoção do ícone fora do callback do tray (evita deadlock no loop nativo) e
// solicita o encerramento do Wails, que dispara o shutdown e fecha servidor,
// agente, bridge e store.
func (a *App) trayQuit() {
	go func() {
		if a.trayStop != nil {
			stop := a.trayStop
			a.trayStop = nil
			stop()
		}
	}()
	if a.ctx != nil {
		wailsRuntime.Quit(a.ctx)
	}
}

// InstallUpdate aplica a atualização previamente baixada e encerra a aplicação com segurança
func (a *App) InstallUpdate() error {
	a.updateMu.Lock()
	newBin := a.downloadedUpdatePath
	a.updateMu.Unlock()

	if newBin == "" {
		if a.server != nil {
			_, info, _ := a.server.GetUpdaterStatus()
			if info != nil {
				candidate := filepath.Join(updater.UpdatesDir(), fmt.Sprintf("geminidesktop-go-%s-%s-%s.new", info.Version, stdRuntime.GOOS, stdRuntime.GOARCH))
				if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() {
					newBin = candidate
				}
			}
		}
	}

	if newBin == "" {
		return fmt.Errorf("nenhuma atualização baixada pronta para instalação")
	}
	a.updateMu.Lock()
	a.applyOnQuit = false
	a.updateMu.Unlock()

	self, err := updater.SelfPath()
	if err != nil {
		return fmt.Errorf("falha ao resolver caminho do executável: %w", err)
	}
	if err := updater.SpawnApplyAndQuit(self, newBin); err != nil {
		return err
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		if a.ctx != nil {
			wailsRuntime.Quit(a.ctx)
		}
	}()
	return nil
}

// RevealLogsFolder abre a pasta de logs no gerenciador de arquivos do sistema
func (a *App) RevealLogsFolder() string {
	dir := logger.GetLogDir()
	if err := browser.OpenFile(dir); err != nil {
		return fmt.Sprintf("falha ao abrir pasta de logs: %v", err)
	}
	return ""
}

// CheckForUpdateNow dispara a verificação imediata de atualizações via binding do Wails
func (a *App) CheckForUpdateNow() string {
	info, err := a.CheckForUpdate(false)
	if err != nil {
		return err.Error()
	}
	if info == nil {
		return "up_to_date"
	}
	return "update_ready"
}

// CheckForUpdateOnFocus revalida atualizações quando o app ganha foco (foco da
// janela ou clique no tray). Usa a checagem em background, portanto respeita o
// throttle de 10 minutos e a preferência "verificar automaticamente".
func (a *App) CheckForUpdateOnFocus() string {
	info, err := a.CheckForUpdate(true)
	if err != nil {
		return err.Error()
	}
	if info == nil {
		return "up_to_date"
	}
	return "update_ready"
}

// ScheduleInstallOnQuit agenda a atualização já baixada para ser aplicada
// quando o app encerrar (helper destacado disparado em shutdown). Retorna ""
// em caso de sucesso ou a mensagem de erro a exibir na UI.
func (a *App) ScheduleInstallOnQuit() string {
	a.updateMu.Lock()
	newBin := a.downloadedUpdatePath
	if newBin == "" {
		a.updateMu.Unlock()
		return "nenhuma atualização pronta"
	}
	a.applyOnQuit = true
	a.updateMu.Unlock()

	log.Printf("[updater] instalação de %s agendada para o encerramento", newBin)
	if a.server != nil {
		_, info, _ := a.server.GetUpdaterStatus()
		a.server.BroadcastUpdateStatus("scheduled", info, "")
	}
	return ""
}

// Show exibe e desminimiza a janela principal trazendo-a para o primeiro plano
func (a *App) Show() {
	if a.ctx != nil {
		wailsRuntime.WindowShow(a.ctx)
		wailsRuntime.WindowUnminimise(a.ctx)
	}
}

func (a *App) getTrayIcon() []byte {
	if stdRuntime.GOOS == "windows" && len(appIconIco) > 0 {
		return appIconIco
	}
	return appIcon
}

// GetServerURL retorna a URL base do servidor HTTP local
func (a *App) GetServerURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", a.port)
}

// GetConfig expõe os detalhes da configuração para o frontend
func (a *App) GetConfig() AppConfigResponse {
	agentCmd := ""
	if a.cfg != nil {
		agentCmd = a.cfg.Agent.Command
	}
	devMode := false
	channel := "stable"
	if a.server != nil {
		devMode = a.server.IsDeveloperMode()
		channel = a.server.GetUpdateChannel()
	} else if a.cfg != nil {
		devMode = a.cfg.IsDeveloperMode()
		channel = a.cfg.GetUpdateChannel()
	}
	return AppConfigResponse{
		Port:          a.port,
		BaseURL:       fmt.Sprintf("http://127.0.0.1:%d", a.port),
		Agent:         agentCmd,
		Token:         a.sessionToken,
		DeveloperMode: devMode,
		UpdateChannel: channel,
	}
}

// SetDeveloperMode permite alternar o modo desenvolvedor e persistir
func (a *App) SetDeveloperMode(enabled bool) error {
	if a.server != nil {
		a.server.SetDeveloperMode(enabled)
	}
	cfgPath, err := config.ConfigFilePath()
	if err != nil {
		return err
	}
	// Recarrega do disco para preservar outros campos modificados em runtime (como UpdateChannel)
	latestCfg, err := config.LoadOrInit(cfgPath)
	if err != nil {
		return err
	}
	latestCfg.DeveloperMode = &enabled
	if a.cfg != nil {
		a.cfg.DeveloperMode = &enabled
		a.cfg.UpdateChannel = latestCfg.UpdateChannel
	}
	return latestCfg.Save(cfgPath)
}

// SelectDirectory abre o seletor nativo de diretórios
func (a *App) SelectDirectory() string {
	res, err := wailsRuntime.OpenDirectoryDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: "Selecionar Pasta de Trabalho",
	})
	if err != nil {
		return ""
	}
	return res
}

// SelectFiles abre o seletor nativo de arquivos múltiplos
func (a *App) SelectFiles() []string {
	res, err := wailsRuntime.OpenMultipleFilesDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: "Selecionar Arquivos",
		Filters: []wailsRuntime.FileFilter{
			{
				DisplayName: "Todos os Arquivos",
				Pattern:     "*.*",
			},
			{
				DisplayName: "Imagens (*.png;*.jpg;*.jpeg;*.webp;*.gif)",
				Pattern:     "*.png;*.jpg;*.jpeg;*.webp;*.gif",
			},
		},
	})
	if err != nil || len(res) == 0 {
		return []string{}
	}
	return res
}

// SavePdfDialog abre o diálogo nativo para o usuário escolher onde salvar,
// gera o PDF no destino escolhido e devolve o caminho ("" se cancelado).
func (a *App) SavePdfDialog(title, markdown string) string {
	if strings.TrimSpace(markdown) == "" || a.ctx == nil {
		return ""
	}
	defName := server.SanitizeFilename(title)
	if defName == "" {
		defName = "resposta"
	}
	defName = fmt.Sprintf("%s-%s.pdf", defName, time.Now().Format("20060102-150405"))

	path, err := wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{
		Title:           "Salvar resposta como PDF",
		DefaultFilename: defName,
		Filters: []wailsRuntime.FileFilter{
			{DisplayName: "PDF (*.pdf)", Pattern: "*.pdf"},
		},
	})
	if err != nil {
		log.Printf("[Wails] falha no diálogo de salvar: %v", err)
		return ""
	}
	if path == "" {
		return "" // usuário cancelou
	}
	if !strings.HasSuffix(strings.ToLower(path), ".pdf") {
		path += ".pdf"
	}
	if err := server.RenderMarkdownPDF(path, title, markdown); err != nil {
		log.Printf("[Wails] falha ao gerar PDF em %s: %v", path, err)
		return ""
	}
	return path
}

func cleanArtifactInputPath(p string) string {
	target := strings.TrimSpace(p)
	if strings.HasPrefix(target, "file://") {
		target = strings.TrimPrefix(target, "file://")
		if unescaped, err := url.PathUnescape(target); err == nil {
			target = unescaped
		}
	}
	return target
}

// OpenArtifact abre um arquivo local no app padrão do sistema. Aceita qualquer
// caminho existente (inclusive fora dos diretórios de trabalho) e bloqueia
// apenas alvos executáveis (.desktop, .sh, .exe...).
func (a *App) OpenArtifact(path string) string {
	if a.server == nil {
		return "servidor indisponível"
	}
	cleanPath, err := a.server.ResolveOpenablePath(cleanArtifactInputPath(path))
	if err != nil {
		return err.Error()
	}
	if err := browser.OpenFile(cleanPath); err != nil {
		return fmt.Sprintf("falha ao abrir arquivo: %v", err)
	}
	return ""
}

// RevealArtifact abre no gerenciador de arquivos do sistema a pasta contendo o arquivo ou o próprio diretório.
func (a *App) RevealArtifact(path string) string {
	if a.server == nil {
		return "servidor indisponível"
	}
	cleanDir, err := a.server.ResolveRevealPath(cleanArtifactInputPath(path))
	if err != nil {
		return err.Error()
	}
	if err := browser.OpenFile(cleanDir); err != nil {
		return fmt.Sprintf("falha ao abrir pasta: %v", err)
	}
	return ""
}

// startup é chamado quando a janela desktop do Wails é inicializada
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	cfg, err := config.LoadOrInit("")
	if err != nil {
		cfg = config.DefaultConfig()
	}
	a.cfg = cfg
	a.port = cfg.Port
	if a.port <= 0 {
		a.port = 8399
	}

	client, err := acp.NewClient(acp.ClientConfig{
		BinaryPath: cfg.Agent.Command,
		Args:       cfg.Agent.Args,
		AutoAuth:   true,
	})
	if err != nil {
		log.Printf("[Wails] erro ao iniciar cliente ACP: %v", err)
	} else {
		a.client = client
		initCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, _ = client.Initialize(initCtx)
		cancel()
	}

	st, err := store.NewStore("")
	if err != nil {
		log.Printf("[Wails] erro ao iniciar SQLite Store: %v", err)
	} else {
		a.store = st
	}

	// Servidor iniciado sem staticFS legado (UI servida pelo AssetServer do Wails)
	a.server = server.NewServerV2(client, cfg.DefaultCWD, nil, st)
	// Fecha os turnos que ficaram abertos por um crash/queda do app (sem store
	// não há onde reaplicar o journal: a chamada é no-op).
	if n, err := server.RecoverInterruptedTurns(st); err != nil {
		log.Printf("[aviso] recuperação de turnos interrompidos: %v", err)
	} else if n > 0 {
		log.Printf("[GeminiDesktop] %d turno(s) interrompido(s) recuperado(s)", n)
	}
	a.server.SetTempWorkspacesDir(cfg.GetTempWorkspacesDir())
	a.server.SetNotificationsEnabled(cfg.NotificationsEnabled())
	a.server.SetNativeDynamicMCP(cfg.NativeDynamicMCPEnabled())
	a.server.SetTurnTimeout(cfg.TurnTimeout())
	a.server.SetAgentBinary(cfg.Agent.Command)
	a.server.SetPort(a.port)
	a.server.SetScreenshotsBaseDir(cfg.GetScreenshotsBaseDir())
	a.server.SetUserSkillsDir(cfg.GetUserSkillsDir())
	a.server.SetBrowserBridge(cfg.GetBrowserBridgePort(), cfg.GetBrowserBridgeTokenPath())
	if cfg.BrowserBridgeUpdateBaseURL != "" {
		a.server.SetBrowserBridgeUpdateBaseURL(cfg.BrowserBridgeUpdateBaseURL)
	}
	a.server.SetDeveloperMode(cfg.IsDeveloperMode())
	a.server.SetUpdateChannel(cfg.GetUpdateChannel())
	a.server.SetDefaultExecutionMode(cfg.GetDefaultExecutionMode())
	a.server.ConfigureEngine(cfg)
	if cfgPath, err := config.ConfigFilePath(); err == nil {
		a.server.SetConfigPath(cfgPath)
	}
	a.server.StartAutomation(cfg)

	// Verificação de licença da conta (híbrida: Google OAuth no agy/gemini ou e-mail + código de ativação nos demais motores).
	if cfg.LicenseRequired() {
		a.licenseVerifier = license.New(license.Options{
			BaseURL:           cfg.GetLicenseBaseURL(),
			IdentityWithToken: license.IdentityWithTokenForBinary(cfg.Agent.Command),
			IsGoogleAgent:     a.server.IsGoogleEngine,
		})
		a.server.SetLicenseVerifier(a.licenseVerifier)
	}

	// Telemetria de saúde (heartbeat + erros anonimizados); opt-out em Configurações.
	a.server.StartTelemetry(cfg, a.licenseVerifier)

	// Garante que o agy conheça o browser-bridge, sincroniza o catálogo de MCPs e
	// baixa pacotes de skills atribuídos ao grupo da licença.
	go func() {
		a.server.EnsureBrowserBridgeMCP()
		a.server.SyncSharedMCP(context.Background())
		_, _ = a.server.SyncSkillPacks(context.Background())
	}()

	// Gera token efêmero de autorização para a sessão da aplicação
	sessionToken := server.GenerateSessionToken()
	a.sessionToken = sessionToken
	a.server.SetSessionToken(sessionToken)
	if err := a.server.WriteRuntimeInfo(); err != nil {
		log.Printf("[runtime] aviso ao gravar runtime.json: %v", err)
	}

	go func() {
		stop, err := bridge.StartInProcessWithCallback(cfg, func(id, tool, summary, targetURL string) {
			if a.server != nil {
				a.server.BroadcastApprovalRequested(id, tool, summary, targetURL)
			}
		})
		if err != nil {
			log.Printf("[bridge] aviso ao iniciar daemon in-process: %v", err)
		}
		a.bridgeStop = stop
	}()
	addr := fmt.Sprintf("127.0.0.1:%d", a.port)
	a.httpServer = &http.Server{
		Addr:              addr,
		Handler:           a.server.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf("[Wails] Servidor HTTP local ativo em http://%s", addr)
		if err := a.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("[Wails] Servidor HTTP encerrado: %v", err)
		}
	}()

	// Injetar variável no window do Webview com a porta real e token de sessão.
	// Feito também em OnDomReady (abaixo) porque neste ponto a página pode
	// ainda não existir; o React monta após o DOM pronto.
	injectJS := config.FormatInjectJSWithToken(a.port, sessionToken)
	wailsRuntime.WindowExecJS(ctx, injectJS)

	// Inicia integração com a bandeja do sistema (System Tray) em segundo plano.
	// Comportamento esperado:
	//   - clique esquerdo no ícone  -> restaura/traz a janela para frente
	//   - clique direito no ícone   -> abre o menu (com "Sair completamente")
	//
	// IMPORTANTE (Windows): a janela Win32 da bandeja tem afinidade de thread.
	// Criar a janela (Register) e bombear mensagens (nativeStart/loop) precisam
	// ocorrer NA MESMA thread travada, senão os cliques WM_*BUTTONUP nunca
	// chegam ao wndProc. Por isso todo o ciclo roda dentro de uma goroutine
	// com runtime.LockOSThread.
	go func() {
		stdRuntime.LockOSThread()
		startTray, stopTray := systray.RunWithExternalLoop(func() {
			iconBytes := a.getTrayIcon()
			if len(iconBytes) > 0 {
				systray.SetIcon(iconBytes)
				log.Printf("[Tray] ícone definido (%d bytes)", len(iconBytes))
			} else {
				log.Printf("[Tray] aviso: nenhum ícone de bandeja disponível")
			}
			systray.SetTitle("Gemini Desktop")
			systray.SetTooltip("Gemini Desktop (ACP & Browser Bridge)")

			// Ação de restauração reutilizada pelo ícone e pelo item do menu.
			showWindow := func() {
				log.Printf("[Tray] restauração solicitada (janela)")
				if a.ctx == nil {
					return
				}
				wailsRuntime.WindowShow(a.ctx)
				wailsRuntime.WindowUnminimise(a.ctx)
			}

			mShow := systray.AddMenuItem("Abrir Gemini Desktop", "Restaurar e exibir a janela principal")
			systray.AddSeparator()
			bridgePort := 9223
			if a.cfg != nil && a.cfg.GetBrowserBridgePort() > 0 {
				bridgePort = a.cfg.GetBrowserBridgePort()
			}
			mBrowser := systray.AddMenuItem(fmt.Sprintf("Navegador: Ativo (Porta %d)", bridgePort), "Ponte do navegador ativa em background")
			mBrowser.Disable()
			// Item dinâmico: só aparece quando há versão baixada pronta.
			mUpdate := systray.AddMenuItem("", "Atualização disponível")
			mUpdate.Hide()
			systray.AddSeparator()
			mQuit := systray.AddMenuItem("Sair completamente", "Encerrar a aplicação e todos os serviços")

			// Clique esquerdo no ícone: restaura a janela.
			systray.SetOnTapped(showWindow)

			go func() {
				for {
					select {
					case <-mShow.ClickedCh:
						showWindow()
						// Trazer o app para frente também revalida atualizações
						// (throttled, sem bloquear o loop do tray).
						go func() { _ = a.CheckForUpdateOnFocus() }()
					case <-mUpdate.ClickedCh:
						log.Printf("[Tray] usuário solicitou instalação da atualização baixada.")
						if err := a.InstallUpdate(); err != nil {
							log.Printf("[Tray] falha ao instalar atualização: %v", err)
						}
					case v := <-a.trayUpdateCh:
						if v == "" {
							continue
						}
						log.Printf("[Tray] atualização %s disponível; exibindo item no menu", v)
						mUpdate.SetTitle("Nova versão " + v + " — reiniciar para aplicar")
						mUpdate.Show()
						systray.SetTooltip("Gemini Desktop — atualização disponível")
					case <-mQuit.ClickedCh:
						log.Printf("[Tray] Usuário solicitou encerramento via menu da bandeja.")
						a.trayQuit()
						return
					}
				}
			}()
		}, func() {
			// onExit: libera o tray quando a aplicação encerra.
		})
		a.trayStop = stopTray
		startTray() // bloqueia (bombeia o loop) nesta thread travada
	}()

	if self, err := updater.SelfPath(); err == nil {
		updater.DeleteStaleBackup(self)
	}

	if a.server != nil {
		a.server.SetCheckUpdateFunc(func() (*updater.UpdateInfo, error) {
			return a.CheckForUpdate(false)
		})
	}

	// Verificação periódica de atualizações: primeira checagem ~5s após o
	// startup e depois a cada 4h (o app normalmente fica aberto por dias).
	// O throttle/guarda de concorrência ficam em CheckForUpdate.
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
		_, _ = a.CheckForUpdate(true)

		ticker := time.NewTicker(4 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = a.CheckForUpdate(true)
			}
		}
	}()

	// Valida a licença imediatamente na inicialização (sem atraso artificial) e
	// revalida periodicamente online para propagar suspensões/revogações antes
	// do vencimento da janela offline.
	go func() {
		if a.licenseVerifier == nil {
			return
		}
		verifyAndBroadcast := func(refresh bool) {
			verifyCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			var state license.State
			if refresh {
				state = a.licenseVerifier.Refresh(verifyCtx)
			} else {
				state = a.licenseVerifier.Verify(verifyCtx)
			}
			cancel()
			if state.Blocked() {
				log.Printf("[license] acesso bloqueado: %s (%s) %s", state.Reason, state.Email, state.Error)
			} else if state.Licensed {
				log.Printf("[license] licença ativa (%s) para %s via %s", state.Plan, state.Email, state.Source)
			}
			if a.server != nil {
				a.server.BroadcastLicenseStatus(state)
				// Licença com Tokens Stivetec + motor nunca escolhido: adota
				// native:stivetec como padrão (idempotente e com credencial em
				// cache, portanto barato nas revalidações de 4h).
				if state.Licensed {
					dCtx, dCancel := context.WithTimeout(context.Background(), 15*time.Second)
					a.server.EnsureDefaultEngineForLicense(dCtx)
					dCancel()
				}
			}
		}

		verifyAndBroadcast(false)

		ticker := time.NewTicker(4 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				verifyAndBroadcast(true)
			}
		}
	}()
}

// CheckForUpdate executa a verificação e download de atualização, notificando frontend e logs
func (a *App) CheckForUpdate(background bool) (*updater.UpdateInfo, error) {
	// Config recarregada do disco a cada checagem: mudanças feitas em
	// Configurações (auto-check, canal, URL base) valem sem reiniciar o app.
	// a.cfg permanece como fallback quando a leitura falha.
	cfg := a.cfg
	if fresh, err := config.LoadOrInit(""); err == nil && fresh != nil {
		cfg = fresh
	}
	if background && !cfg.AutoUpdateEnabled() {
		return nil, nil
	}

	// Guarda de concorrência: ticker, foco e botão "Verificar agora" não
	// rodam ao mesmo tempo (evita status "checking" sobrepostos).
	if !a.checkingUpdate.CompareAndSwap(false, true) {
		return nil, nil
	}
	defer a.checkingUpdate.Store(false)

	// Throttle apenas para checagens automáticas; a manual sempre consulta.
	if background {
		a.updateMu.Lock()
		last := a.lastAutoCheck
		a.updateMu.Unlock()
		if !last.IsZero() && time.Since(last) < 10*time.Minute {
			log.Printf("[updater] checagem automática ignorada (throttle de 10 min, última há %s)", time.Since(last).Truncate(time.Second))
			return nil, nil
		}
		a.updateMu.Lock()
		a.lastAutoCheck = time.Now()
		a.updateMu.Unlock()
	}

	rawURL := updater.ResolveBaseURL(cfg.GetUpdateBaseURL())
	if rawURL == "" {
		return nil, fmt.Errorf("URL base de atualização não configurada")
	}

	channel := "stable"
	if a.server != nil {
		channel = a.server.GetUpdateChannel()
	} else if cfg != nil {
		channel = cfg.GetUpdateChannel()
	}

	log.Printf("[updater] Verificando atualizações em %s (canal: %s, versão atual: %s)...", rawURL, channel, updater.AppVersion)
	if a.server != nil {
		a.server.SetUpdaterStatus("checking", nil, "")
	}

	checkCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	info, err := updater.CheckUpdateWithChannel(checkCtx, rawURL, updater.AppVersion, channel)
	if err != nil {
		log.Printf("[updater] aviso: falha ao consultar atualizações: %v", err)
		if a.server != nil {
			a.server.SetUpdaterStatus("error", nil, err.Error())
		}
		return nil, err
	}
	if info == nil {
		// Nenhuma versão nova, mas pode haver uma atualização já baixada
		// aguardando instalação (ex.: "instalar ao sair" agendado ou download
		// concluído numa checagem anterior). Nesse caso preserva o aviso em vez
		// de reportar "idle" e sumir com o banner.
		a.updateMu.Lock()
		pending := a.downloadedUpdatePath
		a.updateMu.Unlock()
		if pending != "" && a.server != nil {
			if _, stored, _ := a.server.GetUpdaterStatus(); stored != nil {
				a.server.BroadcastUpdateAvailable(stored)
				return nil, nil
			}
		}
		log.Printf("[updater] aplicação já está na versão mais recente (%s)", updater.AppVersion)
		if a.server != nil {
			a.server.SetUpdaterStatus("idle", nil, "")
		}
		return nil, nil
	}

	log.Printf("[updater] nova versão %s encontrada (atual: %s, tamanho: %d bytes). Iniciando download/verificação...", info.Version, updater.AppVersion, info.Size)
	if a.server != nil {
		a.server.BroadcastUpdateStatus("downloading", info, "")
	}

	dlCtx, dlCancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer dlCancel()

	newBin, err := updater.DownloadUpdate(dlCtx, info, updater.UpdatesDir())
	if err != nil {
		log.Printf("[updater] aviso: falha ao baixar atualização: %v", err)
		if a.server != nil {
			a.server.BroadcastUpdateStatus("error", info, err.Error())
		}
		return nil, err
	}

	log.Printf("[updater] versão %s pronta para instalação em %s", info.Version, newBin)
	a.updateMu.Lock()
	a.downloadedUpdatePath = newBin
	if a.notifiedVersions == nil {
		a.notifiedVersions = make(map[string]bool)
	}
	notifyDesktop := !a.notifiedVersions[info.Version]
	if notifyDesktop {
		a.notifiedVersions[info.Version] = true
	}
	a.updateMu.Unlock()

	if a.server != nil {
		a.server.BroadcastUpdateAvailable(info)
		// Notificação nativa (Linux): uma vez por versão a cada sessão.
		// No Windows não há toast; o item + tooltip do tray cobrem o aviso.
		if notifyDesktop {
			a.server.NotifyDesktop("Gemini Desktop", "Nova versão "+info.Version+" disponível — clique para atualizar no app.")
		}
	}

	// Sinaliza o tray sem bloquear: se já houver versão pendente no buffer,
	// o item do menu já está visível.
	select {
	case a.trayUpdateCh <- info.Version:
	default:
	}
	return info, nil
}

// domReady é chamado quando o DOM do Webview está pronto. Reinjeta a
// configuração/token porque o startup roda antes da página existir.
func (a *App) domReady(ctx context.Context) {
	if a.port <= 0 || a.sessionToken == "" {
		return
	}
	injectJS := config.FormatInjectJSWithToken(a.port, a.sessionToken)
	wailsRuntime.WindowExecJS(ctx, injectJS)
	log.Printf("[Wails] token/config injetados no DOM (porta %d)", a.port)
}

// shutdown limpa os recursos ao fechar a janela
func (a *App) shutdown(ctx context.Context) {
	// "Instalar ao sair": dispara o helper destacado ANTES de liberar os
	// recursos. Ele espera este PID terminar e faz o swap com rollback; o
	// shutdown já está em curso, então não chamamos Quit aqui.
	a.updateMu.Lock()
	newBin := a.downloadedUpdatePath
	scheduled := a.applyOnQuit
	a.applyOnQuit = false
	a.updateMu.Unlock()
	if scheduled && newBin != "" {
		if self, err := updater.SelfPath(); err != nil {
			log.Printf("[updater] falha ao resolver executável para instalar ao sair: %v", err)
		} else if err := updater.SpawnApplyAndQuit(self, newBin); err != nil {
			log.Printf("[updater] falha ao agendar instalação ao sair: %v", err)
		} else {
			log.Printf("[updater] instalação de %s agendada para após o encerramento", newBin)
		}
	}
	if a.server != nil {
		a.server.StopAutomation()
		a.server.RemoveRuntimeInfo()
	}
	if a.trayStop != nil {
		a.trayStop()
	}
	if a.httpServer != nil {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = a.httpServer.Shutdown(shutdownCtx)
		cancel()
	}
	if a.client != nil {
		_ = a.client.Close()
	}
	if a.bridgeStop != nil {
		a.bridgeStop()
	}
	if a.store != nil {
		_ = a.store.Close()
	}
}

func init() {
	signal.Ignore(syscall.SIGPIPE)
}

func main() {
	// Subcomando MCP stdio: expõe o browser-bridge ou Telegram ao agy sem abrir a GUI.
	// (agy mcp add browser-bridge <este-exe> mcp-bridge)
	if len(os.Args) > 1 && os.Args[1] == "mcp-bridge" {
		mcpserver.Run(os.Args[2:])
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "mcp-telegram" {
		mcptelegram.Run(updater.AppVersion)
		return
	}

	// Inicialização de logs persistentes em arquivo e console
	if _, err := logger.Init(updater.AppVersion); err != nil {
		log.Printf("[logger] aviso: falha ao inicializar logging em arquivo: %v", err)
	}

	// Guard do modo helper de atualização
	if updater.HandleCLIUpdate(os.Args[1:]) {
		return
	}
	if self, err := updater.SelfPath(); err == nil {
		_ = updater.RecoverInterrupted(self)
	}

	app := NewApp()

	err := wails.Run(&options.App{
		Title:             "Gemini Desktop",
		Width:             1400,
		Height:            900,
		MinWidth:          1024,
		MinHeight:         600,
		HideWindowOnClose: true,
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "com.geminidesktop.app",
			OnSecondInstanceLaunch: func(secondInstanceData options.SecondInstanceData) {
				log.Printf("[SingleInstance] Segunda instância detectada. Trazendo janela existente para primeiro plano.")
				if app.ctx != nil {
					wailsRuntime.WindowShow(app.ctx)
					wailsRuntime.WindowUnminimise(app.ctx)
				}
			},
		},
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 19, G: 19, B: 20, A: 255}, // #131314
		DragAndDrop: &options.DragAndDrop{
			EnableFileDrop:     true, // caminhos absolutos dos arquivos soltos
			DisableWebViewDrop: true, // evita abrir arquivo acidentalmente no webview
			CSSDropProperty:    "--wails-drop-target",
			CSSDropValue:       "drop",
		},
		Linux: &linux.Options{
			Icon: appIcon,
		},
		OnStartup:  app.startup,
		OnDomReady: app.domReady,
		OnShutdown: app.shutdown,
		Bind: []interface{}{
			app,
		},
	})

	if err != nil {
		log.Fatalf("Erro ao iniciar Gemini Desktop via Wails: %v", err)
	}
}
