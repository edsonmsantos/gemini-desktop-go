package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"geminidesktop-go/internal/store"
)

func TestValidateArtifactPath_WorkspacePermitido(t *testing.T) {
	wsDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := store.NewStore(dbPath)
	if err != nil {
		t.Fatalf("erro ao criar store: %v", err)
	}
	defer st.Close()

	if err := st.TouchWorkspace(wsDir); err != nil {
		t.Fatalf("erro ao registrar workspace: %v", err)
	}

	subDir := filepath.Join(wsDir, "sub")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatalf("erro ao criar sub: %v", err)
	}
	validFile := filepath.Join(subDir, "arquivo.md")
	if err := os.WriteFile(validFile, []byte("# Teste"), 0644); err != nil {
		t.Fatalf("erro ao criar arquivo: %v", err)
	}

	srv := &Server{
		store: st,
	}

	// (a) ValidateArtifactPath deve aceitar arquivo dentro do workspace registrado no store
	resolved, err := srv.ValidateArtifactPath(validFile)
	if err != nil {
		t.Fatalf("esperava aceitar arquivo dentro do workspace registrado, obteve erro: %v", err)
	}
	realValidFile, _ := filepath.EvalSymlinks(validFile)
	if resolved != realValidFile {
		t.Fatalf("esperava caminho canônico %s, obteve %s", realValidFile, resolved)
	}

	// (b) Continua rejeitando /etc/passwd e arquivos fora dos workspaces autorizados
	if _, err := srv.ValidateArtifactPath("/etc/passwd"); err == nil {
		t.Fatal("esperava erro para /etc/passwd, mas foi aceito")
	}

	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	_ = os.WriteFile(outsideFile, []byte("segredo"), 0644)
	if _, err := srv.ValidateArtifactPath(outsideFile); err == nil {
		t.Fatal("esperava erro para arquivo fora do workspace, mas foi aceito")
	}

	// Symlink dentro do workspace apontando para fora deve ser rejeitado
	symlinkPath := filepath.Join(wsDir, "symlink-outside.txt")
	_ = os.Symlink(outsideFile, symlinkPath)
	if _, err := srv.ValidateArtifactPath(symlinkPath); err == nil {
		t.Fatal("esperava erro para symlink apontando para fora da allowlist, mas foi aceito")
	}
}

func TestHandleRevealArtifact(t *testing.T) {
	wsDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := store.NewStore(dbPath)
	if err != nil {
		t.Fatalf("erro ao criar store: %v", err)
	}
	defer st.Close()

	if err := st.TouchWorkspace(wsDir); err != nil {
		t.Fatalf("erro ao registrar workspace: %v", err)
	}

	subDir := filepath.Join(wsDir, "relatorios")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatalf("erro ao criar sub: %v", err)
	}
	targetFile := filepath.Join(subDir, "dados.csv")
	if err := os.WriteFile(targetFile, []byte("a,b,c"), 0644); err != nil {
		t.Fatalf("erro ao criar arquivo: %v", err)
	}

	srv := &Server{
		store: st,
		mux:   http.NewServeMux(),
	}
	srv.setupRoutes()

	var openedPath string
	srv.SetPathOpener(func(p string) error {
		openedPath = p
		return nil
	})

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Body inválido -> 400
	resp, err := ts.Client().Post(ts.URL+"/api/artifacts/reveal", "application/json", strings.NewReader(`invalid json`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("esperava 400 para body inválido, obteve %d", resp.StatusCode)
	}

	// 2. Path de arquivo fora dos diretórios de trabalho -> 200 e abre a pasta pai
	//    (reveal aceita qualquer diretório local; não há execução de arquivos)
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "ncdu_root.json")
	if err := os.WriteFile(outsideFile, []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	bodyOutside, _ := json.Marshal(map[string]string{"path": outsideFile})
	resp, err = ts.Client().Post(ts.URL+"/api/artifacts/reveal", "application/json", bytes.NewReader(bodyOutside))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200 para path fora dos workspaces, obteve %d", resp.StatusCode)
	}
	realOutsideDir, _ := filepath.EvalSymlinks(outsideDir)
	if openedPath != realOutsideDir {
		t.Fatalf("esperava opener ter recebido %s, obteve %s", realOutsideDir, openedPath)
	}

	// 2b. Caminho inexistente -> 404
	bodyMissing, _ := json.Marshal(map[string]string{"path": filepath.Join(outsideDir, "nao-existe", "x.txt")})
	resp, err = ts.Client().Post(ts.URL+"/api/artifacts/reveal", "application/json", bytes.NewReader(bodyMissing))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("esperava 404 para caminho inexistente, obteve %d", resp.StatusCode)
	}

	// 3. Path de arquivo válido -> 200 e abre a pasta pai
	bodyFile, _ := json.Marshal(map[string]string{"path": targetFile})
	resp, err = ts.Client().Post(ts.URL+"/api/artifacts/reveal", "application/json", bytes.NewReader(bodyFile))
	if err != nil {
		t.Fatal(err)
	}
	var resFile map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&resFile)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200 para arquivo válido, obteve %d", resp.StatusCode)
	}
	realSubDir, _ := filepath.EvalSymlinks(subDir)
	if openedPath != realSubDir {
		t.Fatalf("esperava opener ter recebido pasta pai %s, obteve %s", realSubDir, openedPath)
	}
	if resFile["status"] != "ok" || resFile["dir"] != realSubDir {
		t.Fatalf("resposta json inesperada: %+v", resFile)
	}

	// 4. Path de diretório válido -> 200 e abre o próprio diretório
	bodyDir, _ := json.Marshal(map[string]string{"path": subDir})
	resp, err = ts.Client().Post(ts.URL+"/api/artifacts/reveal", "application/json", bytes.NewReader(bodyDir))
	if err != nil {
		t.Fatal(err)
	}
	var resDir map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&resDir)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200 para diretório válido, obteve %d", resp.StatusCode)
	}
	if openedPath != realSubDir {
		t.Fatalf("esperava opener ter recebido o próprio diretório %s, obteve %s", realSubDir, openedPath)
	}

	// 5. Path de arquivo na raiz do workspace -> 200 e abre a raiz do workspace
	rootFile := filepath.Join(wsDir, "root.csv")
	if err := os.WriteFile(rootFile, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	bodyRoot, _ := json.Marshal(map[string]string{"path": rootFile})
	resp, err = ts.Client().Post(ts.URL+"/api/artifacts/reveal", "application/json", bytes.NewReader(bodyRoot))
	if err != nil {
		t.Fatal(err)
	}
	var resRoot map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&resRoot)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200 para arquivo na raiz do workspace, obteve %d", resp.StatusCode)
	}
	realWsDir, _ := filepath.EvalSymlinks(wsDir)
	if openedPath != realWsDir {
		t.Fatalf("esperava opener ter recebido a raiz do workspace %s, obteve %s", realWsDir, openedPath)
	}
}

