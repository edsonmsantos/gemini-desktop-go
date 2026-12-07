package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/compaction"
	"geminidesktop-go/internal/llm"
	"geminidesktop-go/internal/store"
	"geminidesktop-go/internal/systemprompt"
	"geminidesktop-go/internal/tokenmeter"
	"geminidesktop-go/internal/tools"

	"github.com/google/uuid"
)

// resolveNativeModel garante que o modelo gravado na conversa pertence ao
// provedor nativo ativo. Após trocar de motor (ex.: ACP/opencode → DeepSeek
// direto), o ID antigo (ex.: "opencode/...") continua salvo e o provedor
// responderia HTTP 400 "unsupported model". Retorna o próprio ID quando válido,
// ou o modelo padrão/primeiro do catálogo quando não for reconhecido.
func (s *Server) resolveNativeModel(ctx context.Context, provider llm.Provider, modelID string) string {
	if provider == nil {
		return modelID
	}
	listCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	specs, err := provider.ListModels(listCtx)
	cancel()
	if err != nil || len(specs) == 0 {
		return modelID
	}
	for _, sp := range specs {
		if strings.EqualFold(sp.ID, modelID) {
			return modelID
		}
	}

	s.engineMu.RLock()
	def := s.engineDefaultModel
	s.engineMu.RUnlock()
	for _, sp := range specs {
		if strings.EqualFold(sp.ID, def) {
			return sp.ID
		}
	}
	log.Printf("[llm] modelo %q não pertence ao provedor ativo; usando %q", modelID, specs[0].ID)
	return specs[0].ID
}

func (s *Server) resolveModelContextWindow(ctx context.Context, provider llm.Provider, modelID string) int {
	if provider != nil {
		listCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		specs, err := provider.ListModels(listCtx)
		cancel()
		if err == nil {
			for _, sp := range specs {
				if strings.EqualFold(sp.ID, modelID) && sp.ContextWindow > 0 {
					return sp.ContextWindow
				}
			}
		}
	}
	return tokenmeter.DefaultContextWindow(modelID, 0)
}

func (s *Server) replaceNativeHistory(convID string, msgs []llm.Message) {
	if s.store == nil {
		return
	}
	payloads := make([]string, 0, len(msgs))
	for _, m := range msgs {
		if b, err := json.Marshal(m); err == nil {
			payloads = append(payloads, string(b))
		}
	}
	_ = s.store.ReplaceNativeMessages(convID, payloads)
}

func (s *Server) requestNativeQuestion(ctx context.Context, convID, sessID string, qReq tools.QuestionRequest, obs *TurnObserver) (tools.AskUserResult, error) {
	if obs != nil && obs.AutoApprovePermissions {
		var answers []tools.QuestionAnswer
		for _, q := range qReq.Questions {
			ans := tools.QuestionAnswer{ID: q.ID}
			if len(q.Options) > 0 {
				ans.Selected = []string{q.Options[0].Label}
			}
			answers = append(answers, ans)
		}
		return tools.AskUserResult{Answers: answers}, nil
	}

	callID := "q-" + uuid.New().String()
	ch := make(chan tools.AskUserResult, 1)

	s.engineMu.Lock()
	if s.nativeQuestions == nil {
		s.nativeQuestions = make(map[string]chan tools.AskUserResult)
	}
	s.nativeQuestions[callID] = ch
	s.engineMu.Unlock()

	defer func() {
		s.engineMu.Lock()
		delete(s.nativeQuestions, callID)
		s.engineMu.Unlock()
	}()

	items := make([]acp.UserQuestionItem, 0, len(qReq.Questions))
	for _, q := range qReq.Questions {
		opts := make([]acp.UserQuestionOption, 0, len(q.Options))
		for _, o := range q.Options {
			opts = append(opts, acp.UserQuestionOption{
				Label:       o.Label,
				Description: o.Description,
			})
		}
		items = append(items, acp.UserQuestionItem{
			ID:          q.ID,
			Header:      q.Header,
			Question:    q.Question,
			Detail:      q.Detail,
			Options:     opts,
			MultiSelect: q.MultiSelect,
		})
	}

	s.Broadcast(acp.Event{
		Type:           "user_question",
		SessionID:      sessID,
		ConversationID: convID,
		UserQuestion: &acp.UserQuestionRequest{
			CallID:    callID,
			Kind:      qReq.Kind,
			Title:     qReq.Title,
			Questions: items,
		},
	})

	questionTitle := strings.TrimSpace(qReq.Title)
	if questionTitle == "" && len(qReq.Questions) > 0 {
		questionTitle = qReq.Questions[0].Question
	}
	if qReq.Kind == "plan_review" {
		s.notifyIntervention("plan:"+callID, "Gemini Desktop · plano pronto",
			"O agente aguarda sua revisão do plano para continuar.")
	} else {
		s.notifyIntervention("question:"+callID, "Gemini Desktop · aguardando você",
			snippetOf(questionTitle))
	}

	select {
	case <-ctx.Done():
		return tools.AskUserResult{Skipped: true}, ctx.Err()
	case res := <-ch:
		return res, nil
	}
}

