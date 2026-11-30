package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/edsonmsantos/browser-bridge/approval"
	"github.com/edsonmsantos/browser-bridge/cachestore"
	"github.com/edsonmsantos/browser-bridge/crxsign"
	"github.com/edsonmsantos/browser-bridge/extensionpack"
	"github.com/edsonmsantos/browser-bridge/mcptools"
	"github.com/edsonmsantos/browser-bridge/policymgr"
	"github.com/edsonmsantos/browser-bridge/relay"
	"github.com/edsonmsantos/browser-bridge/skillsmgr"
	"github.com/edsonmsantos/browser-bridge/updatehost"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const AppVersion = "0.4.1"

//go:embed all:extension
var embeddedExtension embed.FS

func init() {
	relay.ExtensionFS = embeddedExtension
	extensionpack.SetFS(embeddedExtension)
}

func main() {
	if len(os.Args) < 2 {
		runMCP(9223, "")
		return
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	// Flags globais (--port, --dir) podem vir antes ou depois
	var globalPort int
	var globalDir string

	// Verifica flags globais iniciais se o primeiro argumento começar com -
	if strings.HasPrefix(cmd, "-") {
		fs := flag.NewFlagSet("browser-bridge", flag.ContinueOnError)
		fs.IntVar(&globalPort, "port", 0, "Porta do servidor")
		fs.StringVar(&globalDir, "dir", "", "Diretório base de dados")
		if err := fs.Parse(os.Args[1:]); err == nil {
			rem := fs.Args()
			if len(rem) == 0 {
				runMCP(globalPort, globalDir)
				return
			}
			cmd = rem[0]
			args = rem[1:]
		}
	}

	switch cmd {
	case "mcp":
		runMCP(globalPort, globalDir, args...)
	case "serve":
		runServe(globalPort, globalDir, args...)
	case "token":
		runToken(globalDir)
	case "version", "-v", "--version":
		fmt.Printf("browser-bridge v%s\n", AppVersion)
	case "skills":
		runSkills(args)
	case "extension":
		runExtension(args)
	case "install":
		runInstall(globalPort, globalDir, args...)
	case "doctor":
		runDoctor(globalPort, globalDir, args...)
	case "update-host":
		runUpdateHost(args...)
	case "help", "-h", "--help":
		printHelp()
	default:
		// Se não for subcomando conhecido, tenta rodar mcp com os argumentos
		runMCP(globalPort, globalDir, os.Args[1:]...)
	}
}

func printHelp() {
	fmt.Printf(`Browser Bridge v%s — Ponte de automação do navegador para agentes de IA

Uso:
  browser-bridge [comando] [flags]

Comandos principais:
  mcp          Inicia em modo MCP stdio com eleição de porta (padrão)
  serve        Inicia o daemon HTTP + WS + Dashboard em primeiro plano
  token        Imprime o token de autenticação
  version      Exibe a versão do daemon
  install      Instala políticas de extensão nos navegadores (browsers)
  doctor       Diagnóstico do ambiente, daemon e extensão
  update-host  Gera bundle de atualização para hospedagem em VPS
  skills       Gerenciamento de skills (list, install)
  extension    Gerenciamento da extensão do navegador (extract, id)

Flags globais:
  --port <num>   Porta do servidor (padrão 9223 ou BROWSER_BRIDGE_PORT)
  --dir <path>   Diretório base (padrão ~/.browser-bridge ou BROWSER_BRIDGE_DIR)
`, AppVersion)
}

func parseGlobalFlags(defaultPort int, defaultDir string, args []string) (int, string, []string) {
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	port := fs.Int("port", defaultPort, "Porta do daemon")
	dir := fs.String("dir", defaultDir, "Diretório base")
	_ = fs.Parse(args)
	return *port, *dir, fs.Args()
}

func setupEnv(port int, dir string) (int, string) {
	if dir != "" {
		_ = os.Setenv("BROWSER_BRIDGE_DIR", dir)
	}
	effectivePort := port
	if effectivePort <= 0 {
		effectivePort = relay.PortFromEnv()
	}
	return effectivePort, relay.BaseDir()
}

func runToken(dir string) {
	if dir != "" {
		_ = os.Setenv("BROWSER_BRIDGE_DIR", dir)
	}
	token, err := relay.LoadOrCreateToken()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Erro ao carregar token: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(token)
}

func runExtension(args []string) {
	if len(args) == 0 {
		fmt.Println("Uso: browser-bridge extension [extract|id] [flags]")
		return
	}
	switch args[0] {
	case "id":
		fmt.Println(crxsign.ExtensionID())
	case "extract":
		fs := flag.NewFlagSet("extract", flag.ExitOnError)
		targetDir := fs.String("dir", "", "Diretório de destino")
		_ = fs.Parse(args[1:])

		out, err := extensionpack.Extract(nil, *targetDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Erro ao extrair extensão: %v\n", err)
			os.Exit(1)
		}
		extensionpack.PrintInstallInstructions(out)
	default:
		fmt.Printf("Subcomando extension %q desconhecido. Use 'extract' ou 'id'.\n", args[0])
		os.Exit(1)
	}
}

func runSkills(args []string) {
	if len(args) == 0 {
		fmt.Println("Uso: browser-bridge skills [list|install] [flags]")
		return
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("list", flag.ExitOnError)
		from := fs.String("from", "", "Diretório ou arquivo .zip das skills")
		into := fs.String("into", "", "Diretório das skills instaladas (~/.agents/skills)")
		_ = fs.Parse(args[1:])

		list, err := skillsmgr.ListSkills(*from, *into)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			os.Exit(1)
		}
		if len(list) == 0 {
			fmt.Println("Nenhuma skill encontrada na fonte. Use --from <dir|zip> para indicar o diretório ou pacote .zip das skills.")
			return
		}
		fmt.Printf("Skills disponíveis (%d encontradas):\n", len(list))
		for _, s := range list {
			status := "[ ]"
			if s.Installed {
				status = "[x] (instalada)"
			}
			fmt.Printf("  %s %-24s %s\n", status, s.Name, s.SourcePath)
		}

	case "install":
		fs := flag.NewFlagSet("install", flag.ExitOnError)
		from := fs.String("from", "", "Diretório ou arquivo .zip das skills")
		into := fs.String("into", "", "Diretório destino (~/.agents/skills)")
		all := fs.Bool("all", false, "Instalar todas as skills disponíveis")
		force := fs.Bool("force", false, "Sobrescrever skills já instaladas")

		var names []string
		fs.Func("name", "Nome da skill a instalar (pode repetir)", func(v string) error {
			names = append(names, v)
			return nil
		})
		_ = fs.Parse(args[1:])

		installed, err := skillsmgr.InstallSkills(skillsmgr.InstallOptions{
			From:  *from,
			Into:  *into,
			Names: names,
			All:   *all,
			Force: *force,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "Erro ao instalar skills: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Skills instaladas com sucesso (%d):\n", len(installed))
		for _, name := range installed {
			fmt.Printf("  ✔ %s\n", name)
		}
	default:
		fmt.Printf("Subcomando skills %q desconhecido. Use 'list' ou 'install'.\n", args[0])
		os.Exit(1)
	}
}

// AppConfig representa as configurações do browser-bridge carregadas de ~/.browser-bridge/config.json.
type AppConfig struct {
	Port                int      `json:"port,omitempty"`
	Mode                string   `json:"mode,omitempty"`
	DeniedDomains       []string `json:"deniedDomains,omitempty"`
	RequireToken        bool     `json:"requireToken"`
	AllowedExtensionIDs []string `json:"allowedExtensionIds,omitempty"`
	UpdateBaseURL       string   `json:"updateBaseUrl,omitempty"`
}

func loadAppConfig(dir string) AppConfig {
	cfg := AppConfig{
		Mode:                "allow",
		RequireToken:        false,
		AllowedExtensionIDs: []string{crxsign.ExtensionID()},
	}

	base := dir
	if base == "" {
		base = relay.BaseDir()
	}
	configPath := filepath.Join(base, "config.json")
	if data, err := os.ReadFile(configPath); err == nil {
		_ = json.Unmarshal(data, &cfg)
	}

	if envReq := os.Getenv("BROWSER_BRIDGE_REQUIRE_TOKEN"); envReq != "" {
		cfg.RequireToken = (envReq == "true" || envReq == "1")
	}
	if envUpd := os.Getenv("BROWSER_BRIDGE_UPDATE_BASE_URL"); envUpd != "" {
		cfg.UpdateBaseURL = envUpd
	}
	if len(cfg.AllowedExtensionIDs) == 0 {
		cfg.AllowedExtensionIDs = []string{crxsign.ExtensionID()}
	}

	return cfg
}

func runInstall(port int, dir string, args ...string) {
	if len(args) == 0 {
		fmt.Println("Uso: browser-bridge install browsers [--browser brave|chrome|edge|chromium|all] [--remove] [--update-url <url>]")
		return
	}
	switch args[0] {
	case "browsers":
		fs := flag.NewFlagSet("install browsers", flag.ExitOnError)
		browser := fs.String("browser", "all", "Navegador alvo (brave|chrome|edge|chromium|all)")
		remove := fs.Bool("remove", false, "Remover política instalada")
		updateURL := fs.String("update-url", "", "URL base de atualização da extensão")
		_ = fs.Parse(args[1:])

		port, dir = setupEnv(port, dir)
		cfg := loadAppConfig(dir)

		url := *updateURL
		if url == "" {
			if cfg.UpdateBaseURL != "" {
				url = cfg.UpdateBaseURL
			} else {
				url = fmt.Sprintf("http://127.0.0.1:%d/update", port)
			}
		}

		opts := policymgr.InstallOptions{
			Browser:   *browser,
			UpdateURL: url,
			Remove:    *remove,
			OS:        runtime.GOOS,
			Writer:    &policymgr.SystemPolicyWriter{},
		}

		id := crxsign.ExtensionID()
		if err := policymgr.ApplyPolicy(opts, id); err != nil {
			fmt.Fprintf(os.Stderr, "Erro ao aplicar política: %v\n", err)
			os.Exit(1)
		}

		if *remove {
			fmt.Printf("✔ Políticas de extensão removidas com sucesso para [%s]. Reinicie o navegador.\n", *browser)
		} else {
			fmt.Printf("✔ Política ExtensionSettings instalada com sucesso para [%s]!\n", *browser)
			fmt.Printf("  Extension ID: %s\n", id)
			fmt.Printf("  Update URL:   %s\n", url)
			fmt.Println("  Reinicie o navegador para que a extensão seja carregada automaticamente.")
		}
	default:
		fmt.Printf("Subcomando install %q desconhecido. Use 'install browsers'.\n", args[0])
		os.Exit(1)
	}
}

func runDoctor(port int, dir string, args ...string) {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	jsonOutput := fs.Bool("json", false, "Saída em formato JSON estruturado")
	_ = fs.Parse(args)

	effectivePort, baseDir := setupEnv(port, dir)
	report := RunDoctorDiagnostics(DoctorOptions{
		Port: effectivePort,
		Dir:  baseDir,
		JSON: *jsonOutput,
	})

	if *jsonOutput {
		b, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(b))
		return
	}

	PrintDoctorText(report)
}

