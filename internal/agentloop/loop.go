package agentloop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/compaction"
	"geminidesktop-go/internal/llm"
	"geminidesktop-go/internal/tokenmeter"
	"geminidesktop-go/internal/tools"
)

// Config agrupa os parâmetros de execução de um turno do agente nativo.
type Config struct {
	Provider        llm.Provider
	Model           string
	ReasoningEffort string
	MaxTokens       int
	MaxSteps        int
	SystemPrompt    string
	// BuildSystemPrompt permite recompor o prompt entre passos (ex.: saída do Modo Plano).
	BuildSystemPrompt func(planActive bool) string
	IsPlanActive      func() bool

	Pipeline       *tools.Pipeline
	SessionID      string
	ConversationID string

	ContextWindow        int
	TokenMeter           *tokenmeter.Meter
	AutoCompact          bool
	CompactionRatio      float64
	GetTodos             func() []tools.TodoItem
	TodoReminderInterval int
	EmitSuppressTurnDone bool
	// Synthesis, quando configurada, executa uma etapa final sem ferramentas:
	// o modelo principal faz o trabalho (com tools) e este escreve a resposta.
	Synthesis        *SynthesisConfig
	OnMessage        func(llm.Message)
	OnReplaceHistory func([]llm.Message)
	OnTokenSnapshot  func(tokenmeter.Snapshot)
	// OnEvent é chamado no ponto de emissão, ANTES de o evento entrar no
	// eventCh. Usado pelo servidor para registrar o evento no journal do turno
	// (write-as-you-receive), de forma que um crash no meio do turno não perca
	// o que ainda estava na fila em memória.
	OnEvent func(acp.Event)
}

// Result resume a execução de um turno completo.
type Result struct {
	Messages []llm.Message
	Usage    llm.Usage
	Steps    int
}

