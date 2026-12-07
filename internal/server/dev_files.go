package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"geminidesktop-go/internal/sysproc"
)

// changedFile descreve um arquivo alterado no workspace.
type changedFile struct {
	Path   string `json:"path"`   // caminho relativo ao workspace
	Status string `json:"status"` // M, A, D, R, ??, etc.
}

// GET /api/dev/changed-files?cwd=...
//
// Lista arquivos modificados (git status) do workspace. Com git disponível e
// repositório inicializado, usa `git status --porcelain`; caso contrário,
// retorna lista vazia com available=false (a UI mostra o motivo).
func (s *Server) handleDevChangedFiles(w http.ResponseWriter, r *http.Request) {
	if !s.IsDeveloperMode() {
		http.Error(w, "recurso disponível apenas com Modo Desenvolvedor ativo", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")

	cwd := strings.TrimSpace(r.URL.Query().Get("cwd"))
	if cwd == "" {
		cwd = s.defaultCWD
	}
	dir, err := s.ResolveAllowedPath(cwd, true)
	if err != nil {
		http.Error(w, "diretório do workspace não autorizado: "+err.Error(), http.StatusForbidden)
		return
	}

	if _, err := exec.LookPath("git"); err != nil {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"files":     []changedFile{},
			"available": false,
			"reason":    "git não encontrado no PATH",
		})
		return
	}

	if !isGitRepo(dir) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"files":     []changedFile{},
			"available": false,
			"reason":    "o diretório não é um repositório git",
		})
		return
	}

	out, err := runGit(dir, "status", "--porcelain")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"files":     parseGitStatus(out),
		"available": true,
	})
}

// GET /api/dev/file-diff?cwd=...&path=...
//
// Devolve o diff completo (conteúdo antigo vs novo) de um arquivo do workspace,
// comparando o índice/HEAD com a versão atual em disco.
func (s *Server) handleDevFileDiff(w http.ResponseWriter, r *http.Request) {
	if !s.IsDeveloperMode() {
		http.Error(w, "recurso disponível apenas com Modo Desenvolvedor ativo", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")

	cwd := strings.TrimSpace(r.URL.Query().Get("cwd"))
	if cwd == "" {
		cwd = s.defaultCWD
	}
	if _, err := s.ResolveAllowedPath(cwd, true); err != nil {
		http.Error(w, "diretório do workspace não autorizado: "+err.Error(), http.StatusForbidden)
		return
	}

	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	if rel == "" {
		http.Error(w, "parâmetro path é obrigatório", http.StatusBadRequest)
		return
	}
	// Rejeita caminhos fora do workspace (ex.: ../) e absolutos.
	if filepath.IsAbs(rel) || strings.Contains(rel, "..") {
		http.Error(w, "path inválido", http.StatusBadRequest)
		return
	}

	// "Novo" é sempre a árvore de trabalho: as mudanças do agente/usuário
	// costumam ficar não-staged, e comparar HEAD com o ÍNDICE devolvia o mesmo
	// conteúdo (diff vazio) mesmo com o arquivo alterado.
	newContent, err := runGit(cwd, "show", ":"+rel) // fallback: versão do índice
	if worktree, rerr := os.ReadFile(filepath.Join(cwd, rel)); rerr == nil {
		newContent = string(worktree)
		err = nil
	}
	if err != nil {
		newContent = readWorkspaceFile(cwd, rel)
	}

	oldContent, _ := runGit(cwd, "show", "HEAD:"+rel)
	// Arquivo novo (não existe no HEAD) ou renomeado: tenta o primeiro pai/ÍNDICE.
	if strings.TrimSpace(oldContent) == "" && strings.TrimSpace(newContent) != "" {
		if staged, serr := runGit(cwd, "show", ":"+rel); serr == nil && staged != newContent {
			oldContent = staged
		}
	}

	// Arquivos muito grandes ou binários não têm diff útil e travariam a UI.
	const maxDiffBytes = 512 * 1024
	truncated := false
	if len(oldContent) > maxDiffBytes {
		oldContent = oldContent[:maxDiffBytes]
		truncated = true
	}
	if len(newContent) > maxDiffBytes {
		newContent = newContent[:maxDiffBytes]
		truncated = true
	}
	if strings.ContainsRune(oldContent, 0) || strings.ContainsRune(newContent, 0) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"path":    rel,
			"oldText": "",
			"newText": "",
			"binary":  true,
		})
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"path":      rel,
		"oldText":   oldContent,
		"newText":   newContent,
		"truncated": truncated,
	})
}

