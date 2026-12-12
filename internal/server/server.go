package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/agentauth"
	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/license"
	"geminidesktop-go/internal/llmcred"
	"geminidesktop-go/internal/mcp"
	"geminidesktop-go/internal/scheduler"
	"geminidesktop-go/internal/skillpacks"
	"geminidesktop-go/internal/skills"
	"geminidesktop-go/internal/skillvault"
	"geminidesktop-go/internal/store"
	"geminidesktop-go/internal/telegram"
	"geminidesktop-go/internal/telemetry"
	"geminidesktop-go/internal/tools"
	"geminidesktop-go/internal/updater"

	"github.com/edsonmsantos/browser-bridge/policymgr"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/pkg/browser"
)

// ErrPathIsDir é retornado por ValidateArtifactPath quando o caminho informado é um diretório
var ErrPathIsDir = errors.New("o caminho especificado é um diretório")

// ErrBlockedExecutable é retornado ao tentar abrir um arquivo cuja extensão o
// sistema operacional executaria/instalaria diretamente (.desktop, .sh, .exe...).
var ErrBlockedExecutable = errors.New("tipo de arquivo executável não permitido para abertura direta")

// GenerateSessionToken gera um token criptográfico efêmero para a sessão atual
func GenerateSessionToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("token-%d", time.Now().UnixNano())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Server) isAllowedOrigin(origin string) bool {
	if origin == "" {
		return false
	}
	if strings.HasPrefix(origin, "wails://") || strings.HasPrefix(origin, "https://wails.localhost") || strings.HasPrefix(origin, "http://wails.localhost") {
		return true
	}
	// Permite a porta exata da aplicação em 127.0.0.1
	expected127 := fmt.Sprintf("http://127.0.0.1:%d", s.port)
	if origin == expected127 || origin == "http://127.0.0.1" {
		return true
	}
	// Em modo de desenvolvimento (GMD_DEV=1 ou testes com porta 0), permite localhost (Vite 5173, etc.)
	if os.Getenv("GMD_DEV") == "1" || s.port == 0 {
		if origin == "http://localhost" || strings.HasPrefix(origin, "http://localhost:") || strings.HasPrefix(origin, "http://127.0.0.1:") {
			return true
		}
	}
	return false
}

// Server expõe a API HTTP e WebSocket para o frontend local
type Server struct {
	client     *acp.Client
	defaultCWD string
	staticFS   fs.FS
	store      *store.Store

	sessionToken string

	tempWorkspacesDir  string
	googleAccountsPath string

	mux *http.ServeMux

	mu               sync.Mutex
	currentSessionID string

	convMu         sync.RWMutex
	convSessions   map[string]string // convID -> sessionID
	sessConvs      map[string]string // sessionID -> convID
	orphanSessions map[string]bool   // sessionID -> bool (sessões de processos anteriores encerrados)
	loadMu         sync.Mutex        // serializa chamadas session/load evitando replay concorrente com prompt

	clientsMu sync.Mutex
	wsClients map[*websocket.Conn]bool
	writeMu   sync.Mutex // serializa writes WS (gorilla exige um único writer por conn)

	skillsMu       sync.Mutex
	skillsCache    map[string]skillsCacheEntry
	userSkillsDir  string
	skillPacksDir  string
	skillPacksMgr  *skillpacks.Manager
	skillPacksOnce sync.Once
	skillVault     *skillvault.Vault
	skillVaultOnce sync.Once

	notifications bool
	// telemetry envia heartbeats/eventos anonimizados (nil = desativado).
	telemetry *telemetry.Collector
	// nativeDynamicMCP mantém os MCPs executáveis mas fora do prompt até serem
	// ativados pela ferramenta mcp_tools (reduz drasticamente os tokens/passo).
	nativeDynamicMCP bool
	// notifyMu deduplica notificações de intervenção (mesmo pedido não repete).
	notifyMu   sync.Mutex
	notifySeen map[string]time.Time

	agentBinary string
	port        int
	turnTimeout time.Duration

	browserBridgePort          int
	browserBridgeTokenPath     string
	browserBridgeUpdateBaseURL string
	browserExtensionDir        string
	policyWriter               policymgr.PolicyWriter
	screenshotsBaseDir         string
	openFunc                   func(string) error // opener injetável (testes); nil usa browser.OpenFile

	mcpClient *mcp.Client
	mcpMu     sync.Mutex
	mcpCache  mcpCacheEntry

	devMu                sync.RWMutex
	developerMode        bool
	updateChannel        string
	defaultExecutionMode string
	configPath           string

	agentAuthMu   sync.Mutex
	agentAuthBusy bool
	agentAuthErr  string
	agentAuthFn   func() agentauth.Status // injetável em testes; nil = detecção real

	licenseMu       sync.RWMutex
	licenseVerifier *license.Verifier
	licenseFn       func() license.State // injetável em testes

	updaterMu     sync.RWMutex
	updaterStatus string // "idle", "checking", "downloading", "ready", "error"
	updaterInfo   *updater.UpdateInfo
	updaterError  string
	checkUpdateFn func() (*updater.UpdateInfo, error)

	scheduler         *scheduler.Scheduler
	telegramBot       *telegram.Bot
	attachmentsStopCh chan struct{}

	tgSentMu    sync.Mutex
	tgSentMedia map[string]map[string]bool // convID ("*" = ativo sem convID) -> cleanPath -> true

	engineMu   sync.RWMutex
	engineType string // "acp" | "native"
	// steeringMu protege a fila de prompts enviados durante um turno (steering).
	steeringMu     sync.Mutex
	steerQueues    map[string][]steerItem
	engineProvider string // "deepseek" | "commandcode" | "custom" | "stivetec"
	engineBaseURL  string
	// synthesisModel ativa a etapa final de síntese (resposta sem ferramentas).
	synthesisModel string
	// Cliente do modo "Tokens Stivetec" (credencial provisionada pelo backend).
	stivetecMu     sync.Mutex
	stivetecClient *llmcred.Client
	// defaultEngineMu serializa a aplicação do motor padrão automático
	// (licença com Tokens Stivetec), que roda em vários pontos do startup.
	defaultEngineMu    sync.Mutex
	engineAPIKey       string
	engineDefaultModel string
	reasoningEffort    string
	uiMode             string
	nativeMCP          *mcp.NativeManager
	nativeCancels      map[string]nativeCancelEntry
	nativeTurnLocks    map[string]*sync.Mutex
	nativePerms        map[string]chan bool
	nativeQuestions    map[string]chan tools.AskUserResult
}

type nativeCancelEntry struct {
	token  uint64
	cancel context.CancelFunc
}

// steerItem é um prompt enviado enquanto um turno estava em execução. Ele é
// executado como o próximo turno assim que o turno corrente termina.
type steerItem struct {
	Text  string
	Files []string
}

// enqueueSteer adiciona um prompt à fila de steering da conversa.
func (s *Server) enqueueSteer(convID, text string, files []string) {
	s.steeringMu.Lock()
	if s.steerQueues == nil {
		s.steerQueues = make(map[string][]steerItem)
	}
	s.steerQueues[convID] = append(s.steerQueues[convID], steerItem{Text: text, Files: files})
	s.steeringMu.Unlock()
}

// clearSteerQueue descarta prompts pendentes da conversa.
func (s *Server) clearSteerQueue(convID string) {
	s.steeringMu.Lock()
	delete(s.steerQueues, convID)
	s.steeringMu.Unlock()
}

// popSteer retira o próximo prompt pendente da conversa.
func (s *Server) popSteer(convID string) (steerItem, bool) {
	s.steeringMu.Lock()
	defer s.steeringMu.Unlock()
	q := s.steerQueues[convID]
	if len(q) == 0 {
		return steerItem{}, false
	}
	item := q[0]
	if len(q) == 1 {
		delete(s.steerQueues, convID)
	} else {
		s.steerQueues[convID] = q[1:]
	}
	return item, true
}

// hasPendingSteer informa se há prompt enfileirado aguardando execução.
func (s *Server) hasPendingSteer(convID string) bool {
	s.steeringMu.Lock()
	defer s.steeringMu.Unlock()
	return len(s.steerQueues[convID]) > 0
}

// acpTurnRunning informa se o motor ACP tem um turno em andamento na conversa.
// O cliente ACP registra o canal do prompt ativo por sessão.
func (s *Server) acpTurnRunning(convID string) bool {
	if s.client == nil || s.store == nil {
		return false
	}
	conv, err := s.store.GetConversation(convID)
	if err != nil || conv == nil {
		return false
	}
	sessID := conv.ACPSessionID
	if sessID == "" || strings.HasPrefix(sessID, "native-") {
		return false
	}
	return s.client.IsPrompting(sessID)
}

// turnRunning informa se há um turno efetivamente em execução para a conversa.
// Inclui o motor ACP (que não usa nativeCancels). NÃO considera a fila de
// steering: runQueuedSteer usa esta função como guarda antes de consumir a fila.
func (s *Server) turnRunning(convID string) bool {
	s.engineMu.RLock()
	_, ok := s.nativeCancels[convID]
	s.engineMu.RUnlock()
	if ok {
		return true
	}
	return s.acpTurnRunning(convID)
}

// hasWorkPending informa se a conversa ainda tem trabalho pela frente: um turno
// em execução ou prompt de steering na fila. Usado pelo endpoint de estado para
// a UI manter o indicador de trabalho na virada entre turnos encadeados.
func (s *Server) hasWorkPending(convID string) bool {
	return s.turnRunning(convID) || s.hasPendingSteer(convID)
}

type mcpCacheEntry struct {
	servers   []mcp.Server
	available bool
	expiresAt time.Time
}

type skillsCacheEntry struct {
	skills    []skills.Skill
	expiresAt time.Time
}

// NewServer inicializa o servidor preservando compatibilidade legada
func NewServer(client *acp.Client, defaultCwd string, staticFS fs.FS) *Server {
	st, err := store.NewStore("")
	if err != nil {
		log.Printf("[aviso] Não foi possível abrir store SQLite padrão: %v", err)
	}
	return NewServerV2(client, defaultCwd, staticFS, st)
}

// NewServerV2 inicializa o servidor com persistência SQLite
func NewServerV2(client *acp.Client, defaultCwd string, staticFS fs.FS, st *store.Store) *Server {
	s := &Server{
		client:            client,
		defaultCWD:        defaultCwd,
		staticFS:          staticFS,
		store:             st,
		mux:               http.NewServeMux(),
		convSessions:      make(map[string]string),
		sessConvs:         make(map[string]string),
		orphanSessions:    make(map[string]bool),
		wsClients:         make(map[*websocket.Conn]bool),
		skillsCache:       make(map[string]skillsCacheEntry),
		port:              8399,
		turnTimeout:       900 * time.Second,
		browserBridgePort: 9223,
		mcpClient:         mcp.NewClient("agy"),
		updateChannel:     "stable",
		tgSentMedia:       make(map[string]map[string]bool),
		notifySeen:        make(map[string]time.Time),
	}

	if s.client != nil {
		s.client.SetOnExitHandler(s.handleAgentExit)
	}

	s.initScheduler()
	s.initTelegramBot()
	s.setupRoutes()
	return s
}

// StartAutomation inicia o agendador de tarefas e o bot do Telegram conforme a configuração.
func (s *Server) StartAutomation(cfg *config.Config) {
	if s.scheduler != nil {
		s.scheduler.Start()
	}
	if s.telegramBot != nil && cfg != nil {
		s.telegramBot.ApplyConfig(cfg.Telegram, s.defaultCWD, cfg.GetDefaultExecutionMode())
	}
	// Limpeza periódica de anexos do Telegram (> 7 dias)
	s.startAttachmentsCleanupLoop(7 * 24 * time.Hour)
}

// StopAutomation encerra o bot e o agendador de forma limpa.
func (s *Server) StopAutomation() {
	if s.attachmentsStopCh != nil {
		close(s.attachmentsStopCh)
		s.attachmentsStopCh = nil
	}
	if s.telegramBot != nil {
		s.telegramBot.Stop()
	}
	s.engineMu.Lock()
	nm := s.nativeMCP
	s.nativeMCP = nil
	s.engineMu.Unlock()
	if nm != nil {
		nm.Close()
	}
	if s.scheduler != nil {
		s.scheduler.Stop()
	}
}

func (s *Server) handleAgentExit() {
	s.convMu.Lock()
	defer s.convMu.Unlock()
	for sessID := range s.sessConvs {
		s.orphanSessions[sessID] = true
	}
}

