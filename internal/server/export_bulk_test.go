package server

import (
	"archive/zip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"geminidesktop-go/internal/store"
)

func TestExportConversationsZip_EndToEnd(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	st, err := store.NewStore(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatalf("store falhou: %v", err)
	}
	defer st.Close()

	_ = st.CreateConversation(&store.Conversation{
		ID:      "conv-alpha-1234",
		Title:   "Análise Inicial",
		Agent:   "acp",
		ModelID: "gemini-2.5-pro",
		CWD:     tmp,
	})
	_ = st.AppendMessage(&store.Message{
		ConversationID: "conv-alpha-1234",
		Role:           "user",
		Content:        "Olá, resuma o projeto.",
	})
	_ = st.AppendMessage(&store.Message{
		ConversationID: "conv-alpha-1234",
		Role:           "assistant",
		Content:        "Resumo concluído com sucesso.",
	})

	_ = st.CreateConversation(&store.Conversation{
		ID:    "conv-beta-5678",
		Title: "Segunda Sessão",
		Agent: "acp",
		CWD:   tmp,
	})
	_ = st.AppendMessage(&store.Message{
		ConversationID: "conv-beta-5678",
		Role:           "user",
		Content:        "Teste 2",
	})

	srv := NewServerV2(nil, tmp, nil, st)
	srv.SetSessionToken("tok-export")

	req := httptest.NewRequest(http.MethodPost, "/api/export/conversations", nil)
	req.Header.Set("X-Gemini-Token", "tok-export")
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("esperava 200 em /api/export/conversations, obteve %d (%s)", rr.Code, rr.Body.String())
	}

	var resp struct {
		Path        string `json:"path"`
		DisplayPath string `json:"displayPath"`
		Count       int    `json:"count"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
	if resp.Count != 2 {
		t.Fatalf("esperava 2 conversas exportadas, obteve %d", resp.Count)
	}
	if _, err := os.Stat(resp.Path); err != nil {
		t.Fatalf("arquivo ZIP não encontrado em %s: %v", resp.Path, err)
	}

	zr, err := zip.OpenReader(resp.Path)
	if err != nil {
		t.Fatalf("falha ao abrir ZIP gerado: %v", err)
	}
	defer zr.Close()

	var names []string
	var mdCombined string
	for _, f := range zr.File {
		names = append(names, f.Name)
		if strings.HasSuffix(f.Name, ".md") {
			rc, err := f.Open()
			if err == nil {
				b, _ := io.ReadAll(rc)
				_ = rc.Close()
				mdCombined += string(b) + "\n"
			}
		}
	}

	joined := strings.Join(names, "|")
	if !strings.Contains(joined, "index.json") || !strings.Contains(joined, ".md") || !strings.Contains(joined, ".json") {
		t.Fatalf("ZIP incompleto, entradas=%v", names)
	}
	if !strings.Contains(mdCombined, "Resumo concluído com sucesso.") || !strings.Contains(mdCombined, "Teste 2") {
		t.Fatalf("conteúdo esperado ausente nos arquivos Markdown do ZIP: %s", mdCombined)
	}
}