// POST /api/dev/open-in-editor {path}
//
// Abre um arquivo ou pasta no VS Code (comando `code`). Somente em modo dev e
// com o caminho dentro de um workspace autorizado. Se o VS Code não estiver no
// PATH, devolve 503 com instrução para o usuário.
func (s *Server) handleDevOpenInEditor(w http.ResponseWriter, r *http.Request) {
	if !s.IsDeveloperMode() {
		http.Error(w, "recurso disponível apenas com Modo Desenvolvedor ativo", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")

	var req struct {
		Path string `json:"path"`
		CWD  string `json:"cwd"`
		App  string `json:"app"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Path) == "" {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	// Aceita caminho absoluto ou relativo ao workspace (cwd). O arquivo aberto
	// veio da lista de mudanças do Git, então pode não estar na allowlist de
	// artefatos — validamos a existência e que o cwd é um workspace autorizado.
	target := strings.TrimSpace(req.Path)
	if !filepath.IsAbs(target) {
		cwd := strings.TrimSpace(req.CWD)
		if cwd == "" {
			cwd = s.defaultCWD
		}
		dir, derr := s.ResolveAllowedPath(cwd, true)
		if derr != nil {
			http.Error(w, "workspace não autorizado: "+derr.Error(), http.StatusForbidden)
			return
		}
		target = filepath.Join(dir, target)
	}
	if _, statErr := os.Stat(target); statErr != nil {
		http.Error(w, "caminho não encontrado", http.StatusNotFound)
		return
	}
	clean := filepath.Clean(target)

	// App específico opcional (ex.: "vscode", "cursor", "zed", "filemanager").
	if appID := strings.TrimSpace(req.App); appID != "" {
		app, bin, aerr := resolveOpenWith(appID)
		if aerr != nil {
			http.Error(w, "aplicativo não instalado: "+appID, http.StatusServiceUnavailable)
			return
		}
		args := []string{clean}
		if app.Args != nil {
			args = app.Args(clean)
		}
		cmd := exec.Command(bin, args...)
		sysproc.HideConsole(cmd)
		if err := cmd.Start(); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		go func() { _ = cmd.Wait() }()
		_ = json.NewEncoder(w).Encode(map[string]string{"ok": "true", "path": clean})
		return
	}

	codeBin, err := findEditorCommand()
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "VS Code não encontrado. Instale e habilite o comando 'code' no PATH (VS Code → Ctrl+Shift+P → \"Shell Command: Install 'code' command in PATH\").",
		})
		return
	}

	cmd := exec.Command(codeBin, clean)
	sysproc.HideConsole(cmd)
	if err := cmd.Start(); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	// Não esperamos o VS Code terminar; libera o processo em background.
	go func() { _ = cmd.Wait() }()

	_ = json.NewEncoder(w).Encode(map[string]string{"ok": "true", "path": clean})
}

// findEditorCommand localiza o executável do VS Code no PATH, cobrindo o
// `code.cmd` do Windows e variações comuns.
func findEditorCommand() (string, error) {
	candidates := []string{"code", "code.cmd", "code-insiders", "codium"}
	for _, name := range candidates {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", exec.ErrNotFound
}

func isGitRepo(dir string) bool {
	out, err := runGit(dir, "rev-parse", "--is-inside-work-tree")
	return err == nil && strings.TrimSpace(out) == "true"
}

// readWorkspaceFile lê o conteúdo atual do arquivo no workspace (fallback
// quando a versão no índice não está disponível).
func readWorkspaceFile(dir, rel string) string {
	data, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		return ""
	}
	return string(data)
}

// runGit executa um comando git no diretório e devolve stdout.
func runGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	sysproc.HideConsole(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return stdout.String(), nil
}

// parseGitStatus converte a saída de `git status --porcelain` em changedFile.
// Trata renomeações ("R  antigo -> novo") usando o caminho novo.
func parseGitStatus(out string) []changedFile {
	files := make([]changedFile, 0)
	for _, line := range strings.Split(out, "\n") {
		if len(line) < 4 {
			continue
		}
		status := strings.TrimSpace(line[:2])
		if status == "!!" {
			continue // arquivo ignorado (só aparece com --ignored)
		}
		path := strings.TrimSpace(line[3:])
		if i := strings.Index(path, " -> "); i >= 0 {
			path = strings.TrimSpace(path[i+4:])
		}
		path = strings.Trim(path, `"`)
		files = append(files, changedFile{Path: path, Status: status})
	}
	return files
}
