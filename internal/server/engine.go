package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/agentloop"
	"geminidesktop-go/internal/compaction"
	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/legacybridge"
	"geminidesktop-go/internal/llm"
	"geminidesktop-go/internal/llmcred"
	"geminidesktop-go/internal/mcp"
	"geminidesktop-go/internal/store"
	"geminidesktop-go/internal/systemprompt"
	"geminidesktop-go/internal/tokenmeter"
	"geminidesktop-go/internal/tools"
)

// AvailableEngine descreve um motor ou agente ACP detectado no host.
type AvailableEngine struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Type      string `json:"type"` // "acp" | "native"
	Binary    string `json:"binary,omitempty"`
	Installed bool   `json:"installed"`
	// HasKey indica, para provedores personalizados, se já há chave salva.
	HasKey bool `json:"hasKey,omitempty"`
}

// ConfigureEngine aplica a configuração de motor híbrido (ACP vs Native) no Server.
func (s *Server) ConfigureEngine(cfg *config.Config) {
	if s == nil || cfg == nil {
		return
	}
	s.engineMu.Lock()
	engType := strings.ToLower(strings.TrimSpace(cfg.Engine.Type))
	if engType != "native" {
		engType = "acp"
	}
	s.engineType = engType
	s.engineProvider = strings.ToLower(strings.TrimSpace(cfg.Engine.Provider))
	if s.engineProvider == "" {
		s.engineProvider = "deepseek"
	}
	s.engineBaseURL = strings.TrimSpace(cfg.Engine.BaseURL)
	s.engineAPIKey = strings.TrimSpace(cfg.Engine.APIKey)
	s.engineDefaultModel = strings.TrimSpace(cfg.Engine.DefaultModel)
	s.synthesisModel = strings.TrimSpace(cfg.Engine.SynthesisModel)
	s.reasoningEffort = strings.TrimSpace(cfg.Engine.ReasoningEffort)
	s.uiMode = strings.TrimSpace(cfg.UIMode)
	if s.uiMode != "complete" {
		s.uiMode = "simple"
	}
	s.engineMu.Unlock()

	if cfg.Agent.Command != "" {
		s.SetAgentBinary(cfg.Agent.Command)
	}
}

// IsNativeEngine informa se o motor ativo atual é o harness nativo (API direta).
func (s *Server) IsNativeEngine() bool {
	if s == nil {
		return false
	}
	s.engineMu.RLock()
	t := s.engineType
	s.engineMu.RUnlock()
	return t == "native"
}

// IsGoogleEngine informa se o motor ativo usa autenticação Google (agy/gemini ACP).
func (s *Server) IsGoogleEngine() bool {
	if s == nil || s.IsNativeEngine() {
		return false
	}
	s.mu.Lock()
	bin := s.agentBinary
	s.mu.Unlock()
	return config.IsGoogleAgentBinary(bin)
}

func (s *Server) resolvedAPIKey() string {
	s.engineMu.RLock()
	key := s.engineAPIKey
	prov := s.engineProvider
	s.engineMu.RUnlock()
	if key != "" {
		return key
	}
	// Provedor personalizado: a chave vive no registro do config, não nos
	// campos do engine.
	if strings.HasPrefix(prov, "custom:") {
		if cp, ok := s.lookupCustomProvider(strings.TrimPrefix(prov, "custom:")); ok {
			return strings.TrimSpace(cp.APIKey)
		}
		return ""
	}
	switch prov {
	case "deepseek":
		return strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY"))
	case "commandcode":
		if k := strings.TrimSpace(os.Getenv("COMMANDCODE_API_KEY")); k != "" {
			return k
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if data, err := os.ReadFile(filepath.Join(home, ".commandcode", "auth.json")); err == nil {
				var parsed struct {
					APIKey string `json:"apiKey"`
				}
				if json.Unmarshal(data, &parsed) == nil && strings.TrimSpace(parsed.APIKey) != "" {
					return strings.TrimSpace(parsed.APIKey)
				}
			}
		}
	}
	return ""
}

// lookupCustomProvider carrega o config e devolve o provedor personalizado.
func (s *Server) lookupCustomProvider(id string) (*config.CustomProvider, bool) {
	cfg, err := config.LoadOrInit(s.resolvedConfigPath())
	if err != nil || cfg == nil {
		return nil, false
	}
	return cfg.FindCustomProvider(id)
}

func (s *Server) newNativeProvider() llm.Provider {
	s.engineMu.RLock()
	prov := s.engineProvider
	baseURL := s.engineBaseURL
	s.engineMu.RUnlock()

	// Modo "Tokens Stivetec": baseURL e chave vêm do backend, não do config.
	// A credencial é buscada aqui (com cache em disco) para que o turno use
	// sempre a chave vigente da conta.
	if prov == engineProviderStivetec {
		cred, err := s.stivetecCredential(context.Background(), false)
		if err == nil && cred != nil {
			return llm.NewRouterProvider(llm.ProviderConfig{
				Kind:    "custom",
				BaseURL: cred.BaseURL,
				APIKey:  cred.APIKey,
			})
		}
		if err != nil {
			log.Printf("[llm] credencial Stivetec indisponível: %v", err)
		}
		// Sem credencial: devolve um provedor que falha de forma clara em vez
		// de tentar um endpoint vazio.
		return llm.NewRouterProvider(llm.ProviderConfig{Kind: "custom", BaseURL: "", APIKey: ""})
	}

	// provedor personalizado: base URL e chave vêm do registro selecionado.
	if strings.HasPrefix(prov, "custom:") {
		if cp, ok := s.lookupCustomProvider(strings.TrimPrefix(prov, "custom:")); ok {
			if strings.TrimSpace(cp.BaseURL) != "" {
				baseURL = cp.BaseURL
			}
			apiKey := s.resolvedAPIKey()
			if apiKey == "" {
				apiKey = cp.APIKey
			}
			return llm.NewRouterProvider(llm.ProviderConfig{
				Kind:    "custom",
				BaseURL: baseURL,
				APIKey:  apiKey,
			})
		}
	}

	return llm.NewRouterProvider(llm.ProviderConfig{
		Kind:    prov,
		BaseURL: baseURL,
		APIKey:  s.resolvedAPIKey(),
	})
}

