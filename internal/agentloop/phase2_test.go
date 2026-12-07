package agentloop

import (
	"context"
	"strings"
	"sync"
	"testing"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/llm"
	"geminidesktop-go/internal/tokenmeter"
	"geminidesktop-go/internal/tools"
)

type phase2MockProvider struct {
	mu      sync.Mutex
	calls   []llm.Request
	handler func(idx int, req llm.Request) (*llm.Message, *llm.Usage, error)
}

func (p *phase2MockProvider) Stream(ctx context.Context, req llm.Request, onEvent func(llm.StreamEvent)) (*llm.Message, *llm.Usage, error) {
	p.mu.Lock()
	idx := len(p.calls)
	p.calls = append(p.calls, req)
	p.mu.Unlock()
	return p.handler(idx, req)
}

func (p *phase2MockProvider) ListModels(ctx context.Context) ([]llm.ModelSpec, error) {
	return nil, nil
}

func TestAutoCompactionAndTokenEventsInLoop(t *testing.T) {
	prov := &phase2MockProvider{
		handler: func(idx int, req llm.Request) (*llm.Message, *llm.Usage, error) {
			last := req.Messages[len(req.Messages)-1].Content
			if strings.Contains(last, "compaction engine") {
				return &llm.Message{Role: llm.RoleAssistant, Content: "## Primary Request and Intent\n- Teste\n## Key Technical Concepts\n- Go\n## Files and Code\n- a.go\n## Errors and Fixes\n- (none)\n## Pending Jobs\n- (none)\n## Current Work\n- Compaction\n## Next Step\n- Reply\n## Critical Context\n- (none)"}, &llm.Usage{PromptTokens: 150, CompletionTokens: 30}, nil
			}
			return &llm.Message{Role: llm.RoleAssistant, Content: "Resposta final após compactação"}, &llm.Usage{PromptTokens: 90, CompletionTokens: 15}, nil
		},
	}

	var replaced []llm.Message
	meter := tokenmeter.New(1000)
	history := []llm.Message{
		{Role: llm.RoleUser, Content: strings.Repeat("a", 1800)},
		{Role: llm.RoleAssistant, Content: strings.Repeat("b", 1800)},
		{Role: llm.RoleUser, Content: "Qual o resumo?"},
	}

	evCh := make(chan acp.Event, 32)
	res, err := Run(context.Background(), Config{
		Provider:         prov,
		Model:            "deepseek-chat",
		ContextWindow:    1000,
		TokenMeter:       meter,
		AutoCompact:      true,
		CompactionRatio:  0.80,
		OnReplaceHistory: func(h []llm.Message) { replaced = h },
	}, history, evCh)
	close(evCh)

	if err != nil {
		t.Fatalf("Run falhou: %v", err)
	}
	if len(replaced) == 0 {
		t.Fatal("esperava OnReplaceHistory acionado pela auto-compactação")
	}
	if res.Steps != 1 {
		t.Fatalf("esperava 1 step do agente, obteve %d", res.Steps)
	}
	var sawUsage bool
	for ev := range evCh {
		if ev.Type == "context_usage" && ev.ContextUsage != nil {
			sawUsage = true
		}
	}
	if !sawUsage {
		t.Fatal("esperava eventos context_usage emitidos")
	}
}

func TestSubagentParallelFanoutAndResearchPreset(t *testing.T) {
	prov := &phase2MockProvider{
		handler: func(idx int, req llm.Request) (*llm.Message, *llm.Usage, error) {
			// Verifica que o preset research não recebe write_file nem run_command
			for _, ts := range req.Tools {
				if ts.Name == "write_file" || ts.Name == "run_command" {
					return &llm.Message{Role: llm.RoleAssistant, Content: "ERRO: preset research expôs ferramenta de mutação"}, nil, nil
				}
			}
			return &llm.Message{Role: llm.RoleAssistant, Content: "Resultado analisado pelo subagente"}, &llm.Usage{PromptTokens: 50, CompletionTokens: 10}, nil
		},
	}

	base := tools.NewRegistry()
	tools.RegisterBuiltin(base, t.TempDir())

	evCh := make(chan acp.Event, 32)
	mgr := NewSubagentManager(SubagentManagerConfig{
		Provider:       prov,
		DefaultModel:   "deepseek-chat",
		BaseRegistry:   base,
		Policy:         tools.PolicyTotal,
		SessionID:      "s1",
		ConversationID: "c1",
		EventCh:        evCh,
		MaxDepth:       1,
	})

	summary, err := mgr.Run(context.Background(), tools.SubagentRequest{
		Name:        "researcher",
		Description: "Pesquisar repo",
		Prompt:      "Leia e resuma",
		Preset:      "research",
	})
	close(evCh)

	if err != nil {
		t.Fatalf("subagent falhou: %v", err)
	}
	if summary.Status != "completed" || summary.Output != "Resultado analisado pelo subagente" {
		t.Fatalf("resumo inesperado: %+v", summary)
	}
	if len(mgr.List()) != 1 {
		t.Fatalf("esperava 1 subagente listado")
	}
}