func runUpdateHost(args ...string) {
	if len(args) == 0 {
		fmt.Println("Uso: browser-bridge update-host bundle --base-url <https://...> [--out <dir>]")
		return
	}
	switch args[0] {
	case "bundle":
		fs := flag.NewFlagSet("update-host bundle", flag.ExitOnError)
		baseURL := fs.String("base-url", "", "URL base HTTPS onde o bundle será hospedado")
		outDir := fs.String("out", "./bundle", "Diretório de destino dos arquivos gerados")
		_ = fs.Parse(args[1:])

		if *baseURL == "" {
			fmt.Fprintln(os.Stderr, "Erro: a flag --base-url é obrigatória.")
			fmt.Fprintln(os.Stderr, "Exemplo: browser-bridge update-host bundle --base-url https://vps.exemplo.com/bb --out ./dist")
			os.Exit(1)
		}

		if err := updatehost.RunUpdateHostBundle(*baseURL, *outDir); err != nil {
			fmt.Fprintf(os.Stderr, "Erro gerando bundle de atualização: %v\n", err)
			os.Exit(1)
		}

		fmt.Printf("✔ Bundle de atualização gerado com sucesso em: %s\n", *outDir)
		fmt.Printf("  - ext.crx    (CRX3 assinado, id: %s)\n", crxsign.ExtensionID())
		fmt.Printf("  - update.xml (GUpdate manifest, codebase: %s/ext.crx)\n", strings.TrimRight(*baseURL, "/"))
	default:
		fmt.Printf("Subcomando update-host %q desconhecido. Use 'update-host bundle'.\n", args[0])
		os.Exit(1)
	}
}