// BroadcastModelsUpdated notifica os clientes WS que o catálogo de modelos mudou.
func (s *Server) BroadcastModelsUpdated(models []acp.ModelInfo) {
	s.broadcastJSON(map[string]any{
		"type":   "models_updated",
		"models": models,
	})
}

// ActiveModels retorna os modelos disponíveis no motor ativo.
func (s *Server) ActiveModels(ctx context.Context) []acp.ModelInfo {
	if s.IsNativeEngine() {
		specs, err := s.newNativeProvider().ListModels(ctx)
		if err != nil {
			log.Printf("[llm] aviso ao listar modelos nativos: %v", err)
		}
		out := make([]acp.ModelInfo, 0, len(specs))
		for _, sp := range specs {
			out = append(out, acp.ModelInfo{
				ID:      sp.ID,
				ModelID: sp.ID,
				Label:   sp.Name,
				Name:    sp.Name,
			})
		}
		return out
	}

	if s.client == nil {
		return []acp.ModelInfo{}
	}
	models := s.client.Models()
	if len(models) == 0 && s.defaultCWD != "" {
		// Agentes como commandcode acp e agy anunciam modelos em session/new; faz probe leve.
		probeCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		if sessID, err := s.client.NewSession(probeCtx, s.defaultCWD); err == nil {
			_ = s.client.CloseSession(probeCtx, sessID)
			models = s.client.Models()
		}
		cancel()
	}
	if models == nil {
		return []acp.ModelInfo{}
	}
	return models
}

// effectiveHeadlessModel devolve o modelo padrão de turnos sem modelo explícito
// (bot do Telegram, agendador), validado contra o motor ativo.
func (s *Server) effectiveHeadlessModel(ctx context.Context) string {
	s.engineMu.RLock()
	def := strings.TrimSpace(s.engineDefaultModel)
	s.engineMu.RUnlock()

	if s.IsNativeEngine() {
		// O turno nativo valida o ID contra o catálogo do provedor e, no modo
		// Stivetec, usa o combo do plano quando não há modelo configurado.
		return def
	}

	models := s.ActiveModels(ctx)
	if def != "" {
		for _, m := range models {
			if strings.EqualFold(m.ID, def) {
				return m.ID
			}
		}
	}
	// Modelo de trabalho de outro motor: usa o primeiro do catálogo ativo,
	// mesmo critério da UI ao abrir uma conversa.
	if len(models) > 0 {
		return models[0].ID
	}
	return ""
}

// SyncSharedMCP sincroniza o catálogo central ~/.geminidesktop/mcp.json com os
// servidores embutidos e com o agy, repassando-os para o cliente ACP.
func (s *Server) SyncSharedMCP(ctx context.Context) *mcp.SharedConfigFile {
	cfgPath, _ := mcp.DefaultSharedConfigPath()
	_, statErr := os.Stat(cfgPath)
	isFirstInit := os.IsNotExist(statErr)

	shared, err := mcp.LoadSharedConfig(cfgPath)
	if err != nil {
		shared = &mcp.SharedConfigFile{}
	}

	if exePath, err := os.Executable(); err == nil && filepath.Base(exePath) != "wailsbindings.exe" && !strings.HasSuffix(filepath.Base(exePath), ".test") {
		// Remove instalações avulsas antigas do browser-bridge: elas congelam
		// schemas de ferramenta que o app já corrigiu e derrubam turnos em
		// modelos Gemini (INVALID_ARGUMENT em `array` sem `items`).
		legacybridge.Cleanup()

		specs := make([]struct{ Name, Subcommand string }, 0, len(builtinMCPServers))
		for _, sp := range builtinMCPServers {
			specs = append(specs, struct{ Name, Subcommand string }{Name: sp.name, Subcommand: sp.subcommand})
		}
		mcp.UpsertBuiltinServers(shared, exePath, specs)
	}

	// Importa MCPs existentes do agy na inicialização (ou quando usando motor ACP)
	if isFirstInit || !s.IsNativeEngine() {
		s.mcpMu.Lock()
		agyClient := s.mcpClient
		if agyClient == nil {
			agyClient = mcp.NewClient("agy")
			s.mcpClient = agyClient
		}
		s.mcpMu.Unlock()

		listCtx, listCancel := context.WithTimeout(ctx, 4*time.Second)
		if list, err := agyClient.List(listCtx); err == nil {
			mcp.MergeFromAgyServers(shared, list)
		}
		listCancel()

		// Garante que o agy aponte os servidores embutidos para o executável
		// atual. Roda em segundo plano: são subprocessos e não podem atrasar a
		// inicialização da UI.
		go s.syncAgyBuiltinMCP(context.Background())
	}

	_ = mcp.SaveSharedConfig(cfgPath, shared)
	if s.client != nil {
		s.client.SetMCPServers(mcp.ToACPSpecs(shared))
	}
	return shared
}