// SetTempWorkspacesDir define o diretório raiz para criação de workspaces temporários
func (s *Server) SetTempWorkspacesDir(dir string) {
	s.tempWorkspacesDir = dir
}

func (s *Server) getTempWorkspacesDir() string {
	if s.tempWorkspacesDir != "" {
		return s.tempWorkspacesDir
	}
	return filepath.Join(os.TempDir(), "geminidesktop")
}

// clientOrError responde 503 se o agente ACP não está disponível (ex.: falha
// ao iniciar o processo). Retorna true se é seguro usar s.client.
func (s *Server) clientOrError(w http.ResponseWriter) bool {
	if s.IsNativeEngine() {
		return true
	}
	if s.client == nil {
		http.Error(w, "agente ACP indisponível (falha ao iniciar o agente)", http.StatusServiceUnavailable)
		return false
	}
	return true
}

// SetNotificationsEnabled liga/desliga notificações nativas de fim de turno
func (s *Server) SetNotificationsEnabled(enabled bool) {
	s.notifications = enabled
}

// SetNativeDynamicMCP liga/desliga os MCPs dinâmicos no motor nativo.
func (s *Server) SetNativeDynamicMCP(enabled bool) {
	s.nativeDynamicMCP = enabled
}

// SetTelemetry injeta o coletor de telemetria (nil desativa o envio).
func (s *Server) SetTelemetry(c *telemetry.Collector) {
	s.mu.Lock()
	s.telemetry = c
	s.mu.Unlock()
}

// TelemetryConfigured informa se o coletor de telemetria está ativo.
func (s *Server) TelemetryConfigured() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.telemetry != nil
}

// reportTelemetry registra um evento de erro anonimizado (no-op se desligado).
func (s *Server) reportTelemetry(kind, message string) {
	s.mu.Lock()
	c := s.telemetry
	s.mu.Unlock()
	if c == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), telemetry.RequestTimeout)
	defer cancel()
	c.ReportEvent(ctx, kind, message)
}

// NativeDynamicMCPEnabled informa se o catálogo MCP do motor nativo é dinâmico.
func (s *Server) NativeDynamicMCPEnabled() bool {
	return s.nativeDynamicMCP
}

// SetAgentBinary define o nome ou caminho do binário do agente ACP configurado
func (s *Server) SetAgentBinary(binary string) {
	s.agentBinary = binary
}

// SetPort define a porta do servidor HTTP
func (s *Server) SetPort(port int) {
	s.port = port
}

// SetSessionToken define o token de autorização efêmero da sessão atual
func (s *Server) SetSessionToken(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessionToken = token
}

// SessionToken retorna o token de autorização configurado
func (s *Server) SessionToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessionToken
}

// SetTurnTimeout define a duração máxima permitida para um turno (0 = sem limite)
func (s *Server) SetTurnTimeout(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.turnTimeout = d
}

// sessionInitTimeout é o limite para criar/retomar uma sessão ACP (session/new,
// session/load). Agentes como o commandcode inicializam TODOS os servidores MCP
// antes de responder session/new; se um MCP estiver lento ou travado, o próprio
// agente só conclui no seu timeout interno (~80s). Um limite curto aqui era
// interpretado pelo usuário como "o tempo expirou" antes de o agente terminar.
const sessionInitTimeout = 120 * time.Second

// sessionInitCtx deriva um contexto com sessionInitTimeout para criar/retomar
// uma sessão ACP, usando o contexto do pai (ou Background quando nil).
func sessionInitCtx(parent context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, sessionInitTimeout)
}

// SetBrowserBridge configura a porta e o caminho do token da ponte do navegador
func (s *Server) SetBrowserBridge(port int, tokenPath string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.browserBridgePort = port
	s.browserBridgeTokenPath = tokenPath
}

// SetScreenshotsBaseDir configura o diretório base para salvar screenshots
func (s *Server) SetScreenshotsBaseDir(dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.screenshotsBaseDir = dir
}

// SetUserSkillsDir define o diretório raiz das skills de usuário (global)
func (s *Server) SetUserSkillsDir(dir string) {
	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	s.userSkillsDir = dir
}

// ClearSkillsCache invalida o cache em memória das skills
func (s *Server) ClearSkillsCache() {
	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	s.skillsCache = make(map[string]skillsCacheEntry)
}

// SetMCPClient injeta um cliente customizado de MCP (usado em testes)
func (s *Server) SetMCPClient(client *mcp.Client) {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	s.mcpClient = client
	s.mcpCache = mcpCacheEntry{}
}

func isImageFile(path string, size int64) bool {
	if size > 5*1024*1024 || size == 0 {
		return false
	}
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp":
		return true
	default:
		return false
	}
}

func detectImageMime(path string, data []byte) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".bmp":
		return "image/bmp"
	default:
		mime := http.DetectContentType(data)
		if strings.HasPrefix(mime, "image/") {
			return mime
		}
		return "application/octet-stream"
	}
}

func validateImageFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	header := make([]byte, 512)
	n, err := f.Read(header)
	if err != nil && err != io.EOF {
		return err
	}
	if n == 0 {
		return errors.New("arquivo vazio")
	}

	mime := http.DetectContentType(header[:n])
	ext := strings.ToLower(filepath.Ext(path))

	isStdlibImage := mime == "image/png" || mime == "image/jpeg" || mime == "image/gif" ||
		ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif"

	if isStdlibImage {
		if _, err := f.Seek(0, 0); err != nil {
			return err
		}
		if _, _, err := image.DecodeConfig(f); err != nil {
			return err
		}
	}

	return nil
}

func (s *Server) ensureActiveSession(ctx context.Context, conv *store.Conversation) (string, error) {
	if s.IsNativeEngine() {
		sessID := conv.ACPSessionID
		if !strings.HasPrefix(sessID, "native-") {
			sessID = "native-" + conv.ID
			if s.store != nil {
				_ = s.store.UpdateConversationACPSession(conv.ID, sessID)
			}
		}
		s.convMu.Lock()
		s.convSessions[conv.ID] = sessID
		s.sessConvs[sessID] = conv.ID
		s.convMu.Unlock()
		return sessID, nil
	}

	if s.client == nil {
		return "", errors.New("agente ACP indisponível (falha ao iniciar o agente)")
	}
	if s.client == nil {
		return "", errors.New("cliente ACP não inicializado")
	}

	if err := s.client.EnsureProcess(ctx); err != nil {
		return "", err
	}

	s.convMu.Lock()
	activeSessID := s.convSessions[conv.ID]
	isOrphan := s.orphanSessions[conv.ACPSessionID] || conv.ACPSessionID == "" || activeSessID != conv.ACPSessionID
	s.convMu.Unlock()

	if !isOrphan {
		return conv.ACPSessionID, nil
	}

	// Se a sessão for órfã (o processo anterior do agente encerrou), tenta retomar com session/load
	if conv.ACPSessionID != "" {
		s.loadMu.Lock()
		// Re-checa após adquirir lock caso outra goroutine (ex.: /resume) já tenha carregado.
		s.convMu.Lock()
		alreadyLoaded := s.convSessions[conv.ID] == conv.ACPSessionID && !s.orphanSessions[conv.ACPSessionID]
		s.convMu.Unlock()
		if alreadyLoaded {
			s.loadMu.Unlock()
			return conv.ACPSessionID, nil
		}

		loadErr := s.client.LoadSession(ctx, conv.ACPSessionID)
		if loadErr == nil {
			s.convMu.Lock()
			delete(s.orphanSessions, conv.ACPSessionID)
			s.convSessions[conv.ID] = conv.ACPSessionID
			s.sessConvs[conv.ACPSessionID] = conv.ID
			s.convMu.Unlock()
			s.loadMu.Unlock()
			return conv.ACPSessionID, nil
		}
		s.loadMu.Unlock()
		log.Printf("[server] session/load falhou (%v), criando nova sessão para conversa %s", loadErr, conv.ID)
	}

	// Caso session/load não seja suportado ou falhe, cria nova sessão no processo respawnado
	newSessID, err := s.client.NewSession(ctx, conv.CWD)
	if err != nil {
		return "", err
	}

	if conv.ModelID != "" {
		_ = s.client.SetModel(ctx, newSessID, conv.ModelID)
	}
	if conv.ModeID != "" {
		_ = s.client.SetMode(ctx, newSessID, conv.ModeID)
	}

	if s.store != nil {
		_ = s.store.UpdateConversationACPSession(conv.ID, newSessID)
	}

	s.convMu.Lock()
	if conv.ACPSessionID != "" {
		delete(s.orphanSessions, conv.ACPSessionID)
		delete(s.sessConvs, conv.ACPSessionID)
	}
	conv.ACPSessionID = newSessID
	s.convSessions[conv.ID] = newSessID
	s.sessConvs[newSessID] = conv.ID
	s.convMu.Unlock()

	return newSessID, nil
}

func (s *Server) checkWebSocketOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	s.mu.Lock()
	token := s.sessionToken
	s.mu.Unlock()

	// Se não há Origin (cliente CLI ou conexão local)
	if origin == "" {
		if token != "" {
			tok := r.URL.Query().Get("token")
			if tok == "" {
				tok = r.Header.Get("X-Gemini-Token")
			}
			return tok == token
		}
		return true
	}

	if !s.isAllowedOrigin(origin) {
		return false
	}

	if token != "" {
		tok := r.URL.Query().Get("token")
		if tok == "" {
			tok = r.Header.Get("X-Gemini-Token")
		}
		return tok == token
	}

	return true
}

