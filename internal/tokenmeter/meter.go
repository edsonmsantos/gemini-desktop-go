package tokenmeter

import (
	"encoding/json"
	"math"
	"strings"

	"geminidesktop-go/internal/llm"
)

const (
	// CharsPerToken segue a heurística de densidade fixa do deepseek-harness.
	CharsPerToken = 4
	// BlockOverhead representa o framing JSON mínimo por bloco de conteúdo.
	BlockOverhead = 4
	// RoleOverhead representa o custo estrutural por mensagem enviada ao modelo.
	RoleOverhead = 4
	// DefaultWindow é a janela de contexto padrão quando o catálogo não declara contextLength.
	DefaultWindow = 128000
)

// Breakdown estima a composição heurística do próximo prompt enviado ao modelo.
type Breakdown struct {
	SystemTokens  int `json:"systemTokens"`
	ToolsTokens   int `json:"toolsTokens"`
	MessageTokens int `json:"messageTokens"`
}

// CumulativeUsage acumula o consumo real reportado pelo provedor ao longo da conversa.
// ReasoningTokens já faz parte de OutputTokens na contabilidade dos provedores (não é somado de novo).
type CumulativeUsage struct {
	UncachedInputTokens int `json:"uncachedInputTokens"`
	OutputTokens        int `json:"outputTokens"`
	CacheReadTokens     int `json:"cacheReadTokens"`
	ReasoningTokens     int `json:"reasoningTokens"`
	Steps               int `json:"steps"`
}

// Snapshot resume a ocupação atual de contexto e uso acumulado para exibição na UI e compaction.
type Snapshot struct {
	UsedTokens      int             `json:"usedTokens"`
	ProjectedTokens int             `json:"projectedTokens"`
	ContextWindow   int             `json:"contextWindow"`
	Percent         float64         `json:"percent"`
	Breakdown       Breakdown       `json:"breakdown"`
	Usage           CumulativeUsage `json:"usage"`
	Anchored        bool            `json:"anchored"`
}

// Meter mantém a medição de contexto ancorada na resposta real do provedor
// com reprecificação instantânea por delta heurístico após compactações ou edições de superfície.
type Meter struct {
	ContextWindow int
	Usage         CumulativeUsage

	hasBaseline            bool
	baselinePromptTokens   int
	baselineSurfaceTokens  int
	lastBreakdown          Breakdown
	lastProjectedTokens    int
}

// New cria um medidor para a janela de contexto especificada (ou DefaultWindow se <= 0).
func New(contextWindow int) *Meter {
	if contextWindow <= 0 {
		contextWindow = DefaultWindow
	}
	return &Meter{
		ContextWindow: contextWindow,
	}
}

// DefaultContextWindow escolhe a janela de contexto conhecida para o modelo quando não informada pelo catálogo.
func DefaultContextWindow(modelID string, catalogWindow int) int {
	if catalogWindow > 0 {
		return catalogWindow
	}
	m := strings.ToLower(strings.TrimSpace(modelID))
	switch {
	case strings.Contains(m, "claude"):
		return 200000
	case strings.Contains(m, "gemini-2.5"), strings.Contains(m, "gemini-2.0"), strings.Contains(m, "gemini-1.5"):
		return 1000000
	case strings.Contains(m, "gpt-5"), strings.Contains(m, "o3"), strings.Contains(m, "o4"):
		return 200000
	default:
		return DefaultWindow
	}
}

func ceilDiv(chars int) int {
	if chars <= 0 {
		return 0
	}
	return (chars + CharsPerToken - 1) / CharsPerToken
}

// EstimateSystem estima os tokens do system prompt.
func EstimateSystem(systemPrompt string) int {
	trimmed := strings.TrimSpace(systemPrompt)
	if trimmed == "" {
		return 0
	}
	return ceilDiv(len(trimmed)) + RoleOverhead
}

// EstimateTools estima os tokens dos schemas JSON de ferramentas.
func EstimateTools(tools []llm.ToolSchema) int {
	if len(tools) == 0 {
		return 0
	}
	b, err := json.Marshal(tools)
	if err != nil {
		return 0
	}
	return ceilDiv(len(b)) + BlockOverhead
}

// EstimateMessage estima os tokens heurísticos de uma mensagem durável.
func EstimateMessage(m llm.Message) int {
	tokens := RoleOverhead
	if m.Content != "" {
		tokens += ceilDiv(len(m.Content)) + BlockOverhead
	}
	if m.Thinking != "" {
		tokens += ceilDiv(len(m.Thinking)) + BlockOverhead
	}
	for _, tc := range m.ToolCalls {
		tokens += ceilDiv(len(tc.Name)) + ceilDiv(len(tc.Arguments)) + BlockOverhead
	}
	if m.Role == llm.RoleTool && m.Content == "" {
		tokens += BlockOverhead
	}
	return tokens
}

