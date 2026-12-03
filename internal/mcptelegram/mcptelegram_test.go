package mcptelegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPTelegram_SendMediaAndStatusTools(t *testing.T) {
	tmp := t.TempDir()
	img := filepath.Join(tmp, "plot.png")
	if err := os.WriteFile(img, []byte("png"), 0600); err != nil {
		t.Fatalf("erro criando arquivo: %v", err)
	}

	var gotToken string
	var gotPayload map[string]any
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("X-Gemini-Token")
		switch r.URL.Path {
		case "/api/telegram/send-media":
			_ = json.NewDecoder(r.Body).Decode(&gotPayload)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":       true,
				"sentAs":   "photo",
				"filePath": gotPayload["filePath"],
				"chatIds":  []int64{12345},
			})
		case "/api/telegram/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"enabled": true, "connected": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer apiSrv.Close()

	t.Setenv("GEMINIDESKTOP_URL", apiSrv.URL)
	t.Setenv("GEMINIDESKTOP_TOKEN", "mcp-secret-token")

	ctx := context.Background()
	t1, t2 := mcp.NewInMemoryTransports()
	srv := NewServer("test")
	ss, err := srv.Connect(ctx, t1, nil)
	if err != nil {
		t.Fatalf("srv.Connect falhou: %v", err)
	}
	defer ss.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0"}, nil)
	cs, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatalf("client.Connect falhou: %v", err)
	}
	defer cs.Close()

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{
		Name: "telegram_send_media",
		Arguments: map[string]any{
			"file_path":  img,
			"caption":    "Gráfico gerado",
			"media_type": "photo",
		},
	})
	if err != nil {
		t.Fatalf("CallTool falhou: %v", err)
	}
	if res.IsError {
		t.Fatalf("CallTool retornou erro: %+v", res.Content)
	}
	if gotToken != "mcp-secret-token" {
		t.Fatalf("esperava X-Gemini-Token=mcp-secret-token, obteve %q", gotToken)
	}
	if gotPayload["filePath"] != img || gotPayload["caption"] != "Gráfico gerado" {
		t.Fatalf("payload inesperado enviado à API local: %+v", gotPayload)
	}

	stRes, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "telegram_status"})
	if err != nil || stRes.IsError {
		t.Fatalf("telegram_status falhou: %v (%+v)", err, stRes)
	}
}
