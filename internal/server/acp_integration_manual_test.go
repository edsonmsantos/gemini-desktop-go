package server

import (
	"context"
	"os"
	"testing"
	"time"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/mcp"
)

// TestACPSessionInitWithSharedMCPs é um teste de integração manual (opt-in) que
// mede quanto tempo o session/new real leva com os MCPs compartilhados do usuário.
// Habilite com GMD_ACP_INTEGRATION=1.
func TestACPSessionInitWithSharedMCPs(t *testing.T) {
	if os.Getenv("GMD_ACP_INTEGRATION") != "1" {
		t.Skip("defina GMD_ACP_INTEGRATION=1 para rodar esta integração")
	}
	if testing.Short() {
		t.Skip("integração")
	}
	shared, err := mcp.LoadSharedConfig("")
	if err != nil || shared == nil {
		t.Skipf("sem mcp.json: %v", err)
	}
	specs := mcp.ToACPSpecs(shared)
	if len(specs) == 0 {
		t.Skip("nenhum MCP habilitado")
	}
	c, err := acp.NewClient(acp.ClientConfig{
		BinaryPath: "/home/edson/.nvm/versions/node/v22.23.1/bin/commandcode",
		Args:       []string{"acp"},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer c.Close()
	c.SetMCPServers(specs)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := c.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	start := time.Now()
	sctx, scancel := sessionInitCtx(context.Background())
	defer scancel()
	sid, err := c.NewSession(sctx, "/tmp")
	if err != nil {
		t.Fatalf("NewSession falhou após %s: %v", time.Since(start), err)
	}
	t.Logf("session/new com %d MCPs em %s (sid=%s)", len(specs), time.Since(start).Round(time.Millisecond), sid)
}
