package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ScheduledTask representa uma tarefa agendada persistida no SQLite.
type ScheduledTask struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Prompt             string `json:"prompt"`
	CWD                string `json:"cwd"`
	ModelID            string `json:"modelId,omitempty"`
	ExecutionMode      string `json:"executionMode"`
	ScheduleExpr       string `json:"scheduleExpr"`
	ReuseConversation  bool   `json:"reuseConversation"`
	NotifyTelegram     bool   `json:"notifyTelegram"`
	Enabled            bool   `json:"enabled"`
	NextRunAt          int64  `json:"nextRunAt"`
	LastRunAt          int64  `json:"lastRunAt"`
	LastStatus         string `json:"lastStatus,omitempty"`
	LastError          string `json:"lastError,omitempty"`
	LastConversationID string `json:"lastConversationId,omitempty"`
	CreatedAt          int64  `json:"createdAt"`
	UpdatedAt          int64  `json:"updatedAt"`
}

// ScheduledRun registra o histórico de uma execução de tarefa agendada.
type ScheduledRun struct {
	ID             int64  `json:"id"`
	TaskID         string `json:"taskId"`
	ConversationID string `json:"conversationId,omitempty"`
	Status         string `json:"status"` // "running", "success", "error"
	Summary        string `json:"summary,omitempty"`
	Error          string `json:"error,omitempty"`
	StartedAt      int64  `json:"startedAt"`
	FinishedAt     int64  `json:"finishedAt"`
}

