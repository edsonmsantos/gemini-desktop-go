package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"geminidesktop-go/internal/store"
)

// Artifact representa um arquivo (ou diretório) criado/modificado pelo agente na conversa
type Artifact struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`        // unix millis
	IsDir    bool   `json:"isDir,omitempty"` // true quando o artefato é um diretório
}

// Diretórios ignorados na varredura de artefatos (pesados/irrelevantes)
var artifactSkipDirs = map[string]bool{
	".git": true, "node_modules": true, "__pycache__": true,
	".venv": true, "venv": true, "vendor": true, "dist": true,
	"build": true, "target": true, ".cache": true, "venv310": true,
}

// Extensões de scripts auxiliares de processamento: não são entregáveis do
// usuário e por isso ficam fora da lista de artefatos (.py/.js seguem listados)
var artifactScriptExts = map[string]bool{
	".sh": true, ".bash": true, ".zsh": true, ".bat": true,
	".cmd": true, ".ps1": true, ".fish": true,
}

// isArtifactScript indica se o path tem extensão de script auxiliar
func isArtifactScript(path string) bool {
	return artifactScriptExts[strings.ToLower(filepath.Ext(path))]
}

const (
	artifactMaxDepth = 4
	artifactMaxFiles = 200
)

var (
	mdFileLinkRe = regexp.MustCompile(`\[([^\]]*)\]\((file:///[^)\s]+|/[^)\s]+|[^)\s:]+\.[a-zA-Z0-9_.-]{1,15})\)`)
	bareFileRe   = regexp.MustCompile(`file:///[^\s<>"')\]]+`)
	absPathRe    = regexp.MustCompile(`/(?:home|tmp|Users|var)/[^\s<>"')\]:]+\.[a-zA-Z0-9_.-]{1,15}`)
	// Caminhos absolutos terminando em "/" (diretórios). A barra final evita
	// casar palavras comuns; crase é excluída para funcionar em code spans.
	absDirRe   = regexp.MustCompile("/(?:home|tmp|Users|var)/[^\\s<>\"')\\]`]+")
	toolPathRe = regexp.MustCompile(`(?:File|path|out_path|output)\s*[:=]?\s*['"]?([a-zA-Z0-9_./-]+\.[a-zA-Z0-9_.-]{1,15})['"]?`)
)

func cleanCandidatePath(raw, cwd, home string) string {
	target := strings.TrimSpace(raw)
	if strings.HasPrefix(target, "file://") {
		if unescaped, err := url.PathUnescape(strings.TrimPrefix(target, "file://")); err == nil {
			target = unescaped
		} else {
			target = strings.TrimPrefix(target, "file://")
		}
	}
	target = strings.TrimRight(target, ".,;:\")]}")
	if target == "" {
		return ""
	}

	if filepath.IsAbs(target) {
		return filepath.Clean(target)
	}

	// Relativo: tenta resolver com cwd primeiro
	if cwd != "" {
		cand := filepath.Join(cwd, target)
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			return filepath.Clean(cand)
		}
	}

	// Se começar com Downloads/, Documents/, etc., tenta relativo à home do usuário
	if home != "" {
		cand := filepath.Join(home, target)
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			return filepath.Clean(cand)
		}
	}

	if cwd != "" {
		return filepath.Clean(filepath.Join(cwd, target))
	}
	return ""
}