// EstimateMessages soma a estimativa heurística de uma lista de mensagens.
func EstimateMessages(msgs []llm.Message) int {
	total := 0
	for _, m := range msgs {
		total += EstimateMessage(m)
	}
	return total
}

// ComputeBreakdown calcula a composição heurística (system, tools, messages).
func ComputeBreakdown(systemPrompt string, tools []llm.ToolSchema, msgs []llm.Message) Breakdown {
	return Breakdown{
		SystemTokens:  EstimateSystem(systemPrompt),
		ToolsTokens:   EstimateTools(tools),
		MessageTokens: EstimateMessages(msgs),
	}
}

// RepriceSurface atualiza a projeção heurística da superfície atual (antes do passo ou após compactação).
func (m *Meter) RepriceSurface(systemPrompt string, tools []llm.ToolSchema, msgs []llm.Message) Snapshot {
	bd := ComputeBreakdown(systemPrompt, tools, msgs)
	m.lastBreakdown = bd
	surfaceHeuristic := bd.SystemTokens + bd.ToolsTokens + bd.MessageTokens
	if m.hasBaseline {
		delta := surfaceHeuristic - m.baselineSurfaceTokens
		proj := m.baselinePromptTokens + delta
		if proj < 0 {
			proj = 0
		}
		m.lastProjectedTokens = proj
	} else {
		m.lastProjectedTokens = surfaceHeuristic
	}
	return m.Snapshot()
}

// RecordStepUsage registra o uso retornado pelo provedor após uma chamada LLM e ancora a superfície atual.
func (m *Meter) RecordStepUsage(systemPrompt string, tools []llm.ToolSchema, msgsSent []llm.Message, usage *llm.Usage) Snapshot {
	bd := ComputeBreakdown(systemPrompt, tools, msgsSent)
	m.lastBreakdown = bd
	surfaceHeuristic := bd.SystemTokens + bd.ToolsTokens + bd.MessageTokens

	if usage != nil && (usage.PromptTokens > 0 || usage.CompletionTokens > 0) {
		m.Usage.Steps++
		// O prompt_tokens dos provedores JÁ inclui o cache reaproveitado. Guardamos
		// a entrada completa e o crédito de cache separadamente (nunca somando os
		// dois como "consumo": isso contava o cache duas vezes na UI).
		cached := usage.CachedTokens
		if cached < 0 {
			cached = 0
		}
		if cached > usage.PromptTokens {
			cached = usage.PromptTokens
		}
		uncached := usage.PromptTokens - cached
		if uncached < 0 {
			uncached = 0
		}
		m.Usage.UncachedInputTokens += uncached
		m.Usage.CacheReadTokens += cached
		m.Usage.OutputTokens += usage.CompletionTokens
		m.Usage.ReasoningTokens += usage.ReasoningTokens

		if usage.PromptTokens > 0 {
			m.hasBaseline = true
			m.baselinePromptTokens = usage.PromptTokens
			m.baselineSurfaceTokens = surfaceHeuristic
			m.lastProjectedTokens = usage.PromptTokens
		}
	} else if !m.hasBaseline {
		m.lastProjectedTokens = surfaceHeuristic
	} else {
		delta := surfaceHeuristic - m.baselineSurfaceTokens
		proj := m.baselinePromptTokens + delta
		if proj < 0 {
			proj = 0
		}
		m.lastProjectedTokens = proj
	}
	return m.Snapshot()
}

// Restore inicializa o medidor a partir de um Snapshot previamente persistido no store.
func (m *Meter) Restore(s Snapshot) {
	if m == nil {
		return
	}
	if s.ContextWindow > 0 {
		m.ContextWindow = s.ContextWindow
	}
	m.Usage = s.Usage
	m.lastBreakdown = s.Breakdown
	m.lastProjectedTokens = s.ProjectedTokens
	if s.Anchored && s.UsedTokens > 0 {
		m.hasBaseline = true
		m.baselinePromptTokens = s.UsedTokens
		m.baselineSurfaceTokens = s.Breakdown.SystemTokens + s.Breakdown.ToolsTokens + s.Breakdown.MessageTokens
	}
}

// Snapshot retorna uma foto consistente da ocupação e consumo atual.
func (m *Meter) Snapshot() Snapshot {
	win := m.ContextWindow
	if win <= 0 {
		win = DefaultWindow
	}
	used := m.lastProjectedTokens
	if used < 0 {
		used = 0
	}
	pct := 0.0
	if win > 0 && used > 0 {
		pct = math.Round((float64(used)*1000.0)/float64(win)) / 10.0
		if pct > 100 {
			pct = 100
		}
	}
	return Snapshot{
		UsedTokens:      used,
		ProjectedTokens: used,
		ContextWindow:   win,
		Percent:         pct,
		Breakdown:       m.lastBreakdown,
		Usage:           m.Usage,
		Anchored:        m.hasBaseline,
	}
}