func (s *Store) migrateSchedules() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	queries := []string{
		`CREATE TABLE IF NOT EXISTS scheduled_tasks (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			prompt TEXT NOT NULL,
			cwd TEXT DEFAULT '',
			model_id TEXT DEFAULT '',
			execution_mode TEXT DEFAULT 'ask',
			schedule_expr TEXT NOT NULL,
			reuse_conversation INTEGER DEFAULT 0,
			notify_telegram INTEGER DEFAULT 0,
			enabled INTEGER DEFAULT 1,
			next_run_at INTEGER DEFAULT 0,
			last_run_at INTEGER DEFAULT 0,
			last_status TEXT DEFAULT '',
			last_error TEXT DEFAULT '',
			last_conversation_id TEXT DEFAULT '',
			created_at INTEGER,
			updated_at INTEGER
		);`,
		`CREATE INDEX IF NOT EXISTS idx_scheduled_due ON scheduled_tasks(enabled, next_run_at);`,
		`CREATE TABLE IF NOT EXISTS scheduled_runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			task_id TEXT NOT NULL,
			conversation_id TEXT DEFAULT '',
			status TEXT NOT NULL,
			summary TEXT DEFAULT '',
			error TEXT DEFAULT '',
			started_at INTEGER,
			finished_at INTEGER,
			FOREIGN KEY(task_id) REFERENCES scheduled_tasks(id) ON DELETE CASCADE
		);`,
		`CREATE INDEX IF NOT EXISTS idx_scheduled_runs_task ON scheduled_runs(task_id, started_at DESC);`,
	}

	for _, q := range queries {
		if _, err := s.db.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

func scanScheduledTask(scan func(dest ...any) error) (*ScheduledTask, error) {
	var t ScheduledTask
	var reuse, notify, enabled int
	err := scan(
		&t.ID, &t.Name, &t.Prompt, &t.CWD, &t.ModelID, &t.ExecutionMode,
		&t.ScheduleExpr, &reuse, &notify, &enabled,
		&t.NextRunAt, &t.LastRunAt, &t.LastStatus, &t.LastError, &t.LastConversationID,
		&t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	t.ReuseConversation = reuse != 0
	t.NotifyTelegram = notify != 0
	t.Enabled = enabled != 0
	return &t, nil
}

const scheduledTaskSelectCols = `
	id, name, prompt, COALESCE(cwd, ''), COALESCE(model_id, ''), COALESCE(execution_mode, 'ask'),
	schedule_expr, COALESCE(reuse_conversation, 0), COALESCE(notify_telegram, 0), COALESCE(enabled, 1),
	COALESCE(next_run_at, 0), COALESCE(last_run_at, 0), COALESCE(last_status, ''), COALESCE(last_error, ''),
	COALESCE(last_conversation_id, ''), COALESCE(created_at, 0), COALESCE(updated_at, 0)`

// ListScheduledTasks lista todas as tarefas agendadas ordenadas por criação/atualização.
func (s *Store) ListScheduledTasks() ([]*ScheduledTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`SELECT ` + scheduledTaskSelectCols + ` FROM scheduled_tasks ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]*ScheduledTask, 0)
	for rows.Next() {
		t, err := scanScheduledTask(rows.Scan)
		if err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

// GetScheduledTask retorna uma tarefa agendada pelo ID.
func (s *Store) GetScheduledTask(id string) (*ScheduledTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row := s.db.QueryRow(`SELECT `+scheduledTaskSelectCols+` FROM scheduled_tasks WHERE id = ?`, id)
	t, err := scanScheduledTask(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("tarefa agendada %s não encontrada", id)
	}
	return t, err
}

// SaveScheduledTask cria ou atualiza uma tarefa agendada.
func (s *Store) SaveScheduledTask(t *ScheduledTask) (*ScheduledTask, error) {
	if t == nil {
		return nil, errors.New("tarefa nula")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UnixMilli()
	if strings.TrimSpace(t.ID) == "" {
		t.ID = uuid.New().String()
		t.CreatedAt = now
	} else {
		var existingCreated int64
		err := s.db.QueryRow(`SELECT COALESCE(created_at, 0) FROM scheduled_tasks WHERE id = ?`, t.ID).Scan(&existingCreated)
		if errors.Is(err, sql.ErrNoRows) {
			t.CreatedAt = now
		} else if err != nil {
			return nil, err
		} else if existingCreated > 0 {
			t.CreatedAt = existingCreated
		}
	}
	t.UpdatedAt = now
	if strings.TrimSpace(t.ExecutionMode) == "" {
		t.ExecutionMode = "ask"
	}

	reuse := 0
	if t.ReuseConversation {
		reuse = 1
	}
	notify := 0
	if t.NotifyTelegram {
		notify = 1
	}
	enabled := 0
	if t.Enabled {
		enabled = 1
	}

	_, err := s.db.Exec(`
		INSERT INTO scheduled_tasks (
			id, name, prompt, cwd, model_id, execution_mode, schedule_expr,
			reuse_conversation, notify_telegram, enabled, next_run_at,
			last_run_at, last_status, last_error, last_conversation_id,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			prompt = excluded.prompt,
			cwd = excluded.cwd,
			model_id = excluded.model_id,
			execution_mode = excluded.execution_mode,
			schedule_expr = excluded.schedule_expr,
			reuse_conversation = excluded.reuse_conversation,
			notify_telegram = excluded.notify_telegram,
			enabled = excluded.enabled,
			next_run_at = excluded.next_run_at,
			updated_at = excluded.updated_at
	`, t.ID, t.Name, t.Prompt, t.CWD, t.ModelID, t.ExecutionMode, t.ScheduleExpr,
		reuse, notify, enabled, t.NextRunAt,
		t.LastRunAt, t.LastStatus, t.LastError, t.LastConversationID,
		t.CreatedAt, t.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return t, nil
}

// SetScheduledTaskEnabled ativa ou pausa uma tarefa agendada e atualiza seu próximo disparo.
func (s *Store) SetScheduledTaskEnabled(id string, enabled bool, nextRunAt int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	en := 0
	if enabled {
		en = 1
	}
	res, err := s.db.Exec(`UPDATE scheduled_tasks SET enabled = ?, next_run_at = ?, updated_at = ? WHERE id = ?`,
		en, nextRunAt, time.Now().UnixMilli(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("tarefa agendada %s não encontrada", id)
	}
	return nil
}

// DeleteScheduledTask remove uma tarefa agendada e seu histórico (CASCADE).
func (s *Store) DeleteScheduledTask(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	res, err := s.db.Exec(`DELETE FROM scheduled_tasks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("tarefa agendada %s não encontrada", id)
	}
	return nil
}

// ListDueScheduledTasks retorna tarefas ativas cujo next_run_at <= nowMs.
func (s *Store) ListDueScheduledTasks(nowMs int64) ([]*ScheduledTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`
		SELECT `+scheduledTaskSelectCols+`
		FROM scheduled_tasks
		WHERE enabled = 1 AND next_run_at > 0 AND next_run_at <= ?
		ORDER BY next_run_at ASC`, nowMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]*ScheduledTask, 0)
	for rows.Next() {
		t, err := scanScheduledTask(rows.Scan)
		if err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

// UpdateScheduledTaskSchedule atualiza next_run_at e enabled após o agendamento de um disparo.
func (s *Store) UpdateScheduledTaskSchedule(id string, nextRunAt int64, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	en := 0
	if enabled {
		en = 1
	}
	_, err := s.db.Exec(`UPDATE scheduled_tasks SET next_run_at = ?, enabled = ?, updated_at = ? WHERE id = ?`,
		nextRunAt, en, time.Now().UnixMilli(), id)
	return err
}

// RecordScheduledRunStart registra o início de uma execução e marca a tarefa como "running".
func (s *Store) RecordScheduledRunStart(taskID, convID string, startedAt int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	res, err := s.db.Exec(`
		INSERT INTO scheduled_runs (task_id, conversation_id, status, started_at, finished_at)
		VALUES (?, ?, 'running', ?, 0)`, taskID, convID, startedAt)
	if err != nil {
		return 0, err
	}
	runID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}

	_, _ = s.db.Exec(`
		UPDATE scheduled_tasks
		SET last_run_at = ?, last_status = 'running', last_error = '', updated_at = ?
		WHERE id = ?`, startedAt, startedAt, taskID)
	return runID, nil
}

// RecordScheduledRunFinish atualiza o histórico e o status final da tarefa após a execução.
func (s *Store) RecordScheduledRunFinish(runID int64, taskID, convID, status, summary, errMsg string, finishedAt int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := s.db.Exec(`
		UPDATE scheduled_runs
		SET conversation_id = ?, status = ?, summary = ?, error = ?, finished_at = ?
		WHERE id = ?`, convID, status, summary, errMsg, finishedAt, runID); err != nil {
		return err
	}

	if convID != "" {
		_, _ = s.db.Exec(`
			UPDATE scheduled_tasks
			SET last_status = ?, last_error = ?, last_conversation_id = ?, updated_at = ?
			WHERE id = ?`, status, errMsg, convID, finishedAt, taskID)
	} else {
		_, _ = s.db.Exec(`
			UPDATE scheduled_tasks
			SET last_status = ?, last_error = ?, updated_at = ?
			WHERE id = ?`, status, errMsg, finishedAt, taskID)
	}
	return nil
}

// ListScheduledRuns lista as execuções recentes de uma tarefa.
func (s *Store) ListScheduledRuns(taskID string, limit int) ([]*ScheduledRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.Query(`
		SELECT id, task_id, COALESCE(conversation_id, ''), status, COALESCE(summary, ''), COALESCE(error, ''),
		       COALESCE(started_at, 0), COALESCE(finished_at, 0)
		FROM scheduled_runs
		WHERE task_id = ?
		ORDER BY started_at DESC, id DESC
		LIMIT ?`, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]*ScheduledRun, 0)
	for rows.Next() {
		var r ScheduledRun
		if err := rows.Scan(&r.ID, &r.TaskID, &r.ConversationID, &r.Status, &r.Summary, &r.Error, &r.StartedAt, &r.FinishedAt); err != nil {
			return nil, err
		}
		list = append(list, &r)
	}
	return list, rows.Err()
}