// Handler expõe o roteador HTTP com middleware CORS
func (s *Server) Handler() http.Handler {
	return s.corsMiddleware(s.mux)
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")

		if origin != "" {
			if !s.isAllowedOrigin(origin) {
				http.Error(w, "Origin not allowed", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,PATCH,DELETE,OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Gemini-Token, Authorization")
		}

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		// Proteção contra payload excessivo / DoS por exaustão de memória (40MB cobre anexos base64 de até 25-28MB)
		if r.Body != nil && (r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete) {
			r.Body = http.MaxBytesReader(w, r.Body, 40<<20) // 40MB max
		}

		// Validação de token de sessão em endpoints protegidos
		s.mu.Lock()
		token := s.sessionToken
		s.mu.Unlock()

		// Endpoints públicos isentos de token: GET / e GET /api/health
		isPublic := r.Method == http.MethodGet && (r.URL.Path == "/" || r.URL.Path == "/api/health")

		if !isPublic && token != "" {
			clientToken := r.Header.Get("X-Gemini-Token")
			if clientToken == "" {
				authHdr := r.Header.Get("Authorization")
				if strings.HasPrefix(authHdr, "Bearer ") {
					clientToken = strings.TrimPrefix(authHdr, "Bearer ")
				}
			}
			if clientToken == "" && r.URL.Path == "/api/stream" {
				clientToken = r.URL.Query().Get("token")
			}
			if clientToken != token {
				http.Error(w, "Unauthorized: missing or invalid session token", http.StatusUnauthorized)
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) setupRoutes() {
	// Endpoints comuns
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/diagnostics", s.handleDiagnostics)
	s.mux.HandleFunc("GET /api/onboarding/status", s.handleOnboardingStatus)
	s.mux.HandleFunc("POST /api/onboarding/done", s.handleOnboardingDone)
	s.mux.HandleFunc("GET /api/agent-info", s.handleAgentInfo)
	s.mux.HandleFunc("GET /api/agent/auth", s.handleAgentAuth)
	s.mux.HandleFunc("POST /api/agent/login", s.handleAgentLogin)
	s.mux.HandleFunc("POST /api/agent/install", s.handleAgentInstall)
	s.mux.HandleFunc("GET /api/license", s.handleLicense)
	s.mux.HandleFunc("POST /api/license/refresh", s.handleLicenseRefresh)
	s.mux.HandleFunc("POST /api/license/activate", s.handleLicenseActivate)
	s.mux.HandleFunc("GET /api/stream", s.handleStream)
	s.mux.HandleFunc("GET /api/models", s.handleModels)
	s.mux.HandleFunc("GET /api/workspaces", s.handleWorkspaces)
	s.mux.HandleFunc("GET /api/skills", s.handleSkills)
	s.mux.HandleFunc("POST /api/skills/sync", s.handleSyncSkillPacks)
	s.mux.HandleFunc("POST /api/skills/packs/{slug}/toggle", s.handleToggleSkillPack)
	s.mux.HandleFunc("POST /api/skills/vault", s.handleSaveSkillVaultSecret)
	s.mux.HandleFunc("DELETE /api/skills/vault", s.handleDeleteSkillVaultSecret)
	s.mux.HandleFunc("GET /api/mcp", s.handleListMCP)
	s.mux.HandleFunc("POST /api/mcp/{name}/toggle", s.handleToggleMCP)
	s.mux.HandleFunc("GET /api/search", s.handleSearch)
	s.mux.HandleFunc("POST /api/attachments", s.handleAttachment)
	s.mux.HandleFunc("GET /api/clipboard/image", s.handleClipboardImage)
	s.mux.HandleFunc("GET /api/conversations/{id}/artifacts", s.handleArtifacts)
	s.mux.HandleFunc("POST /api/export/pdf", s.handleExportPDF)
	s.mux.HandleFunc("POST /api/export/conversations", s.handleExportConversations)
	s.mux.HandleFunc("POST /api/open-url", s.handleOpenURL)
	s.mux.HandleFunc("POST /api/artifacts/open", s.handleOpenArtifact)
	s.mux.HandleFunc("POST /api/artifacts/reveal", s.handleRevealArtifact)
	s.mux.HandleFunc("GET /api/open-with", s.handleListOpenWith)
	s.mux.HandleFunc("POST /api/open-with", s.handleOpenWith)
	s.mux.HandleFunc("GET /api/conversations/{id}/goal", s.handleGetGoal)
	s.mux.HandleFunc("POST /api/conversations/{id}/goal", s.handleSetGoal)
	s.mux.HandleFunc("POST /api/files/content", s.handleFileContent)
	s.mux.HandleFunc("POST /api/sources/resolve", s.handleResolveSources)

	// Integração com Navegador (Browser Bridge)
	s.mux.HandleFunc("GET /api/browser/status", s.handleBrowserStatus)
	s.mux.HandleFunc("GET /api/browser/approvals", s.handleBrowserApprovals)
	s.mux.HandleFunc("POST /api/browser/approvals/{id}", s.handleBrowserResolveApproval)
	s.mux.HandleFunc("GET /api/browser/wizard/state", s.handleBrowserWizardState)
	s.mux.HandleFunc("POST /api/browser/install-policy", s.handleBrowserInstallPolicy)
	s.mux.HandleFunc("POST /api/browser/remove-policy", s.handleBrowserRemovePolicy)
	s.mux.HandleFunc("POST /api/browser/extension/extract", s.handleBrowserExtensionExtract)

	// Biblioteca de prompts salvos
	s.mux.HandleFunc("GET /api/prompts", s.handleListPrompts)
	s.mux.HandleFunc("POST /api/prompts", s.handleCreatePrompt)
	s.mux.HandleFunc("PUT /api/prompts/{id}", s.handleUpdatePrompt)
	s.mux.HandleFunc("DELETE /api/prompts/{id}", s.handleDeletePrompt)

	// Tarefas Agendadas (Cron)
	s.mux.HandleFunc("GET /api/schedules", s.handleListSchedules)
	s.mux.HandleFunc("POST /api/schedules", s.handleCreateSchedule)
	s.mux.HandleFunc("PUT /api/schedules/{id}", s.handleUpdateSchedule)
	s.mux.HandleFunc("POST /api/schedules/{id}/toggle", s.handleToggleSchedule)
	s.mux.HandleFunc("POST /api/schedules/{id}/run", s.handleRunScheduleNow)
	s.mux.HandleFunc("DELETE /api/schedules/{id}", s.handleDeleteSchedule)
	s.mux.HandleFunc("GET /api/schedules/{id}/runs", s.handleListScheduleRuns)

	// Acesso Remoto via Bot (Telegram)
	s.mux.HandleFunc("GET /api/telegram/status", s.handleTelegramStatus)
	s.mux.HandleFunc("POST /api/telegram/config", s.handleTelegramConfig)
	s.mux.HandleFunc("POST /api/telegram/pairing-code", s.handleTelegramPairingCode)
	s.mux.HandleFunc("DELETE /api/telegram/chats/{chatId}", s.handleTelegramDeleteChat)
	s.mux.HandleFunc("PATCH /api/telegram/chats/{chatId}", s.handleTelegramUpdateChat)
	s.mux.HandleFunc("POST /api/telegram/chats/{chatId}/test", s.handleTelegramTestChat)
	s.mux.HandleFunc("POST /api/telegram/attachments/cleanup", s.handleTelegramAttachmentsCleanup)
	s.mux.HandleFunc("POST /api/telegram/send-media", s.handleTelegramSendMedia)
	s.mux.HandleFunc("POST /api/telegram/send-message", s.handleTelegramSendMessage)

	// Modo Desenvolvedor e Configurações de Runtime
	s.mux.HandleFunc("GET /api/config", s.handleGetConfig)
	s.mux.HandleFunc("POST /api/config", s.handleUpdateConfig)
	s.mux.HandleFunc("GET /api/engines", s.handleGetEngines)
	s.mux.HandleFunc("POST /api/engines/select", s.handleSelectEngine)
	s.mux.HandleFunc("POST /api/question/respond", s.handleQuestionRespond)

	// Atualizações (Updater)
	s.mux.HandleFunc("GET /api/updater/status", s.handleUpdaterStatus)
	s.mux.HandleFunc("POST /api/updater/check", s.handleUpdaterCheck)

	// Logs do Sistema
	s.mux.HandleFunc("GET /api/logs/path", s.handleLogsPath)
	s.mux.HandleFunc("GET /api/logs/tail", s.handleLogsTail)
	s.mux.HandleFunc("POST /api/logs/reveal", s.handleLogsReveal)

	// Provedores personalizados (CRUD)
	s.mux.HandleFunc("GET /api/providers/custom", s.handleListCustomProviders)
	s.mux.HandleFunc("POST /api/providers/custom", s.handleUpsertCustomProvider)
	s.mux.HandleFunc("DELETE /api/providers/custom/{id}", s.handleDeleteCustomProvider)

	// Modo "Tokens Stivetec": status, consumo e sincronização de credencial.
	s.mux.HandleFunc("GET /api/stivetec/status", s.handleStivetecStatus)
	s.mux.HandleFunc("POST /api/stivetec/sync", s.handleStivetecSync)

	// Arquivos de instruções do workspace (GEMINI.md / AGENTS.md)
	s.mux.HandleFunc("GET /api/workspace/instruction-file", s.handleGetWorkspaceInstructionFile)
	s.mux.HandleFunc("POST /api/workspace/instruction-file", s.handleSaveWorkspaceInstructionFile)

	// Modo desenvolvedor: arquivos modificados e diff
	s.mux.HandleFunc("GET /api/dev/changed-files", s.handleDevChangedFiles)
	s.mux.HandleFunc("GET /api/dev/file-diff", s.handleDevFileDiff)
	s.mux.HandleFunc("POST /api/dev/open-in-editor", s.handleDevOpenInEditor)

	// Pastas de conversas
	s.mux.HandleFunc("GET /api/folders", s.handleListFolders)
	s.mux.HandleFunc("PATCH /api/conversations/{id}/folder", s.handlePatchConversationFolder)
	s.mux.HandleFunc("DELETE /api/folders/{name...}", s.handleDeleteFolder)

	// Endpoints v2 de conversas
	s.mux.HandleFunc("POST /api/conversations", s.handleCreateConversation)
	s.mux.HandleFunc("GET /api/conversations", s.handleListConversations)
	s.mux.HandleFunc("GET /api/conversations/{id}", s.handleGetConversation)
	s.mux.HandleFunc("DELETE /api/conversations/{id}", s.handleDeleteConversation)
	s.mux.HandleFunc("PATCH /api/conversations/{id}", s.handlePatchConversation)
	s.mux.HandleFunc("GET /api/conversations/{id}/capabilities", s.handleConversationCapabilities)
	s.mux.HandleFunc("POST /api/conversations/{id}/mode", s.handleConversationMode)
	s.mux.HandleFunc("POST /api/conversations/{id}/prompt", s.handleConversationPrompt)
	s.mux.HandleFunc("POST /api/conversations/{id}/compact", s.handleConversationCompact)
	s.mux.HandleFunc("POST /api/conversations/{id}/plan", s.handleConversationPlan)
	s.mux.HandleFunc("GET /api/conversations/{id}/state", s.handleConversationState)
	s.mux.HandleFunc("POST /api/conversations/{id}/regenerate", s.handleConversationRegenerate)
	s.mux.HandleFunc("POST /api/conversations/{id}/resume", s.handleConversationResume)

	// Endpoints legados (deprecated)
	s.mux.HandleFunc("POST /api/session", s.handleSession)
	s.mux.HandleFunc("POST /api/prompt", s.handlePrompt)
	s.mux.HandleFunc("POST /api/permission", s.handlePermission)
	s.mux.HandleFunc("POST /api/cancel", s.handleCancel)

	// Arquivos estáticos da interface web ou endpoint de status quando API-only
	if s.staticFS != nil {
		fileServer := http.FileServer(http.FS(s.staticFS))
		s.mux.Handle("/", fileServer)
	} else {
		s.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"app":    "Gemini Desktop API",
				"status": "running",
			})
		})
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "ok",
		"version": updater.AppVersion,
	})
}

// GET /api/agent-info
func (s *Server) handleAgentInfo(w http.ResponseWriter, r *http.Request) {
	// NOTA: já é nil-safe — o email vem do arquivo google_accounts.json e o
	// tier é condicional (abaixo); não usar clientOrError aqui.
	w.Header().Set("Content-Type", "application/json")

	type response struct {
		Email *string       `json:"email"`
		Tier  *acp.TierInfo `json:"tier"`
	}

	var tier *acp.TierInfo
	if s.client != nil {
		tier = s.client.LatestTier()
	}

	email := s.readActiveGoogleEmail()
	// Fallback: o agy guarda a conta no Credential Manager, não em
	// ~/.gemini/google_accounts.json. Sem isso, o usuário logado não apareceria.
	if email == nil {
		if account := s.agentAuthStatus().Account; account != "" {
			email = &account
		}
	}
	_ = json.NewEncoder(w).Encode(response{Email: email, Tier: tier})
}

// GET /api/models
func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	if !s.IsNativeEngine() && !s.clientOrError(w) {
		return
	}
	models := s.ActiveModels(r.Context())
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(models)
}

// GET /api/workspaces
func (s *Server) handleWorkspaces(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]interface{}{})
		return
	}

	wsList, err := s.store.ListWorkspaces(10)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(wsList)
}

// SkillsResponse formato de resposta de GET /api/skills
type SkillsResponse struct {
	Skills       []skills.Skill         `json:"skills"`
	UserDir      string                 `json:"userDir"`
	WorkspaceDir *string                `json:"workspaceDir"`
	Groups       []skillpacks.GroupInfo `json:"groups,omitempty"`
	Packs        []skillpacks.PackState `json:"packs,omitempty"`
	LastSyncAt   *time.Time             `json:"lastSyncAt,omitempty"`
	SyncError    string                 `json:"syncError,omitempty"`
}

// GET /api/skills?cwd=<path>
func (s *Server) handleSkills(w http.ResponseWriter, r *http.Request) {
	s.skillsMu.Lock()
	userDir := s.userSkillsDir
	s.skillsMu.Unlock()

	if userDir == "" {
		home, err := os.UserHomeDir()
		if err == nil {
			userDir = filepath.Join(home, ".agents", "skills")
		}
	}

	var workspaceDir *string
	var wsDirToScan string
	cwd := strings.TrimSpace(r.URL.Query().Get("cwd"))
	if cwd != "" {
		info, err := os.Stat(cwd)
		if err == nil && info.IsDir() {
			wsSkills := filepath.Join(cwd, ".agents", "skills")
			workspaceDir = &wsSkills
			wsDirToScan = wsSkills
		}
	}

	var packState skillpacks.State
	var managedDirs []skills.ManagedDir
	if mgr := s.skillPacksManager(); mgr != nil {
		packState = mgr.Status()
		managedDirs = mgr.ActiveManagedDirs()
	}

	cacheKey := userDir + "|" + wsDirToScan + "|" + packState.SyncHash

	s.skillsMu.Lock()
	if entry, found := s.skillsCache[cacheKey]; found && time.Now().Before(entry.expiresAt) {
		skillsCopy := entry.skills
		s.skillsMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(SkillsResponse{
			Skills:       skillsCopy,
			UserDir:      userDir,
			WorkspaceDir: workspaceDir,
			Groups:       packState.Groups,
			Packs:        packState.Packs,
			LastSyncAt:   packState.LastSyncAt,
			SyncError:    packState.LastError,
		})
		return
	}
	s.skillsMu.Unlock()

	scanner := skills.Scanner{
		ManagedDirs:  managedDirs,
		UserDir:      userDir,
		WorkspaceDir: wsDirToScan,
	}
	list, _ := scanner.Scan()
	if list == nil {
		list = []skills.Skill{}
	}
	s.annotateSkillSecrets(list)

	s.skillsMu.Lock()
	s.skillsCache[cacheKey] = skillsCacheEntry{
		skills:    list,
		expiresAt: time.Now().Add(30 * time.Second),
	}
	s.skillsMu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(SkillsResponse{
		Skills:       list,
		UserDir:      userDir,
		WorkspaceDir: workspaceDir,
		Groups:       packState.Groups,
		Packs:        packState.Packs,
		LastSyncAt:   packState.LastSyncAt,
		SyncError:    packState.LastError,
	})
}

