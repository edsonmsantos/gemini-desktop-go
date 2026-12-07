package agentloop

import (
	"context"

	"strings"

	"geminidesktop-go/internal/acp"
	"testing"

	"geminidesktop-go/internal/llm"
)

// synthFakeProvider registra as requisições e devolve uma resposta fixa por modelo.
type synthFakeProvider struct {
	seen []llm.Request
	resp map[string]string
}

func (f *synthFakeProvider) Stream(_ context.Context, req llm.Request, onEvent func(llm.StreamEvent)) (*llm.Message, *llm.Usage, error) {
	f.seen = append(f.seen, req)
	text := f.resp[req.Model]
	if onEvent != nil {
		onEvent(llm.StreamEvent{Type: llm.EventTextDelta, Text: text})
	}
	return &llm.Message{Role: llm.RoleAssistant, Content: text}, &llm.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}, nil
}

func (f *synthFakeProvider) ListModels(context.Context) ([]llm.ModelSpec, error) { return nil, nil }

func reqForModel(seen []llm.Request, model string) *llm.Request {
	for i := range seen {
		if seen[i].Model == model {
			return &seen[i]
		}
	}
	return nil
}

// TestSynthesis_ReplacesDraft verifica a Leitura A: o modelo de trabalho executa
// (com tools) e a resposta ao usuário vem do modelo de síntese, sem tools.
func TestSynthesis_ReplacesDraft(t *testing.T) {
	prov := &synthFakeProvider{resp: map[string]string{
		"worker": "rascunho-do-worker",
		"synth":  "resposta-final-sintetizada",
	}}

	events := make(chan acp.Event, 200)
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

	var persisted []llm.Message
	_, err := Run(context.Background(), Config{
		Provider:     prov,
		Model:        "worker",
		SystemPrompt: "sys",
		MaxSteps:     5,
		Synthesis:    &SynthesisConfig{Provider: prov, Model: "synth"},
		OnMessage:    func(m llm.Message) { persisted = append(persisted, m) },
	}, []llm.Message{{Role: llm.RoleUser, Content: "liste os arquivos"}}, events)
	close(events)
	<-done

	if err != nil {
		t.Fatalf("Run falhou: %v", err)
	}

	joined := strings.Join(texts, "")
	if strings.Contains(joined, "rascunho-do-worker") {
		t.Errorf("o rascunho do worker vazou para o usuário: %q", joined)
	}
	if !strings.Contains(joined, "resposta-final-sintetizada") {
		t.Errorf("a síntese não chegou ao usuário: %q", joined)
	}

	// A síntese é chamada sem tools e com a instrução de síntese.
	sReq := reqForModel(prov.seen, "synth")
	if sReq == nil {
		t.Fatal("o modelo de síntese não foi chamado")
	}
	if len(sReq.Tools) != 0 {
		t.Errorf("a síntese deveria rodar sem tools, recebeu %d", len(sReq.Tools))
	}
	if !strings.Contains(sReq.SystemPrompt, "Tarefa de síntese") {
		t.Error("a instrução de síntese não foi anexada ao system prompt")
	}

	// Só a versão sintetizada é persistida.
	if len(persisted) == 0 {
		t.Fatal("nada foi persistido")
	}
	last := persisted[len(persisted)-1]
	if last.Content != "resposta-final-sintetizada" {
		t.Errorf("persistiu %q, esperava a síntese", last.Content)
	}
}

// TestSynthesis_FallbackKeepsDraft garante que uma falha da síntese não perde a
// resposta: o rascunho do worker é entregue.
func TestSynthesis_FallbackKeepsDraft(t *testing.T) {
	prov := &synthFakeProvider{resp: map[string]string{
		"worker": "rascunho-do-worker",
		"synth":  "", // vazio => síntese considerada falha
	}}

	events := make(chan acp.Event, 200)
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
		Synthesis:    &SynthesisConfig{Provider: prov, Model: "synth"},
	}, []llm.Message{{Role: llm.RoleUser, Content: "oi"}}, events)
	close(events)
	<-done

	if err != nil {
		t.Fatalf("Run falhou: %v", err)
	}
	if !strings.Contains(strings.Join(texts, ""), "rascunho-do-worker") {
		t.Errorf("com síntese vazia, o rascunho deveria ser entregue; obteve %q", strings.Join(texts, ""))
	}
}

// TestSynthesis_DisabledStreamsNormally garante que sem síntese o comportamento
// antigo permanece (streaming direto, sem chamada extra).
func TestSynthesis_DisabledStreamsNormally(t *testing.T) {
	prov := &synthFakeProvider{resp: map[string]string{"worker": "texto-direto"}}

	events := make(chan acp.Event, 200)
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
	}, []llm.Message{{Role: llm.RoleUser, Content: "oi"}}, events)
	close(events)
	<-done

	if err != nil {
		t.Fatalf("Run falhou: %v", err)
	}
	if strings.Join(texts, "") != "texto-direto" {
		t.Errorf("sem síntese o texto deveria fluir direto, obteve %q", strings.Join(texts, ""))
	}
	if len(prov.seen) != 1 {
		t.Errorf("sem síntese deveria haver 1 chamada, houve %d", len(prov.seen))
	}
}