// Run executa o loop ReAct completo (auto-compaction, streaming LLM, token meter, todo reminders,
// execução em lote de tools e repetição), emitindo eventos compatíveis com acp.Event no eventCh.
func Run(ctx context.Context, cfg Config, history []llm.Message, eventCh chan<- acp.Event) (Result, error) {
	if cfg.Provider == nil {
		return Result{}, errors.New("provedor LLM não configurado")
	}
	if cfg.Model == "" {
		return Result{}, errors.New("modelo não selecionado")
	}
	maxSteps := cfg.MaxSteps
	if maxSteps <= 0 {
		// Tarefas de navegação/coleta gastam muitos passos: cada site custa
		// navigate + get_content + evaluate. Com 40, cinco sites com alguma
		// retentativa chegavam perto do limite e o turno terminava por
		// max_steps no meio da coleta. O contexto sobra (1-2% da janela), então
		// o custo por passo adicional é baixo.
		maxSteps = 80
	}

	meter := cfg.TokenMeter
	if meter == nil {
		meter = tokenmeter.New(tokenmeter.DefaultContextWindow(cfg.Model, cfg.ContextWindow))
	} else if cfg.ContextWindow > 0 {
		meter.ContextWindow = cfg.ContextWindow
	}

	messages := make([]llm.Message, len(history))
	copy(messages, history)

	var (
		added               []llm.Message
		totUsage            llm.Usage
		steps               int
		stepsSinceTodoWrite int
		overflowRetried     bool
	)

	emit := func(ev acp.Event) {
		if eventCh == nil {
			return
		}
		ev.SessionID = cfg.SessionID
		ev.ConversationID = cfg.ConversationID
		// Registro no journal do turno: primeiro o disco, depois a fila.
		if cfg.OnEvent != nil {
			cfg.OnEvent(ev)
		}
		select {
		case eventCh <- ev:
		case <-ctx.Done():
		}
	}

	emitContextSnapshot := func(snap tokenmeter.Snapshot) {
		if cfg.EmitSuppressTurnDone {
			return
		}
		if cfg.OnTokenSnapshot != nil {
			cfg.OnTokenSnapshot(snap)
		}
		emit(acp.Event{
			Type:         "context_usage",
			ContextUsage: snapshotToEvent(snap),
		})
	}

	currentSysPrompt := func() string {
		if cfg.BuildSystemPrompt != nil {
			planActive := cfg.IsPlanActive != nil && cfg.IsPlanActive()
			return cfg.BuildSystemPrompt(planActive)
		}
		return cfg.SystemPrompt
	}

	currentTools := func() []llm.ToolSchema {
		if cfg.Pipeline != nil && cfg.Pipeline.Registry != nil {
			return cfg.Pipeline.Registry.Schemas()
		}
		return nil
	}

	for steps = 1; steps <= maxSteps; steps++ {
		if ctx.Err() != nil {
			return Result{Messages: added, Usage: totUsage, Steps: steps - 1}, ctx.Err()
		}

		sysPrompt := currentSysPrompt()
		toolSchemas := currentTools()

		// Lembrete periódico de checklist todo (transitório neste turno para não poluir native_messages).
		if cfg.GetTodos != nil && cfg.TodoReminderInterval > 0 {
			todos := cfg.GetTodos()
			if hasUnfinishedTodos(todos) && stepsSinceTodoWrite >= cfg.TodoReminderInterval {
				reminder := buildTodoReminderMessage(todos)
				messages = append(messages, reminder)
				stepsSinceTodoWrite = 0
			}
		}

		// Pré-passo: verifica pressão de contexto e executa auto-compactação quando necessário.
		preSnap := meter.RepriceSurface(sysPrompt, toolSchemas, messages)
		emitContextSnapshot(preSnap)
		if cfg.AutoCompact && compaction.ShouldAutoCompact(preSnap, cfg.CompactionRatio) {
			if cRes, cErr := compaction.Compact(ctx, cfg.Provider, messages, compaction.Options{
				Model:          cfg.Model,
				SystemPrompt:   sysPrompt,
				Tools:          toolSchemas,
				ContextWindow:  meter.ContextWindow,
				ThresholdRatio: cfg.CompactionRatio,
			}); cErr == nil && cRes.Compacted {
				messages = cRes.History
				added = append([]llm.Message(nil), cRes.History...)
				if cfg.OnReplaceHistory != nil {
					cfg.OnReplaceHistory(cRes.History)
				}
				postSnap := meter.RepriceSurface(sysPrompt, toolSchemas, messages)
				emitContextSnapshot(postSnap)
			}
		}

		req := llm.Request{
			Model:           cfg.Model,
			SystemPrompt:    sysPrompt,
			Messages:        messages,
			Tools:           toolSchemas,
			MaxTokens:       cfg.MaxTokens,
			ReasoningEffort: cfg.ReasoningEffort,
		}

		// Buffer do texto deste passo quando a síntese está ativa. O propósito é
		// não exibir o rascunho final; mas a narração de passos intermediários
		// (que chamam ferramentas) continua útil, então é emitida ao fim do passo.
		var stepText strings.Builder

		assistantMsg, stepUsage, err := cfg.Provider.Stream(ctx, req, func(ev llm.StreamEvent) {
			switch ev.Type {
			case llm.EventTextDelta:
				if ev.Text != "" {
					if cfg.Synthesis.Enabled() {
						stepText.WriteString(ev.Text)
						return
					}
					emit(acp.Event{
						Type:         "message_chunk",
						MessageChunk: &acp.MessageChunk{Text: ev.Text},
					})
				}
			case llm.EventThinkingDelta:
				if ev.Text != "" {
					emit(acp.Event{
						Type:         "thought_chunk",
						ThoughtChunk: &acp.ThoughtChunk{Text: ev.Text},
					})
				}
			case llm.EventToolCallStart:
				emit(acp.Event{
					Type: "tool_call",
					ToolCall: &acp.ToolCall{
						ID:     ev.ToolCallID,
						Status: acp.ToolCallPending,
						Title:  ev.ToolName,
						Name:   ev.ToolName,
					},
				})
			}
		})

		// Recuperação automática de overflow de janela de contexto (uma tentativa por passo)
		if err != nil && cfg.AutoCompact && !overflowRetried && compaction.IsContextWindowError(err) {
			overflowRetried = true
			if cRes, cErr := compaction.Compact(ctx, cfg.Provider, messages, compaction.Options{
				Model:         cfg.Model,
				SystemPrompt:  sysPrompt,
				Tools:         toolSchemas,
				ContextWindow: meter.ContextWindow,
				Manual:        true,
			}); cErr == nil && cRes.Compacted {
				messages = cRes.History
				added = append([]llm.Message(nil), cRes.History...)
				if cfg.OnReplaceHistory != nil {
					cfg.OnReplaceHistory(cRes.History)
				}
				emitContextSnapshot(meter.RepriceSurface(sysPrompt, toolSchemas, messages))
				steps--
				continue
			}
		}

		if stepUsage != nil {
			totUsage.PromptTokens += stepUsage.PromptTokens
			totUsage.CompletionTokens += stepUsage.CompletionTokens
			totUsage.TotalTokens += stepUsage.TotalTokens
			totUsage.ReasoningTokens += stepUsage.ReasoningTokens
			totUsage.CachedTokens += stepUsage.CachedTokens
		}
		if err != nil {
			msgText := llm.FriendlyError(err)
			if errors.Is(err, context.Canceled) {
				msgText = "turno cancelado"
			} else if errors.Is(err, context.DeadlineExceeded) {
				msgText = "tempo expirou durante a chamada ao modelo"
			}
			emit(acp.Event{
				Type:  "error",
				Error: &acp.ErrorEvent{Msg: msgText},
			})
			return Result{Messages: added, Usage: totUsage, Steps: steps}, err
		}

		overflowRetried = false
		stepSnap := meter.RecordStepUsage(sysPrompt, toolSchemas, messages, stepUsage)
		emitContextSnapshot(stepSnap)

		if assistantMsg == nil {
			break
		}

		// Passo intermediário (vai chamar ferramentas): a narração é útil para o
		// usuário acompanhar o trabalho, então liberamos o texto retido agora.
		// No passo final o texto é descartado em favor da síntese.
		if cfg.Synthesis.Enabled() && len(assistantMsg.ToolCalls) > 0 && stepText.Len() > 0 {
			emit(acp.Event{
				Type:         "message_chunk",
				MessageChunk: &acp.MessageChunk{Text: stepText.String()},
			})
		}

		// Turno sem chamadas de ferramenta = resposta final. Com síntese ativa, o
		// texto do modelo principal é rascunho (retenção no streaming acima): a
		// resposta ao usuário vem da síntese, e só ela é persistida.
		if len(assistantMsg.ToolCalls) == 0 && cfg.Synthesis.Enabled() {
			// messages ainda não contém este passo; a síntese recebe o histórico
			// completo incluindo a requisição do usuário e os resultados das tools.
			if synthesizeFinal(ctx, cfg.Synthesis, sysPrompt, messages, assistantMsg, &totUsage) {
				emit(acp.Event{
					Type:         "message_chunk",
					MessageChunk: &acp.MessageChunk{Text: assistantMsg.Content},
				})
			} else {
				// Síntese indisponível agora: entrega o rascunho retido.
				emit(acp.Event{
					Type:         "message_chunk",
					MessageChunk: &acp.MessageChunk{Text: assistantMsg.Content},
				})
			}
		}

		messages = append(messages, *assistantMsg)
		added = append(added, *assistantMsg)
		if cfg.OnMessage != nil {
			cfg.OnMessage(*assistantMsg)
		}

		calledTodoWrite := false
		for _, tc := range assistantMsg.ToolCalls {
			if tc.Name == "todo_write" {
				calledTodoWrite = true
				break
			}
		}
		if calledTodoWrite {
			stepsSinceTodoWrite = 0
		} else if cfg.GetTodos != nil && hasUnfinishedTodos(cfg.GetTodos()) {
			stepsSinceTodoWrite++
		} else {
			stepsSinceTodoWrite = 0
		}

		if len(assistantMsg.ToolCalls) == 0 {
			if !cfg.EmitSuppressTurnDone {
				emit(acp.Event{
					Type:     "turn_done",
					TurnDone: &acp.TurnDone{StopReason: "end_turn"},
				})
			}
			return Result{Messages: added, Usage: totUsage, Steps: steps}, nil
		}

		toolResults := executeToolBatch(ctx, cfg.Pipeline, assistantMsg.ToolCalls, emit)
		for _, tr := range toolResults {
			messages = append(messages, tr)
			added = append(added, tr)
			if cfg.OnMessage != nil {
				cfg.OnMessage(tr)
			}
		}

		if ctx.Err() != nil {
			if !cfg.EmitSuppressTurnDone {
				emit(acp.Event{
					Type:  "error",
					Error: &acp.ErrorEvent{Msg: "turno cancelado"},
				})
			}
			return Result{Messages: added, Usage: totUsage, Steps: steps}, ctx.Err()
		}
	}

	if !cfg.EmitSuppressTurnDone {
		emit(acp.Event{
			Type:     "turn_done",
			TurnDone: &acp.TurnDone{StopReason: "max_steps"},
		})
	}
	return Result{Messages: added, Usage: totUsage, Steps: steps - 1}, nil
}

