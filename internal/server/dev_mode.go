package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"geminidesktop-go/internal/config"
)

// SetDeveloperMode define se o modo desenvolvedor está ativado
func (s *Server) SetDeveloperMode(enabled bool) {
	s.devMu.Lock()
	defer s.devMu.Unlock()
	s.developerMode = enabled
}

// IsDeveloperMode retorna se o modo desenvolvedor está ativado
func (s *Server) IsDeveloperMode() bool {
	s.devMu.RLock()
	defer s.devMu.RUnlock()
	return s.developerMode
}

// SetUpdateChannel define o canal de atualização ("stable" ou "dev")
func (s *Server) SetUpdateChannel(channel string) {
	s.devMu.Lock()
	defer s.devMu.Unlock()
	if channel == "" {
		channel = "stable"
	}
	s.updateChannel = channel
}

// GetUpdateChannel retorna o canal de atualização configurado
func (s *Server) GetUpdateChannel() string {
	s.devMu.RLock()
	defer s.devMu.RUnlock()
	if s.updateChannel == "" {
		return "stable"
	}
	return s.updateChannel
}

// SetDefaultExecutionMode define o tipo de execução padrão ("ask", "full" ou
// "total"). Atualiza também a auto-aprovação de permissões no cliente ACP.
func (s *Server) SetDefaultExecutionMode(mode string) {
	if !config.IsValidExecutionMode(mode) {
		mode = config.ExecutionModeAsk
	}
	s.devMu.Lock()
	s.defaultExecutionMode = mode
	s.devMu.Unlock()
	if s.client != nil {
		approve := config.AutoApprovePermissions(mode)
		s.client.SetAutoApprovePermissions(approve)
		log.Printf("[config] tipo de execução: %s (auto-aprovar permissões: %v)", mode, approve)
	}
}

// GetDefaultExecutionMode retorna o tipo de execução padrão ("ask" por padrão).
func (s *Server) GetDefaultExecutionMode() string {
	s.devMu.RLock()
	defer s.devMu.RUnlock()
	if s.defaultExecutionMode == "" {
		return config.ExecutionModeAsk
	}
	return s.defaultExecutionMode
}

// SetConfigPath define o caminho explícito do arquivo de configuração
func (s *Server) SetConfigPath(path string) {
	s.devMu.Lock()
	defer s.devMu.Unlock()
	s.configPath = path
}

type configResponse struct {
	DeveloperMode        bool   `json:"developerMode"`
	UpdateChannel        string `json:"updateChannel"`
	Port                 int    `json:"port"`
	BaseURL              string `json:"baseUrl"`
	Agent                string `json:"agent"`
	AutoUpdateCheck      bool   `json:"autoUpdateCheck"`
	DefaultExecutionMode string `json:"defaultExecutionMode"`
	NativeDynamicMCP     bool   `json:"nativeDynamicMCP"`
	Telemetry            bool   `json:"telemetry"`
}

type updateConfigRequest struct {
	DeveloperMode        *bool   `json:"developerMode,omitempty"`
	UpdateChannel        *string `json:"updateChannel,omitempty"`
	AutoUpdateCheck      *bool   `json:"autoUpdateCheck,omitempty"`
	DefaultExecutionMode *string `json:"defaultExecutionMode,omitempty"`
	NativeDynamicMCP     *bool   `json:"nativeDynamicMCP,omitempty"`
	Telemetry            *bool   `json:"telemetry,omitempty"`
}

// GET /api/config — retorna a configuração em tempo de execução
func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	port := s.port
	if port <= 0 {
		port = 8399
	}
	// autoUpdateCheck reflete a config persistida (antes era fixo em true).
	autoUpdateCheck := true
	if cfg, err := config.LoadOrInit(s.resolvedConfigPath()); err == nil && cfg != nil {
		autoUpdateCheck = cfg.AutoUpdateEnabled()
	}
	resp := configResponse{
		DeveloperMode:        s.IsDeveloperMode(),
		UpdateChannel:        s.GetUpdateChannel(),
		Port:                 port,
		BaseURL:              fmt.Sprintf("http://127.0.0.1:%d", port),
		Agent:                s.agentBinary,
		AutoUpdateCheck:      autoUpdateCheck,
		DefaultExecutionMode: s.GetDefaultExecutionMode(),
		NativeDynamicMCP:     s.NativeDynamicMCPEnabled(),
		Telemetry:            s.telemetryEnabledSetting(),
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// POST /api/config — atualiza configurações em tempo de execução com persistência atômica
func (s *Server) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "método não permitido", http.StatusMethodNotAllowed)
		return
	}
	var req updateConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "JSON inválido: "+err.Error(), http.StatusBadRequest)
		return
	}

	s.devMu.RLock()
	cfgPath := s.configPath
	s.devMu.RUnlock()

	if cfgPath == "" {
		p, err := config.ConfigFilePath()
		if err == nil {
			cfgPath = p
		}
	}

	cfg, err := config.LoadOrInit(cfgPath)
	if err != nil {
		http.Error(w, "falha ao carregar configuração: "+err.Error(), http.StatusInternalServerError)
		return
	}

	if req.DeveloperMode != nil {
		cfg.DeveloperMode = req.DeveloperMode
		s.SetDeveloperMode(*req.DeveloperMode)
	}
	if req.UpdateChannel != nil {
		ch := strings.ToLower(strings.TrimSpace(*req.UpdateChannel))
		if ch != "stable" && ch != "dev" {
			http.Error(w, "canal de atualização inválido (deve ser 'stable' ou 'dev')", http.StatusBadRequest)
			return
		}
		cfg.UpdateChannel = ch
		s.SetUpdateChannel(ch)
	}
	if req.AutoUpdateCheck != nil {
		cfg.AutoUpdateCheck = req.AutoUpdateCheck
	}
	if req.NativeDynamicMCP != nil {
		cfg.NativeDynamicMCP = req.NativeDynamicMCP
		s.SetNativeDynamicMCP(*req.NativeDynamicMCP)
	}
	if req.Telemetry != nil {
		cfg.Telemetry = req.Telemetry
	}
	if req.DefaultExecutionMode != nil {
		mode := strings.ToLower(strings.TrimSpace(*req.DefaultExecutionMode))
		if !config.IsValidExecutionMode(mode) {
			http.Error(w, "defaultExecutionMode inválido (deve ser 'ask', 'full' ou 'total')", http.StatusBadRequest)
			return
		}
		cfg.DefaultExecutionMode = mode
		s.SetDefaultExecutionMode(mode)
	}

	if err := cfg.Save(cfgPath); err != nil {
		http.Error(w, "falha ao salvar configuração: "+err.Error(), http.StatusInternalServerError)
		return
	}

	s.handleGetConfig(w, r)
}

