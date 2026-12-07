package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"geminidesktop-go/internal/store"
)

// Regressão: o diff de um arquivo alterado deve refletir a ÁRVORE DE TRABALHO.
// Comparar HEAD com o ÍNDICE devolvia o mesmo conteúdo (diff vazio) quando o
// usuário/agente deixa as mudanças não-staged.
func TestDevFileDiff_ComparaWorktree(t *testing.T) {
	repo := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	run("init", "-q")
	run("config", "user.email", "t@t")
	run("config", "user.name", "t")

	file := filepath.Join(repo, "a.txt")
	if err := os.WriteFile(file, []byte("linha1\nlinha2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "a.txt")
	run("commit", "-q", "-m", "init")

	// Mudança NÃO staged: HEAD e índice iguais, worktree diferente.
	if err := os.WriteFile(file, []byte("linha1\nlinha2 alterada\nlinha3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(t.TempDir(), "t.db")
	st, err := store.NewStore(dbPath)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer st.Close()
	if err := st.TouchWorkspace(repo); err != nil {
		t.Fatalf("workspace: %v", err)
	}

	srv := &Server{store: st, mux: http.NewServeMux(), developerMode: true}
	srv.setupRoutes()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	q := url.Values{}
	q.Set("cwd", repo)
	q.Set("path", "a.txt")
	resp, err := ts.Client().Get(ts.URL + "/api/dev/file-diff?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status inesperado: %d", resp.StatusCode)
	}

	var out struct {
		Path    string `json:"path"`
		OldText string `json:"oldText"`
		NewText string `json:"newText"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !strings.Contains(out.OldText, "linha2") || strings.Contains(out.OldText, "alterada") {
		t.Fatalf("oldText deveria ser a versão do HEAD: %q", out.OldText)
	}
	if !strings.Contains(out.NewText, "alterada") {
		t.Fatalf("newText deveria refletir a árvore de trabalho: %q", out.NewText)
	}
}