// detectAvailableEngines lista os motores ACP instalados e os provedores nativos.
func (s *Server) detectAvailableEngines() []AvailableEngine {
	findBin := func(names ...string) (string, bool) {
		for _, n := range names {
			if p, err := exec.LookPath(n); err == nil {
				return p, true
			}
		}
		home, _ := os.UserHomeDir()
		var cands []string
		if home != "" {
			for _, n := range names {
				cands = append(cands,
					filepath.Join(home, ".local", "bin", n),
					filepath.Join(home, ".opencode", "bin", n),
					filepath.Join(home, ".npm-global", "bin", n),
				)
				if matches, err := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", n)); err == nil && len(matches) > 0 {
					cands = append(cands, matches[len(matches)-1])
				}
			}
		}
		for _, c := range cands {
			if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
				return c, true
			}
		}
		return "", false
	}

	agyBin, agyOK := findBin("agy")
	cmdBin, cmdOK := findBin("commandcode", "cmd")
	ocBin, ocOK := findBin("opencode")

	engines := []AvailableEngine{
		{ID: "acp:agy", Label: "Antigravity (agy ACP — Gemini)", Type: "acp", Binary: agyBin, Installed: agyOK},
		{ID: "acp:commandcode", Label: "Command Code (commandcode ACP — Plano Go)", Type: "acp", Binary: cmdBin, Installed: cmdOK},
		{ID: "acp:opencode", Label: "OpenCode (opencode ACP)", Type: "acp", Binary: ocBin, Installed: ocOK},
		{ID: "native:deepseek", Label: "DeepSeek Direto (Motor Nativo API)", Type: "native", Installed: true},
		{ID: "native:commandcode", Label: "Command Code Provider API (Créditos/GOAT)", Type: "native", Installed: true},
		// Modo opcional: usa a chave provisionada pelo nosso backend.
		{ID: "native:" + engineProviderStivetec, Label: "Tokens Stivetec (roteado)", Type: "native", Installed: true},
	}

	// Provedores personalizados cadastrados, um item por registro.
	if cfg, err := config.LoadOrInit(s.resolvedConfigPath()); err == nil && cfg != nil {
		for _, cp := range cfg.CustomProviders {
			host := hostOfURL(cp.BaseURL)
			label := cp.Name
			// Evita "host — host" quando o nome já é o host (caso da migração).
			if host != "" && !strings.EqualFold(strings.TrimSpace(cp.Name), host) {
				label = fmt.Sprintf("%s — %s", cp.Name, host)
			}
			engines = append(engines, AvailableEngine{
				ID:        "native:custom:" + cp.ID,
				Label:     label,
				Type:      "native",
				Installed: true,
				HasKey:    strings.TrimSpace(cp.APIKey) != "",
			})
		}
	}

	return engines
}

// hostOfURL devolve o host de uma URL para exibição compacta no seletor.
func hostOfURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return raw
	}
	return u.Host
}

// GET /api/engines
func (s *Server) handleGetEngines(w http.ResponseWriter, r *http.Request) {
	s.engineMu.RLock()
	engType := s.engineType
	if engType == "" {
		engType = "acp"
	}
	prov := s.engineProvider
	baseURL := s.engineBaseURL
	effort := s.reasoningEffort
	defaultModel := s.engineDefaultModel
	synthesisModel := s.synthesisModel
	uiMode := s.uiMode
	if uiMode == "" {
		uiMode = "simple"
	}
	s.engineMu.RUnlock()

	s.mu.Lock()
	bin := s.agentBinary
	s.mu.Unlock()

	activeID := "acp:agy"
	if engType == "native" {
		if prov == "" {
			prov = "deepseek"
		}
		activeID = "native:" + prov
	} else {
		base := strings.ToLower(filepath.Base(strings.ReplaceAll(bin, "\\", "/")))
		switch {
		case strings.HasPrefix(base, "commandcode") || base == "cmd" || strings.HasPrefix(base, "cmd."):
			activeID = "acp:commandcode"
		case strings.HasPrefix(base, "opencode"):
			activeID = "acp:opencode"
		default:
			// Inclui "gemini": o CLI antigo é depreciado e foi removido do
			// seletor; uma config antiga que ainda o aponte cai no agy, que é o
			// representante atual do Gemini.
			activeID = "acp:agy"
		}
	}

	// Provedor personalizado ativo: reporta os dados do registro (base URL e
	// preview da chave vivem lá, não nos campos avulsos do engine).
	activeProviderName := prov
	activeProviderID := ""
	if strings.HasPrefix(prov, "custom:") {
		activeProviderID = strings.TrimPrefix(prov, "custom:")
		if cp, ok := s.lookupCustomProvider(activeProviderID); ok {
			activeProviderName = cp.Name
			if strings.TrimSpace(cp.BaseURL) != "" {
				baseURL = cp.BaseURL
			}
		}
	}

	key := s.resolvedAPIKey()
	keyPreview := ""
	if len(key) > 8 {
		keyPreview = key[:4] + "…" + key[len(key)-4:]
	} else if key != "" {
		keyPreview = "••••"
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"activeEngineId":  activeID,
		"engineType":      engType,
		"provider":        prov,
		"providerName":    activeProviderName,
		"providerId":      activeProviderID,
		"baseURL":         baseURL,
		"hasApiKey":       key != "",
		"apiKeyPreview":   keyPreview,
		"reasoningEffort": effort,
		"defaultModel":    defaultModel,
		"synthesisModel":  synthesisModel,
		"uiMode":          uiMode,
		"agentBinary":     bin,
		"engines":         s.detectAvailableEngines(),
		"customProviders": s.customProvidersPublic(),
	})
}