func snapshotToEvent(s tokenmeter.Snapshot) *acp.ContextUsageEvent {
	return &acp.ContextUsageEvent{
		UsedTokens:      s.UsedTokens,
		ProjectedTokens: s.ProjectedTokens,
		ContextWindow:   s.ContextWindow,
		Percent:         s.Percent,
		Anchored:        s.Anchored,
		Breakdown: acp.ContextBreakdown{
			SystemTokens:  s.Breakdown.SystemTokens,
			ToolsTokens:   s.Breakdown.ToolsTokens,
			MessageTokens: s.Breakdown.MessageTokens,
		},
		Usage: acp.ContextCumulativeUsage{
			UncachedInputTokens: s.Usage.UncachedInputTokens,
			OutputTokens:        s.Usage.OutputTokens,
			CacheReadTokens:     s.Usage.CacheReadTokens,
			ReasoningTokens:     s.Usage.ReasoningTokens,
			Steps:               s.Usage.Steps,
		},
	}
}

func hasUnfinishedTodos(todos []tools.TodoItem) bool {
	for _, t := range todos {
		if t.Status != "completed" {
			return true
		}
	}
	return false
}

func buildTodoReminderMessage(todos []tools.TodoItem) llm.Message {
	var b strings.Builder
	b.WriteString("<system-reminder>\n")
	b.WriteString("An open task list has remained unchanged while the work continued. Reconcile it with actual progress before proceeding when the list is still useful. Invoke `todo_write` with `todos` set to the entire replacement array: move finished work to `completed`, mark active work `in_progress`, or pass `todos: []` if tracking is no longer needed.\n\nCurrent todo list:\n")
	for i, item := range todos {
		fmt.Fprintf(&b, "%d. [%s] %q\n", i+1, item.Status, item.Content)
	}
	b.WriteString("</system-reminder>")
	return llm.Message{
		Role:    llm.RoleUser,
		Content: b.String(),
	}
}

