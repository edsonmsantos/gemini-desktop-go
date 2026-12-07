package tokenmeter

import (
	"testing"

	"geminidesktop-go/internal/llm"
)

func TestMeterAnchorsUsageAndRepricesCompactionDelta(t *testing.T) {
	m := New(128000)
	sys := "Você é um assistente de código."
	tools := []llm.ToolSchema{{Name: "read_file", Description: "Lê arquivo", Parameters: map[string]any{"type": "object"}}}
	msgs := []llm.Message{
		{Role: llm.RoleUser, Content: "Analise os logs antigos e veja os erros repetidos por favor."},
		{Role: llm.RoleAssistant, Content: "Aqui está a análise completa dos logs com detalhes extensos."},
		{Role: llm.RoleUser, Content: "Agora corrija o bug principal."},
	}

	snap0 := m.RepriceSurface(sys, tools, msgs)
	if snap0.Anchored {
		t.Fatal("não deveria estar ancorado antes da resposta do provedor")
	}
	if snap0.Breakdown.SystemTokens == 0 || snap0.Breakdown.ToolsTokens == 0 || snap0.Breakdown.MessageTokens == 0 {
		t.Fatalf("breakdown esperado não-zero: %+v", snap0.Breakdown)
	}

	snap1 := m.RecordStepUsage(sys, tools, msgs, &llm.Usage{
		PromptTokens:     10000,
		CompletionTokens: 500,
		TotalTokens:      10500,
		CachedTokens:     6000,
		ReasoningTokens:  200,
	})
	if !snap1.Anchored || snap1.UsedTokens != 10000 {
		t.Fatalf("esperado anchored=true e used=10000, obteve %+v", snap1)
	}
	if snap1.Usage.UncachedInputTokens != 4000 || snap1.Usage.CacheReadTokens != 6000 || snap1.Usage.OutputTokens != 500 {
		t.Fatalf("uso acumulado divergente: %+v", snap1.Usage)
	}

	// Após compactação removendo mensagens grandes, a projeção cai proporcionalmente ao delta
	compacted := []llm.Message{
		{Role: llm.RoleUser, Content: "Resumo curto."},
	}
	snap2 := m.RepriceSurface(sys, tools, compacted)
	if snap2.ProjectedTokens >= snap1.ProjectedTokens {
		t.Fatalf("esperava redução após compactação: before=%d after=%d", snap1.ProjectedTokens, snap2.ProjectedTokens)
	}
	if snap2.Percent <= 0 || snap2.Percent >= 100 {
		t.Fatalf("percentual inesperado: %v", snap2.Percent)
	}
}

// Regressão: prompt_tokens já inclui o cache. O medidor não pode contar o cache
// duas vezes (sintoma: "Entrada" e "Cache hit" somados muito acima do real).
func TestMeterCacheNaoContaDuasVezes(t *testing.T) {
	m := New(128000)
	sys := "sys"
	msgs := []llm.Message{{Role: llm.RoleUser, Content: "oi"}}

	m.RecordStepUsage(sys, nil, msgs, &llm.Usage{PromptTokens: 1000, CachedTokens: 900, CompletionTokens: 10})
	m.RecordStepUsage(sys, nil, msgs, &llm.Usage{PromptTokens: 1500, CachedTokens: 1400, CompletionTokens: 5})

	snap := m.Snapshot()
	if snap.Usage.CacheReadTokens != 2300 {
		t.Fatalf("cache acumulado inesperado: %d", snap.Usage.CacheReadTokens)
	}
	if snap.Usage.UncachedInputTokens != 200 {
		t.Fatalf("entrada não-cacheada inesperada: %d", snap.Usage.UncachedInputTokens)
	}
	if snap.Usage.Steps != 2 {
		t.Fatalf("passos inesperados: %d", snap.Usage.Steps)
	}

	// Cache inconsistente (maior que o prompt) não pode gerar entrada negativa.
	m2 := New(128000)
	m2.RecordStepUsage(sys, nil, msgs, &llm.Usage{PromptTokens: 10, CachedTokens: 50})
	if s := m2.Snapshot(); s.Usage.UncachedInputTokens != 0 || s.Usage.CacheReadTokens != 10 {
		t.Fatalf("cache acima do prompt deveria ser limitado: %+v", s.Usage)
	}
}