var mcpNameRegex = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// GET /api/mcp
func (s *Server) handleListMCP(w http.ResponseWriter, r *http.Request) {
	if s.IsNativeEngine() || !s.IsGoogleEngine() {
		s.handleListSharedMCP(w, r)
		return
	}
	// Garante o registro do browser-bridge no agy ao abrir a aba MCP.
	s.EnsureBrowserBridgeMCP()

	s.mcpMu.Lock()
	if time.Now().Before(s.mcpCache.expiresAt) {
		servers := s.mcpCache.servers
		avail := s.mcpCache.available
		s.mcpMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"servers":   servers,
			"available": avail,
		})
		return
	}
	client := s.mcpClient
	if client == nil {
		client = mcp.NewClient("agy")
		s.mcpClient = client
	}
	s.mcpMu.Unlock()

	list, err := client.List(r.Context())
	available := true
	if err != nil {
		if errors.Is(err, mcp.ErrMCPUnavailable) {
			available = false
			list = []mcp.Server{}
		} else {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if list == nil {
		list = []mcp.Server{}
	}

	s.mcpMu.Lock()
	s.mcpCache = mcpCacheEntry{
		servers:   list,
		available: available,
		expiresAt: time.Now().Add(5 * time.Second),
	}
	s.mcpMu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"servers":   list,
		"available": available,
	})
}

// POST /api/mcp/{name}/toggle
func (s *Server) handleToggleMCP(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !mcpNameRegex.MatchString(name) {
		http.Error(w, "invalid server name", http.StatusBadRequest)
		return
	}

	var req struct {
		Enable bool `json:"enable"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	if s.IsNativeEngine() || !s.IsGoogleEngine() {
		s.handleToggleSharedMCP(w, r, name, req.Enable)
		return
	}

	s.mcpMu.Lock()
	client := s.mcpClient
	if client == nil {
		client = mcp.NewClient("agy")
		s.mcpClient = client
	}
	s.mcpMu.Unlock()

	var err error
	if req.Enable {
		err = client.Enable(r.Context(), name)
	} else {
		err = client.Disable(r.Context(), name)
	}

	if err != nil {
		if errors.Is(err, mcp.ErrMCPUnavailable) {
			http.Error(w, "agy CLI indisponível", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Invalida cache de listagem
	s.mcpMu.Lock()
	s.mcpCache = mcpCacheEntry{}
	s.mcpMu.Unlock()

	// Também sincroniza o toggle no catálogo compartilhado (~/.geminidesktop/mcp.json)
	if shared, lerr := mcp.LoadSharedConfig(""); lerr == nil {
		for i := range shared.Servers {
			if shared.Servers[i].Name == name {
				shared.Servers[i].Enabled = req.Enable
			}
		}
		_ = mcp.SaveSharedConfig("", shared)
	}

	// Re-lista para retornar o status atualizado
	updatedList, err := client.List(r.Context())
	var updatedServer *mcp.Server
	status := "disabled"
	if req.Enable {
		status = "enabled"
	}
	if err == nil {
		for _, srv := range updatedList {
			if srv.Name == name {
				updatedServer = &srv
				status = srv.Status
				break
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	resp := map[string]interface{}{
		"name":   name,
		"status": status,
	}
	if updatedServer != nil {
		resp["server"] = updatedServer
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// GET /api/search?q=<query>
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if s.store == nil || q == "" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"results": []store.SearchResult{},
		})
		return
	}

	results, err := s.store.Search(q, 40)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"results": results,
	})
}

// POST /api/conversations {cwd, modelId?, modeId?}
func (s *Server) handleCreateConversation(w http.ResponseWriter, r *http.Request) {
	if !s.clientOrError(w) {
		return
	}
	var req struct {
		CWD     string `json:"cwd"`
		ModelID string `json:"modelId"`
		ModeID  string `json:"modeId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	convID := uuid.New().String()

	cwd := strings.TrimSpace(req.CWD)
	isTemp := false
	if cwd == "" {
		tempBase := s.getTempWorkspacesDir()
		cwd = filepath.Join(tempBase, convID)
		if err := os.MkdirAll(cwd, 0700); err != nil {
			http.Error(w, "falha ao criar workspace temporario: "+err.Error(), http.StatusInternalServerError)
			return
		}
		isTemp = true
	} else {
		// Validação de cwd: deve ser absoluto e existir
		if !filepath.IsAbs(cwd) {
			http.Error(w, "cwd deve ser um caminho absoluto", http.StatusBadRequest)
			return
		}
		info, err := os.Stat(cwd)
		if err != nil || !info.IsDir() {
			http.Error(w, "cwd inválido ou inexistente", http.StatusBadRequest)
			return
		}
	}

	var (
		sessID        string
		effectiveMode string
		agentTag      = "acp"
	)
	if s.IsNativeEngine() {
		sessID = "native-" + convID
		agentTag = "native"
		effectiveMode = req.ModeID
		if effectiveMode == "" {
			effectiveMode = s.GetDefaultExecutionMode()
		}
	} else {
		if !s.clientOrError(w) {
			return
		}
		ctx, cancel := sessionInitCtx(r.Context())
		defer cancel()

		start := time.Now()
		var err error
		sessID, err = s.client.NewSession(ctx, cwd)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				log.Printf("[acp] session/new excedeu %s (agente %s): inicialização dos MCPs travada",
					sessionInitTimeout, s.agentBinary)
				http.Error(w, "o agente demorou demais para inicializar a sessão (um servidor MCP pode estar travado)", http.StatusGatewayTimeout)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if d := time.Since(start); d > 3*time.Second {
			log.Printf("[acp] session/new levou %s (MCPs lentos?)", d.Round(time.Millisecond))
		}

		if req.ModelID != "" {
			_ = s.client.SetModel(ctx, sessID, req.ModelID)
		}

		effectiveMode = req.ModeID
		if effectiveMode == "" {
			effectiveMode = config.AgentModeForBinary(s.agentBinary, s.GetDefaultExecutionMode())
		}
		_ = s.client.SetMode(ctx, sessID, effectiveMode)
	}

	conv := &store.Conversation{
		ID:           convID,
		Title:        "",
		Agent:        agentTag,
		ModelID:      req.ModelID,
		ModeID:       effectiveMode,
		CWD:          cwd,
		ACPSessionID: sessID,
	}

	if s.store != nil {
		if err := s.store.CreateConversation(conv); err != nil {
			http.Error(w, "falha ao persistir conversa: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if !isTemp {
			_ = s.store.TouchWorkspace(cwd)
		}
	}

	s.convMu.Lock()
	s.convSessions[convID] = sessID
	s.sessConvs[sessID] = convID
	s.convMu.Unlock()

	s.mu.Lock()
	s.currentSessionID = sessID
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"id":        convID,
		"title":     "",
		"sessionId": sessID,
		"cwd":       cwd,
		"modelId":   req.ModelID,
		"modeId":    req.ModeID,
	})
}

// GET /api/conversations
func (s *Server) handleListConversations(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]interface{}{})
		return
	}

	list, err := s.store.ListConversations()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(list)
}

// GET /api/conversations/{id}
func (s *Server) handleGetConversation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}

	conv, err := s.store.GetConversation(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	msgs, err := s.store.GetMessages(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"conversation": conv,
		"messages":     msgs,
	})
}

// DELETE /api/conversations/{id}
func (s *Server) handleDeleteConversation(w http.ResponseWriter, r *http.Request) {
	if !s.clientOrError(w) {
		return
	}
	id := r.PathValue("id")
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}

	conv, err := s.store.GetConversation(id)
	if err == nil && s.client != nil && conv.ACPSessionID != "" && !strings.HasPrefix(conv.ACPSessionID, "native-") {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = s.client.CloseSession(ctx, conv.ACPSessionID)
		cancel()
	}

	if err := s.store.DeleteConversation(id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// A conversa se foi: os journals de turno dela também (não são recuperáveis).
	_ = RemoveTurnJournalsForConversation(id)

	s.convMu.Lock()
	if sid, ok := s.convSessions[id]; ok {
		delete(s.sessConvs, sid)
		delete(s.convSessions, id)
	}
	s.convMu.Unlock()

	// P0.5: Limpeza segura de screenshots e temp workspace associados à conversa
	s.mu.Lock()
	shotsBase := s.screenshotsBaseDir
	s.mu.Unlock()
	if shotsBase != "" && id != "" {
		cleanShotsBase := filepath.Clean(shotsBase)
		convShotsDir := filepath.Clean(filepath.Join(cleanShotsBase, id))
		rel, err := filepath.Rel(cleanShotsBase, convShotsDir)
		if err == nil && !strings.HasPrefix(rel, "..") && rel != "." && filepath.Base(convShotsDir) == id {
			_ = os.RemoveAll(convShotsDir)
		}
	}

	if conv != nil && conv.CWD != "" && id != "" {
		tempBase := filepath.Clean(s.getTempWorkspacesDir())
		convCwd := filepath.Clean(conv.CWD)
		rel, err := filepath.Rel(tempBase, convCwd)
		// Guarda de segurança estrita: só apaga se convCwd estiver estritamente dentro de tempWorkspacesDir E basename == id
		if err == nil && !strings.HasPrefix(rel, "..") && rel != "." && filepath.Base(convCwd) == id {
			_ = os.RemoveAll(convCwd)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

// PATCH /api/conversations/{id} {title?, modelId?}
func (s *Server) handlePatchConversation(w http.ResponseWriter, r *http.Request) {
	if !s.clientOrError(w) {
		return
	}
	id := r.PathValue("id")
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}

	var req struct {
		Title   *string `json:"title"`
		ModelID *string `json:"modelId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	conv, err := s.store.GetConversation(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	if req.Title != nil {
		if err := s.store.UpdateConversationTitle(id, *req.Title); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	if req.ModelID != nil && *req.ModelID != "" {
		if !s.IsNativeEngine() {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			err := s.client.SetModel(ctx, conv.ACPSessionID, *req.ModelID)
			cancel()

			if errors.Is(err, acp.ErrModelNotSupported) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotImplemented)
				_ = json.NewEncoder(w).Encode(map[string]string{
					"error": "agente não suporta seleção de modelo",
				})
				return
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		} else {
			// Rejeita IDs de outro motor (ex.: "opencode/..." após trocar para a
			// API da DeepSeek) no momento em que são escolhidos, em vez de deixar
			// o turno falhar depois com HTTP 400 do provedor.
			valid := s.resolveNativeModel(r.Context(), s.newNativeProvider(), *req.ModelID)
			if !strings.EqualFold(valid, *req.ModelID) {
				http.Error(w, "modelo incompatível com o motor ativo: "+*req.ModelID, http.StatusBadRequest)
				return
			}
		}
		_ = s.store.UpdateConversationModel(id, *req.ModelID)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

// GET /api/conversations/{id}/capabilities
func (s *Server) handleConversationCapabilities(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}

	conv, err := s.store.GetConversation(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	if s.IsNativeEngine() {
		currentMode := conv.ModeID
		if currentMode == "" {
			currentMode = s.GetDefaultExecutionMode()
		}
		planActive, _ := s.store.GetPlanActive(id)
		var tokenSnap any
		if raw, err := s.store.GetTokenSnapshotJSON(id); err == nil && raw != "" {
			_ = json.Unmarshal([]byte(raw), &tokenSnap)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"modes": acp.ModesInfo{
				CurrentModeID: currentMode,
				Current:       currentMode,
				AvailableModes: []acp.ModeInfo{
					{ID: "ask", Name: "Perguntar antes", Description: "Solicita aprovação antes de editar arquivos ou rodar comandos"},
					{ID: "full", Name: "Edições automáticas", Description: "Edita arquivos automaticamente e pede confirmação para comandos"},
					{ID: "total", Name: "Acesso total", Description: "Executa ferramentas sem confirmação manual"},
				},
			},
			"tier":          nil,
			"configOptions": []acp.ConfigOption{},
			"planActive":    planActive,
			"tokenUsage":    tokenSnap,
		})
		return
	}

	if !s.clientOrError(w) {
		return
	}

	s.convMu.Lock()
	isOrphan := s.orphanSessions[conv.ACPSessionID] || conv.ACPSessionID == "" || s.convSessions[conv.ID] != conv.ACPSessionID
	s.convMu.Unlock()

	if isOrphan {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "sessão inativa ou órfã",
		})
		return
	}

	caps, ok := s.client.SessionCapabilities(conv.ACPSessionID)
	if !ok {
		caps = acp.SessionCaps{}
	}

	configOptions := caps.ConfigOptions
	if configOptions == nil {
		configOptions = []acp.ConfigOption{}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"modes":         caps.Modes,
		"tier":          caps.Tier,
		"configOptions": configOptions,
	})
}

// POST /api/conversations/{id}/mode {modeId}
func (s *Server) handleConversationMode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}

	var req struct {
		ModeID string `json:"modeId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.ModeID) == "" {
		http.Error(w, "modeId é obrigatório", http.StatusBadRequest)
		return
	}

	conv, err := s.store.GetConversation(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	if s.IsNativeEngine() {
		_ = s.store.UpdateConversationMode(id, req.ModeID)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status": "ok",
			"modeId": req.ModeID,
		})
		return
	}

	if !s.clientOrError(w) {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	sessID, err := s.ensureActiveSession(ctx, conv)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	err = s.client.SetMode(ctx, sessID, req.ModeID)
	if errors.Is(err, acp.ErrModeNotSupported) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotImplemented)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "agente não suporta troca de modo",
		})
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if s.store != nil {
		_ = s.store.UpdateConversationMode(id, req.ModeID)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status": "ok",
		"modeId": req.ModeID,
	})
}

