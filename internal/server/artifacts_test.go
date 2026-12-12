package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"geminidesktop-go/internal/store"
)

func TestHandleArtifacts_ListaCriadosPosConversa(t *testing.T) {
	cwd := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "art.db")
	st, err := store.NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Arquivo PRÉ-existente (input do usuário): não deve aparecer
	os.WriteFile(filepath.Join(cwd, "input.txt"), []byte("entrada"), 0644)
	time.Sleep(20 * time.Millisecond)

	conv := &store.Conversation{
		ID: "conv-art", Title: "Art", Agent: "agy", ModelID: "m",
		CWD: cwd, ACPSessionID: "s", CreatedAt: time.Now().UnixMilli(), UpdatedAt: time.Now().UnixMilli(),
	}
	if err := st.CreateConversation(conv); err != nil {
		t.Fatal(err)
	}

	// Agente "cria" arquivos: raiz, subdiretório e oculto (deve ignorar)
	time.Sleep(20 * time.Millisecond)
	os.WriteFile(filepath.Join(cwd, "relatorio.pdf"), []byte("pdf"), 0644)
	os.MkdirAll(filepath.Join(cwd, "saida"), 0755)
	os.WriteFile(filepath.Join(cwd, "saida", "dados.json"), []byte("{}"), 0644)
	os.WriteFile(filepath.Join(cwd, ".oculto"), []byte("x"), 0644)
	os.MkdirAll(filepath.Join(cwd, "node_modules", "x"), 0755)
	os.WriteFile(filepath.Join(cwd, "node_modules", "x", "lib.js"), []byte("y"), 0644)

	s := &Server{store: st, mux: http.NewServeMux()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/conversations/{id}/artifacts", s.handleArtifacts)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/conversations/conv-art/artifacts")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200, obteve %d", resp.StatusCode)
	}
	var out struct {
		Artifacts []Artifact `json:"artifacts"`
		Total     int        `json:"total"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}

	names := map[string]bool{}
	for _, a := range out.Artifacts {
		names[a.Name] = true
	}
	if !names["relatorio.pdf"] || !names[filepath.Join("saida", "dados.json")] {
		t.Fatalf("artefatos esperados ausentes: %+v", names)
	}
	if names["input.txt"] {
		t.Fatalf("input pré-existente não deveria aparecer: %+v", names)
	}
	if names[".oculto"] || names[filepath.Join("node_modules", "x", "lib.js")] {
		t.Fatalf("oculto/node_modules não deveriam aparecer: %+v", names)
	}
	// Ordenado por modificação desc: o mais recente primeiro
	if len(out.Artifacts) > 1 && out.Artifacts[0].Modified < out.Artifacts[len(out.Artifacts)-1].Modified {
		t.Fatal("lista não está ordenada desc")
	}
}

func TestHandleArtifacts_ConvSemCwd(t *testing.T) {
	st, err := store.NewStore(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	conv := &store.Conversation{
		ID: "conv-sem-cwd", Title: "X", Agent: "agy", ModelID: "m",
		CWD: "", ACPSessionID: "s", CreatedAt: 1, UpdatedAt: 1,
	}
	if err := st.CreateConversation(conv); err != nil {
		t.Fatal(err)
	}
	s := &Server{store: st, mux: http.NewServeMux()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/conversations/{id}/artifacts", s.handleArtifacts)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/api/conversations/conv-sem-cwd/artifacts")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Total int `json:"total"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Total != 0 {
		t.Fatalf("esperava 0 artefatos, obteve %d", out.Total)
	}
}

