package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/scheduler"
	"geminidesktop-go/internal/store"
)

// ExecuteTask implementa scheduler.Runner executando o prompt via RunPromptHeadless.
func (s *Server) ExecuteTask(ctx context.Context, req scheduler.ExecRequest) (scheduler.ExecResult, error) {
	res, err := s.RunPromptHeadless(ctx, HeadlessTurnRequest{
		ConversationID: req.ConversationID,
		CWD:            req.CWD,
		ModelID:        req.ModelID,
		ExecutionMode:  req.ExecutionMode,
		Title:          req.Title,
		Folder:         req.Folder,
		Text:           req.Text,
	})
	shots := s.filterUndeliveredTelegramMedia(res.ConversationID, res.Screenshots)
	media := s.filterUndeliveredTelegramMedia(res.ConversationID, res.MediaFiles)
	s.resetTelegramMediaDelivered(res.ConversationID)
	return scheduler.ExecResult{
		ConversationID: res.ConversationID,
		Text:           res.Text,
		Screenshots:    shots,
		MediaFiles:     media,
	}, err
}

func (s *Server) initScheduler() {
	s.scheduler = scheduler.New(s.store, s)
	s.scheduler.SetCallbacks(
		func(taskID string, run *store.ScheduledRun) {
			s.broadcastJSON(map[string]interface{}{
				"type":   "schedule_run_updated",
				"taskId": taskID,
				"run":    run,
			})
		},
		func(task *store.ScheduledTask, res scheduler.ExecResult, execErr error) {
			if task == nil {
				return
			}
			if execErr != nil {
				s.NotifyDesktop("Tarefa falhou: "+task.Name, snippetOf(execErr.Error()))
				if task.NotifyTelegram && s.telegramBot != nil {
					s.telegramBot.BroadcastToPairedChats(fmt.Sprintf("❌ *Tarefa agendada falhou:* %s\n\n%s", task.Name, execErr.Error()))
				}
				return
			}
			s.NotifyDesktop("Tarefa concluída: "+task.Name, snippetOf(res.Text))
			if task.NotifyTelegram && s.telegramBot != nil {
				msg := strings.TrimSpace(res.Text)
				if msg == "" {
					msg = "Concluída sem texto de resposta."
				}
				s.telegramBot.BroadcastToPairedChats(fmt.Sprintf("⏰ *Tarefa concluída:* %s\n\n%s", task.Name, msg))
				sent := make(map[string]bool)
				for _, shot := range res.Screenshots {
					clean := filepath.Clean(shot)
					if clean != "" && !sent[clean] {
						sent[clean] = true
						s.telegramBot.BroadcastMediaToPairedChats(clean, "📸 "+task.Name)
					}
				}
				for _, mf := range res.MediaFiles {
					clean := filepath.Clean(mf)
					if clean != "" && !sent[clean] {
						sent[clean] = true
						s.telegramBot.BroadcastMediaToPairedChats(clean, "📎 "+filepath.Base(clean))
					}
				}
			}
		},
	)
}

type scheduleRequest struct {
	Name              string `json:"name"`
	Prompt            string `json:"prompt"`
	CWD               string `json:"cwd"`
	ModelID           string `json:"modelId"`
	ExecutionMode     string `json:"executionMode"`
	ScheduleExpr      string `json:"scheduleExpr"`
	ReuseConversation bool   `json:"reuseConversation"`
	NotifyTelegram    bool   `json:"notifyTelegram"`
	Enabled           *bool  `json:"enabled"`
}

