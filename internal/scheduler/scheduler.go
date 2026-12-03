package scheduler

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"geminidesktop-go/internal/store"
)

// ExecRequest descreve os dados necessários para executar uma tarefa agendada.
type ExecRequest struct {
	ConversationID string
	CWD            string
	ModelID        string
	ExecutionMode  string
	Title          string
	Folder         string
	Text           string
}

// ExecResult retorna a conversa usada e o resultado consolidado (texto e mídias).
type ExecResult struct {
	ConversationID string
	Text           string
	Screenshots    []string
	MediaFiles     []string
}

// Runner abstrai a execução de turnos para permitir testes isolados.
type Runner interface {
	ExecuteTask(ctx context.Context, req ExecRequest) (ExecResult, error)
}

// Scheduler dispara tarefas agendadas salvas no SQLite quando atingem o horário.
type Scheduler struct {
	store       *store.Store
	runner      Runner
	pollEvery   time.Duration
	taskTimeout time.Duration
	nowFn       func() time.Time

	onRunUpdate func(taskID string, run *store.ScheduledRun)
	onNotify    func(task *store.ScheduledTask, res ExecResult, err error)

	mu        sync.Mutex
	started   bool
	stopCh    chan struct{}
	wg        sync.WaitGroup
	running   map[string]bool
	semaphore chan struct{}
}

// New cria um agendador de tarefas.
func New(st *store.Store, runner Runner) *Scheduler {
	return &Scheduler{
		store:       st,
		runner:      runner,
		pollEvery:   15 * time.Second,
		taskTimeout: 15 * time.Minute,
		nowFn:       time.Now,
		running:     make(map[string]bool),
		semaphore:   make(chan struct{}, 2),
	}
}

// SetCallbacks registra hooks de notificação e atualização para a UI/Telegram.
func (s *Scheduler) SetCallbacks(onRunUpdate func(string, *store.ScheduledRun), onNotify func(*store.ScheduledTask, ExecResult, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onRunUpdate = onRunUpdate
	s.onNotify = onNotify
}

// Start inicia o loop de verificação em segundo plano.
func (s *Scheduler) Start() {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.stopCh = make(chan struct{})
	stopCh := s.stopCh
	pollEvery := s.pollEvery
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		// Primeira checagem logo após o boot.
		select {
		case <-stopCh:
			return
		case <-time.After(3 * time.Second):
		}
		s.Tick()

		ticker := time.NewTicker(pollEvery)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				s.Tick()
			}
		}
	}()
}

// Stop interrompe o agendador e aguarda as goroutines ativas finalizarem brevemente.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return
	}
	s.started = false
	close(s.stopCh)
	s.mu.Unlock()
	s.wg.Wait()
}

// Tick verifica tarefas vencidas e dispara cada uma de forma assíncrona.
func (s *Scheduler) Tick() {
	if s.store == nil || s.runner == nil {
		return
	}
	now := s.nowFn()
	tasks, err := s.store.ListDueScheduledTasks(now.UnixMilli())
	if err != nil {
		log.Printf("[scheduler] falha ao consultar tarefas vencidas: %v", err)
		return
	}
	for _, task := range tasks {
		s.dispatch(task, true)
	}
}

// TriggerNow dispara imediatamente uma tarefa pelo ID (ignora estado pausado).
func (s *Scheduler) TriggerNow(taskID string) error {
	if s.store == nil || s.runner == nil {
		return fmt.Errorf("agendador indisponível")
	}
	task, err := s.store.GetScheduledTask(taskID)
	if err != nil {
		return err
	}
	if !s.dispatch(task, false) {
		return fmt.Errorf("a tarefa %q já está em execução", task.Name)
	}
	return nil
}

func (s *Scheduler) dispatch(task *store.ScheduledTask, advanceSchedule bool) bool {
	s.mu.Lock()
	if s.running[task.ID] {
		s.mu.Unlock()
		return false
	}
	s.running[task.ID] = true
	stopCh := s.stopCh
	onRunUpdate := s.onRunUpdate
	onNotify := s.onNotify
	s.mu.Unlock()

	if advanceSchedule {
		now := s.nowFn()
		if IsOnceExpr(task.ScheduleExpr) {
			_ = s.store.UpdateScheduledTaskSchedule(task.ID, 0, false)
		} else {
			nextTime, err := NextRun(task.ScheduleExpr, now)
			if err != nil || nextTime.IsZero() {
				_ = s.store.UpdateScheduledTaskSchedule(task.ID, 0, false)
			} else {
				_ = s.store.UpdateScheduledTaskSchedule(task.ID, nextTime.UnixMilli(), task.Enabled)
			}
		}
	}

	s.wg.Add(1)
	go func(t *store.ScheduledTask) {
		defer s.wg.Done()
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[scheduler] panic recuperado na tarefa %s: %v", t.ID, r)
			}
			s.mu.Lock()
			delete(s.running, t.ID)
			s.mu.Unlock()
		}()

		select {
		case s.semaphore <- struct{}{}:
			defer func() { <-s.semaphore }()
		case <-stopCh:
			return
		}

		s.execute(t, onRunUpdate, onNotify)
	}(task)

	return true
}

func (s *Scheduler) execute(task *store.ScheduledTask, onRunUpdate func(string, *store.ScheduledRun), onNotify func(*store.ScheduledTask, ExecResult, error)) {
	startedAt := s.nowFn().UnixMilli()
	convID := ""
	if task.ReuseConversation && strings.TrimSpace(task.LastConversationID) != "" {
		convID = task.LastConversationID
	}

	runID, err := s.store.RecordScheduledRunStart(task.ID, convID, startedAt)
	if err != nil {
		log.Printf("[scheduler] falha ao registrar início da tarefa %s: %v", task.ID, err)
	}
	if onRunUpdate != nil {
		onRunUpdate(task.ID, &store.ScheduledRun{
			ID:             runID,
			TaskID:         task.ID,
			ConversationID: convID,
			Status:         "running",
			StartedAt:      startedAt,
		})
	}

	ctx, cancel := context.WithTimeout(context.Background(), s.taskTimeout)
	defer cancel()

	res, execErr := s.runner.ExecuteTask(ctx, ExecRequest{
		ConversationID: convID,
		CWD:            task.CWD,
		ModelID:        task.ModelID,
		ExecutionMode:  task.ExecutionMode,
		Title:          "⏰ " + task.Name,
		Folder:         "Automações",
		Text:           task.Prompt,
	})

	finishedAt := s.nowFn().UnixMilli()
	finalConvID := res.ConversationID
	if finalConvID == "" {
		finalConvID = convID
	}
	status := "success"
	errMsg := ""
	summary := compactSummary(res.Text)
	if execErr != nil {
		status = "error"
		errMsg = execErr.Error()
		if summary == "" {
			summary = errMsg
		}
	}

	if runID > 0 {
		_ = s.store.RecordScheduledRunFinish(runID, task.ID, finalConvID, status, summary, errMsg, finishedAt)
	}

	if onRunUpdate != nil {
		onRunUpdate(task.ID, &store.ScheduledRun{
			ID:             runID,
			TaskID:         task.ID,
			ConversationID: finalConvID,
			Status:         status,
			Summary:        summary,
			Error:          errMsg,
			StartedAt:      startedAt,
			FinishedAt:     finishedAt,
		})
	}
	if onNotify != nil {
		onNotify(task, res, execErr)
	}
}

func compactSummary(text string) string {
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if len(runes) > 300 {
		return string(runes[:300]) + "..."
	}
	return text
}