func extractArtifactsFromMessages(messages []*store.Message, cwd string) []Artifact {
	home, _ := os.UserHomeDir()
	seen := make(map[string]bool)
	var out []Artifact

	checkAndAdd := func(raw string) {
		p := cleanCandidatePath(raw, cwd, home)
		if p == "" || seen[p] {
			return
		}
		fi, err := os.Stat(p)
		if err != nil {
			return
		}
		isDir := fi.IsDir()
		// Scripts auxiliares de processamento não entram na lista
		if !isDir && isArtifactScript(p) {
			return
		}
		var size int64
		if !isDir {
			size = fi.Size()
		}
		seen[p] = true
		out = append(out, Artifact{
			Path:     p,
			Name:     filepath.Base(p),
			Size:     size,
			Modified: fi.ModTime().UnixMilli(),
			IsDir:    isDir,
		})
	}

	for _, msg := range messages {
		if msg == nil {
			continue
		}
		text := msg.Content + "\n" + msg.Meta

		for _, m := range mdFileLinkRe.FindAllStringSubmatch(text, -1) {
			if len(m) > 2 {
				checkAndAdd(m[2])
			}
		}
		for _, m := range bareFileRe.FindAllString(text, -1) {
			checkAndAdd(m)
		}
		for _, m := range absPathRe.FindAllString(text, -1) {
			checkAndAdd(m)
		}
		// Diretórios referenciados com barra final (ex.: .../command-code-goat/)
		for _, m := range absDirRe.FindAllString(text, -1) {
			checkAndAdd(m)
		}
		for _, m := range toolPathRe.FindAllStringSubmatch(text, -1) {
			if len(m) > 1 {
				checkAndAdd(m[1])
			}
		}
	}

	return out
}

// listConversationArtifactsRaw retorna artefatos gerados/modificados da conversa.
func (s *Server) listConversationArtifactsRaw(id string) ([]Artifact, int, error) {
	conv, err := s.store.GetConversation(id)
	if err != nil {
		return nil, 0, err
	}

	artifactsMap := make(map[string]Artifact)

	// 1. Extrai arquivos gerados/referenciados nas mensagens e tool calls da conversa
	if msgs, err := s.store.GetMessages(id); err == nil {
		fromMsgs := extractArtifactsFromMessages(msgs, conv.CWD)
		for _, a := range fromMsgs {
			artifactsMap[a.Path] = a
		}
	}

	// 2. Varre o diretório do workspace da conversa se for válido
	cwd := strings.TrimSpace(conv.CWD)
	if cwd != "" && filepath.IsAbs(cwd) {
		if st, err := os.Stat(cwd); err == nil && st.IsDir() {
			baseline := time.UnixMilli(conv.CreatedAt)
			// Se o CWD for temporário exclusivo da conversa, aceita todos os arquivos não vazios
			if strings.HasPrefix(cwd, s.getTempWorkspacesDir()) {
				baseline = time.Time{}
			}
			fromWalk := walkArtifacts(cwd, cwd, 0, baseline)
			for _, a := range fromWalk {
				if _, exists := artifactsMap[a.Path]; !exists {
					artifactsMap[a.Path] = a
				}
			}
		}
	}

	artifacts := make([]Artifact, 0, len(artifactsMap))
	for _, a := range artifactsMap {
		artifacts = append(artifacts, a)
	}

	sort.Slice(artifacts, func(i, j int) bool {
		return artifacts[i].Modified > artifacts[j].Modified
	})
	total := len(artifacts)
	if total > artifactMaxFiles {
		artifacts = artifacts[:artifactMaxFiles]
	}
	return artifacts, total, nil
}

// GET /api/conversations/{id}/artifacts — lista arquivos criados/modificados
// no workspace da conversa ou gerados nas mensagens/tool_calls, ordenados por modificação desc.
func (s *Server) handleArtifacts(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}
	id := r.PathValue("id")
	artifacts, total, err := s.listConversationArtifactsRaw(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"artifacts": artifacts, "total": total})
}

// walkArtifacts varre dir recursivamente coletando arquivos modificados após baseline
func walkArtifacts(root, dir string, depth int, baseline time.Time) []Artifact {
	if depth > artifactMaxDepth || len(dir) > 500 {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Artifact
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || artifactSkipDirs[name] {
			continue
		}
		full := filepath.Join(dir, name)
		if e.IsDir() {
			out = append(out, walkArtifacts(root, full, depth+1, baseline)...)
			if len(out) > artifactMaxFiles*4 {
				break
			}
			continue
		}
		info, err := e.Info()
		if err != nil || (!baseline.IsZero() && info.ModTime().Before(baseline)) {
			continue
		}
		// Scripts auxiliares de processamento não entram na lista
		if isArtifactScript(full) {
			continue
		}
		rel, err := filepath.Rel(root, full)
		if err != nil {
			rel = name
		}
		out = append(out, Artifact{
			Path:     full,
			Name:     rel,
			Size:     info.Size(),
			Modified: info.ModTime().UnixMilli(),
		})
	}
	return out
}
