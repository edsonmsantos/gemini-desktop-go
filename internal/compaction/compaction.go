package compaction

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"geminidesktop-go/internal/llm"
	"geminidesktop-go/internal/tokenmeter"
)

const (
	// DefaultThresholdRatio aciona auto-compactação ao atingir 80% da janela de contexto.
	DefaultThresholdRatio = 0.80
	// DefaultRetainRatio mantém ~16% da janela em mensagens recentes intactas após compactação.
	DefaultRetainRatio = 0.16
	// DefaultSummaryMaxTokens reserva orçamento de saída suficiente para o resumo estruturado.
	DefaultSummaryMaxTokens = 8192

	// DefaultPruneThresholdChars aciona truncamento determinístico de tool results antigos e gigantes.
	DefaultPruneThresholdChars = 16000
	DefaultPruneHeadChars      = 4000
	DefaultPruneTailChars      = 4000
	PruneMarker                = "\n\n...[saída intermediária truncada pelo compactador para economizar contexto]...\n\n"

	SummaryOpenTag  = "<compacted-summary>"
	SummaryCloseTag = "</compacted-summary>"
)

// CheckpointPreamble instrui o modelo a tratar o bloco compactado como contexto já estabelecido.
const CheckpointPreamble = "This is an automatically generated checkpoint condensing an earlier span of the conversation to free up context. Treat the captured context as established background and build on it without restating it. Continue the task directly from the messages that follow, without acknowledging this checkpoint."

// CompactionInstruction reproduz o prompt de resumo estruturado em 8 seções do deepseek-harness,
// enviado como última mensagem user para reaproveitar o KV prefix cache do provedor.
var CompactionInstruction = strings.Join([]string{
	"You are now acting as a compaction engine for this AI coding assistant. Condense the conversation ABOVE into a structured checkpoint that lets another model resume the work with no loss of essential context.",
	"",
	"Output EXACTLY the Markdown structure below: keep every section, in order. Use terse bullets, not prose paragraphs. Write \"(none)\" for an empty section — never drop a section.",
	"",
	"## Primary Request and Intent",
	"- [the user's original and evolving goals; quote verbatim where the exact wording matters]",
	"",
	"## Key Technical Concepts",
	"- [technologies, frameworks, patterns, and conventions in play]",
	"",
	"## Files and Code",
	"- [exact path: why it matters, key changes or snippets]",
	"",
	"## Errors and Fixes",
	"- [error: how it was resolved, plus any related user feedback]",
	"",
	"## Pending Jobs",
	"- [explicitly requested work not yet completed]",
	"",
	"## Current Work",
	"- [precisely what was in progress at this checkpoint]",
	"",
	"## Next Step",
	"- [the single next action, directly in line with the most recent request, or \"(none)\"]",
	"",
	"## Critical Context",
	"- [decisions and their rationale, constraints, user preferences, open questions, data needed to continue]",
	"",
	"Rules:",
	"- Write concise engineering prose matching the user's conversation language when helpful, keeping exact technical tokens intact. Preserve exact file paths, commands, error strings, identifiers, numeric values, function signatures, and syntax fragments.",
	"- Capture user feedback and explicit instructions faithfully, especially corrections.",
	"- Do NOT mention this summarization request or that the context was compacted.",
	"- Output only the checkpoint text: do not call any tool or take any other action.",
	fmt.Sprintf("- If the conversation already contains a %s block, it is a PRIOR checkpoint. Do not copy it forward verbatim: preserve still-true facts, drop stale ones, and merge newer information into a single consolidated summary under the same structure.", SummaryOpenTag),
}, "\n")

// Options configura uma execução de compactação.
type Options struct {
	Model          string
	SystemPrompt   string
	Tools          []llm.ToolSchema
	ContextWindow  int
	ThresholdRatio float64
	RetainRatio    float64
	RetainTokens   int
	SummaryMaxTok  int
	// Focus permite ao usuário orientar o `/compact <foco>` no que priorizar no resumo.
	Focus string
	// Manual força a compactação mesmo quando o histórico ainda está abaixo do RetainTokens padrão.
	Manual bool
}

// Result descreve o resultado da operação de compactação.
type Result struct {
	Compacted     bool          `json:"compacted"`
	History       []llm.Message `json:"-"`
	SummaryText   string        `json:"summaryText,omitempty"`
	RemovedCount  int           `json:"removedCount"`
	RetainedCount int           `json:"retainedCount"`
	PrunedTools   int           `json:"prunedTools"`
	TokensBefore  int           `json:"tokensBefore"`
	TokensAfter   int           `json:"tokensAfter"`
	Usage         *llm.Usage    `json:"usage,omitempty"`
}