// customProvidersPublic devolve os provedores salvos para a UI, sem expor a
// chave — apenas se há uma e um preview mascarado.
func (s *Server) customProvidersPublic() []map[string]any {
	cfg, err := config.LoadOrInit(s.resolvedConfigPath())
	if err != nil || cfg == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(cfg.CustomProviders))
	for _, cp := range cfg.CustomProviders {
		preview := ""
		if k := strings.TrimSpace(cp.APIKey); k != "" {
			if len(k) > 8 {
				preview = k[:4] + "…" + k[len(k)-4:]
			} else {
				preview = "••••"
			}
		}
		out = append(out, map[string]any{
			"id":              cp.ID,
			"name":            cp.Name,
			"baseURL":         cp.BaseURL,
			"defaultModel":    cp.DefaultModel,
			"reasoningEffort": cp.ReasoningEffort,
			"hasApiKey":       strings.TrimSpace(cp.APIKey) != "",
			"apiKeyPreview":   preview,
		})
	}
	return out
}

// POST /api/engines/select
func (s *Server) handleSelectEngine(w http.ResponseWriter, r *http.Request) {
	var req struct {
		EngineID        string  `json:"engineId"`
		Provider        string  `json:"provider,omitempty"`
		BaseURL         *string `json:"baseURL,omitempty"`
		APIKey          *string `json:"apiKey,omitempty"`
		ReasoningEffort *string `json:"reasoningEffort,omitempty"`
		UIMode          *string `json:"uiMode,omitempty"`
		// SynthesisModel ativa a etapa final de síntese. Ponteiro para distinguir
		// "não enviado" (mantém) de "enviado vazio" (desliga).
		SynthesisModel *string `json:"synthesisModel,omitempty"`
		// DefaultModel troca o modelo de trabalho do motor nativo.
		DefaultModel *string `json:"defaultModel,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "JSON inválido: "+err.Error(), http.StatusBadRequest)
		return
	}

	cfgPath := s.resolvedConfigPath()
	cfg, err := config.LoadOrInit(cfgPath)
	if err != nil {
		http.Error(w, "falha ao carregar config: "+err.Error(), http.StatusInternalServerError)
		return
	}

	prevWasNative := cfg.IsNativeEngine()
	prevCommand := cfg.Agent.Command
	prevProvider := cfg.Engine.Provider

	engID := strings.TrimSpace(req.EngineID)
	if strings.HasPrefix(engID, "native:") {
		prov := strings.TrimPrefix(engID, "native:")
		cfg.Engine.Type = "native"
		// "custom:<id>" seleciona um provedor salvo. Base URL e chave passam a
		// vir do registro, então limpamos os campos avulsos do engine para não
		// vazar valor de outra seleção.
		if strings.HasPrefix(prov, "custom:") {
			cpID := strings.TrimPrefix(prov, "custom:")
			if cpID == "" {
				// Formato antigo "native:custom" sem id. Se ainda houver dados
				// inline, cria um registro a partir deles (a UI sempre envia id).
				inlineURL := ""
				if req.BaseURL != nil {
					inlineURL = strings.TrimSpace(*req.BaseURL)
				}
				if inlineURL == "" {
					inlineURL = strings.TrimSpace(cfg.Engine.BaseURL)
				}
				if inlineURL == "" {
					http.Error(w, "selecione um provedor personalizado cadastrado", http.StatusBadRequest)
					return
				}
				inlineKey := ""
				if req.APIKey != nil {
					inlineKey = strings.TrimSpace(*req.APIKey)
				}
				if inlineKey == "" {
					inlineKey = strings.TrimSpace(cfg.Engine.APIKey)
				}
				created, uerr := cfg.UpsertCustomProvider(config.CustomProvider{
					Name:    "Personalizado (" + hostOfURL(inlineURL) + ")",
					BaseURL: inlineURL,
					APIKey:  inlineKey,
				})
				if uerr != nil {
					http.Error(w, uerr.Error(), http.StatusBadRequest)
					return
				}
				cfg.Engine.Provider = "custom:" + created.ID
				cfg.Engine.BaseURL = ""
				cfg.Engine.APIKey = ""
			} else {
				if _, ok := cfg.FindCustomProvider(cpID); !ok {
					http.Error(w, "provedor personalizado não encontrado: "+cpID, http.StatusBadRequest)
					return
				}
				cfg.Engine.Provider = prov
				cfg.Engine.BaseURL = ""
				cfg.Engine.APIKey = ""
			}
		} else {
			cfg.Engine.Provider = prov
		}
	} else if strings.HasPrefix(engID, "acp:") {
		cfg.Engine.Type = "acp"
		target := strings.TrimPrefix(engID, "acp:")
		engines := s.detectAvailableEngines()
		binPath := target
		for _, e := range engines {
			if e.ID == engID && e.Binary != "" {
				binPath = e.Binary
				break
			}
		}
		args, err := acp.DeriveAgentArgs(binPath)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		cfg.Agent.Command = binPath
		cfg.Agent.Args = args
		cfg.CLIPath = binPath
	}

	// Provedor personalizado tira base URL/chave do registro selecionado; os
	// campos avulsos não se aplicam e não devem sobrescrever nada.
	isCustomProvider := strings.HasPrefix(cfg.Engine.Provider, "custom:")

	if req.BaseURL != nil && !isCustomProvider {
		cfg.Engine.BaseURL = strings.TrimSpace(*req.BaseURL)
	}
	if req.APIKey != nil && strings.TrimSpace(*req.APIKey) != "" && !isCustomProvider {
		cfg.Engine.APIKey = strings.TrimSpace(*req.APIKey)
	}
	if req.ReasoningEffort != nil {
		cfg.Engine.ReasoningEffort = strings.TrimSpace(*req.ReasoningEffort)
	}
	if req.SynthesisModel != nil {
		cfg.Engine.SynthesisModel = strings.TrimSpace(*req.SynthesisModel)
	}
	if req.DefaultModel != nil {
		cfg.Engine.DefaultModel = strings.TrimSpace(*req.DefaultModel)
	}
	if req.UIMode != nil {
		m := strings.ToLower(strings.TrimSpace(*req.UIMode))
		if m == "complete" || m == "simple" {
			cfg.UIMode = m
		}
	}

	if err := cfg.Save(cfgPath); err != nil {
		http.Error(w, "falha ao salvar config: "+err.Error(), http.StatusInternalServerError)
		return
	}

	s.ConfigureEngine(cfg)

	engineSwitched := (prevWasNative != cfg.IsNativeEngine()) ||
		(cfg.IsNativeEngine() && prevProvider != cfg.Engine.Provider) ||
		(!cfg.IsNativeEngine() && prevCommand != cfg.Agent.Command)

	if engineSwitched {
		if !cfg.IsNativeEngine() && s.client != nil && strings.HasPrefix(engID, "acp:") {
			s.SyncSharedMCP(r.Context())
			s.client.SetAgent(cfg.Agent.Command, cfg.Agent.Args)
			rCtx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			if err := s.client.Restart(rCtx); err != nil {
				cancel()
				http.Error(w, "falha ao iniciar agente "+cfg.Agent.Command+": "+err.Error(), http.StatusInternalServerError)
				return
			}
			cancel()

			// Invalida sessões ACP antigas vinculadas ao processo anterior.
			s.convMu.Lock()
			for _, sessID := range s.convSessions {
				s.orphanSessions[sessID] = true
			}
			s.convSessions = make(map[string]string)
			s.sessConvs = make(map[string]string)
			s.convMu.Unlock()
		}

		models := s.ActiveModels(r.Context())
		s.BroadcastModelsUpdated(models)

		if s.licenseVerifier != nil {
			lCtx, lCancel := context.WithTimeout(r.Context(), 10*time.Second)
			s.verifyLicense(lCtx)
			lCancel()
		}
	}

	s.handleGetEngines(w, r)
}

// ---------------------------------------------------------------- Native Turn Execution

// runNativeTurn executa um turno no motor nativo. journal pode ser nil: quando
// presente, cada evento é registrado em disco no ponto de emissão (antes de
// entrar no eventCh), para sobreviver a um crash no meio do turno.
func (s *Server) runNativeTurn(ctx context.Context, conv *store.Conversation, sessID, userText string, contentBlocks []interface{}, eventCh chan<- acp.Event, obs *TurnObserver, journal *TurnJournal) {
	// Modo Tokens Stivetec: a chave vem do backend, não do config local. Buscar
	// aqui garante mensagem clara quando a licença/plano não autoriza o turno.
	// O combo do plano (ex.: "stv/pro") é o modelo padrão do gateway; o
	// DefaultModel vem do painel admin (modelo padrão do plano) e tem
	// prioridade sobre o combo.
	var stivetecCombo string
	var stivetecDefaultModel string
	if s.IsStivetecEngine() {
		cred, err := s.stivetecCredential(ctx, false)
		if err != nil {
			msg := "Não foi possível usar seus tokens: " + err.Error()
			if errors.Is(err, llmcred.ErrNotLicensed) || errors.Is(err, llmcred.ErrSuspended) {
				msg += ". Troque para outro motor em Configurações ou regularize sua licença."
			}
			eventCh <- acp.Event{Type: "error", Error: &acp.ErrorEvent{Msg: msg}}
			return
		}
		if cred != nil {
			stivetecCombo = strings.TrimSpace(cred.Combo)
			stivetecDefaultModel = strings.TrimSpace(cred.DefaultModel)
		}
	} else if s.resolvedAPIKey() == "" {
		s.engineMu.RLock()
		base := s.engineBaseURL
		s.engineMu.RUnlock()
		if base == "" || !strings.Contains(base, "127.0.0.1") && !strings.Contains(base, "localhost") {
			eventCh <- acp.Event{
				Type:  "error",
				Error: &acp.ErrorEvent{Msg: "Chave de API não configurada para o motor nativo. Configure em Configurações > Motor de IA."},
			}
			return
		}
	}

	// Serializa turnos concorrentes na mesma conversa e registra cancelamento com token único
	convLock := s.acquireNativeTurnLock(conv.ID)
	convLock.Lock()
	defer convLock.Unlock()

	turnCtx, cancel := context.WithCancel(ctx)
	turnToken := s.registerNativeCancel(conv.ID, sessID, cancel)
	defer func() {
		cancel()
		s.unregisterNativeCancel(conv.ID, sessID, turnToken)
	}()

	cwd := conv.CWD
	if cwd == "" {
		cwd = s.defaultCWD
	}

	reg := tools.NewRegistry()
	tools.RegisterBuiltin(reg, cwd)

	// Conecta MCPs compartilhados (~/.geminidesktop/mcp.json)
	s.engineMu.Lock()
	if s.nativeMCP == nil {
		s.nativeMCP = mcp.NewNativeManager()
	}
	mcpMgr := s.nativeMCP
	s.engineMu.Unlock()

	sharedMCP := s.SyncSharedMCP(turnCtx)
	mcpInstrs, mcpErrs := mcpMgr.ConnectAndRegisterOpts(turnCtx, sharedMCP, reg, s.NativeDynamicMCPEnabled())
	for _, e := range mcpErrs {
		log.Printf("[mcp native] aviso: %s", e)
	}
	if s.NativeDynamicMCPEnabled() {
		// Ferramentas MCP executáveis mas fora dos schemas: expõe só o índice e a
		// ferramenta mcp_tools para ativação sob demanda.
		tools.RegisterDeferredMCPTools(reg)
		mcpInstrs = append(mcpInstrs, tools.DeferredMCPIndexInstructions(reg))
	}

	execMode := s.GetDefaultExecutionMode()
	switch strings.ToLower(conv.ModeID) {
	case "total", "bypass":
		execMode = config.ExecutionModeTotal
	case "full", "auto", "auto-accept":
		execMode = config.ExecutionModeFull
	case "ask", "default":
		execMode = config.ExecutionModeAsk
	}
	if obs != nil && obs.AutoApprovePermissions {
		execMode = config.ExecutionModeTotal
	}

	pipeline := &tools.Pipeline{
		Registry:      reg,
		Policy:        tools.ApprovalPolicy(execMode),
		WorkspaceRoot: cwd,
		ResolveVault:  s.buildVaultResolver(cwd),
		Approve: func(pCtx context.Context, callID string, tool tools.Tool, rawArgs map[string]any) (bool, error) {
			return s.requestNativePermission(pCtx, conv.ID, sessID, callID, tool, rawArgs, obs)
		},
	}

	// Extrai prompt do usuário antes de reconstruir o histórico e persiste em native_messages
	if userText == "" {
		userText = extractTextFromBlocks(contentBlocks)
	}
	history := s.loadNativeHistory(conv.ID, userText)
	if s.store != nil && strings.TrimSpace(userText) != "" && len(history) > 0 && history[len(history)-1].Role == llm.RoleUser {
		if b, err := json.Marshal(history[len(history)-1]); err == nil {
			_ = s.store.AppendNativeMessage(conv.ID, string(b))
		}
	}

	s.skillsMu.Lock()
	skillsDir := s.userSkillsDir
	s.skillsMu.Unlock()
	managedSkillDirs := s.activeManagedSkillDirs()

	var planActiveFlag int32
	if s.store != nil {
		if act, err := s.store.GetPlanActive(conv.ID); err == nil && act {
			planActiveFlag = 1
		}
	}

	buildSysPrompt := func(planActive bool) string {
		var extra []systemprompt.Section
		if planActive {
			extra = append(extra, systemprompt.PlanModeSections(true)...)
		}
		if s.store != nil {
			if goal, err := s.store.GetConversationGoal(conv.ID); err == nil {
				extra = append(extra, systemprompt.GoalSection(goal)...)
			}
		}
		return systemprompt.Build(systemprompt.Options{
			CWD:              cwd,
			UserSkillsDir:    skillsDir,
			ManagedSkillDirs: managedSkillDirs,
			MCPInstructions:  mcpInstrs,
			ExtraSections:    extra,
		})
	}

	// Prioridade: conversa > escolha local do usuário (Engine.DefaultModel) >
	// modelo padrão do plano (admin) > combo do plano > hardcoded.
	s.engineMu.RLock()
	modelID := conv.ModelID
	if modelID == "" {
		modelID = s.engineDefaultModel
	}
	if modelID == "" && stivetecDefaultModel != "" {
		modelID = stivetecDefaultModel
	}
	if modelID == "" && stivetecCombo != "" {
		modelID = stivetecCombo
	}
	if modelID == "" {
		if s.engineProvider == "commandcode" {
			modelID = "deepseek/deepseek-v4-flash"
		} else {
			modelID = "deepseek-chat"
		}
	}
	effort := s.reasoningEffort
	s.engineMu.RUnlock()

	provider := s.newNativeProvider()
	// Um modelo gravado por outro motor (ex.: "opencode/..." ao trocar para a
	// API da DeepSeek) faria o provedor responder HTTP 400. Só aceita IDs que o
	// provedor ativo reconhece; senão usa o padrão/primeiro disponível do catálogo.
	modelID = s.resolveNativeModel(turnCtx, provider, modelID)
	ctxWin := s.resolveModelContextWindow(turnCtx, provider, modelID)
	meter := tokenmeter.New(ctxWin)
	if s.store != nil {
		if rawSnap, err := s.store.GetTokenSnapshotJSON(conv.ID); err == nil && rawSnap != "" {
			var prev tokenmeter.Snapshot
			if json.Unmarshal([]byte(rawSnap), &prev) == nil {
				meter.Restore(prev)
			}
		}
	}

	var todosMu sync.Mutex
	var currentTodos []tools.TodoItem

	// Etapa final de síntese (opcional): o modelo abaixo executa as ferramentas
	// e o modelo de síntese escreve a resposta, sem ferramentas. Reaproveita o
	// mesmo provedor — só o modelo muda.
	s.engineMu.RLock()
	synthModel := s.synthesisModel
	s.engineMu.RUnlock()
	var synthesisCFG *agentloop.SynthesisConfig
	if strings.TrimSpace(synthModel) != "" {
		synthesisCFG = &agentloop.SynthesisConfig{
			Provider:        provider,
			Model:           synthModel,
			ReasoningEffort: effort,
		}
	}

	subMgr := agentloop.NewSubagentManager(agentloop.SubagentManagerConfig{
		Provider:         provider,
		DefaultModel:     modelID,
		DefaultEffort:    effort,
		CWD:              cwd,
		UserSkillsDir:    skillsDir,
		ManagedSkillDirs: managedSkillDirs,
		MCPInstructions:  mcpInstrs,
		BaseRegistry:     reg,
		Policy:           pipeline.Policy,
		Approve:          pipeline.Approve,
		SessionID:        sessID,
		ConversationID:   conv.ID,
		EventCh:          eventCh,
		CurrentDepth:     0,
		MaxDepth:         2,
		MaxConcurrent:    4,
		MaxStepsPerChild: 30,
	})

	hooks := &tools.HarnessHooks{
		AllowParallelInProgress: true,
		OnTodoUpdate: func(items []tools.TodoItem) {
			todosMu.Lock()
			currentTodos = append([]tools.TodoItem(nil), items...)
			todosMu.Unlock()

			entries := make([]acp.PlanEntry, 0, len(items))
			for _, it := range items {
				entries = append(entries, acp.PlanEntry{
					Content: it.Content,
					Status:  it.Status,
				})
			}
			if s.store != nil {
				if raw, err := json.Marshal(items); err == nil {
					_ = s.store.SetConversationTodosJSON(conv.ID, string(raw))
				}
			}
			select {
			case eventCh <- acp.Event{
				Type:           "plan",
				SessionID:      sessID,
				ConversationID: conv.ID,
				Plan:           &acp.Plan{Entries: entries},
			}:
			case <-turnCtx.Done():
			}
		},
		AskUser: func(qCtx context.Context, qReq tools.QuestionRequest) (tools.AskUserResult, error) {
			return s.requestNativeQuestion(qCtx, conv.ID, sessID, qReq, obs)
		},
		IsPlanActive: func() bool {
			return atomic.LoadInt32(&planActiveFlag) != 0
		},
		OnApprovePlan: func(planMarkdown string) error {
			atomic.StoreInt32(&planActiveFlag, 0)
			if s.store != nil {
				_ = s.store.SetPlanActive(conv.ID, false)
			}
			s.Broadcast(acp.Event{
				Type:           "plan_mode_updated",
				SessionID:      sessID,
				ConversationID: conv.ID,
				PlanMode:       &acp.PlanModeEvent{Active: false},
			})
			return nil
		},
		RunSubagent:   subMgr.Run,
		ListSubagents: subMgr.List,
		CurrentDepth:  0,
		MaxDepth:      2,
	}
	tools.RegisterHarnessTools(reg, hooks)

	res, err := agentloop.Run(turnCtx, agentloop.Config{
		Provider:             provider,
		Model:                modelID,
		ReasoningEffort:      effort,
		SystemPrompt:         buildSysPrompt(atomic.LoadInt32(&planActiveFlag) != 0),
		BuildSystemPrompt:    buildSysPrompt,
		IsPlanActive:         hooks.IsPlanActive,
		Pipeline:             pipeline,
		SessionID:            sessID,
		ConversationID:       conv.ID,
		ContextWindow:        ctxWin,
		TokenMeter:           meter,
		AutoCompact:          true,
		CompactionRatio:      compaction.DefaultThresholdRatio,
		TodoReminderInterval: 10,
		GetTodos: func() []tools.TodoItem {
			todosMu.Lock()
			defer todosMu.Unlock()
			return append([]tools.TodoItem(nil), currentTodos...)
		},
		OnMessage: func(m llm.Message) {
			if s.store == nil {
				return
			}
			if b, merr := json.Marshal(m); merr == nil {
				_ = s.store.AppendNativeMessage(conv.ID, string(b))
			}
		},
		OnReplaceHistory: func(msgs []llm.Message) {
			s.replaceNativeHistory(conv.ID, msgs)
		},
		OnTokenSnapshot: func(snap tokenmeter.Snapshot) {
			if s.store != nil {
				if b, err := json.Marshal(snap); err == nil {
					_ = s.store.SetTokenSnapshotJSON(conv.ID, string(b))
				}
			}
		},
		// Journal do turno: registra o evento em disco no ponto de emissão,
		// antes de ele entrar na fila em memória do consumidor.
		OnEvent: func(ev acp.Event) {
			if journal != nil {
				journal.Record(ev)
			}
		},
		Synthesis: synthesisCFG,
	}, history, eventCh)
	// Modo Tokens Stivetec: reporta os tokens que o tokenmeter contou neste
	// turno. O gateway não expõe tokens por chave, mas o cliente os mede com
	// precisão. Falha aqui não afeta o turno (é métrica).
	if s.IsStivetecEngine() {
		u := res.Usage
		in := u.PromptTokens - u.CachedTokens
		if in < 0 {
			in = 0
		}
		go func() {
			cli := s.currentStivetecClient()
			if cli == nil {
				return
			}
			rctx, rcancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer rcancel()
			if rerr := cli.ReportUsage(rctx, in, u.CachedTokens, u.CompletionTokens, 1); rerr != nil {
				log.Printf("[llm] falha ao reportar consumo: %v", rerr)
			}
		}()
	}

	if err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("[native turn error] conv=%s err=%v", conv.ID, err)
		kind := "agent_error"
		if strings.Contains(strings.ToLower(err.Error()), "http ") {
			kind = "llm_error"
		}
		go s.reportTelemetry(kind, err.Error())
	}
}

func (s *Server) loadNativeHistory(convID, currentUserText string) []llm.Message {
	var history []llm.Message
	if s.store != nil {
		if rawList, err := s.store.GetNativeMessages(convID); err == nil && len(rawList) > 0 {
			for _, raw := range rawList {
				var m llm.Message
				if json.Unmarshal([]byte(raw), &m) == nil {
					history = append(history, m)
				}
			}
		} else if msgs, err := s.store.GetMessages(convID); err == nil && len(msgs) > 1 {
			// Migração de histórico prévio caso a conversa tenha começado no motor ACP
			for i := 0; i < len(msgs)-1; i++ {
				m := msgs[i]
				switch m.Role {
				case "user":
					if m.Content != "" {
						history = append(history, llm.Message{Role: llm.RoleUser, Content: m.Content})
					}
				case "assistant":
					if m.Content != "" {
						history = append(history, llm.Message{Role: llm.RoleAssistant, Content: m.Content})
					}
				}
			}
		}
	}
	if strings.TrimSpace(currentUserText) != "" {
		history = append(history, llm.Message{
			Role:    llm.RoleUser,
			Content: currentUserText,
		})
	}
	return history
}

func extractTextFromBlocks(blocks []interface{}) string {
	var parts []string
	for _, b := range blocks {
		if m, ok := b.(map[string]string); ok {
			if t := m["text"]; t != "" {
				parts = append(parts, t)
			}
		} else if m, ok := b.(map[string]interface{}); ok {
			if t, _ := m["text"].(string); t != "" {
				parts = append(parts, t)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func (s *Server) requestNativePermission(ctx context.Context, convID, sessID, callID string, tool tools.Tool, rawArgs map[string]any, obs *TurnObserver) (bool, error) {
	ch := make(chan bool, 1)
	s.engineMu.Lock()
	if s.nativePerms == nil {
		s.nativePerms = make(map[string]chan bool)
	}
	s.nativePerms[callID] = ch
	s.engineMu.Unlock()

	defer func() {
		s.engineMu.Lock()
		delete(s.nativePerms, callID)
		s.engineMu.Unlock()
	}()

	req := acp.PermissionRequest{
		CallID: callID,
		Options: []acp.PermissionOption{
			{OptionID: "allow_once", Name: "Permitir", Kind: "allow_once"},
			{OptionID: "reject_once", Name: "Negar", Kind: "reject_once"},
		},
		ToolCall: acp.ToolCall{
			ID:       callID,
			Status:   acp.ToolCallPending,
			Title:    tool.Name(),
			Kind:     tool.Kind(),
			Name:     tool.Name(),
			RawInput: rawArgs,
		},
	}

	if obs != nil && obs.OnPermission != nil {
		obs.OnPermission(req)
	}
	if obs == nil || !obs.AutoApprovePermissions {
		s.notifyIntervention("perm:"+callID, "Gemini Desktop · aguardando você",
			fmt.Sprintf("Permissão pendente para %s. Volte ao app para aprovar ou negar.", tool.Name()))
	}
	s.Broadcast(acp.Event{
		Type:              "permission_request",
		SessionID:         sessID,
		ConversationID:    convID,
		PermissionRequest: &req,
	})

	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case allow := <-ch:
		return allow, nil
	}
}

func (s *Server) resolveNativePermission(callID string, allow bool) bool {
	s.engineMu.Lock()
	ch := s.nativePerms[callID]
	s.engineMu.Unlock()
	if ch == nil {
		return false
	}
	select {
	case ch <- allow:
	default:
	}
	return true
}

func (s *Server) acquireNativeTurnLock(convID string) *sync.Mutex {
	s.engineMu.Lock()
	defer s.engineMu.Unlock()
	if s.nativeTurnLocks == nil {
		s.nativeTurnLocks = make(map[string]*sync.Mutex)
	}
	mu := s.nativeTurnLocks[convID]
	if mu == nil {
		mu = &sync.Mutex{}
		s.nativeTurnLocks[convID] = mu
	}
	return mu
}

var nativeCancelSeq atomic.Uint64

func (s *Server) registerNativeCancel(convID, sessID string, cancel context.CancelFunc) uint64 {
	tok := nativeCancelSeq.Add(1)
	entry := nativeCancelEntry{token: tok, cancel: cancel}
	s.engineMu.Lock()
	if s.nativeCancels == nil {
		s.nativeCancels = make(map[string]nativeCancelEntry)
	}
	if convID != "" {
		s.nativeCancels[convID] = entry
	}
	if sessID != "" {
		s.nativeCancels[sessID] = entry
	}
	s.engineMu.Unlock()
	return tok
}

func (s *Server) unregisterNativeCancel(convID, sessID string, tok uint64) {
	s.engineMu.Lock()
	if cur, ok := s.nativeCancels[convID]; ok && cur.token == tok {
		delete(s.nativeCancels, convID)
	}
	if cur, ok := s.nativeCancels[sessID]; ok && cur.token == tok {
		delete(s.nativeCancels, sessID)
	}
	s.engineMu.Unlock()
}

func (s *Server) cancelNativeTurn(id string) bool {
	s.engineMu.Lock()
	entry, ok := s.nativeCancels[id]
	s.engineMu.Unlock()
	if !ok || entry.cancel == nil {
		return false
	}
	entry.cancel()
	return true
}

func (s *Server) handleListSharedMCP(w http.ResponseWriter, r *http.Request) {
	shared := s.SyncSharedMCP(r.Context())
	servers := make([]mcp.Server, 0, len(shared.Servers))
	for _, item := range shared.Servers {
		status := "disabled"
		if item.Enabled {
			status = "enabled"
		}
		cmd := item.URL
		if cmd == "" {
			cmd = strings.TrimSpace(item.Command + " " + strings.Join(item.Args, " "))
		}
		servers = append(servers, mcp.Server{
			Name:    item.Name,
			Type:    item.Transport,
			Status:  status,
			Command: cmd,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"servers":   servers,
		"available": true,
	})
}

func (s *Server) handleToggleSharedMCP(w http.ResponseWriter, r *http.Request, name string, enable bool) {
	shared, err := mcp.LoadSharedConfig("")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	found := false
	for i := range shared.Servers {
		if shared.Servers[i].Name == name {
			shared.Servers[i].Enabled = enable
			found = true
			break
		}
	}
	if !found {
		http.Error(w, fmt.Sprintf("servidor MCP %s não encontrado", name), http.StatusNotFound)
		return
	}
	if err := mcp.SaveSharedConfig("", shared); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if s.client != nil {
		s.client.SetMCPServers(mcp.ToACPSpecs(shared))
	}
	// Tenta sincronizar também no agy se estiver disponível (best-effort)
	s.mcpMu.Lock()
	agyClient := s.mcpClient
	s.mcpMu.Unlock()
	if agyClient != nil {
		if enable {
			_ = agyClient.Enable(r.Context(), name)
		} else {
			_ = agyClient.Disable(r.Context(), name)
		}
	}

	status := "disabled"
	if enable {
		status = "enabled"
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"name":   name,
		"status": status,
	})
}
