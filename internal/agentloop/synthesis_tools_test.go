package agentloop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/llm"
	"geminidesktop-go/internal/tools"
)

// toolProvider simula: 1º passo devolve uma tool call, 2º passo devolve texto.
type toolProvider struct {
	step  int
	seen  []llm.Request
	texts []string
}

func (p *toolProvider) Stream(_ context.Context, req llm.Request, onEvent func(llm.StreamEvent)) (*llm.Message, *llm.Usage, error) {
	p.seen = append(p.seen, req)
	p.step++

	if p.step == 1 {
		// narração + chamada de ferramenta
		if onEvent != nil {
			onEvent(llm.StreamEvent{Type: llm.EventTextDelta, Text: "vou listar os arquivos"})
		}
		return &llm.Message{
			Role:      llm.RoleAssistant,
			Content:   "vou listar os arquivos",
			ToolCalls: []llm.ToolCall{{ID: "c1", Name: "list_dir", Arguments: `{"path":"/tmp"}`}},
		}, &llm.Usage{PromptTokens: 5}, nil
	}

	// passo final do worker
	if onEvent != nil {
		onEvent(llm.StreamEvent{Type: llm.EventTextDelta, Text: "rascunho-final"})
	}
	return &llm.Message{Role: llm.RoleAssistant, Content: "rascunho-final"}, &llm.Usage{PromptTokens: 5}, nil
}

func (p *toolProvider) ListModels(context.Context) ([]llm.ModelSpec, error) { return nil, nil }

// synthProvider responde como o modelo de síntese.
type synthProvider struct {
	inner    *toolProvider
	returned []string
}

func (s *synthProvider) Stream(ctx context.Context, req llm.Request, onEvent func(llm.StreamEvent)) (*llm.Message, *llm.Usage, error) {
	if req.Model == "synth" {
		s.returned = append(s.returned, req.SystemPrompt)
		return &llm.Message{Role: llm.RoleAssistant, Content: "SÍNTESE-FINAL"}, &llm.Usage{PromptTokens: 7}, nil
	}
	return s.inner.Stream(ctx, req, onEvent)
}

func (s *synthProvider) ListModels(context.Context) ([]llm.ModelSpec, error) { return nil, nil }

// TestSynthesis_WithToolCalls garante que:
//   - a narração do passo intermediário chega ao usuário;
//   - o rascunho final do worker NÃO chega;
//   - a síntese roda uma única vez, no fim, sem tools.
func TestSynthesis_WithToolCalls(t *testing.T) {
	inner := &toolProvider{}
	prov := &synthProvider{inner: inner}

	// Registro mínimo com list_dir.
	reg := tools.NewRegistry()
	var ran int
	reg.Register(&stubTool{name: "list_dir", run: func() string { ran++; return "a.txt\nb.txt" }})

	pipeline := &tools.Pipeline{Registry: reg, Policy: tools.PolicyTotal}

	events := make(chan acp.Event, 300)
	var texts []string
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range events {
			if ev.Type == "message_chunk" && ev.MessageChunk != nil {
				texts = append(texts, ev.MessageChunk.Text)
			}
		}
	}()

	_, err := Run(context.Background(), Config{
		Provider:     prov,
		Model:        "worker",
		SystemPrompt: "sys",
		MaxSteps:     5,
		Pipeline:     pipeline,
		Synthesis:    &SynthesisConfig{Provider: prov, Model: "synth"},
	}, []llm.Message{{Role: llm.RoleUser, Content: "liste /tmp"}}, events)
	close(events)
	<-done

	if err != nil {
		t.Fatalf("Run falhou: %v", err)
	}
	all := strings.Join(texts, "")

	if ran != 1 {
		t.Errorf("a ferramenta deveria ter rodado 1x, rodou %d", ran)
	}
	if !strings.Contains(all, "vou listar os arquivos") {
		t.Errorf("a narração intermediária deveria chegar ao usuário; obteve %q", all)
	}
	if strings.Contains(all, "rascunho-final") {
		t.Errorf("o rascunho final vazou: %q", all)
	}
	if !strings.Contains(all, "SÍNTESE-FINAL") {
		t.Errorf("a síntese não chegou: %q", all)
	}
	if len(prov.returned) != 1 {
		t.Errorf("a síntese deveria rodar 1x, rodou %d", len(prov.returned))
	}
	if !strings.Contains(prov.returned[0], "Tarefa de síntese") {
		t.Error("instrução de síntese ausente")
	}
}

// stubTool implementa tools.Tool para o teste.
type stubTool struct {
	name string
	run  func() string
}

func (s *stubTool) Name() string                                             { return s.name }
func (s *stubTool) Description() string                                      { return "stub" }
func (s *stubTool) Parameters() map[string]any                               { return map[string]any{"type": "object"} }
func (s *stubTool) Kind() string                                             { return "read" }
func (s *stubTool) ParallelSafe() bool                                       { return true }
func (s *stubTool) Execute(context.Context, json.RawMessage) (string, error) { return s.run(), nil }