// ToolPairingBalancedBefore informa se o corte imediatamente antes do índice `cutIdx`
// preserva pareamento completo entre tool_calls do assistente e mensagens tool correspondentes.
func ToolPairingBalancedBefore(messages []llm.Message, cutIdx int) bool {
	if cutIdx <= 0 {
		return true
	}
	if cutIdx > len(messages) {
		cutIdx = len(messages)
	}
	open := 0
	for i := 0; i < cutIdx; i++ {
		m := messages[i]
		switch m.Role {
		case llm.RoleAssistant:
			open += len(m.ToolCalls)
		case llm.RoleTool:
			open--
			if open < 0 {
				return false
			}
		}
	}
	return open == 0
}

// SelectCompactableEnd escolhe o índice exclusivo `endIdx` do prefixo compactável (`messages[:endIdx]`),
// retendo pelo menos `retainTokens` de mensagens recentes sem jamais quebrar pares tool_call/tool_result.
// Retorna 0 se não há prefixo válido a compactar.
func SelectCompactableEnd(messages []llm.Message, retainTokens int, manual bool) int {
	n := len(messages)
	if n == 0 {
		return 0
	}
	if manual && n < 2 {
		return 0
	}
	if retainTokens < 0 {
		retainTokens = 0
	}

	accumulated := 0
	keepFrom := n
	for i := n - 1; i >= 0; i-- {
		accumulated += tokenmeter.EstimateMessage(messages[i])
		keepFrom = i
		if accumulated >= retainTokens {
			break
		}
	}

	// Em /compact manual em conversas curtas, garante ao menos a compactação da parte inicial
	// deixando o último turno balanceado intacto (se possível).
	if keepFrom == 0 && manual && n >= 2 {
		keepFrom = n - 1
		if keepFrom > 1 && messages[keepFrom].Role == llm.RoleTool {
			// Recua até antes do assistant(tool_calls) que abriu esta etapa
			for keepFrom > 1 && !ToolPairingBalancedBefore(messages, keepFrom) {
				keepFrom--
			}
		}
	}

	for keepFrom > 0 && !ToolPairingBalancedBefore(messages, keepFrom) {
		keepFrom--
	}
	if keepFrom <= 0 {
		return 0
	}
	// Não vale compactar 1 única mensagem que já é um checkpoint se nada mudou depois
	if manual && keepFrom == 1 && strings.Contains(messages[0].Content, SummaryOpenTag) {
		return 0
	}
	return keepFrom
}

// PruneOversizedToolResults trunca resultados gigantes de ferramentas (head + marcador + tail por runa)
// antes de chamar a sumarização LLM ou em mensagens antigas.
func PruneOversizedToolResults(messages []llm.Message, maxIdx int, thresholdChars, headChars, tailChars int) ([]llm.Message, int) {
	if thresholdChars <= 0 {
		thresholdChars = DefaultPruneThresholdChars
	}
	if headChars <= 0 {
		headChars = DefaultPruneHeadChars
	}
	if tailChars <= 0 {
		tailChars = DefaultPruneTailChars
	}
	if maxIdx <= 0 || maxIdx > len(messages) {
		maxIdx = len(messages)
	}

	out := make([]llm.Message, len(messages))
	copy(out, messages)
	pruned := 0

	for i := 0; i < maxIdx; i++ {
		if out[i].Role != llm.RoleTool {
			continue
		}
		runes := []rune(out[i].Content)
		if len(runes) <= thresholdChars || len(runes) <= headChars+tailChars+len([]rune(PruneMarker)) {
			continue
		}
		out[i].Content = string(runes[:headChars]) + PruneMarker + string(runes[len(runes)-tailChars:])
		pruned++
	}
	return out, pruned
}

// ShouldAutoCompact decide se a ocupação atual atingiu o limiar de auto-compactação.
func ShouldAutoCompact(snap tokenmeter.Snapshot, thresholdRatio float64) bool {
	if thresholdRatio <= 0 || thresholdRatio >= 1 {
		thresholdRatio = DefaultThresholdRatio
	}
	if snap.ContextWindow <= 0 {
		return false
	}
	trigger := int(math.Floor(float64(snap.ContextWindow) * thresholdRatio))
	return snap.ProjectedTokens >= trigger
}

// IsContextWindowError detecta erros de estouro de janela de contexto retornados por provedores OpenAI/Anthropic/DeepSeek.
func IsContextWindowError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "context_length_exceeded") ||
		strings.Contains(msg, "maximum context length") ||
		strings.Contains(msg, "context window") ||
		strings.Contains(msg, "prompt is too long") ||
		strings.Contains(msg, "too many tokens") ||
		strings.Contains(msg, "reduce the length of the messages")
}