// POST /api/conversations/{id}/prompt {text, files?}
func (s *Server) handleConversationPrompt(w http.ResponseWriter, r *http.Request) {
	if !s.requireAgentAuthenticated(w) {
		return
	}
	if !s.requireLicensed(w) {
		return
	}
	id := r.PathValue("id")
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}

	conv, err := s.store.GetConversation(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	var req struct {
		Text  string   `json:"text"`
		Files []string `json:"files,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	// Steering: com um turno ativo, o prompt entra na fila e vira o próximo turno
	// quando o atual terminar (o usuário não precisa esperar para "continuar").
	if s.turnRunning(id) && len(req.Files) == 0 {
		s.enqueueSteer(id, req.Text, req.Files)
		s.BroadcastEvent(map[string]interface{}{
			"type":           "steer_queued",
			"conversationId": id,
			"text":           req.Text,
		})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":         "queued",
			"conversationId": id,
		})
		return
	}

	contentBlocks, metaJSON, invalidFiles, err := buildPromptContentBlocks(req.Text, req.Files)
	if len(invalidFiles) > 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"error":        "arquivos inexistentes ou invalidos",
			"invalidFiles": invalidFiles,
		})
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Garante que o agente está ativo e recupera/cria sessão válida (com auto-respawn se morreu)
	sessID, err := s.ensureActiveSession(r.Context(), conv)
	if err != nil {
		http.Error(w, "falha ao inicializar sessão do agente: "+err.Error(), http.StatusInternalServerError)
		return
	}

	trimmedText := strings.TrimSpace(req.Text)
	// Comandos locais do harness nativo (/compact, /plan)
	if s.IsNativeEngine() && len(req.Files) == 0 && (trimmedText == "/compact" || strings.HasPrefix(trimmedText, "/compact ") || trimmedText == "/plan" || strings.HasPrefix(trimmedText, "/plan ")) {
		handled, rewritten := s.handleNativeSlashCommand(w, conv, sessID, trimmedText)
		if handled {
			return
		}
		if rewritten != "" {
			req.Text = rewritten
			trimmedText = rewritten
			contentBlocks = []interface{}{map[string]string{"type": "text", "text": rewritten}}
		}
	}

	// Se for a 1ª mensagem e a conversa estiver sem título, define título com os primeiros ~60 caracteres
	if conv.Title == "" {
		title := trimmedText
		if title == "" && len(req.Files) > 0 {
			title = filepath.Base(req.Files[0])
		}
		if titleRunes := []rune(title); len(titleRunes) > 60 {
			title = string(titleRunes[:60]) + "..."
		}
		_ = s.store.UpdateConversationTitle(id, title)
	}

	// Persiste mensagem do usuário ANTES de rodar o turno (durabilidade > latência)
	userMsg := &store.Message{
		ConversationID: id,
		Role:           "user",
		Content:        req.Text,
		Meta:           metaJSON,
		CreatedAt:      time.Now().UnixMilli(),
	}
	_ = s.store.AppendMessage(userMsg)

	eventCh := make(chan acp.Event, 200)
	s.startTurn(id, sessID, contentBlocks, eventCh)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":         "started",
		"conversationId": id,
		"sessionId":      sessID,
	})
}

// startTurn processa eventos do ACP, persiste no SQLite, faz broadcast no WebSocket
// e dispara notificação nativa no fim do turno (se habilitada).
func (s *Server) startTurn(id, sessID string, contentBlocks []interface{}, eventCh chan acp.Event) {
	s.startTurnWithObserver(id, sessID, contentBlocks, eventCh, nil)
}

func (s *Server) startTurnWithObserver(id, sessID string, contentBlocks []interface{}, eventCh chan acp.Event, obs *TurnObserver) {
	isNative := s.IsNativeEngine()
	// Panic em goroutine própria CRASHA o processo (sem recover do net/http)
	if !isNative && s.client == nil {
		ev := acp.Event{Type: "error", ConversationID: id, Error: &acp.ErrorEvent{Msg: "agente ACP indisponível (falha ao iniciar o agente)"}}
		select {
		case eventCh <- ev:
		default:
		}
		close(eventCh)
		s.Broadcast(ev)
		if obs != nil && obs.OnDone != nil {
			obs.OnDone(TurnResult{ConversationID: id, SessionID: sessID, Error: ev.Error.Msg})
		}
		return
	}
	var turnText strings.Builder
	var lastErr string
	var stopReason string
	var terminalEmitted bool
	var shotMu sync.Mutex
	var screenshots []string
	var shotWG sync.WaitGroup
	turnStart := time.Now()

	// SQLite indisponível: eventos seguem para a UI ao vivo, mas nada persiste
	persist := s.store != nil
	saveMsg := func(msg *store.Message) {
		if persist {
			_ = s.store.AppendMessage(msg)
		}
	}

	// Journal do turno: registra cada evento em disco conforme chega, para a
	// recuperação conseguir fechar o turno se o app morrer no meio. Nunca falha
	// o turno — sem journal, o comportamento é o de antes.
	var journal *TurnJournal
	if persist {
		engineName := "acp"
		if isNative {
			engineName = "native"
		}
		if j, err := NewTurnJournal(id, engineName); err == nil {
			journal = j
		} else {
			log.Printf("[journal] falha ao abrir journal do turno: %v", err)
		}
	}
	// Fecha o journal nos pontos terminais (Finish é idempotente: chamar mais de
	// uma vez é seguro e o primeiro motivo vence).
	finishJournal := func(reason string) {
		if journal != nil {
			journal.Finish(reason)
		}
	}

	// consumerDone fecha quando o consumidor de eventos terminou de processar
	// (incluindo o broadcast do turn_done). O encadeamento do steering espera
	// isso para não esvaziar a fila antes de o turn_done ser publicado — senão
	// a UI recebia queuePending=false e apagava o indicador de trabalho.
	consumerDone := make(chan struct{})

	go func() {
		defer close(consumerDone)
		// Panic aqui CRASHAVA o processo (goroutine própria, sem o recover do
		// net/http). Agora é logado, o turno é marcado como interrompido no
		// store e o journal é fechado com motivo "panic". Não re-panica: os
		// defers registrados antes (close do consumerDone) precisam rodar.
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[journal] pânico no consumidor de eventos do turno %s: %v", id, r)
				if persist && s.store != nil {
					s.markTurnInterruptedForConversation(id)
				}
				finishJournal("panic")
				// Ninguém mais lê o canal: drena até o produtor fechá-lo, senão
				// o turno ficaria bloqueado escrevendo no eventCh (e segurando o
				// lock da conversa) até o timeout.
				go func() {
					for range eventCh {
					}
				}()
			}
		}()
		for ev := range eventCh {
			ev.ConversationID = id

			switch ev.Type {
			case "message_chunk":
				if ev.MessageChunk != nil {
					turnText.WriteString(ev.MessageChunk.Text)
					if persist {
						_, _ = s.store.AppendOrUpdateChunk(id, "assistant", ev.MessageChunk.Text)
					}
					if obs != nil && obs.OnProgress != nil {
						obs.OnProgress("", turnText.String())
					}
				}
			case "thought_chunk":
				if ev.ThoughtChunk != nil && persist {
					_, _ = s.store.AppendOrUpdateChunk(id, "thought", ev.ThoughtChunk.Text)
				}
			case "tool_call":
				if ev.ToolCall != nil {
					if obs != nil && obs.OnProgress != nil {
						label := strings.TrimSpace(ev.ToolCall.Title)
						if label == "" {
							label = strings.TrimSpace(ev.ToolCall.Name)
						}
						if label != "" {
							obs.OnProgress(label, turnText.String())
						}
					}
				}
				if ev.ToolCall != nil && persist {
					_, _ = s.store.UpsertToolCallMessage(id, ev.ToolCall.ID, string(ev.ToolCall.Status), ev.ToolCall.Title, ev.ToolCall.Kind, ev.ToolCall.Name, ev.ToolCall.RawInput, ev.ToolCall.RawOutput)

					if ev.ToolCall.Status == "completed" {
						isScreenshot := false
						if strings.Contains(ev.ToolCall.Title, "browser_screenshot") || strings.Contains(ev.ToolCall.Title, "browser_som_screenshot") {
							isScreenshot = true
						}
						if ev.ToolCall.RawInput != nil {
							if tn, ok := ev.ToolCall.RawInput["ToolName"].(string); ok {
								if tn == "browser_screenshot" || tn == "browser_som_screenshot" {
									isScreenshot = true
								}
							}
						}
						if isScreenshot {
							shotWG.Add(1)
							go func(convID, toolCallID string, sinceMs int64, tc acp.ToolCall) {
								defer shotWG.Done()
								shotPath, err := s.resolveLatestScreenshot(context.Background(), convID, sinceMs)
								if err != nil {
									log.Printf("[browser] falha ao resolver screenshot para tool_call %s: %v", toolCallID, err)
									return
								}
								if shotPath == "" {
									return
								}
								shotMu.Lock()
								screenshots = append(screenshots, shotPath)
								shotMu.Unlock()
								if obs != nil && obs.OnScreenshot != nil {
									obs.OnScreenshot(shotPath)
								}
								if err := s.store.AttachScreenshotToToolCall(convID, toolCallID, shotPath); err != nil {
									log.Printf("[browser] falha ao anexar screenshot na store: %v", err)
									return
								}
								s.broadcastBrowserToolCallScreenshot(convID, tc, shotPath)
							}(id, ev.ToolCall.ID, time.Now().UnixMilli(), *ev.ToolCall)
						}
					}
				}
			case "plan":
				if ev.Plan != nil {
					planBytes, _ := json.Marshal(ev.Plan)
					saveMsg(&store.Message{
						ConversationID: id,
						Role:           "plan",
						Content:        "Plano de execução",
						Meta:           string(planBytes),
					})
				}
			case "permission_request":
				// Não persiste: o pedido é interativo e efêmero. Ao recarregar a
				// conversa, um card estático sem ação ficaria "pendurado" na UI.
				// O modal ao vivo é alimentado pelo broadcast do WebSocket.
				if ev.PermissionRequest != nil && obs != nil {
					if obs.AutoApprovePermissions {
						callID := ev.PermissionRequest.CallID
						go func() {
							_ = s.client.RespondPermission(callID, true)
						}()
						continue
					}
					if obs.OnPermission != nil {
						obs.OnPermission(*ev.PermissionRequest)
					}
				}
				if ev.PermissionRequest != nil && (obs == nil || !obs.AutoApprovePermissions) {
					s.notifyIntervention("perm:"+ev.PermissionRequest.CallID, "Gemini Desktop · aguardando você",
						"Aprovação de ferramenta pendente. Volte ao app para prosseguir.")
				}

			case "user_question":
				if ev.UserQuestion != nil {
					title := ev.UserQuestion.Title
					if title == "" && len(ev.UserQuestion.Questions) > 0 {
						title = ev.UserQuestion.Questions[0].Question
					}
					s.notifyIntervention("question:"+ev.UserQuestion.CallID, "Gemini Desktop · aguardando você",
						snippetOf(title))
				}

			case "turn_done":
				if ev.TurnDone != nil {
					stopReason = ev.TurnDone.StopReason
					terminalEmitted = true
					finishJournal(stopReason)
					if persist {
						_ = s.store.UpdateAssistantTurnDone(id, ev.TurnDone.StopReason)
					}
					if s.notifications && ev.TurnDone.StopReason == "end_turn" {
						go s.desktopNotify("Gemini Desktop", snippetOf(turnText.String()))
					}
					// Se há steering na fila, o próximo turno começa logo em seguida:
					// avisa a UI para manter o indicador de trabalho, evitando a
					// janela muda entre turnos em que parecia ter travado.
					if s.hasPendingSteer(id) {
						ev.TurnDone.QueuePending = true
					}
				}
			case "error":
				if ev.Error != nil {
					lastErr = ev.Error.Msg
					terminalEmitted = true
					// O erro é terminal e a rede de segurança abaixo é pulada
					// (terminalEmitted=true): fecha o journal aqui.
					finishJournal("error")
					saveMsg(&store.Message{
						ConversationID: id,
						Role:           "error",
						Content:        ev.Error.Msg,
					})
					// Telemetria: só a mensagem, já anonimizada pelo coletor.
					if !isNative {
						go s.reportTelemetry("agent_error", ev.Error.Msg)
					}
				}
			}

			// Broadcast WebSocket
			s.Broadcast(ev)
		}

		// Rede de segurança: se o turno terminou sem evento terminal (ex.: ctx
		// expirado no topo do loop de passos, que retorna sem emitir), a UI
		// continuaria "processando" indefinidamente. Emite turn_done uma vez.
		if !terminalEmitted {
			if stopReason == "" {
				stopReason = "end_turn"
			}
			finishJournal(stopReason)
			s.Broadcast(acp.Event{
				Type:           "turn_done",
				SessionID:      sessID,
				ConversationID: id,
				TurnDone:       &acp.TurnDone{StopReason: stopReason},
			})
			if persist {
				_ = s.store.UpdateAssistantTurnDone(id, stopReason)
			}
		}

		// Turno encerrado com erro sem turn_done: avisa também
		if lastErr != "" && s.notifications {
			go s.desktopNotify("Gemini Desktop", "⚠️ O assistente teve um problema: "+snippetOf(lastErr))
		}

		if obs != nil && obs.OnDone != nil {
			waitCh := make(chan struct{})
			go func() {
				shotWG.Wait()
				close(waitCh)
			}()
			select {
			case <-waitCh:
			case <-time.After(2 * time.Second):
			}
			shotMu.Lock()
			shotsCopy := append([]string(nil), screenshots...)
			shotMu.Unlock()
			mediaFiles := s.collectTurnMediaFiles(id, turnStart, turnText.String(), shotsCopy)
			obs.OnDone(TurnResult{
				ConversationID: id,
				SessionID:      sessID,
				Text:           strings.TrimSpace(turnText.String()),
				Error:          lastErr,
				StopReason:     stopReason,
				Screenshots:    shotsCopy,
				MediaFiles:     mediaFiles,
			})
		}
	}()

	s.mu.Lock()
	turnTimeout := s.turnTimeout
	s.mu.Unlock()

	// Dispara o turno de forma assíncrona
	go func() {
		var ctx context.Context
		var cancel context.CancelFunc
		if turnTimeout > 0 {
			ctx, cancel = context.WithTimeout(context.Background(), turnTimeout)
		} else {
			ctx, cancel = context.WithCancel(context.Background())
		}
		defer cancel()

		if isNative {
			var conv *store.Conversation
			if s.store != nil {
				conv, _ = s.store.GetConversation(id)
			}
			if conv == nil {
				conv = &store.Conversation{ID: id, CWD: s.defaultCWD, ACPSessionID: sessID}
			}
			s.runNativeTurn(ctx, conv, sessID, "", contentBlocks, eventCh, obs, journal)
			// Fecha o canal para o consumidor drenar e publicar o turn_done (com
			// queuePending correto). Só depois a fila é consumida, para a UI não
			// receber queuePending=false e apagar o indicador de trabalho.
			close(eventCh)
			<-consumerDone
			s.runQueuedSteer(id)
			return
		}

		// Modo ACP: o journal é alimentado no ponto de emissão do cliente
		// (emitEvent), antes de o evento entrar na fila da sessão.
		if journal != nil {
			s.client.SetEventRecorder(sessID, journalEventSink{j: journal})
			defer s.client.SetEventRecorder(sessID, nil)
		}
		if err := s.client.PromptSessionWithContent(ctx, sessID, contentBlocks, eventCh); err != nil {
			log.Printf("[conversation prompt error] %v", err)
		}
		close(eventCh)
		// Encadeia prompts enfileirados (steering) após o turno terminar —
		// somente depois do consumidor ter publicado o turn_done.
		<-consumerDone
		s.runQueuedSteer(id)
	}()
}

// journalEventSink adapta o journal do turno à interface acp.EventRecorder
// (o pacote acp não pode importar server). É seguro com journal nil.
type journalEventSink struct{ j *TurnJournal }

// RecordEvent registra o evento no journal do turno, se houver um aberto.
func (s journalEventSink) RecordEvent(ev acp.Event) {
	if s.j != nil {
		s.j.Record(ev)
	}
}

// snippetOf resume um texto para corpo de notificação (primeiras ~80 runas)
func snippetOf(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return "Nova resposta pronta."
	}
	runes := []rune(text)
	if len(runes) > 80 {
		return string(runes[:80]) + "…"
	}
	return text
}

// desktopNotify envia notificação nativa via notify-send (silencioso se indisponível)
func (s *Server) desktopNotify(title, body string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "notify-send", "-a", "Gemini Desktop", "-i", "geminidesktop-go", "-u", "normal", title, body)
	if err := cmd.Run(); err != nil {
		log.Printf("[aviso] notify-send indisponível: %v", err)
	}
}

// notifyIntervention avisa o usuário (fora do app) que o agente está bloqueado
// esperando uma ação humana: permissão de ferramenta ou resposta de pergunta.
// Deduplica por chave para que o mesmo pedido não repita a notificação.
func (s *Server) notifyIntervention(key, title, body string) {
	if !s.notifications || key == "" {
		return
	}
	now := time.Now()
	s.notifyMu.Lock()
	for k, at := range s.notifySeen {
		if now.Sub(at) > time.Hour {
			delete(s.notifySeen, k)
		}
	}
	if _, seen := s.notifySeen[key]; seen {
		s.notifyMu.Unlock()
		return
	}
	s.notifySeen[key] = now
	s.notifyMu.Unlock()

	go s.desktopNotify(title, body)
}

// handleAttachment salva um anexo enviado em base64 (print colado, drag & drop)
// em ~/.geminidesktop/attachments e devolve o caminho absoluto.
func (s *Server) handleAttachment(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Filename string `json:"filename"`
		Data     string `json:"dataBase64"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.Data == "" {
		http.Error(w, "dataBase64 obrigatório", http.StatusBadRequest)
		return
	}
	data, err := base64.StdEncoding.DecodeString(req.Data)
	if err != nil {
		http.Error(w, "base64 inválido", http.StatusBadRequest)
		return
	}
	const maxAttachment = 25 << 20 // 25 MB
	if len(data) == 0 || len(data) > maxAttachment {
		http.Error(w, "anexo vazio ou maior que 25 MB", http.StatusRequestEntityTooLarge)
		return
	}

	name := SanitizeFilename(req.Filename)
	if name == "" {
		// Nome padrão para anexos sem nome; extensão pelo CONTEÚDO real
		// (detectImageMime tem fallback octet-stream, nunca vazio)
		ext := ""
		if len(data) > 8 {
			if mime := http.DetectContentType(data); strings.HasPrefix(mime, "image/") {
				switch {
				case strings.Contains(mime, "jpeg"):
					ext = ".jpg"
				case strings.Contains(mime, "webp"):
					ext = ".webp"
				case strings.Contains(mime, "gif"):
					ext = ".gif"
				case strings.Contains(mime, "bmp"):
					ext = ".bmp"
				default:
					ext = ".png"
				}
			}
		}
		if ext != "" {
			name = "captura-" + time.Now().Format("20060102-150405") + ext
		} else {
			name = "anexo-" + time.Now().Format("20060102-150405")
		}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		http.Error(w, "falha ao resolver diretório do usuário", http.StatusInternalServerError)
		return
	}
	dir := filepath.Join(home, ".geminidesktop", "attachments")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		http.Error(w, "falha ao criar diretório de anexos", http.StatusInternalServerError)
		return
	}

	// Prefixo aleatório para nunca sobrescrever anexos anteriores
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	path := filepath.Join(dir, fmt.Sprintf("%x-%s", rnd, name))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		http.Error(w, "falha ao salvar anexo", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"path": path})
}