func executeToolBatch(ctx context.Context, pipeline *tools.Pipeline, calls []llm.ToolCall, emit func(acp.Event)) []llm.Message {
	results := make([]llm.Message, len(calls))

	runOne := func(i int, tc llm.ToolCall) {
		var rawInput map[string]any
		_ = json.Unmarshal([]byte(tc.Arguments), &rawInput)

		kind := ""
		if pipeline != nil && pipeline.Registry != nil {
			if t, ok := pipeline.Registry.Get(tc.Name); ok {
				kind = t.Kind()
			}
		}

		emit(acp.Event{
			Type: "tool_call",
			ToolCall: &acp.ToolCall{
				ID:       tc.ID,
				Status:   acp.ToolCallInProgress,
				Title:    tc.Name,
				Kind:     kind,
				Name:     tc.Name,
				RawInput: rawInput,
			},
		})

		if ctx.Err() != nil {
			msg := "Execução cancelada pelo usuário."
			results[i] = llm.Message{
				Role:       llm.RoleTool,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				Content:    msg,
				IsError:    true,
			}
			emit(acp.Event{
				Type: "tool_call",
				ToolCall: &acp.ToolCall{
					ID:        tc.ID,
					Status:    acp.ToolCallFailed,
					Title:     tc.Name,
					Kind:      kind,
					Name:      tc.Name,
					RawInput:  rawInput,
					RawOutput: msg,
				},
			})
			return
		}

		if pipeline == nil || pipeline.Registry == nil {
			msg := "pipeline de ferramentas indisponível"
			results[i] = llm.Message{
				Role:       llm.RoleTool,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				Content:    msg,
				IsError:    true,
			}
			return
		}

		out, err := pipeline.Run(ctx, tc.ID, tc.Name, tc.Arguments)
		if err != nil {
			errText := err.Error()
			if out != "" {
				errText = fmt.Sprintf("%s\n%s", out, errText)
			}
			results[i] = llm.Message{
				Role:       llm.RoleTool,
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				Content:    errText,
				IsError:    true,
			}
			emit(acp.Event{
				Type: "tool_call",
				ToolCall: &acp.ToolCall{
					ID:        tc.ID,
					Status:    acp.ToolCallFailed,
					Title:     tc.Name,
					Kind:      kind,
					Name:      tc.Name,
					RawInput:  rawInput,
					RawOutput: errText,
				},
			})
			return
		}

		results[i] = llm.Message{
			Role:       llm.RoleTool,
			ToolCallID: tc.ID,
			ToolName:   tc.Name,
			Content:    out,
		}
		emit(acp.Event{
			Type: "tool_call",
			ToolCall: &acp.ToolCall{
				ID:        tc.ID,
				Status:    acp.ToolCallCompleted,
				Title:     tc.Name,
				Kind:      kind,
				Name:      tc.Name,
				RawInput:  rawInput,
				RawOutput: out,
			},
		})
	}

	// Executa chamadas parallel-safe juntas em goroutines e barreiras para mutações/shell.
	i := 0
	for i < len(calls) {
		isParallel := false
		if pipeline != nil && pipeline.Registry != nil {
			if t, ok := pipeline.Registry.Get(calls[i].Name); ok {
				isParallel = t.ParallelSafe() && !pipeline.NeedsApproval(t)
			}
		}
		if !isParallel {
			runOne(i, calls[i])
			i++
			continue
		}

		j := i + 1
		for j < len(calls) {
			nextParallel := false
			if t, ok := pipeline.Registry.Get(calls[j].Name); ok {
				nextParallel = t.ParallelSafe() && !pipeline.NeedsApproval(t)
			}
			if !nextParallel {
				break
			}
			j++
		}

		if j-i == 1 {
			runOne(i, calls[i])
		} else {
			var wg sync.WaitGroup
			for k := i; k < j; k++ {
				wg.Add(1)
				go func(idx int, tc llm.ToolCall) {
					defer wg.Done()
					runOne(idx, tc)
				}(k, calls[k])
			}
			wg.Wait()
		}
		i = j
	}

	return results
}
