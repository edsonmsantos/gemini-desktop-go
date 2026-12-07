package mcp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"geminidesktop-go/internal/mcp"
	"geminidesktop-go/internal/tools"
)

func TestSharedConfigRoundTripAndMergeFromAgy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	cfg, err := mcp.LoadSharedConfig(path)
	if err != nil {
		t.Fatalf("LoadSharedConfig: %v", err)
	}

	agyList := []mcp.Server{
		{Name: "blender", Type: "stdio", Status: "enabled", Command: "/usr/bin/blender-mcp --flag"},
		{Name: "remote", Type: "http", Status: "disabled", Command: "https://example.com/mcp"},
	}
	if !mcp.MergeFromAgyServers(cfg, agyList) {
		t.Fatal("esperava alteração ao importar servidores do agy")
	}

	mcp.UpsertBuiltinServers(cfg, "/usr/bin/geminidesktop-go", []struct{ Name, Subcommand string }{
		{Name: "browser-bridge", Subcommand: "mcp-bridge"},
	})

	if err := mcp.SaveSharedConfig(path, cfg); err != nil {
		t.Fatalf("SaveSharedConfig: %v", err)
	}

	loaded, err := mcp.LoadSharedConfig(path)
	if err != nil {
		t.Fatalf("LoadSharedConfig reload: %v", err)
	}
	if len(loaded.Servers) != 3 {
		t.Fatalf("esperava 3 servidores compartilhados, obteve %d", len(loaded.Servers))
	}

	specs := mcp.ToACPSpecs(loaded)
	if len(specs) != 2 { // blender (enabled) + browser-bridge (enabled); remote is disabled
		t.Fatalf("esperava 2 specs habilitados para ACP, obteve %d", len(specs))
	}
}

func TestNativeManager_HTTPStreamableSSE(t *testing.T) {
	var seenSession string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if sid := r.Header.Get("Mcp-Session-Id"); sid != "" {
			seenSession = sid
		}
		w.Header().Set("Content-Type", "text/event-stream")
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sess-sse-42")
			_, _ = fmt.Fprint(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"instructions\":\"Use sse_echo com cuidado.\"}}\n\n")
		case "tools/list":
			_, _ = fmt.Fprint(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"tools\":[{\"name\":\"sse_echo\",\"description\":\"Ecoa texto\",\"inputSchema\":{\"type\":\"object\"}}]}}\n\n")
		case "tools/call":
			args, _ := req.Params["arguments"].(map[string]any)
			msg, _ := args["msg"].(string)
			_, _ = fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"eco:%s\"}]}}\n\n", msg)
		}
	}))
	defer srv.Close()

	mgr := mcp.NewNativeManager()
	defer mgr.Close()

	reg := tools.NewRegistry()
	instrs, errs := mgr.ConnectAndRegister(context.Background(), &mcp.SharedConfigFile{
		Servers: []mcp.SharedConfigEntry{{
			Name:      "remote_sse",
			Transport: "http",
			URL:       srv.URL,
			Enabled:   true,
		}},
	}, reg)
	if len(errs) != 0 {
		t.Fatalf("erros inesperados ao conectar MCP SSE: %v", errs)
	}
	if !strings.Contains(strings.Join(instrs, "\n"), "Use sse_echo com cuidado.") {
		t.Fatalf("instruções MCP ausentes: %v", instrs)
	}

	tool, ok := reg.Get("mcp__remote_sse__sse_echo")
	if !ok {
		t.Fatal("tool mcp__remote_sse__sse_echo não foi registrada")
	}
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"msg":"ola"}`))
	if err != nil || out != "eco:ola" {
		t.Fatalf("execução tool SSE falhou: out=%q err=%v", out, err)
	}
	if seenSession != "sess-sse-42" {
		t.Fatalf("esperava Mcp-Session-Id=sess-sse-42, obteve %q", seenSession)
	}
}

func TestNativeManager_HTTPConcurrentExecuteRaceFree(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sess-race-1")
			_, _ = fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"instructions":""}}`)
		case "tools/list":
			_, _ = fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"ping","description":"ping","inputSchema":{"type":"object"}}]}}`)
		case "tools/call":
			_, _ = fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"pong"}]}}`)
		}
	}))
	defer srv.Close()

	mgr := mcp.NewNativeManager()
	defer mgr.Close()
	reg := tools.NewRegistry()
	_, errs := mgr.ConnectAndRegister(context.Background(), &mcp.SharedConfigFile{
		Servers: []mcp.SharedConfigEntry{{
			Name:      "concurrent_http",
			Transport: "http",
			URL:       srv.URL,
			Enabled:   true,
		}},
	}, reg)
	if len(errs) != 0 {
		t.Fatalf("erros inesperados: %v", errs)
	}
	tool, ok := reg.Get("mcp__concurrent_http__ping")
	if !ok {
		t.Fatal("tool mcp__concurrent_http__ping ausente")
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := tool.Execute(context.Background(), json.RawMessage(`{}`))
			if err != nil || out != "pong" {
				t.Errorf("execução concorrente falhou: out=%q err=%v", out, err)
			}
		}()
	}
	wg.Wait()
}

// Regressão: agentes ACP (ex.: opencode) rejeitam session/new com -32602 quando
// um servidor MCP omite "args"/"env" ou traz "args": null. Toda spec serializada
// deve manter esses campos como arrays, e headers como array de {name,value}.
func TestToACPSpecs_ArraysSemprePresentes(t *testing.T) {
	cfg := &mcp.SharedConfigFile{Servers: []mcp.SharedConfigEntry{
		{Name: "sem-args", Transport: "stdio", Command: "/bin/echo", Enabled: true},
		{Name: "com-args", Transport: "stdio", Command: "npx", Args: []string{"-y", "pkg"}, Enabled: true},
		{Name: "remoto", Transport: "http", URL: "https://exemplo/mcp", Headers: map[string]string{"Authorization": "Bearer x"}, Enabled: true},
		{Name: "desabilitado", Transport: "stdio", Command: "/bin/false", Enabled: false},
	}}

	specs := mcp.ToACPSpecs(cfg)
	if len(specs) != 3 {
		t.Fatalf("esperava 3 specs habilitadas, obteve %d", len(specs))
	}
	raw, err := json.Marshal(specs)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var decoded []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for i, item := range decoded {
		name := string(item["name"])
		for _, key := range []string{"args", "env"} {
			val, ok := item[key]
			if !ok {
				t.Fatalf("spec %q sem %q no JSON: %s", name, key, string(raw))
			}
			if string(val) == "null" {
				t.Fatalf("spec %q com %q=null (agente exige array): %s", name, key, string(raw))
			}
		}
		if strings.Contains(string(item["name"]), "remoto") {
			if _, ok := item["headers"]; !ok {
				t.Fatalf("spec http sem headers no JSON: %s", string(raw))
			}
		}
		_ = i
	}
}
