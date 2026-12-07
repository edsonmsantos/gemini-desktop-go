package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"runtime"
	"strings"

	"geminidesktop-go/internal/sysproc"
)

// openWithApp descreve um aplicativo instalado capaz de abrir um caminho.
type openWithApp struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// openWithCandidates é o catálogo de apps conhecidos, por plataforma. Cada
// entrada lista nomes de executáveis aceitos (em ordem de preferência).
type openWithCandidate struct {
	ID    string
	Label string
	Bins  []string
	// Args, quando definido, monta os argumentos (ex.: abrir arquivo na linha).
	Args func(path string) []string
}

func openWithCatalog() []openWithCandidate {
	switch runtime.GOOS {
	case "darwin":
		return []openWithCandidate{
			{ID: "finder", Label: "Finder", Bins: []string{"open"}, Args: func(p string) []string { return []string{p} }},
			{ID: "vscode", Label: "VS Code", Bins: []string{"code"}, Args: func(p string) []string { return []string{p} }},
			{ID: "cursor", Label: "Cursor", Bins: []string{"cursor"}, Args: func(p string) []string { return []string{p} }},
			{ID: "zed", Label: "Zed", Bins: []string{"zed"}, Args: func(p string) []string { return []string{p} }},
			{ID: "sublime", Label: "Sublime Text", Bins: []string{"subl"}, Args: func(p string) []string { return []string{p} }},
			{ID: "terminal", Label: "Terminal", Bins: []string{"open"}, Args: func(p string) []string { return []string{"-a", "Terminal", p} }},
		}
	case "windows":
		return []openWithCandidate{
			{ID: "explorer", Label: "Explorer", Bins: []string{"explorer"}, Args: func(p string) []string { return []string{p} }},
			{ID: "vscode", Label: "VS Code", Bins: []string{"code", "code.cmd"}, Args: func(p string) []string { return []string{p} }},
			{ID: "cursor", Label: "Cursor", Bins: []string{"cursor", "cursor.cmd"}, Args: func(p string) []string { return []string{p} }},
			{ID: "zed", Label: "Zed", Bins: []string{"zed"}, Args: func(p string) []string { return []string{p} }},
			{ID: "terminal", Label: "Terminal", Bins: []string{"wt", "cmd"}, Args: func(p string) []string { return []string{"/c", "start", "", p} }},
		}
	default:
		return []openWithCandidate{
			{ID: "filemanager", Label: "Gerenciador de arquivos", Bins: []string{"xdg-open"}, Args: func(p string) []string { return []string{p} }},
			{ID: "vscode", Label: "VS Code", Bins: []string{"code", "codium", "code-insiders"}, Args: func(p string) []string { return []string{p} }},
			{ID: "cursor", Label: "Cursor", Bins: []string{"cursor"}, Args: func(p string) []string { return []string{p} }},
			{ID: "zed", Label: "Zed", Bins: []string{"zed"}, Args: func(p string) []string { return []string{p} }},
			{ID: "sublime", Label: "Sublime Text", Bins: []string{"subl"}, Args: func(p string) []string { return []string{p} }},
			{ID: "vscodium", Label: "VSCodium", Bins: []string{"codium"}, Args: func(p string) []string { return []string{p} }},
			{ID: "terminal", Label: "Terminal", Bins: []string{"gnome-terminal", "konsole", "kitty", "alacritty", "xterm"}, Args: func(p string) []string { return []string{"--working-directory", p} }},
		}
	}
}

// resolveOpenWith encontra o binário de um app do catálogo pelo ID.
func resolveOpenWith(id string) (openWithCandidate, string, error) {
	for _, c := range openWithCatalog() {
		if c.ID != id {
			continue
		}
		for _, name := range c.Bins {
			if p, err := exec.LookPath(name); err == nil {
				return c, p, nil
			}
		}
		return c, "", exec.ErrNotFound
	}
	return openWithCandidate{}, "", errors.New("aplicativo desconhecido")
}

// GET /api/open-with — lista os aplicativos instalados disponíveis para abrir caminhos.
func (s *Server) handleListOpenWith(w http.ResponseWriter, r *http.Request) {
	apps := make([]openWithApp, 0, 8)
	seen := make(map[string]bool)
	for _, c := range openWithCatalog() {
		if seen[c.ID] {
			continue
		}
		if _, bin, err := resolveOpenWith(c.ID); err == nil && bin != "" {
			seen[c.ID] = true
			apps = append(apps, openWithApp{ID: c.ID, Label: c.Label})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"apps": apps})
}

// GET /api/conversations/{id}/goal — lê o objetivo durável da conversa.
func (s *Server) handleGetGoal(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}
	id := r.PathValue("id")
	goal, err := s.store.GetConversationGoal(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"goal": goal})
}

// POST /api/conversations/{id}/goal {goal} — define ou limpa o objetivo da conversa.
func (s *Server) handleSetGoal(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}
	id := r.PathValue("id")
	var req struct {
		Goal string `json:"goal"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	goal := strings.TrimSpace(req.Goal)
	if len([]rune(goal)) > 2000 {
		http.Error(w, "objetivo muito longo (máx. 2000 caracteres)", http.StatusBadRequest)
		return
	}
	if err := s.store.SetConversationGoal(id, goal); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// Mantém as janelas abertas sincronizadas.
	s.BroadcastEvent(map[string]interface{}{
		"type":           "goal_updated",
		"conversationId": id,
		"goal":           goal,
	})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "goal": goal})
}
func (s *Server) handleOpenWith(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
		App  string `json:"app"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Path) == "" || strings.TrimSpace(req.App) == "" {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	// Valida o caminho (arquivo ou diretório) sem restringir à allowlist:
	// o destino é aberto em um app externo escolhido pelo usuário.
	clean := strings.TrimSpace(req.Path)
	if _, err := s.ResolveRevealPath(clean); err != nil {
		if resolved, oerr := s.ResolveOpenablePath(clean); oerr == nil {
			clean = resolved
		} else {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	app, bin, err := resolveOpenWith(strings.TrimSpace(req.App))
	if err != nil {
		http.Error(w, "aplicativo não instalado: "+req.App, http.StatusServiceUnavailable)
		return
	}

	args := []string{clean}
	if app.Args != nil {
		args = app.Args(clean)
	}
	cmd := exec.Command(bin, args...)
	sysproc.HideConsole(cmd)
	if err := cmd.Start(); err != nil {
		http.Error(w, "falha ao abrir: "+err.Error(), http.StatusInternalServerError)
		return
	}
	go func() { _ = cmd.Wait() }()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}