func TestFileContent_WorkspacePermitido(t *testing.T) {
	wsDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := store.NewStore(dbPath)
	if err != nil {
		t.Fatalf("erro ao criar store: %v", err)
	}
	defer st.Close()

	if err := st.TouchWorkspace(wsDir); err != nil {
		t.Fatalf("erro ao registrar workspace: %v", err)
	}

	targetFile := filepath.Join(wsDir, "relatorio.md")
	if err := os.WriteFile(targetFile, []byte("# Relatório Confidencial"), 0644); err != nil {
		t.Fatalf("erro ao criar arquivo: %v", err)
	}

	srv := &Server{
		store: st,
		mux:   http.NewServeMux(),
	}
	srv.setupRoutes()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	body, _ := json.Marshal(map[string]string{"path": targetFile})
	resp, err := ts.Client().Post(ts.URL+"/api/files/content", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200 para /api/files/content dentro de workspace registrado, obteve %d", resp.StatusCode)
	}
}

func TestHandleRevealArtifact_ConversationCWD(t *testing.T) {
	// Garante que o CWD de uma conversa persistida no banco é automaticamente permitido no reveal
	convDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := store.NewStore(dbPath)
	if err != nil {
		t.Fatalf("erro ao criar store: %v", err)
	}
	defer st.Close()

	conv := &store.Conversation{
		ID:           "test-conv-cwd-1",
		Title:        "Conversa de Teste",
		CWD:          convDir,
		ACPSessionID: "sess-1",
	}
	if err := st.CreateConversation(conv); err != nil {
		t.Fatalf("falha ao criar conversa: %v", err)
	}

	srv := &Server{
		store: st,
		mux:   http.NewServeMux(),
	}
	srv.setupRoutes()

	var openedPath string
	srv.SetPathOpener(func(p string) error {
		openedPath = p
		return nil
	})

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Reveal no CWD da conversa diretamente (sem ter chamado TouchWorkspace)
	bodyCwd, _ := json.Marshal(map[string]string{"path": convDir})
	resp, err := ts.Client().Post(ts.URL+"/api/artifacts/reveal", "application/json", bytes.NewReader(bodyCwd))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200 para CWD da conversa, obteve %d", resp.StatusCode)
	}
	realConvDir, _ := filepath.EvalSymlinks(convDir)
	if openedPath != realConvDir {
		t.Fatalf("esperava opener %s, obteve %s", realConvDir, openedPath)
	}

	// 2. Reveal em arquivo não existente cujo diretório pai existe
	nonExistentFile := filepath.Join(convDir, "gerado_inexistente.html")
	bodyFile, _ := json.Marshal(map[string]string{"path": nonExistentFile})
	resp, err = ts.Client().Post(ts.URL+"/api/artifacts/reveal", "application/json", bytes.NewReader(bodyFile))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200 para arquivo inexistente com pasta pai existente, obteve %d", resp.StatusCode)
	}
	if openedPath != realConvDir {
		t.Fatalf("esperava pasta pai %s, obteve %s", realConvDir, openedPath)
	}
}