// handleClipboardImage salva a imagem atualmente na clipboard do sistema como
// anexo e devolve o caminho. Necessário porque o WebKitGTK não expõe imagens
// da clipboard no evento paste do webview.
func (s *Server) handleClipboardImage(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	// 1. Descobre se há imagem na clipboard (lista de targets)
	targets, err := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-t", "TARGETS", "-o").Output()
	if err != nil {
		s.writeClipboardMiss(w)
		return
	}
	clipType := ""
	for _, t := range []string{"image/png", "image/jpeg"} {
		if strings.Contains(string(targets), t) {
			clipType = t
			break
		}
	}
	if clipType == "" {
		s.writeClipboardMiss(w)
		return
	}

	// 2. Lê os bytes da imagem
	data, err := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-t", clipType, "-o").Output()
	if err != nil || len(data) == 0 {
		s.writeClipboardMiss(w)
		return
	}

	// 3. Salva como anexo (mesmo diretório de attachments)
	home, err := os.UserHomeDir()
	if err != nil {
		s.writeClipboardMiss(w)
		return
	}
	dir := filepath.Join(home, ".geminidesktop", "attachments")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		s.writeClipboardMiss(w)
		return
	}
	ext := ".png"
	if clipType == "image/jpeg" {
		ext = ".jpg"
	}
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	path := filepath.Join(dir, fmt.Sprintf("%x-captura-%s%s", rnd, time.Now().Format("20060102-150405"), ext))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		s.writeClipboardMiss(w)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"hasImage": true, "path": path})
}

// writeClipboardMiss responde que não há imagem na clipboard
func (s *Server) writeClipboardMiss(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"hasImage": false})
}

// sanitizeFilename limpa um nome de arquivo enviado pelo cliente
func SanitizeFilename(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '.', r == '-', r == '_', r == '(', r == ')':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	cleaned := strings.Trim(b.String(), "-.")
	if cleaned == "" || cleaned == "." || len(cleaned) > 120 {
		return ""
	}
	return cleaned
}

// recoverFilesFromMeta extrai os caminhos de arquivos do meta de uma mensagem
// de usuário (formato legado: "nome (caminho)")
func recoverFilesFromMeta(meta string) []string {
	if meta == "" {
		return nil
	}
	var raw []string
	if err := json.Unmarshal([]byte(meta), &raw); err != nil {
		return nil
	}
	var files []string
	for _, entry := range raw {
		idx := strings.LastIndex(entry, " (")
		if idx < 0 || !strings.HasSuffix(entry, ")") {
			continue
		}
		path := entry[idx+2 : len(entry)-1]
		if filepath.IsAbs(path) {
			if _, err := os.Stat(path); err == nil {
				files = append(files, path)
			}
		}
	}
	return files
}