func runServe(port int, dir string, args ...string) {
	port, dir, _ = parseGlobalFlags(port, dir, args)
	effectivePort, baseDir := setupEnv(port, dir)

	cfg := loadAppConfig(baseDir)

	token, err := relay.LoadOrCreateToken()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Erro carregando token: %v\n", err)
		os.Exit(1)
	}

	cache, err := cachestore.NewCacheManager(baseDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Erro abrindo cachestore: %v\n", err)
		os.Exit(1)
	}
	defer cache.Close()

	appr := approval.NewManager()
	appr.NotifyOnStderr = true

	var bridge relay.Bridge

	restHandler := relay.NewRESTHandler(token, AppVersion, cache, appr, func() relay.BridgeInfo {
		if bridge != nil {
			return bridge.Info()
		}
		return relay.BridgeInfo{Mode: "serve", Port: effectivePort}
	})

	onCmdResult := func(cmd string, args any, data any) {
		recordCache(cache, cmd, args, data)
	}

	hb, err := relay.NewHostBridge(effectivePort, token, restHandler)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Erro iniciando daemon primário na porta %d: %v\n", effectivePort, err)
		os.Exit(1)
	}
	hb.RequireToken = cfg.RequireToken
	hb.AllowedExtensionIDs = cfg.AllowedExtensionIDs
	hb.UpdateBaseURL = cfg.UpdateBaseURL
	hb.OnCommandResult = onCmdResult
	bridge = hb
	defer hb.Close()

	fmt.Fprintf(os.Stderr, "[browser-bridge] daemon v%s rodando em http://127.0.0.1:%d\n", AppVersion, effectivePort)
	fmt.Fprintf(os.Stderr, "[browser-bridge] dashboard disponível em http://127.0.0.1:%d/cache?token=%s\n", effectivePort, token)

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	<-sigChan

	fmt.Fprintln(os.Stderr, "\n[browser-bridge] encerrando graciosamente...")
}