func (s *Server) parseAndValidateSchedule(req scheduleRequest, existing *store.ScheduledTask) (*store.ScheduledTask, int, string) {
	name := strings.TrimSpace(req.Name)
	prompt := strings.TrimSpace(req.Prompt)
	expr := strings.TrimSpace(req.ScheduleExpr)
	if name == "" {
		return nil, http.StatusBadRequest, "nome da tarefa é obrigatório"
	}
	if prompt == "" {
		return nil, http.StatusBadRequest, "prompt da tarefa é obrigatório"
	}
	if err := scheduler.ValidateScheduleExpr(expr); err != nil {
		return nil, http.StatusBadRequest, "agendamento inválido: " + err.Error()
	}

	cwd := strings.TrimSpace(req.CWD)
	if cwd != "" {
		if !filepath.IsAbs(cwd) {
			return nil, http.StatusBadRequest, "cwd deve ser um caminho absoluto"
		}
		info, err := os.Stat(cwd)
		if err != nil || !info.IsDir() {
			return nil, http.StatusBadRequest, "diretório cwd inválido ou inexistente"
		}
	}

	mode := strings.ToLower(strings.TrimSpace(req.ExecutionMode))
	if mode == "" {
		mode = config.ExecutionModeAsk
	}
	if !config.IsValidExecutionMode(mode) {
		return nil, http.StatusBadRequest, "executionMode inválido (use ask, full ou total)"
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	} else if existing != nil {
		enabled = existing.Enabled
	}

	var nextRunAt int64
	if enabled {
		next, err := scheduler.NextRun(expr, time.Now())
		if err != nil {
			return nil, http.StatusBadRequest, err.Error()
		}
		if next.IsZero() {
			if scheduler.IsOnceExpr(expr) {
				return nil, http.StatusBadRequest, "o horário informado para execução única já passou"
			}
			return nil, http.StatusBadRequest, "não foi possível calcular próxima execução"
		}
		nextRunAt = next.UnixMilli()
	}

	task := &store.ScheduledTask{
		Name:              name,
		Prompt:            prompt,
		CWD:               cwd,
		ModelID:           strings.TrimSpace(req.ModelID),
		ExecutionMode:     mode,
		ScheduleExpr:      expr,
		ReuseConversation: req.ReuseConversation,
		NotifyTelegram:    req.NotifyTelegram,
		Enabled:           enabled,
		NextRunAt:         nextRunAt,
	}
	if existing != nil {
		task.ID = existing.ID
		task.LastRunAt = existing.LastRunAt
		task.LastStatus = existing.LastStatus
		task.LastError = existing.LastError
		task.LastConversationID = existing.LastConversationID
		task.CreatedAt = existing.CreatedAt
	}
	return task, 0, ""
}

func (s *Server) handleListSchedules(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}
	tasks, err := s.store.ListScheduledTasks()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(tasks)
}

func (s *Server) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}
	var req scheduleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "JSON inválido", http.StatusBadRequest)
		return
	}
	task, status, msg := s.parseAndValidateSchedule(req, nil)
	if status != 0 {
		http.Error(w, msg, status)
		return
	}
	saved, err := s.store.SaveScheduledTask(task)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(saved)
}

func (s *Server) handleUpdateSchedule(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}
	id := r.PathValue("id")
	existing, err := s.store.GetScheduledTask(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	var req scheduleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "JSON inválido", http.StatusBadRequest)
		return
	}
	task, status, msg := s.parseAndValidateSchedule(req, existing)
	if status != 0 {
		http.Error(w, msg, status)
		return
	}
	saved, err := s.store.SaveScheduledTask(task)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(saved)
}

func (s *Server) handleToggleSchedule(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}
	id := r.PathValue("id")
	task, err := s.store.GetScheduledTask(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	var req struct {
		Enabled *bool `json:"enabled"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	nextEnabled := !task.Enabled
	if req.Enabled != nil {
		nextEnabled = *req.Enabled
	}

	var nextRunAt int64
	if nextEnabled {
		next, err := scheduler.NextRun(task.ScheduleExpr, time.Now())
		if err != nil || next.IsZero() {
			http.Error(w, "não foi possível calcular a próxima execução para reativar", http.StatusBadRequest)
			return
		}
		nextRunAt = next.UnixMilli()
	}

	if err := s.store.SetScheduledTaskEnabled(id, nextEnabled, nextRunAt); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	updated, err := s.store.GetScheduledTask(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(updated)
}

func (s *Server) handleRunScheduleNow(w http.ResponseWriter, r *http.Request) {
	if s.scheduler == nil {
		http.Error(w, "agendador indisponível", http.StatusInternalServerError)
		return
	}
	id := r.PathValue("id")
	if err := s.scheduler.TriggerNow(id); err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "não encontrada") {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "taskId": id})
}

func (s *Server) handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}
	id := r.PathValue("id")
	if err := s.store.DeleteScheduledTask(id); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"ok": true})
}

func (s *Server) handleListScheduleRuns(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}
	id := r.PathValue("id")
	if _, err := s.store.GetScheduledTask(id); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	runs, err := s.store.ListScheduledRuns(id, 30)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(runs)
}
