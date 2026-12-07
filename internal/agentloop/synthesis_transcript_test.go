package agentloop

import (
	"strings"
	"testing"

	"geminidesktop-go/internal/llm"
)

// TestBuildSynthesisMessages garante o formato achatado: pedido do usuário e
// observações das ferramentas em texto, sem protocolo de tool_calls.
//
// Isso é o que impede o modelo de síntese de "continuar o laço" (responder
// "vou ler o arquivo..." em vez de sintetizar) — comportamento medido com
// transcripts nativos.
func TestBuildSynthesisMessages(t *testing.T) {
	history := []llm.Message{
		{Role: llm.RoleUser, Content: "leia notas.txt"},
		{Role: llm.RoleAssistant, Content: "vou listar", ToolCalls: []llm.ToolCall{
			{ID: "c1", Name: "read_file", Arguments: `{"path":"notas.txt"}`},
		}},
		{Role: llm.RoleTool, ToolCallID: "c1", ToolName: "read_file",
			Content: "alfa=1\nbeta=2\ngamma=3"},
	}

	out := buildSynthesisMessages(history)
	if len(out) != 1 {
		t.Fatalf("esperava 1 mensagem achatada, obteve %d", len(out))
	}
	msg := out[0]
	if msg.Role != llm.RoleUser {
		t.Fatalf("a mensagem deveria ser do usuário, obteve %q", msg.Role)
	}
	if len(msg.ToolCalls) != 0 {
		t.Error("não deveria haver tool_calls no transcript de síntese")
	}

	for _, want := range []string{
		"leia notas.txt", // pedido original
		"[read_file]",    // nome da ferramenta
		"alfa=1",         // observação real
		"beta=2",
		"gamma=3",
		"[nota do agente]", // narração intermediária preservada como contexto
	} {
		if !strings.Contains(msg.Content, want) {
			t.Errorf("faltou %q no transcript:\n%s", want, msg.Content)
		}
	}
	if !strings.Contains(msg.Content, "Escreva agora a resposta final") {
		t.Error("falta a instrução de fechamento")
	}
}

// TestBuildSynthesisMessages_NoTools cobre o caso em que nada foi executado.
func TestBuildSynthesisMessages_NoTools(t *testing.T) {
	out := buildSynthesisMessages([]llm.Message{
		{Role: llm.RoleUser, Content: "oi"},
	})
	if len(out) != 1 {
		t.Fatalf("esperava 1 mensagem, obteve %d", len(out))
	}
	if !strings.Contains(out[0].Content, "(nenhuma ferramenta foi executada)") {
		t.Errorf("deveria indicar ausência de ferramentas:\n%s", out[0].Content)
	}
}