func runMCP(port int, dir string, args ...string) {
	port, dir, _ = parseGlobalFlags(port, dir, args)
	effectivePort, baseDir := setupEnv(port, dir)

	cfg := loadAppConfig(baseDir)

	token, err := relay.LoadOrCreateToken()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Erro carregando token: %v\n", err)
		os.Exit(1)
	}

	cache, err := cachestore.NewCacheManager(baseDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Erro abrindo cachestore: %v\n", err)
		os.Exit(1)
	}
	defer cache.Close()

	appr := approval.NewManager()
	appr.NotifyOnStderr = false // no modo MCP não polui stderr desnecessariamente

	var bridge relay.Bridge

	restHandler := relay.NewRESTHandler(token, AppVersion, cache, appr, func() relay.BridgeInfo {
		if bridge != nil {
			return bridge.Info()
		}
		return relay.BridgeInfo{Mode: "mcp", Port: effectivePort}
	})

	onCmdResult := func(cmd string, args any, data any) {
		recordCache(cache, cmd, args, data)
	}

	eb, err := relay.ElectAndRunWithConfig(effectivePort, token, restHandler, onCmdResult, cfg.RequireToken, cfg.AllowedExtensionIDs, cfg.UpdateBaseURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Erro iniciando eleição da ponte: %v\n", err)
		os.Exit(1)
	}
	bridge = eb
	defer eb.Close()

	mcpServer := mcptools.NewServer(eb, cache, appr, AppVersion)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Trata sinais SIGINT/SIGTERM
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigChan
		_ = eb.Close()
		_ = cache.Close()
		cancel()
	}()

	if err := mcpServer.Run(ctx, &mcp.StdioTransport{}); err != nil && err != context.Canceled && err != io.EOF {
		fmt.Fprintf(os.Stderr, "Servidor MCP finalizado: %v\n", err)
	}

	// Encerramento limpo ao sair do Run (EOF no stdin)
	_ = eb.Close()
	_ = cache.Close()
	cancel()
	os.Exit(0)
}