// GET /api/workspace/instruction-file?cwd=...
func (s *Server) handleGetWorkspaceInstructionFile(w http.ResponseWriter, r *http.Request) {
	if !s.IsDeveloperMode() {
		http.Error(w, "recurso disponível apenas com Modo Desenvolvedor ativo", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	cwd := strings.TrimSpace(r.URL.Query().Get("cwd"))
	if cwd == "" {
		cwd = s.defaultCWD
	}

	cleanDir, err := s.ResolveAllowedPath(cwd, true)
	if err != nil {
		http.Error(w, "diretório do workspace não autorizado: "+err.Error(), http.StatusForbidden)
		return
	}

	candidates := []string{"GEMINI.md", "AGENTS.md"}
	foundFile := ""
	var content []byte

	for _, cand := range candidates {
		fullPath := filepath.Join(cleanDir, cand)
		if fi, err := os.Stat(fullPath); err == nil {
			if fi.Size() > 2*1024*1024 {
				http.Error(w, "arquivo excede o limite de 2MB", http.StatusRequestEntityTooLarge)
				return
			}
			if data, err := os.ReadFile(fullPath); err == nil {
				foundFile = cand
				content = data
				break
			}
		}
	}

	if foundFile == "" {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"filename": "GEMINI.md",
			"path":     filepath.Join(cleanDir, "GEMINI.md"),
			"content":  "",
			"exists":   false,
		})
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"filename": foundFile,
		"path":     filepath.Join(cleanDir, foundFile),
		"content":  string(content),
		"exists":   true,
	})
}

type saveInstructionRequest struct {
	CWD      string `json:"cwd"`
	Filename string `json:"filename"`
	Content  string `json:"content"`
}

// POST /api/workspace/instruction-file
func (s *Server) handleSaveWorkspaceInstructionFile(w http.ResponseWriter, r *http.Request) {
	if !s.IsDeveloperMode() {
		http.Error(w, "recurso disponível apenas com Modo Desenvolvedor ativo", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "método não permitido", http.StatusMethodNotAllowed)
		return
	}

	var req saveInstructionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "JSON inválido: "+err.Error(), http.StatusBadRequest)
		return
	}

	filename := strings.TrimSpace(req.Filename)
	if filename != "GEMINI.md" && filename != "AGENTS.md" {
		http.Error(w, "nome de arquivo não permitido (deve ser GEMINI.md ou AGENTS.md)", http.StatusBadRequest)
		return
	}

	cwd := strings.TrimSpace(req.CWD)
	if cwd == "" {
		cwd = s.defaultCWD
	}

	cleanDir, err := s.ResolveAllowedPath(cwd, true)
	if err != nil {
		http.Error(w, "diretório do workspace não autorizado: "+err.Error(), http.StatusForbidden)
		return
	}

	if len(req.Content) > 2*1024*1024 {
		http.Error(w, "conteúdo excede o limite de 2MB", http.StatusRequestEntityTooLarge)
		return
	}

	targetPath := filepath.Join(cleanDir, filename)
	tmpFile := filepath.Join(cleanDir, fmt.Sprintf(".%s.tmp-%d", filename, time.Now().UnixNano()))

	if err := os.WriteFile(tmpFile, []byte(req.Content), 0644); err != nil {
		http.Error(w, "falha ao gravar arquivo temporário: "+err.Error(), http.StatusInternalServerError)
		return
	}

	if err := os.Rename(tmpFile, targetPath); err != nil {
		_ = os.Remove(tmpFile)
		http.Error(w, "falha ao atualizar arquivo de instruções: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"ok":       true,
		"filename": filename,
		"path":     targetPath,
		"size":     len(req.Content),
	})
}
