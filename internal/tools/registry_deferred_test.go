package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// fakeTool é uma ferramenta trivial para exercitar o registry.
type fakeTool struct {
	name string
	desc string
	kind string
}

func (t *fakeTool) Name() string                                                 { return t.name }
func (t *fakeTool) Description() string                                          { return t.desc }
func (t *fakeTool) Parameters() map[string]any                                   { return map[string]any{"type": "object"} }
func (t *fakeTool) ParallelSafe() bool                                           { return true }
func (t *fakeTool) Kind() string                                                 { return t.kind }
func (t *fakeTool) Execute(_ context.Context, _ json.RawMessage) (string, error) { return "ok", nil }

func TestRegistry_DeferredNaoEntraNosSchemas(t *testing.T) {
	reg := NewRegistry()
	reg.RegisterDeferred(&fakeTool{name: "mcp__reddit__search_reddit", desc: "Busca posts no Reddit", kind: "read"}, true)
	reg.RegisterDeferred(&fakeTool{name: "mcp__reddit__get_post_comments", desc: "Comentários de um post", kind: "read"}, true)
	reg.Register(&fakeTool{name: "read_file", desc: "Lê arquivo", kind: "read"})

	if got := len(reg.Schemas()); got != 1 {
		t.Fatalf("deferred não deveria entrar nos schemas; esperava 1, obteve %d", got)
	}
	// Mas continua executável.
	if _, ok := reg.Get("mcp__reddit__search_reddit"); !ok {
		t.Fatal("deferred deve ser executável via Get")
	}

	servers := reg.DeferredServers()
	if len(servers["reddit"]) != 2 {
		t.Fatalf("esperava 2 ferramentas deferred em reddit, obteve %v", servers)
	}

	RegisterDeferredMCPTools(reg)
	if _, ok := reg.Get("mcp_tools"); !ok {
		t.Fatal("mcp_tools deveria ser registrada quando há deferred")
	}

	instructions := DeferredMCPIndexInstructions(reg)
	if !strings.Contains(instructions, "reddit") || !strings.Contains(instructions, "2 ferramentas") {
		t.Fatalf("índice inesperado: %q", instructions)
	}
}

func TestRegistry_AtivacaoPorServidorEBusca(t *testing.T) {
	reg := NewRegistry()
	reg.RegisterDeferred(&fakeTool{name: "mcp__reddit__search_reddit", desc: "Busca posts", kind: "read"}, true)
	reg.RegisterDeferred(&fakeTool{name: "mcp__gsc__check_alerts", desc: "Alertas do Search Console", kind: "read"}, true)
	reg.Register(&fakeTool{name: "read_file", desc: "Lê arquivo", kind: "read"})

	activated := reg.ActivateByServer("reddit")
	if len(activated) != 1 || activated[0] != "mcp__reddit__search_reddit" {
		t.Fatalf("ativação por servidor inesperada: %v", activated)
	}
	if len(reg.Schemas()) != 2 {
		t.Fatalf("após ativar reddit esperava 2 schemas, obteve %d", len(reg.Schemas()))
	}

	hits := reg.SearchDeferred("alertas search console", 5)
	if len(hits) != 1 || hits[0] != "mcp__gsc__check_alerts" {
		t.Fatalf("busca inesperada: %v", hits)
	}
	if !reg.Activate(hits[0]) {
		t.Fatal("Activate deveria encontrar a ferramenta")
	}
	if len(reg.DeferredServers()) != 0 {
		t.Fatalf("nada deveria restar deferred: %v", reg.DeferredServers())
	}
}