func recordCache(cache *cachestore.CacheManager, cmd string, args any, data any) {
	if cache == nil || data == nil {
		return
	}
	d, ok := data.(map[string]any)
	if !ok {
		return
	}

	u := fmt.Sprintf("%v", d["url"])
	title := fmt.Sprintf("%v", d["title"])

	switch cmd {
	case "screenshot":
		b64, _ := d["data"].(string)
		mime, _ := d["mimeType"].(string)
		if mime == "" {
			mime = "image/png"
		}
		if b64 != "" {
			_, _ = cache.Save(cachestore.SaveEntry{
				URL:         u,
				Title:       title,
				ContentType: "screenshot",
				ImageBase64: b64,
				MimeType:    mime,
			})
		}
	case "somScreenshot":
		b64, _ := d["data"].(string)
		mime, _ := d["mimeType"].(string)
		if mime == "" {
			mime = "image/jpeg"
		}
		legend, _ := d["legend"].(string)
		if b64 != "" {
			_, _ = cache.Save(cachestore.SaveEntry{
				URL:         u,
				Title:       title,
				ContentType: "som_screenshot",
				ImageBase64: b64,
				MimeType:    mime,
				Payload:     legend,
			})
		}
	case "getContent", "content":
		payload := d["content"]
		if payload == nil {
			payload = d["text"]
		}
		if payload != nil {
			_, _ = cache.Save(cachestore.SaveEntry{
				URL:         u,
				Title:       title,
				ContentType: "content",
				Payload:     payload,
			})
		}
	case "getInteractives", "interactives":
		payload := d["interactives"]
		if payload == nil {
			payload = d["formattedText"]
		}
		if payload != nil {
			_, _ = cache.Save(cachestore.SaveEntry{
				URL:         u,
				Title:       title,
				ContentType: "interactives",
				Payload:     payload,
			})
		}
	case "getHtml", "html":
		if htmlStr, ok := d["html"].(string); ok && htmlStr != "" {
			_, _ = cache.Save(cachestore.SaveEntry{
				URL:         u,
				Title:       title,
				ContentType: "html",
				Payload:     htmlStr,
			})
		}
	case "getApiData":
		if entries, ok := d["entries"].([]any); ok && len(entries) > 0 {
			_, _ = cache.Save(cachestore.SaveEntry{
				URL:         u,
				Title:       title,
				ContentType: "api_data",
				Payload:     entries,
			})
		}
	}
}