func (s *Server) resolveNativeQuestion(callID string, res tools.AskUserResult) bool {
	s.engineMu.Lock()
	ch := s.nativeQuestions[callID]
	s.engineMu.Unlock()
	if ch == nil {
		return false
	}
	select {
	case ch <- res:
	default:
	}
	return true
}

// POST /api/question/respond
func (s *Server) handleQuestionRespond(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CallID  string                 `json:"callId"`
		Skipped bool                   `json:"skipped"`
		Answers []tools.QuestionAnswer `json:"answers"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "JSON inválido", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.CallID) == "" {
		http.Error(w, "callId é obrigatório", http.StatusBadRequest)
		return
	}
	if !s.resolveNativeQuestion(req.CallID, tools.AskUserResult{
		Skipped: req.Skipped,
		Answers: req.Answers,
	}) {
		http.Error(w, "pergunta não encontrada ou já respondida", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

// POST /api/conversations/{id}/plan {active}
func (s *Server) handleConversationPlan(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}
	conv, err := s.store.GetConversation(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	var req struct {
		Active bool `json:"active"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "JSON inválido", http.StatusBadRequest)
		return
	}
	if err := s.store.SetPlanActive(id, req.Active); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.Broadcast(acp.Event{
		Type:           "plan_mode_updated",
		SessionID:      conv.ACPSessionID,
		ConversationID: id,
		PlanMode:       &acp.PlanModeEvent{Active: req.Active},
	})

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status": "ok",
		"active": req.Active,
	})
}

// GET /api/conversations/{id}/state
func (s *Server) handleConversationState(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}
	if _, err := s.store.GetConversation(id); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	planActive, _ := s.store.GetPlanActive(id)

	var tokenSnap any
	if raw, err := s.store.GetTokenSnapshotJSON(id); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &tokenSnap)
	}
	var todos []acp.PlanEntry
	if rawTodos, err := s.store.GetConversationTodosJSON(id); err == nil && rawTodos != "" {
		var items []tools.TodoItem
		if json.Unmarshal([]byte(rawTodos), &items) == nil {
			for _, it := range items {
				if it.Status != "completed" {
					todos = append(todos, acp.PlanEntry{Content: it.Content, Status: it.Status})
				}
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"planActive": planActive,
		"tokenUsage": tokenSnap,
		"todos":      todos,
		// running permite à UI reconciliar o estado de "processando" quando um
		// evento WS se perde (reconexão, frame descartado) ou quando um turno
		// encadeado começa depois do turn_done anterior.
		"running": s.hasWorkPending(id),
	})
}