// POST /api/conversations/{id}/regenerate — descarta o último turno e reenvia
// o último prompt do usuário (com text opcional para edição).
func (s *Server) handleConversationRegenerate(w http.ResponseWriter, r *http.Request) {
	if !s.requireAgentAuthenticated(w) {
		return
	}
	if !s.requireLicensed(w) {
		return
	}
	id := r.PathValue("id")
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}
	conv, err := s.store.GetConversation(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	var req struct {
		Text string `json:"text,omitempty"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}

	msgs, err := s.store.GetMessages(id)
	if err != nil {
		http.Error(w, "falha ao carregar histórico: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Localiza o último prompt do usuário
	var lastUser *store.Message
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			lastUser = msgs[i]
			break
		}
	}
	if lastUser == nil {
		http.Error(w, "nenhuma mensagem do usuário para regenerar", http.StatusBadRequest)
		return
	}

	text := strings.TrimSpace(req.Text)
	if text == "" {
		text = lastUser.Content
	}
	files := recoverFilesFromMeta(lastUser.Meta)

	if text == "" && len(files) == 0 {
		http.Error(w, "prompt sem conteúdo para reenviar", http.StatusBadRequest)
		return
	}

	// Revalida arquivos (podem ter sido apagados desde então)
	var validFiles []string
	for _, f := range files {
		if _, err := os.Stat(f); err == nil {
			validFiles = append(validFiles, f)
		}
	}

	// Garante a sessão ANTES de truncar: se falhar, o histórico permanece intacto
	sessID, err := s.ensureActiveSession(r.Context(), conv)
	if err != nil {
		http.Error(w, "falha ao inicializar sessão do agente: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Serializa a reescrita de histórico com turnos nativos ou compactações concorrentes.
	var rewriteErr error
	var rewriteStatus int
	func() {
		convLock := s.acquireNativeTurnLock(id)
		convLock.Lock()
		defer convLock.Unlock()

		// Re-lê mensagens dentro do lock para garantir seq atualizado caso um turno tenha terminado durante ensureActiveSession.
		latestMsgs, gerr := s.store.GetMessages(id)
		if gerr != nil {
			rewriteStatus = http.StatusInternalServerError
			rewriteErr = fmt.Errorf("falha ao carregar histórico: %w", gerr)
			return
		}
		targetSeq := lastUser.Seq
		for i := len(latestMsgs) - 1; i >= 0; i-- {
			if latestMsgs[i].Role == "user" {
				targetSeq = latestMsgs[i].Seq
				break
			}
		}

		// Trunca tudo a partir do último prompt (último turno completo)
		if err := s.store.DeleteMessagesFrom(id, targetSeq); err != nil {
			rewriteStatus = http.StatusInternalServerError
			rewriteErr = fmt.Errorf("falha ao truncar histórico: %w", err)
			return
		}
		if err := s.store.RewindLastUserTurnNativeMessages(id); err != nil {
			log.Printf("[regenerate] aviso ao rebobinar native_messages: %v", err)
		}

		// Re-persiste o prompt do usuário (novo turno)
		userMsg := &store.Message{
			ConversationID: id,
			Role:           "user",
			Content:        text,
			Meta:           lastUser.Meta,
			CreatedAt:      time.Now().UnixMilli(),
		}
		_ = s.store.AppendMessage(userMsg)
	}()
	if rewriteErr != nil {
		http.Error(w, rewriteErr.Error(), rewriteStatus)
		return
	}

	var contentBlocks []interface{}
	if text != "" {
		contentBlocks = append(contentBlocks, map[string]string{
			"type": "text",
			"text": text,
		})
	}
	for _, f := range validFiles {
		if stat, err := os.Stat(f); err == nil && !stat.IsDir() && isImageFile(f, stat.Size()) {
			if data, err := os.ReadFile(f); err == nil {
				contentBlocks = append(contentBlocks, map[string]string{
					"type":     "image",
					"data":     base64.StdEncoding.EncodeToString(data),
					"mimeType": detectImageMime(f, data),
				})
				continue
			}
		}
		contentBlocks = append(contentBlocks, map[string]string{
			"type": "text",
			"text": fmt.Sprintf("Arquivo anexado: %s", f),
		})
	}

	eventCh := make(chan acp.Event, 200)
	s.startTurn(id, sessID, contentBlocks, eventCh)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":         "started",
		"conversationId": id,
		"sessionId":      sessID,
	})
}

// POST /api/conversations/{id}/resume
func (s *Server) handleConversationResume(w http.ResponseWriter, r *http.Request) {
	if !s.clientOrError(w) {
		return
	}
	id := r.PathValue("id")
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}

	conv, err := s.store.GetConversation(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	if conv.ACPSessionID == "" || s.IsNativeEngine() || strings.HasPrefix(conv.ACPSessionID, "native-") {
		msgs, _ := s.store.GetMessages(id)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"conversation": conv,
			"messages":     msgs,
			"sessionId":    "",
		})
		return
	}

	s.loadMu.Lock()
	defer s.loadMu.Unlock()

	s.convMu.RLock()
	alreadyLoaded := s.convSessions[conv.ID] == conv.ACPSessionID && !s.orphanSessions[conv.ACPSessionID]
	s.convMu.RUnlock()

	// Evita chamar session/load se a sessão já estiver carregada ou em turno ativo
	// (chamar session/load durante turno ativo faria replay histórico no chat).
	if !alreadyLoaded && !s.client.HasActivePrompt(conv.ACPSessionID) {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()

		if err := s.client.EnsureProcess(ctx); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		err = s.client.LoadSession(ctx, conv.ACPSessionID)
		if errors.Is(err, acp.ErrResumeNotSupported) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnprocessableEntity)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error": "agente não suporta retomada",
			})
			return
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		s.convMu.Lock()
		delete(s.orphanSessions, conv.ACPSessionID)
		s.convSessions[conv.ID] = conv.ACPSessionID
		s.sessConvs[conv.ACPSessionID] = conv.ID
		s.convMu.Unlock()
	}

	msgs, _ := s.store.GetMessages(id)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"conversation": conv,
		"messages":     msgs,
		"sessionId":    conv.ACPSessionID,
	})
}

// --- Endpoints legados (retrocompatibilidade) ---

type sessionReq struct {
	CWD string `json:"cwd"`
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	if !s.clientOrError(w) {
		return
	}
	var req sessionReq
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}

	cwd := req.CWD
	if cwd == "" {
		cwd = s.defaultCWD
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	sessID, err := s.client.NewSession(ctx, cwd)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	s.mu.Lock()
	s.currentSessionID = sessID
	s.mu.Unlock()

	if s.store != nil {
		_ = s.store.TouchWorkspace(cwd)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"sessionId": sessID,
		"cwd":       cwd,
	})
}

type promptReq struct {
	SessionID      string   `json:"sessionId"`
	ConversationID string   `json:"conversationId"`
	Text           string   `json:"text"`
	Files          []string `json:"files"`
}

func (s *Server) handlePrompt(w http.ResponseWriter, r *http.Request) {
	if !s.requireAgentAuthenticated(w) {
		return
	}
	if !s.requireLicensed(w) {
		return
	}
	if !s.clientOrError(w) {
		return
	}
	var req promptReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	// Steering: se já existe um turno ativo na conversa, o prompt é enfileirado
	// e passa a ser o próximo turno assim que o atual terminar.
	convID := strings.TrimSpace(req.ConversationID)
	if convID != "" && s.turnRunning(convID) {
		s.enqueueSteer(convID, req.Text, req.Files)
		s.BroadcastEvent(map[string]interface{}{
			"type":           "steer_queued",
			"conversationId": convID,
			"text":           req.Text,
		})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "queued", "conversationId": convID})
		return
	}

	sessID := req.SessionID
	if sessID == "" {
		s.mu.Lock()
		sessID = s.currentSessionID
		s.mu.Unlock()
	}

	if sessID == "" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		var err error
		sessID, err = s.client.NewSession(ctx, s.defaultCWD)
		cancel()
		if err != nil {
			http.Error(w, "nenhuma sessão ativa e falha ao criar: "+err.Error(), http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		s.currentSessionID = sessID
		s.mu.Unlock()
	}

	eventCh := make(chan acp.Event, 200)

	go func() {
		for ev := range eventCh {
			s.Broadcast(ev)
		}
	}()

	go func() {
		defer close(eventCh)
		ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
		defer cancel()

		if err := s.client.PromptSession(ctx, sessID, req.Text, eventCh); err != nil {
			log.Printf("[prompt error] %v", err)
		}
		// Encadeia prompts enfileirados (steering) após o turno atual.
		if convID != "" {
			s.runQueuedSteer(convID)
		}
	}()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":    "started",
		"sessionId": sessID,
	})
}

type permissionReq struct {
	CallID string `json:"callId"`
	Allow  bool   `json:"allow"`
}

func (s *Server) handlePermission(w http.ResponseWriter, r *http.Request) {
	var req permissionReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json body", http.StatusBadRequest)
		return
	}

	if s.resolveNativePermission(req.CallID, req.Allow) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
		return
	}

	if !s.clientOrError(w) {
		return
	}
	if err := s.client.RespondPermission(req.CallID, req.Allow); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

type cancelReq struct {
	SessionID string `json:"sessionId"`
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	var req cancelReq
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}

	sessID := req.SessionID
	if sessID == "" {
		s.mu.Lock()
		sessID = s.currentSessionID
		s.mu.Unlock()
	}

	if s.cancelNativeTurn(sessID) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
		return
	}

	if !s.clientOrError(w) {
		return
	}
	if err := s.client.Cancel(sessID); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	upgrader := websocket.Upgrader{
		CheckOrigin: s.checkWebSocketOrigin,
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[ws upgrade error] %v", err)
		return
	}

	s.clientsMu.Lock()
	s.wsClients[conn] = true
	s.clientsMu.Unlock()

	defer func() {
		s.clientsMu.Lock()
		delete(s.wsClients, conn)
		s.clientsMu.Unlock()
		_ = conn.Close()
	}()

	conn.SetReadLimit(4096)
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	done := make(chan struct{})
	defer close(done)

	go func() {
		for {
			select {
			case <-ticker.C:
				s.writeMu.Lock()
				err := conn.WriteControl(websocket.PingMessage, []byte{}, time.Now().Add(10*time.Second))
				s.writeMu.Unlock()
				if err != nil {
					return
				}
			case <-done:
				return
			}
		}
	}()

	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			break
		}
	}
}

// BroadcastApprovalRequested envia notificação imediata via WebSocket para o frontend
// e também encaminha aos chats vinculados do Telegram com botões inline.
func (s *Server) BroadcastApprovalRequested(id, tool, summary, targetURL string) {
	s.broadcastJSON(map[string]interface{}{
		"type": "browser_approval_requested",
		"browserApproval": map[string]interface{}{
			"id":        id,
			"tool":      tool,
			"summary":   summary,
			"targetUrl": targetURL,
		},
	})
	if s.telegramBot != nil {
		go s.telegramBot.NotifyBrowserApproval(id, tool, summary, targetURL)
	}
}

// BroadcastUpdateAvailable envia notificação de atualização disponível para o frontend via WebSocket
func (s *Server) BroadcastUpdateAvailable(info *updater.UpdateInfo) {
	if info == nil {
		return
	}
	s.SetUpdaterStatus("ready", info, "")
	s.broadcastJSON(map[string]interface{}{
		"type": "update_available",
		"update": map[string]interface{}{
			"version":    info.Version,
			"url":        info.URL,
			"sha256":     info.SHA256,
			"size":       info.Size,
			"notes":      info.Notes,
			"releasedAt": info.ReleasedAt,
		},
	})
}

// blockedExecutableExtensions lista extensões que o sistema operacional
// executaria/instalaria ao abrir o arquivo (launchers, scripts, binários,
// instaladores). Qualquer outro tipo é aberto no app padrão do sistema.
var blockedExecutableExtensions = map[string]bool{
	".desktop":  true,
	".sh":       true,
	".bash":     true,
	".zsh":      true,
	".fish":     true,
	".bin":      true,
	".run":      true,
	".exe":      true,
	".msi":      true,
	".bat":      true,
	".cmd":      true,
	".com":      true,
	".ps1":      true,
	".appimage": true,
	".deb":      true,
	".rpm":      true,
	".apk":      true,
	".command":  true,
}

// isBlockedExecutable verifica se o caminho tem extensão executável/instalável.
func isBlockedExecutable(path string) bool {
	return blockedExecutableExtensions[strings.ToLower(filepath.Ext(path))]
}

// hasExecutableMagic detecta conteúdo executável independente do nome/estensão:
// ELF (Linux), PE/MZ (Windows) e scripts com shebang ("#!"). Cobre o caso de
// symlink ou arquivo renomeado (ex.: "notas.txt" -> /bin/sh).
func hasExecutableMagic(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	head := make([]byte, 4)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.ErrUnexpectedEOF {
		return false
	}
	head = head[:n]
	if len(head) >= 2 && head[0] == '#' && head[1] == '!' {
		return true
	}
	if len(head) >= 4 && head[0] == 0x7F && head[1] == 'E' && head[2] == 'L' && head[3] == 'F' {
		return true
	}
	if len(head) >= 2 && head[0] == 'M' && head[1] == 'Z' {
		return true
	}
	return false
}

// ResolveOpenablePath valida e resolve um caminho informado pelo usuário/agente
// para abertura no app padrão. Aceita qualquer caminho local existente
// (inclusive fora dos diretórios de trabalho) e bloqueia apenas alvos
// executáveis, checando tanto o nome pedido quanto o alvo real do symlink.
func (s *Server) ResolveOpenablePath(path string) (string, error) {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return "", errors.New("caminho vazio")
	}
	if strings.HasPrefix(clean, "file://") {
		clean = strings.TrimPrefix(clean, "file://")
		if unescaped, err := url.PathUnescape(clean); err == nil {
			clean = unescaped
		}
	}
	cleanPath := filepath.Clean(clean)
	if !filepath.IsAbs(cleanPath) {
		abs, err := filepath.Abs(cleanPath)
		if err != nil {
			return "", errors.New("caminho inválido")
		}
		cleanPath = abs
	}
	if isBlockedExecutable(cleanPath) {
		return "", ErrBlockedExecutable
	}

	realTarget, err := filepath.EvalSymlinks(cleanPath)
	if err != nil {
		return "", err
	}
	if isBlockedExecutable(realTarget) || hasExecutableMagic(realTarget) {
		return "", ErrBlockedExecutable
	}

	fi, err := os.Stat(realTarget)
	if err != nil {
		return "", err
	}
	if fi.IsDir() {
		return "", ErrPathIsDir
	}
	return realTarget, nil
}

// resolveRevealPath resolve o diretório a ser aberto no gerenciador de arquivos:
// usa o próprio caminho se for diretório, senão a pasta pai. Aceita qualquer
// caminho local, sem as restrições de allowlist dos artefatos.
func (s *Server) ResolveRevealPath(path string) (string, error) {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return "", errors.New("caminho vazio")
	}
	if strings.HasPrefix(clean, "file://") {
		clean = strings.TrimPrefix(clean, "file://")
		if unescaped, err := url.PathUnescape(clean); err == nil {
			clean = unescaped
		}
	}
	target := clean
	if fi, err := os.Stat(target); err == nil {
		if !fi.IsDir() {
			target = filepath.Dir(target)
		}
	} else if os.IsNotExist(err) {
		parent := filepath.Dir(target)
		if fiParent, errParent := os.Stat(parent); errParent == nil && fiParent.IsDir() {
			target = parent
		}
	}
	cleanPath := filepath.Clean(target)
	if !filepath.IsAbs(cleanPath) {
		abs, err := filepath.Abs(cleanPath)
		if err != nil {
			return "", errors.New("caminho inválido")
		}
		cleanPath = abs
	}
	realTarget, err := filepath.EvalSymlinks(cleanPath)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(realTarget)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", ErrPathIsDir
	}
	return realTarget, nil
}

// collectAllowedDirs monta a lista de diretórios autorizados para validação de
// artefatos: pastas base do app, workspaces temporários, defaultCWD e os
// workspaces registrados no store (pastas de conversas escolhidas pelo usuário).
func (s *Server) collectAllowedDirs() []string {
	home, _ := os.UserHomeDir()
	var allowedDirs []string

	if home != "" {
		allowedDirs = append(allowedDirs,
			filepath.Join(home, "Downloads"),
			filepath.Join(home, "Downloads", "Gemini Desktop"),
			filepath.Join(home, ".geminidesktop", "attachments"),
			filepath.Join(home, ".geminidesktop", "screenshots"),
			filepath.Join(home, ".gemini"),
		)
	}

	s.mu.Lock()
	if s.screenshotsBaseDir != "" {
		allowedDirs = append(allowedDirs, filepath.Clean(s.screenshotsBaseDir))
	}
	s.mu.Unlock()

	if s.tempWorkspacesDir != "" {
		allowedDirs = append(allowedDirs, filepath.Clean(s.tempWorkspacesDir))
	}
	allowedDirs = append(allowedDirs, filepath.Clean(s.getTempWorkspacesDir()))

	if s.defaultCWD != "" && filepath.IsAbs(s.defaultCWD) {
		allowedDirs = append(allowedDirs, filepath.Clean(s.defaultCWD))
	}

	// Workspaces recentes do store: CWDs de conversas em pastas reais do usuário.
	// Só recebem TouchWorkspace de diretórios escolhidos explicitamente nos diálogos.
	if s.store != nil {
		if workspaces, err := s.store.ListWorkspaces(50); err == nil {
			for _, ws := range workspaces {
				cwd := strings.TrimSpace(ws.CWD)
				if cwd == "" || !filepath.IsAbs(cwd) {
					continue
				}
				clean := filepath.Clean(cwd)
				dup := false
				for _, d := range allowedDirs {
					if d == clean {
						dup = true
						break
					}
				}
				if !dup {
					allowedDirs = append(allowedDirs, clean)
				}
			}
		}

		if convs, err := s.store.ListConversations(); err == nil {
			for _, c := range convs {
				cwd := strings.TrimSpace(c.CWD)
				if cwd == "" || !filepath.IsAbs(cwd) {
					continue
				}
				clean := filepath.Clean(cwd)
				dup := false
				for _, d := range allowedDirs {
					if d == clean {
						dup = true
						break
					}
				}
				if !dup {
					allowedDirs = append(allowedDirs, clean)
				}
			}
		}
	}
	return allowedDirs
}

// ValidateArtifactPath verifica se o arquivo está localizado em diretórios seguros autorizados
// e retorna o caminho canônico absoluto validado resolvendo symlinks.
func (s *Server) ValidateArtifactPath(path string) (string, error) {
	return s.ResolveAllowedPath(path, false)
}

// ResolveAllowedPath valida o caminho contra os diretórios autorizados resolvendo
// symlinks. Com allowDir=true aceita que o alvo seja um diretório (ex.: "abrir na pasta").
func (s *Server) ResolveAllowedPath(path string, allowDir bool) (string, error) {
	clean := strings.TrimSpace(path)
	if strings.HasPrefix(clean, "file://") {
		clean = strings.TrimPrefix(clean, "file://")
		if unescaped, err := url.PathUnescape(clean); err == nil {
			clean = unescaped
		}
	}
	cleanPath := filepath.Clean(clean)
	if !filepath.IsAbs(cleanPath) {
		abs, err := filepath.Abs(cleanPath)
		if err != nil {
			return "", errors.New("caminho inválido")
		}
		cleanPath = abs
	}

	allowedDirs := s.collectAllowedDirs()

	// 1. Validação sintática: o caminho fornecido deve estar localizado em um diretório permitido
	var allowedSyntactic bool
	for _, dir := range allowedDirs {
		if dir == "" {
			continue
		}
		rel, err := filepath.Rel(dir, cleanPath)
		if err == nil && !strings.HasPrefix(rel, "..") {
			if rel == "." {
				if allowDir {
					allowedSyntactic = true
					break
				}
			} else {
				allowedSyntactic = true
				break
			}
		}
	}
	if !allowedSyntactic {
		return "", errors.New("acesso ao caminho não autorizado (fora dos diretórios de trabalho ou artefatos)")
	}

	// 2. Resolução estrita de links simbólicos (R1: previne bypass onde symlink aponta para arquivos fora da allowlist)
	realTarget, err := filepath.EvalSymlinks(cleanPath)
	if err != nil {
		return "", err
	}

	// 3. Re-validação do alvo resolvido contra os diretórios autorizados (também resolvidos por EvalSymlinks)
	var allowedResolved bool
	for _, dir := range allowedDirs {
		if dir == "" {
			continue
		}
		realDir, err := filepath.EvalSymlinks(dir)
		if err != nil {
			realDir = dir
		}
		rel, err := filepath.Rel(realDir, realTarget)
		if err == nil && !strings.HasPrefix(rel, "..") {
			if rel == "." {
				if allowDir {
					allowedResolved = true
					break
				}
			} else {
				allowedResolved = true
				break
			}
		}
	}
	if !allowedResolved {
		return "", errors.New("acesso ao caminho não autorizado (link simbólico aponta para fora dos diretórios autorizados)")
	}

	fi, err := os.Stat(realTarget)
	if err != nil {
		return "", err
	}
	if fi.IsDir() && !allowDir {
		return "", ErrPathIsDir
	}

	return realTarget, nil
}

// SetPathOpener injeta a função usada para abrir caminhos no sistema (uso em testes)
func (s *Server) SetPathOpener(fn func(string) error) {
	s.mu.Lock()
	s.openFunc = fn
	s.mu.Unlock()
}

// openPath abre um caminho (arquivo ou diretório) no app/gerenciador padrão do sistema
func (s *Server) openPath(path string) error {
	s.mu.Lock()
	opener := s.openFunc
	s.mu.Unlock()
	if opener != nil {
		return opener(path)
	}
	return browser.OpenFile(path)
}

func (s *Server) handleOpenArtifact(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Path) == "" {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	cleanPath, err := s.ResolveOpenablePath(req.Path)
	if err != nil {
		switch {
		case os.IsNotExist(err):
			http.Error(w, "arquivo não encontrado", http.StatusNotFound)
		case errors.Is(err, ErrBlockedExecutable):
			http.Error(w, ErrBlockedExecutable.Error(), http.StatusBadRequest)
		case errors.Is(err, ErrPathIsDir):
			http.Error(w, ErrPathIsDir.Error(), http.StatusBadRequest)
		default:
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
		return
	}

	if err := s.openPath(cleanPath); err != nil {
		http.Error(w, fmt.Sprintf("falha ao abrir arquivo: %v", err), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

// handleRevealArtifact abre a pasta do caminho informado no gerenciador de
// arquivos do sistema ("abrir na pasta" do menu de contexto dos artefatos).
func (s *Server) handleRevealArtifact(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Path) == "" {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	// Aceita caminho de arquivo (usa o diretório pai) ou de diretório (usa ele próprio)
	dir, err := s.ResolveRevealPath(req.Path)
	if err != nil {
		switch {
		case os.IsNotExist(err):
			http.Error(w, "diretório não encontrado", http.StatusNotFound)
		case errors.Is(err, ErrPathIsDir):
			http.Error(w, ErrPathIsDir.Error(), http.StatusBadRequest)
		default:
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
		return
	}

	if err := s.openPath(dir); err != nil {
		http.Error(w, fmt.Sprintf("falha ao abrir diretório: %v", err), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "dir": dir})
}

// Broadcast envia um frame JSON para todos os clientes conectados ao WebSocket
func (s *Server) Broadcast(ev acp.Event) {
	s.broadcastJSON(ev)
}

func (s *Server) broadcastJSON(v interface{}) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}

	// Snapshot das conexões sob lock; escrita fora do lock com deadline curto,
	// para que um cliente WS lento/travado não bloqueie os broadcasts e o
	// registro de novas conexões.
	s.clientsMu.Lock()
	conns := make([]*websocket.Conn, 0, len(s.wsClients))
	for conn := range s.wsClients {
		conns = append(conns, conn)
	}
	s.clientsMu.Unlock()

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	for _, conn := range conns {
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
			s.clientsMu.Lock()
			if _, ok := s.wsClients[conn]; ok {
				_ = conn.Close()
				delete(s.wsClients, conn)
			}
			s.clientsMu.Unlock()
		}
	}
}

func (s *Server) handleBrowserStatus(w http.ResponseWriter, r *http.Request) {
	status := s.browserStatus(r.Context())
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(status)
}

func (s *Server) handleBrowserApprovals(w http.ResponseWriter, r *http.Request) {
	list, status, err := s.pollApprovals(r.Context())
	if status == http.StatusNotFound {
		http.Error(w, "approvals não disponível na ponte", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(list)
}

func (s *Server) handleBrowserResolveApproval(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		http.Error(w, "id obrigatório", http.StatusBadRequest)
		return
	}

	var body struct {
		Approve bool `json:"approve"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "payload inválido", http.StatusBadRequest)
		return
	}

	status, err := s.resolveApproval(r.Context(), id, body.Approve)
	if err != nil && status == http.StatusBadGateway {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.WriteHeader(status)
}
