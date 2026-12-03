package scheduler

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"geminidesktop-go/internal/store"
)

type mockRunner struct {
	calls atomic.Int32
	delay time.Duration
	err   error
}

func (m *mockRunner) ExecuteTask(ctx context.Context, req ExecRequest) (ExecResult, error) {
	m.calls.Add(1)
	if m.delay > 0 {
		select {
		case <-time.After(m.delay):
		case <-ctx.Done():
			return ExecResult{}, ctx.Err()
		}
	}
	if m.err != nil {
		return ExecResult{ConversationID: "conv-err"}, m.err
	}
	convID := req.ConversationID
	if convID == "" {
		convID = "conv-new"
	}
	return ExecResult{
		ConversationID: convID,
		Text:           "Resumo concluído com sucesso.",
	}, nil
}

func TestScheduler_TickAndOnce(t *testing.T) {
	st, err := store.NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("falha ao abrir store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	runner := &mockRunner{}
	sched := New(st, runner)

	doneCh := make(chan string, 2)
	sched.SetCallbacks(func(taskID string, run *store.ScheduledRun) {
		if run.Status == "success" || run.Status == "error" {
			doneCh <- run.Status
		}
	}, nil)

	task, err := st.SaveScheduledTask(&store.ScheduledTask{
		Name:          "Checagem única",
		Prompt:        "Verificar status",
		ExecutionMode: "full",
		ScheduleExpr:  "once:" + itoa64(now.Add(time.Minute).UnixMilli()),
		Enabled:       true,
		NextRunAt:     now.Add(-time.Second).UnixMilli(), // já vencida
	})
	if err != nil {
		t.Fatalf("falha ao salvar tarefa: %v", err)
	}

	sched.Tick()

	select {
	case status := <-doneCh:
		if status != "success" {
			t.Fatalf("esperava success, obteve %s", status)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timeout aguardando execução da tarefa")
	}

	if runner.calls.Load() != 1 {
		t.Fatalf("esperava 1 execução, obteve %d", runner.calls.Load())
	}

	updated, err := st.GetScheduledTask(task.ID)
	if err != nil {
		t.Fatalf("falha ao recarregar tarefa: %v", err)
	}
	if updated.Enabled {
		t.Fatalf("tarefa once deveria ficar desabilitada após disparo")
	}
	if updated.LastStatus != "success" || updated.LastConversationID != "conv-new" {
		t.Fatalf("estado inesperado: %+v", updated)
	}

	runs, err := st.ListScheduledRuns(task.ID, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("esperava 1 run registrado, obteve %d (%v)", len(runs), err)
	}
}

func TestScheduler_PreventOverlap(t *testing.T) {
	st, err := store.NewStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("falha ao abrir store: %v", err)
	}
	defer st.Close()

	runner := &mockRunner{delay: 150 * time.Millisecond}
	sched := New(st, runner)

	task, err := st.SaveScheduledTask(&store.ScheduledTask{
		Name:         "Lenta",
		Prompt:       "Executar",
		ScheduleExpr: "@every 5m",
		Enabled:      true,
		NextRunAt:    time.Now().Add(time.Minute).UnixMilli(),
	})
	if err != nil {
		t.Fatalf("erro ao salvar: %v", err)
	}

	if err := sched.TriggerNow(task.ID); err != nil {
		t.Fatalf("primeiro TriggerNow falhou: %v", err)
	}
	if err := sched.TriggerNow(task.ID); err == nil {
		t.Fatalf("segundo TriggerNow simultâneo deveria ser rejeitado")
	}

	time.Sleep(250 * time.Millisecond)
	if runner.calls.Load() != 1 {
		t.Fatalf("esperava exatamente 1 execução, obteve %d", runner.calls.Load())
	}
}