// Compact resume o prefixo antigo da conversa usando o provedor LLM (reaproveitando o KV prefix cache)
// e retorna o novo histórico condensado `[checkpointUserMsg, retainedTail...]`.
func Compact(ctx context.Context, provider llm.Provider, history []llm.Message, opts Options) (Result, error) {
	if provider == nil {
		return Result{}, errors.New("provedor LLM não configurado para compactação")
	}
	if opts.Model == "" {
		return Result{}, errors.New("modelo não informado para compactação")
	}

	tokensBefore := tokenmeter.EstimateMessages(history)
	ctxWin := opts.ContextWindow
	if ctxWin <= 0 {
		ctxWin = tokenmeter.DefaultContextWindow(opts.Model, 0)
	}
	retainTokens := opts.RetainTokens
	if retainTokens <= 0 {
		ratio := opts.RetainRatio
		if ratio <= 0 || ratio >= 0.8 {
			ratio = DefaultRetainRatio
		}
		retainTokens = int(math.Floor(float64(ctxWin) * ratio))
	}
	if opts.Manual && retainTokens > 4096 {
		// Em /compact manual, retemos apenas a cauda recente imediata para condensar o máximo possível.
		retainTokens = 2048
	}

	// Seleciona primeiro a fronteira segura entre prefixo compactável e cauda recente preservada.
	// Em seguida trunca apenas resultados gigantes do prefixo compactável, mantendo a cauda 100% intacta.
	endIdx := SelectCompactableEnd(history, retainTokens, opts.Manual)
	if endIdx <= 0 {
		return Result{
			Compacted:     false,
			History:       history,
			RemovedCount:  0,
			RetainedCount: len(history),
			PrunedTools:   0,
			TokensBefore:  tokensBefore,
			TokensAfter:   tokensBefore,
		}, nil
	}

	prunedPrefix, prunedCount := PruneOversizedToolResults(history[:endIdx], endIdx, DefaultPruneThresholdChars, DefaultPruneHeadChars, DefaultPruneTailChars)
	prefix := prunedPrefix
	tail := history[endIdx:]

	directive := CompactionInstruction
	if focus := strings.TrimSpace(opts.Focus); focus != "" {
		directive += "\n\nAdditional user focus for this checkpoint: " + focus
	}

	reqMsgs := make([]llm.Message, 0, len(prefix)+1)
	reqMsgs = append(reqMsgs, prefix...)
	reqMsgs = append(reqMsgs, llm.Message{
		Role:    llm.RoleUser,
		Content: directive,
	})

	maxTok := opts.SummaryMaxTok
	if maxTok <= 0 {
		maxTok = DefaultSummaryMaxTokens
	}

	summaryMsg, usage, err := provider.Stream(ctx, llm.Request{
		Model:           opts.Model,
		SystemPrompt:    opts.SystemPrompt,
		Messages:        reqMsgs,
		Tools:           opts.Tools,
		MaxTokens:       maxTok,
		ReasoningEffort: "off",
	}, nil)
	if err != nil {
		return Result{}, fmt.Errorf("falha ao gerar resumo de compactação: %w", err)
	}
	if summaryMsg == nil || strings.TrimSpace(summaryMsg.Content) == "" {
		return Result{}, errors.New("provedor retornou resumo de compactação vazio")
	}

	summaryBody := strings.TrimSpace(summaryMsg.Content)
	summaryBody = stripSummaryWrapper(summaryBody)
	checkpoint := llm.Message{
		Role: llm.RoleUser,
		Content: fmt.Sprintf("%s\n\n%s\n%s\n%s",
			CheckpointPreamble, SummaryOpenTag, summaryBody, SummaryCloseTag),
	}

	newHistory := make([]llm.Message, 0, 1+len(tail))
	newHistory = append(newHistory, checkpoint)
	newHistory = append(newHistory, tail...)

	tokensAfter := tokenmeter.EstimateMessages(newHistory)
	// Em auto-compactação, rejeita checkpoint se não reduziu tokens em relação à cauda removida.
	if !opts.Manual && tokensAfter >= tokensBefore && prunedCount == 0 {
		return Result{
			Compacted:     false,
			History:       history,
			RemovedCount:  0,
			RetainedCount: len(history),
			TokensBefore:  tokensBefore,
			TokensAfter:   tokensBefore,
			Usage:         usage,
		}, nil
	}

	return Result{
		Compacted:     true,
		History:       newHistory,
		SummaryText:   summaryBody,
		RemovedCount:  endIdx,
		RetainedCount: len(tail),
		PrunedTools:   prunedCount,
		TokensBefore:  tokensBefore,
		TokensAfter:   tokensAfter,
		Usage:         usage,
	}, nil
}

func stripSummaryWrapper(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, SummaryOpenTag)
	s = strings.TrimSuffix(s, SummaryCloseTag)
	return strings.TrimSpace(s)
}
