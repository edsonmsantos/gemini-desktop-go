package agentloop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/llm"
	"geminidesktop-go/internal/tools"
)

type fakeProvider struct {
	step int
}

func (f *fakeProvider) ListModels(ctx context.Context) ([]llm.ModelSpec, error) {
	return nil, nil
}

func (f *fakeProvider) Stream(ctx context.Context, req llm.Request, onEvent func(llm.StreamEvent)) (*llm.Message, *llm.Usage, error) {
	f.step++
	if f.step == 1 {
		if onEvent != nil {
			onEvent(llm.StreamEvent{Type: llm.EventThinkingDelta, Text: "lendo arquivo"})
			onEvent(llm.StreamEvent{Type: llm.EventToolCallStart, ToolCallID: "tc1", ToolName: "read_file"})
		}
		return &llm.Message{
			Role:     llm.RoleAssistant,
			Thinking: "lendo arquivo",
			ToolCalls: []llm.ToolCall{{
				ID:        "tc1",
				Name:      "read_file",
				Arguments: `{"path":"nota.txt"}`,
			}},
		}, &llm.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}, nil
	}
	if len(req.Messages) == 0 || req.Messages[len(req.Messages)-1].Role != llm.RoleTool {
		return nil, nil, context.DeadlineExceeded
	}
	if onEvent != nil {
		onEvent(llm.StreamEvent{Type: llm.EventTextDelta, Text: "Conteúdo confirmado."})
	}
	return &llm.Message{
		Role:    llm.RoleAssistant,
		Content: "Conteúdo confirmado.",
	}, &llm.Usage{PromptTokens: 20, CompletionTokens: 8, TotalTokens: 28}, nil
}

func TestAgentLoop_MultiStepWithTools(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "nota.txt"), []byte("valor secreto 42"), 0o600); err != nil {
		t.Fatal(err)
	}

	reg := tools.NewRegistry()
	tools.RegisterBuiltin(reg, dir)
	pipe := &tools.Pipeline{Registry: reg, Policy: tools.PolicyTotal}

	ch := make(chan acp.Event, 32)
	res, err := Run(context.Background(), Config{
		Provider: pipeProvider(),
		Model:    "deepseek-chat",
		Pipeline: pipe,
	}, []llm.Message{{Role: llm.RoleUser, Content: "leia nota.txt"}}, ch)
	if err != nil {
		t.Fatalf("Run falhou: %v", err)
	}
	if res.Steps != 2 || res.Usage.TotalTokens != 43 {
		t.Fatalf("resultado inesperado: %+v", res)
	}
	if len(res.Messages) != 3 {
		t.Fatalf("esperava 3 mensagens (assistant+tool+assistant), obteve %d", len(res.Messages))
	}
	if !strings.Contains(res.Messages[1].Content, "valor secreto 42") {
		t.Fatalf("tool result inesperado: %q", res.Messages[1].Content)
	}
}

func pipeProvider() llm.Provider {
	return &fakeProvider{}
}

type todoReminderProvider struct {
	step          int
	sawReminderAt int
}

func (p *todoReminderProvider) ListModels(ctx context.Context) ([]llm.ModelSpec, error) {
	return nil, nil
}

func (p *todoReminderProvider) Stream(ctx context.Context, req llm.Request, onEvent func(llm.StreamEvent)) (*llm.Message, *llm.Usage, error) {
	p.step++
	for _, m := range req.Messages {
		if m.Role == llm.RoleUser && strings.Contains(m.Content, "An open task list has remained unchanged") {
			p.sawReminderAt = p.step
		}
	}
	if p.step < 3 {
		return &llm.Message{
			Role: llm.RoleAssistant,
			ToolCalls: []llm.ToolCall{{
				ID:        "tc_step",
				Name:      "list_dir",
				Arguments: `{}`,
			}},
		}, &llm.Usage{TotalTokens: 10}, nil
	}
	return &llm.Message{Role: llm.RoleAssistant, Content: "Final"}, &llm.Usage{TotalTokens: 10}, nil
}

func TestAgentLoop_TodoReminderIsTransient(t *testing.T) {
	dir := t.TempDir()
	reg := tools.NewRegistry()
	tools.RegisterBuiltin(reg, dir)
	pipe := &tools.Pipeline{Registry: reg, Policy: tools.PolicyTotal}

	prov := &todoReminderProvider{}
	var persisted []llm.Message
	res, err := Run(context.Background(), Config{
		Provider:             prov,
		Model:                "deepseek-chat",
		Pipeline:             pipe,
		TodoReminderInterval: 2,
		GetTodos: func() []tools.TodoItem {
			return []tools.TodoItem{{Content: "Pendente", Status: "in_progress"}}
		},
		OnMessage: func(m llm.Message) {
			persisted = append(persisted, m)
		},
	}, []llm.Message{{Role: llm.RoleUser, Content: "iniciar"}}, nil)
	if err != nil {
		t.Fatalf("Run falhou: %v", err)
	}
	if prov.sawReminderAt == 0 {
		t.Fatal("esperava envio do lembrete de todo ao provedor no passo >= 2")
	}
	for _, m := range persisted {
		if strings.Contains(m.Content, "An open task list has remained unchanged") {
			t.Fatalf("lembrete sintético não deveria ser persistido via OnMessage: %+v", m)
		}
	}
	for _, m := range res.Messages {
		if strings.Contains(m.Content, "An open task list has remained unchanged") {
			t.Fatalf("lembrete sintético não deveria estar em Result.Messages: %+v", m)
		}
	}
}
