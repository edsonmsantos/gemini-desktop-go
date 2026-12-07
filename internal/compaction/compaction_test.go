package compaction

import (
	"context"
	"strings"
	"testing"

	"geminidesktop-go/internal/llm"
	"geminidesktop-go/internal/tokenmeter"
)

type mockCompactProvider struct {
	lastReq llm.Request
	reply   string
}

func (m *mockCompactProvider) Stream(ctx context.Context, req llm.Request, onEvent func(llm.StreamEvent)) (*llm.Message, *llm.Usage, error) {
	m.lastReq = req
	return &llm.Message{Role: llm.RoleAssistant, Content: m.reply}, &llm.Usage{PromptTokens: 200, CompletionTokens: 40, TotalTokens: 240}, nil
}

func (m *mockCompactProvider) ListModels(ctx context.Context) ([]llm.ModelSpec, error) {
	return nil, nil
}

func TestToolPairingBalancedBeforeAndRangeSelection(t *testing.T) {
	msgs := []llm.Message{
		{Role: llm.RoleUser, Content: strings.Repeat("A", 800)},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "read_file"}, {ID: "c2", Name: "read_file"}}},
		{Role: llm.RoleTool, ToolCallID: "c1", Content: strings.Repeat("B", 800)},
		{Role: llm.RoleTool, ToolCallID: "c2", Content: strings.Repeat("C", 800)},
		{Role: llm.RoleAssistant, Content: "Pronto"},
		{Role: llm.RoleUser, Content: "Ultima pergunta curta"},
	}

	if ToolPairingBalancedBefore(msgs, 2) {
		t.Fatal("corte no meio de tool_calls não deveria ser balanceado")
	}
	if ToolPairingBalancedBefore(msgs, 3) {
		t.Fatal("corte após apenas 1 de 2 tool results não deveria ser balanceado")
	}
	if !ToolPairingBalancedBefore(msgs, 4) {
		t.Fatal("corte após todos os tool results deveria ser balanceado")
	}

	endIdx := SelectCompactableEnd(msgs, 200, false)
	if !ToolPairingBalancedBefore(msgs, endIdx) {
		t.Fatalf("SelectCompactableEnd retornou corte desbalanceado: %d", endIdx)
	}
}

func TestCompactReusesPrefixAndPreservesTail(t *testing.T) {
	prov := &mockCompactProvider{
		reply: "## Primary Request and Intent\n- Teste\n## Key Technical Concepts\n- Go\n## Files and Code\n- main.go\n## Errors and Fixes\n- (none)\n## Pending Jobs\n- (none)\n## Current Work\n- Tests\n## Next Step\n- Run tests\n## Critical Context\n- (none)",
	}
	history := []llm.Message{
		{Role: llm.RoleUser, Content: strings.Repeat("contexto inicial longo ", 120)},
		{Role: llm.RoleAssistant, Content: strings.Repeat("resposta longa inicial ", 120)},
		{Role: llm.RoleUser, Content: "Qual o próximo passo?"},
		{Role: llm.RoleAssistant, Content: "Vamos rodar os testes."},
	}

	res, err := Compact(context.Background(), prov, history, Options{
		Model:        "deepseek-chat",
		SystemPrompt: "SYS_PREFIX",
		Tools:        []llm.ToolSchema{{Name: "read_file"}},
		Manual:       true,
		Focus:        "manter arquivos",
	})
	if err != nil {
		t.Fatalf("Compact falhou: %v", err)
	}
	if !res.Compacted {
		t.Fatal("esperava Compacted=true")
	}
	if prov.lastReq.SystemPrompt != "SYS_PREFIX" || len(prov.lastReq.Tools) != 1 {
		t.Fatal("esperava preservação exata de SystemPrompt e Tools para reuso de KV cache")
	}
	lastReqMsg := prov.lastReq.Messages[len(prov.lastReq.Messages)-1]
	if !strings.Contains(lastReqMsg.Content, "Additional user focus for this checkpoint: manter arquivos") {
		t.Fatalf("foco do usuário ausente no directive: %s", lastReqMsg.Content)
	}
	if len(res.History) < 2 || !strings.Contains(res.History[0].Content, SummaryOpenTag) {
		t.Fatalf("esperava mensagem checkpoint seguida da cauda, obteve %+v", res.History)
	}
	if !ShouldAutoCompact(tokenmeter.Snapshot{ProjectedTokens: 103000, ContextWindow: 128000}, 0.80) {
		t.Fatal("esperava ShouldAutoCompact=true acima de 80%")
	}
	if !IsContextWindowError(context.DeadlineExceeded) && IsContextWindowError(nil) {
		t.Fatal("detecção incorreta de erro de contexto")
	}
}

func TestCompactPreservesOversizedToolResultInRetainedTail(t *testing.T) {
	prov := &mockCompactProvider{
		reply: "## Primary Request and Intent\n- Teste\n## Key Technical Concepts\n- Go\n## Files and Code\n- a.go\n## Errors and Fixes\n- (none)\n## Pending Jobs\n- (none)\n## Current Work\n- Tests\n## Next Step\n- Done\n## Critical Context\n- (none)",
	}
	oldBigTool := "OLD_PREFIX_" + strings.Repeat("X", DefaultPruneThresholdChars+1000) + "_OLD_END"
	tailBigTool := "TAIL_KEEP_" + strings.Repeat("Y", DefaultPruneThresholdChars+1000) + "_TAIL_END"

	history := []llm.Message{
		{Role: llm.RoleUser, Content: strings.Repeat("inicio antigo ", 120)},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c_old", Name: "read_file"}}},
		{Role: llm.RoleTool, ToolCallID: "c_old", Content: oldBigTool},
		{Role: llm.RoleAssistant, Content: strings.Repeat("analise antiga ", 120)},
		{Role: llm.RoleUser, Content: "Leia o arquivo recente"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c_tail", Name: "read_file"}}},
		{Role: llm.RoleTool, ToolCallID: "c_tail", Content: tailBigTool},
		{Role: llm.RoleAssistant, Content: "Pronto."},
	}

	res, err := Compact(context.Background(), prov, history, Options{
		Model:        "deepseek-chat",
		RetainTokens: 3200,
	})
	if err != nil {
		t.Fatalf("Compact falhou: %v", err)
	}
	if !res.Compacted {
		t.Fatal("esperava Compacted=true")
	}
	// Verifica que o tool result da cauda retida foi preservado 100% verbatim.
	foundVerbatimTail := false
	for _, m := range res.History {
		if m.Role == llm.RoleTool && m.ToolCallID == "c_tail" {
			if m.Content != tailBigTool {
				t.Fatalf("tool result da cauda foi truncado! len=%d vs esperado=%d", len(m.Content), len(tailBigTool))
			}
			foundVerbatimTail = true
		}
	}
	if !foundVerbatimTail {
		t.Fatalf("tool result c_tail não foi encontrado na cauda retida: %+v", res.History)
	}
	// Verifica que o prefixo antigo enviado ao resumidor foi podado.
	prunedInReq := false
	for _, m := range prov.lastReq.Messages {
		if m.Role == llm.RoleTool && m.ToolCallID == "c_old" {
			if strings.Contains(m.Content, PruneMarker) {
				prunedInReq = true
			}
		}
	}
	if !prunedInReq || res.PrunedTools != 1 {
		t.Fatalf("esperava poda de 1 tool result gigante no prefixo compactável (prunedInReq=%v PrunedTools=%d)", prunedInReq, res.PrunedTools)
	}
}