// POST /api/conversations/{id}/compact {focus?}
func (s *Server) handleConversationCompact(w http.ResponseWriter, r *http.Request) {
	if !s.IsNativeEngine() {
		http.Error(w, "compactação nativa disponível apenas no motor nativo", http.StatusBadRequest)
		return
	}
	id := r.PathValue("id")
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}
	conv, err := s.store.GetConversation(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	var req struct {
		Focus string `json:"focus,omitempty"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}

	res, snap, err := s.compactNativeConversation(r.Context(), conv, req.Focus)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":        "ok",
		"compacted":     res.Compacted,
		"removedCount":  res.RemovedCount,
		"retainedCount": res.RetainedCount,
		"tokensBefore":  res.TokensBefore,
		"tokensAfter":   res.TokensAfter,
		"tokenUsage":    snap,
	})
}

func (s *Server) appendNativeMessage(convID string, m llm.Message) {
	if s.store == nil {
		return
	}
	if b, err := json.Marshal(m); err == nil {
		_ = s.store.AppendNativeMessage(convID, string(b))
	}
}

func (s *Server) compactNativeConversation(ctx context.Context, conv *store.Conversation, focus string) (compaction.Result, tokenmeter.Snapshot, error) {
	convLock := s.acquireNativeTurnLock(conv.ID)
	convLock.Lock()
	defer convLock.Unlock()

	history := s.loadNativeHistory(conv.ID, "")
	if len(history) < 2 {
		return compaction.Result{Compacted: false}, tokenmeter.Snapshot{}, fmt.Errorf("histórico insuficiente para compactar (%d mensagens)", len(history))
	}

	modelID := conv.ModelID
	if modelID == "" {
		s.engineMu.RLock()
		modelID = s.engineDefaultModel
		prov := s.engineProvider
		s.engineMu.RUnlock()
		if modelID == "" {
			if prov == "commandcode" {
				modelID = "deepseek/deepseek-v4-flash"
			} else {
				modelID = "deepseek-chat"
			}
		}
	}

	cwd := conv.CWD
	if cwd == "" {
		cwd = s.defaultCWD
	}
	reg := tools.NewRegistry()
	tools.RegisterBuiltin(reg, cwd)

	s.skillsMu.Lock()
	skillsDir := s.userSkillsDir
	s.skillsMu.Unlock()
	managedSkillDirs := s.activeManagedSkillDirs()

	planActive := false
	if s.store != nil {
		planActive, _ = s.store.GetPlanActive(conv.ID)
	}
	sysPrompt := systemprompt.Build(systemprompt.Options{
		CWD:              cwd,
		UserSkillsDir:    skillsDir,
		ManagedSkillDirs: managedSkillDirs,
		ExtraSections:    systemprompt.PlanModeSections(planActive),
	})

	provider := s.newNativeProvider()
	ctxWin := s.resolveModelContextWindow(ctx, provider, modelID)
	meter := tokenmeter.New(ctxWin)
	if s.store != nil {
		if rawSnap, err := s.store.GetTokenSnapshotJSON(conv.ID); err == nil && rawSnap != "" {
			var prev tokenmeter.Snapshot
			if json.Unmarshal([]byte(rawSnap), &prev) == nil {
				meter.Restore(prev)
			}
		}
	}

	toolSchemas := reg.Schemas()
	res, err := compaction.Compact(ctx, provider, history, compaction.Options{
		Model:         modelID,
		SystemPrompt:  sysPrompt,
		Tools:         toolSchemas,
		ContextWindow: ctxWin,
		Focus:         focus,
		Manual:        true,
	})
	if err != nil {
		return compaction.Result{}, tokenmeter.Snapshot{}, err
	}

	if res.Compacted {
		s.replaceNativeHistory(conv.ID, res.History)
	}
	snap := meter.RepriceSurface(sysPrompt, toolSchemas, res.History)
	if s.store != nil {
		if b, merr := json.Marshal(snap); merr == nil {
			_ = s.store.SetTokenSnapshotJSON(conv.ID, string(b))
		}
	}

	s.Broadcast(acp.Event{
		Type:           "context_usage",
		SessionID:      conv.ACPSessionID,
		ConversationID: conv.ID,
		ContextUsage: &acp.ContextUsageEvent{
			UsedTokens:      snap.UsedTokens,
			ProjectedTokens: snap.ProjectedTokens,
			ContextWindow:   snap.ContextWindow,
			Percent:         snap.Percent,
			Anchored:        snap.Anchored,
			Breakdown: acp.ContextBreakdown{
				SystemTokens:  snap.Breakdown.SystemTokens,
				ToolsTokens:   snap.Breakdown.ToolsTokens,
				MessageTokens: snap.Breakdown.MessageTokens,
			},
			Usage: acp.ContextCumulativeUsage{
				UncachedInputTokens: snap.Usage.UncachedInputTokens,
				OutputTokens:        snap.Usage.OutputTokens,
				CacheReadTokens:     snap.Usage.CacheReadTokens,
				ReasoningTokens:     snap.Usage.ReasoningTokens,
				Steps:               snap.Usage.Steps,
			},
		},
	})
	return res, snap, nil
}

// handleNativeSlashCommand processa comandos locais (`/compact`, `/plan`, `/plan off`) no motor nativo.
// Retorna (handled, rewrittenText) onde handled=true indica que a resposta HTTP já foi gravada.
func (s *Server) handleNativeSlashCommand(w http.ResponseWriter, conv *store.Conversation, sessID, trimmed string) (bool, string) {
	if trimmed == "/plan" || trimmed == "/plan off" || strings.HasPrefix(trimmed, "/plan ") {
		arg := strings.TrimSpace(strings.TrimPrefix(trimmed, "/plan"))
		if arg == "off" {
			convLock := s.acquireNativeTurnLock(conv.ID)
			convLock.Lock()
			_ = s.store.SetPlanActive(conv.ID, false)
			_ = s.store.AppendMessage(&store.Message{
				ConversationID: conv.ID,
				Role:           "user",
				Content:        trimmed,
				CreatedAt:      time.Now().UnixMilli(),
			})
			reply := "Modo Plano desativado."
			_ = s.store.AppendMessage(&store.Message{
				ConversationID: conv.ID,
				Role:           "assistant",
				Content:        reply,
				CreatedAt:      time.Now().UnixMilli(),
			})
			s.appendNativeMessage(conv.ID, llm.Message{Role: llm.RoleUser, Content: trimmed})
			s.appendNativeMessage(conv.ID, llm.Message{Role: llm.RoleAssistant, Content: reply})
			convLock.Unlock()
			s.Broadcast(acp.Event{Type: "plan_mode_updated", SessionID: sessID, ConversationID: conv.ID, PlanMode: &acp.PlanModeEvent{Active: false}})
			s.Broadcast(acp.Event{Type: "message_chunk", SessionID: sessID, ConversationID: conv.ID, MessageChunk: &acp.MessageChunk{Text: reply}})
			s.Broadcast(acp.Event{Type: "turn_done", SessionID: sessID, ConversationID: conv.ID, TurnDone: &acp.TurnDone{StopReason: "end_turn"}})

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "started", "conversationId": conv.ID, "sessionId": sessID})
			return true, ""
		}

		_ = s.store.SetPlanActive(conv.ID, true)
		s.Broadcast(acp.Event{Type: "plan_mode_updated", SessionID: sessID, ConversationID: conv.ID, PlanMode: &acp.PlanModeEvent{Active: true}})

		if arg == "" {
			convLock := s.acquireNativeTurnLock(conv.ID)
			convLock.Lock()
			_ = s.store.AppendMessage(&store.Message{
				ConversationID: conv.ID,
				Role:           "user",
				Content:        trimmed,
				CreatedAt:      time.Now().UnixMilli(),
			})
			reply := "Modo Plano ativado. Envie o objetivo ou código para análise; apresentarei um plano estruturado via `exit_plan_mode` antes de editar."
			_ = s.store.AppendMessage(&store.Message{
				ConversationID: conv.ID,
				Role:           "assistant",
				Content:        reply,
				CreatedAt:      time.Now().UnixMilli(),
			})
			s.appendNativeMessage(conv.ID, llm.Message{Role: llm.RoleUser, Content: trimmed})
			s.appendNativeMessage(conv.ID, llm.Message{Role: llm.RoleAssistant, Content: reply})
			convLock.Unlock()
			s.Broadcast(acp.Event{Type: "message_chunk", SessionID: sessID, ConversationID: conv.ID, MessageChunk: &acp.MessageChunk{Text: reply}})
			s.Broadcast(acp.Event{Type: "turn_done", SessionID: sessID, ConversationID: conv.ID, TurnDone: &acp.TurnDone{StopReason: "end_turn"}})

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "started", "conversationId": conv.ID, "sessionId": sessID})
			return true, ""
		}
		// `/plan <instrução>` entra em modo plano e prossegue executando o texto restante como prompt.
		return false, arg
	}

	if trimmed == "/compact" || strings.HasPrefix(trimmed, "/compact ") {
		focus := strings.TrimSpace(strings.TrimPrefix(trimmed, "/compact"))
		_ = s.store.AppendMessage(&store.Message{
			ConversationID: conv.ID,
			Role:           "user",
			Content:        trimmed,
			CreatedAt:      time.Now().UnixMilli(),
		})
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			res, _, err := s.compactNativeConversation(ctx, conv, focus)
			if err != nil {
				msg := "Não foi possível compactar o contexto: " + err.Error()
				_ = s.store.AppendMessage(&store.Message{
					ConversationID: conv.ID,
					Role:           "error",
					Content:        msg,
					CreatedAt:      time.Now().UnixMilli(),
				})
				s.Broadcast(acp.Event{Type: "error", SessionID: sessID, ConversationID: conv.ID, Error: &acp.ErrorEvent{Msg: msg}})
				return
			}
			var notice string
			if res.Compacted {
				notice = fmt.Sprintf("Contexto compactado: %d mensagem(ns) antiga(s) resumida(s) em checkpoint e %d recente(s) preservada(s) (~%d -> ~%d tokens).", res.RemovedCount, res.RetainedCount, res.TokensBefore, res.TokensAfter)
			} else {
				notice = "Nenhuma compactação necessária no momento (histórico curto ou já condensado)."
			}
			_ = s.store.AppendMessage(&store.Message{
				ConversationID: conv.ID,
				Role:           "assistant",
				Content:        notice,
				CreatedAt:      time.Now().UnixMilli(),
			})
			s.Broadcast(acp.Event{Type: "message_chunk", SessionID: sessID, ConversationID: conv.ID, MessageChunk: &acp.MessageChunk{Text: notice}})
			s.Broadcast(acp.Event{Type: "turn_done", SessionID: sessID, ConversationID: conv.ID, TurnDone: &acp.TurnDone{StopReason: "end_turn"}})
		}()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "started", "conversationId": conv.ID, "sessionId": sessID})
		return true, ""
	}

	return false, ""
}