func TestHandleArtifacts_FromMessages(t *testing.T) {
	st, err := store.NewStore(filepath.Join(t.TempDir(), "art_msg.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	conv := &store.Conversation{
		ID: "conv-msg", Title: "Conv Msg", Agent: "agy", ModelID: "m",
		CWD: t.TempDir(), ACPSessionID: "s", CreatedAt: 1, UpdatedAt: 1,
	}
	if err := st.CreateConversation(conv); err != nil {
		t.Fatal(err)
	}

	// Cria arquivo em local externo
	extDir := t.TempDir()
	extFile := filepath.Join(extDir, "compilado.html")
	if err := os.WriteFile(extFile, []byte("<h1>Compilado</h1>"), 0644); err != nil {
		t.Fatal(err)
	}

	// Mensagem do assistente referenciando o arquivo via file://
	msg := &store.Message{
		ConversationID: "conv-msg",
		Seq:            1,
		Role:           "assistant",
		Content:        "Atualizado o relatório [compilado.html](file://" + extFile + ") com sucesso.",
		CreatedAt:      time.Now().UnixMilli(),
	}
	if err := st.AppendMessage(msg); err != nil {
		t.Fatal(err)
	}

	s := &Server{store: st, mux: http.NewServeMux()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/conversations/{id}/artifacts", s.handleArtifacts)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/conversations/conv-msg/artifacts")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200, obteve %d", resp.StatusCode)
	}

	var out struct {
		Artifacts []Artifact `json:"artifacts"`
		Total     int        `json:"total"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Total != 1 || len(out.Artifacts) != 1 {
		t.Fatalf("esperava 1 artefato detectado a partir das mensagens, obteve %d", out.Total)
	}
	if out.Artifacts[0].Path != extFile {
		t.Fatalf("esperava path %s, obteve %s", extFile, out.Artifacts[0].Path)
	}
	if out.Artifacts[0].Name != "compilado.html" {
		t.Fatalf("esperava nome compilado.html, obteve %s", out.Artifacts[0].Name)
	}
}

// TestWalkArtifacts_IgnoraScriptsAuxiliares valida que scripts auxiliares de
// processamento (.sh, .bash, .ps1, ...) não entram na lista, mas .py/.js sim.
func TestWalkArtifacts_IgnoraScriptsAuxiliares(t *testing.T) {
	dir := t.TempDir()
	arquivos := []string{"helper.sh", "run.py", "out.md", "build.bat", "tool.ps1"}
	for _, n := range arquivos {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	names := map[string]bool{}
	for _, a := range walkArtifacts(dir, dir, 0, time.Time{}) {
		names[a.Name] = true
	}
	if !names["out.md"] || !names["run.py"] {
		t.Fatalf("esperava out.md e run.py na varredura: %+v", names)
	}
	if names["helper.sh"] || names["build.bat"] || names["tool.ps1"] {
		t.Fatalf("scripts auxiliares não deveriam aparecer: %+v", names)
	}
	if len(names) != 2 {
		t.Fatalf("esperava 2 artefatos, obteve %d: %+v", len(names), names)
	}
}

// TestExtractArtifactsFromMessages_IgnoraScriptsAuxiliares valida o mesmo filtro
// aplicado aos caminhos extraídos das mensagens.
func TestExtractArtifactsFromMessages_IgnoraScriptsAuxiliares(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"helper.sh", "run.py"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	msgs := []*store.Message{{
		ConversationID: "conv-scripts", Seq: 1, Role: "assistant",
		Content: "Script " + filepath.Join(dir, "helper.sh") + " e resultado " + filepath.Join(dir, "run.py"),
	}}
	arts := extractArtifactsFromMessages(msgs, dir)
	if len(arts) != 1 {
		t.Fatalf("esperava 1 artefato (run.py), obteve %d: %+v", len(arts), arts)
	}
	if arts[0].Name != "run.py" || arts[0].IsDir {
		t.Fatalf("esperava run.py como arquivo, obteve %+v", arts[0])
	}
}

// TestExtractArtifactsFromMessages_DiretorioComBarraFinal valida que um diretório
// referenciado com barra final nas mensagens é retornado como artefato IsDir.
func TestExtractArtifactsFromMessages_DiretorioComBarraFinal(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "command-code-goat")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}

	msgs := []*store.Message{{
		ConversationID: "conv-dir", Seq: 1, Role: "assistant",
		Content: "Saída gravada em `" + dir + "/` ao final da execução.",
	}}
	arts := extractArtifactsFromMessages(msgs, base)
	if len(arts) != 1 {
		t.Fatalf("esperava 1 artefato (diretório), obteve %d: %+v", len(arts), arts)
	}
	a := arts[0]
	if !a.IsDir {
		t.Fatalf("esperava IsDir=true para %s, obteve %+v", dir, a)
	}
	if a.Path != dir || a.Name != "command-code-goat" {
		t.Fatalf("esperava path %s e nome command-code-goat, obteve %+v", dir, a)
	}
}

// TestHandleArtifacts_DiretorioDasMensagens valida o diretório como artefato
// clicável ponta a ponta (handler GET + campo isDir no JSON).
func TestHandleArtifacts_DiretorioDasMensagens(t *testing.T) {
	st, err := store.NewStore(filepath.Join(t.TempDir(), "art_dir.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// CWD vazio: isola o teste da varredura de workspace
	conv := &store.Conversation{
		ID: "conv-dir-get", Title: "Conv Dir", Agent: "agy", ModelID: "m",
		CWD: "", ACPSessionID: "s", CreatedAt: 1, UpdatedAt: 1,
	}
	if err := st.CreateConversation(conv); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(t.TempDir(), "command-code-goat")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	msg := &store.Message{
		ConversationID: "conv-dir-get",
		Seq:            1,
		Role:           "assistant",
		Content:        "Diretório de artefatos: " + dir + "/ pronto para download.",
		CreatedAt:      time.Now().UnixMilli(),
	}
	if err := st.AppendMessage(msg); err != nil {
		t.Fatal(err)
	}

	s := &Server{store: st, mux: http.NewServeMux()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/conversations/{id}/artifacts", s.handleArtifacts)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/conversations/conv-dir-get/artifacts")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200, obteve %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	var out struct {
		Artifacts []Artifact `json:"artifacts"`
		Total     int        `json:"total"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.Total != 1 || len(out.Artifacts) != 1 {
		t.Fatalf("esperava 1 artefato, obteve total=%d lista=%+v", out.Total, out.Artifacts)
	}
	if !out.Artifacts[0].IsDir {
		t.Fatalf("esperava IsDir=true, obteve %+v", out.Artifacts[0])
	}
	if out.Artifacts[0].Path != dir {
		t.Fatalf("esperava path %s, obteve %s", dir, out.Artifacts[0].Path)
	}
	// o campo isDir precisa aparecer no JSON (frontend usa para tornar clicável)
	if !strings.Contains(string(body), `"isDir":true`) {
		t.Fatalf("JSON sem isDir=true: %s", string(body))
	}
}

// TestOpenURL_RejeitaArquivo valida que /api/open-url rejeita paths locais (P0.3)
func TestOpenURL_RejeitaArquivo(t *testing.T) {
	s := &Server{}
	ts := httptest.NewServer(http.HandlerFunc(s.handleOpenURL))
	defer ts.Close()

	// arquivo inexistente ou caminho local → 400 Bad Request
	resp, _ := http.Post(ts.URL, "application/json", bytes.NewReader([]byte(`{"url":"/tmp/nao-existe-xyz.pdf"}`)))
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("esperava 400 para caminho de arquivo local, obteve %d", resp.StatusCode)
	}

	// diretório → 400 Bad Request
	dir := t.TempDir()
	resp2, _ := http.Post(ts.URL, "application/json", bytes.NewReader([]byte(`{"url":"`+dir+`"}`)))
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusBadRequest {
		t.Fatalf("esperava 400 para diretório, obteve %d", resp2.StatusCode)
	}
}
