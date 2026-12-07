package mcptools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/edsonmsantos/browser-bridge/approval"
	"github.com/edsonmsantos/browser-bridge/relay"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fakeVaultBridge struct {
	tabURL   string
	lastArgs map[string]any
}

func (f *fakeVaultBridge) SendCommand(_ context.Context, cmd string, args any, _ time.Duration) (any, error) {
	if cmd == "active_tab" {
		return map[string]any{"url": f.tabURL}, nil
	}
	f.lastArgs, _ = args.(map[string]any)
	return map[string]any{"typed": f.lastArgs}, nil
}

func (f *fakeVaultBridge) Info() relay.BridgeInfo { return relay.BridgeInfo{} }
func (f *fakeVaultBridge) Close() error           { return nil }

func TestSecretInterceptor_ResolvesAndRedacts(t *testing.T) {
	br := &fakeVaultBridge{tabURL: "https://erp.empresa.com.br/login"}
	appr := approval.NewManager()
	appr.NotifyOnStderr = false

	srv := NewServerWithOptions(br, nil, appr, "test", ServerOptions{
		SecretInterceptor: func(_ context.Context, _ string, rawArgs json.RawMessage, tabURL string) (json.RawMessage, func(string) string, error) {
			if !strings.Contains(tabURL, "erp.empresa.com.br") {
				return nil, nil, errors.New("domínio proibido")
			}
			out := strings.ReplaceAll(string(rawArgs), "{{VAULT:erp:1}}", "segredo-real")
			return json.RawMessage(out), func(s string) string {
				return strings.ReplaceAll(s, "segredo-real", "[REDACTED]")
			}, nil
		},
	})

	res, err := CallToolDirect(srv, context.Background(), "browser_act", map[string]any{
		"steps": []map[string]any{
			{"op": "type", "selector": "#pass", "text": "{{VAULT:erp:1}}"},
		},
	})
	if err != nil {
		t.Fatalf("CallToolDirect falhou: %v", err)
	}
	if res.IsError {
		t.Fatalf("esperava sucesso, obteve erro: %+v", res.Content)
	}
	// Verifica que o navegador recebeu o segredo real
	rawSent, _ := json.Marshal(br.lastArgs)
	if !strings.Contains(string(rawSent), "segredo-real") {
		t.Fatalf("esperava segredo real enviado ao bridge, obteve: %s", string(rawSent))
	}
	// Verifica que a resposta ao modelo veio mascarada
	txt := res.Content[0].(*mcp.TextContent).Text
	if strings.Contains(txt, "segredo-real") || !strings.Contains(txt, "[REDACTED]") {
		t.Fatalf("esperava saída redigida, obteve: %s", txt)
	}

	// Em domínio proibido, bloqueia antes de chamar o bridge
	br.tabURL = "https://evil.com/phish"
	br.lastArgs = nil
	res2, err := CallToolDirect(srv, context.Background(), "browser_act", map[string]any{
		"steps": []map[string]any{
			{"op": "type", "selector": "#pass", "text": "{{VAULT:erp:1}}"},
		},
	})
	if err != nil || !res2.IsError {
		t.Fatalf("esperava IsError=true em domínio proibido")
	}
	if br.lastArgs != nil {
		t.Fatalf("não deveria ter chamado o bridge em domínio proibido")
	}
}
