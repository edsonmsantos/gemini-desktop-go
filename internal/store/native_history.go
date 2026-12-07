package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

func (s *Store) migrateNativeHistory() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS native_messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			conversation_id TEXT NOT NULL,
			seq INTEGER NOT NULL,
			payload_json TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			FOREIGN KEY(conversation_id) REFERENCES conversations(id) ON DELETE CASCADE
		);
		CREATE INDEX IF NOT EXISTS idx_native_messages_conv ON native_messages(conversation_id, seq);

		CREATE TABLE IF NOT EXISTS conversation_state (
			conversation_id TEXT PRIMARY KEY,
			plan_active INTEGER NOT NULL DEFAULT 0,
			token_snapshot_json TEXT NOT NULL DEFAULT '',
			todos_json TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL,
			FOREIGN KEY(conversation_id) REFERENCES conversations(id) ON DELETE CASCADE
		);
	`)
	return err
}

// AppendNativeMessage grava um item estruturado (llm.Message JSON) do motor nativo de forma atômica.
func (s *Store) AppendNativeMessage(convID, payloadJSON string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, err := s.db.Exec(
		`INSERT INTO native_messages (conversation_id, seq, payload_json, created_at)
		 VALUES (?, COALESCE((SELECT MAX(seq) FROM native_messages WHERE conversation_id = ?), 0) + 1, ?, ?)`,
		convID, convID, payloadJSON, time.Now().UnixMilli(),
	)
	return err
}

// ReplaceNativeMessages substitui atomicamente todo o histórico nativo da conversa
// após uma operação de compactação (checkpoint + cauda recente).
func (s *Store) ReplaceNativeMessages(convID string, payloads []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	if _, err = tx.Exec(`DELETE FROM native_messages WHERE conversation_id = ?`, convID); err != nil {
		return err
	}

	now := time.Now().UnixMilli()
	stmt, err := tx.Prepare(`INSERT INTO native_messages (conversation_id, seq, payload_json, created_at) VALUES (?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for i, p := range payloads {
		if _, err = stmt.Exec(convID, i+1, p, now); err != nil {
			return err
		}
	}
	err = tx.Commit()
	return err
}

// GetNativeMessages retorna todos os payloads JSON ordenados do histórico nativo.
func (s *Store) GetNativeMessages(convID string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`SELECT payload_json FROM native_messages WHERE conversation_id = ? ORDER BY seq ASC, id ASC`, convID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// TruncateNativeMessagesAfter mantém apenas os primeiros keepCount registros nativos.
func (s *Store) TruncateNativeMessagesAfter(convID string, keepCount int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if keepCount <= 0 {
		_, err := s.db.Exec(`DELETE FROM native_messages WHERE conversation_id = ?`, convID)
		return err
	}
	_, err := s.db.Exec(`
		DELETE FROM native_messages
		WHERE conversation_id = ? AND seq > ?
	`, convID, keepCount)
	return err
}

// RewindLastUserTurnNativeMessages remove a última mensagem role="user" e tudo o que veio depois dela
// em `native_messages` (usado por regenerate/edit no motor nativo).
func (s *Store) RewindLastUserTurnNativeMessages(convID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`SELECT seq, payload_json FROM native_messages WHERE conversation_id = ? ORDER BY seq ASC, id ASC`, convID)
	if err != nil {
		return err
	}
	type entry struct {
		seq int
		raw string
	}
	var list []entry
	for rows.Next() {
		var e entry
		if scanErr := rows.Scan(&e.seq, &e.raw); scanErr != nil {
			rows.Close()
			return scanErr
		}
		list = append(list, e)
	}
	rows.Close()
	if len(list) == 0 {
		return nil
	}

	cutSeq := -1
	for i := len(list) - 1; i >= 0; i-- {
		var hdr struct {
			Role string `json:"role"`
		}
		if json.Unmarshal([]byte(list[i].raw), &hdr) == nil && hdr.Role == "user" {
			cutSeq = list[i].seq
			break
		}
	}
	if cutSeq < 0 {
		return nil
	}
	_, err = s.db.Exec(`DELETE FROM native_messages WHERE conversation_id = ? AND seq >= ?`, convID, cutSeq)
	return err
}

// GetPlanActive informa se o Modo Plano está ativo na conversa.
func (s *Store) GetPlanActive(convID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var v int
	err := s.db.QueryRow(`SELECT plan_active FROM conversation_state WHERE conversation_id = ?`, convID).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return v != 0, nil
}

// SetPlanActive atualiza o estado durável do Modo Plano na conversa.
func (s *Store) SetPlanActive(convID string, active bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	v := 0
	if active {
		v = 1
	}
	_, err := s.db.Exec(`
		INSERT INTO conversation_state (conversation_id, plan_active, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(conversation_id) DO UPDATE SET
			plan_active = excluded.plan_active,
			updated_at = excluded.updated_at
	`, convID, v, time.Now().UnixMilli())
	return err
}

// GetTokenSnapshotJSON recupera o JSON do último TokenMeter Snapshot salvo para a conversa.
func (s *Store) GetTokenSnapshotJSON(convID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var raw string
	err := s.db.QueryRow(`SELECT token_snapshot_json FROM conversation_state WHERE conversation_id = ?`, convID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return raw, err
}

// SetTokenSnapshotJSON persiste o JSON atualizado do TokenMeter Snapshot para a conversa.
func (s *Store) SetTokenSnapshotJSON(convID, rawJSON string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, err := s.db.Exec(`
		INSERT INTO conversation_state (conversation_id, token_snapshot_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(conversation_id) DO UPDATE SET
			token_snapshot_json = excluded.token_snapshot_json,
			updated_at = excluded.updated_at
	`, convID, rawJSON, time.Now().UnixMilli())
	return err
}

// GetConversationTodosJSON recupera o último checklist de tarefas persistido da conversa.
func (s *Store) GetConversationTodosJSON(convID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var raw string
	err := s.db.QueryRow(`SELECT todos_json FROM conversation_state WHERE conversation_id = ?`, convID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return raw, err
}

// SetConversationTodosJSON persiste o checklist de tarefas atual da conversa.
func (s *Store) SetConversationTodosJSON(convID, rawJSON string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, err := s.db.Exec(`
		INSERT INTO conversation_state (conversation_id, todos_json, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(conversation_id) DO UPDATE SET
			todos_json = excluded.todos_json,
			updated_at = excluded.updated_at
	`, convID, rawJSON, time.Now().UnixMilli())
	return err
}

// UsageTotals soma o uso acumulado (tokens/passos) de todas as conversas com
// snapshot salvo. Usado apenas pela telemetria — nunca retorna conteúdo.
func (s *Store) UsageTotals() ([]CumulativeUsageRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`SELECT token_snapshot_json FROM conversation_state WHERE token_snapshot_json != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []CumulativeUsageRow
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var snap struct {
			Usage struct {
				UncachedInputTokens int `json:"uncachedInputTokens"`
				OutputTokens        int `json:"outputTokens"`
				CacheReadTokens     int `json:"cacheReadTokens"`
				Steps               int `json:"steps"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(raw), &snap) != nil {
			continue
		}
		out = append(out, CumulativeUsageRow{
			UncachedInputTokens: snap.Usage.UncachedInputTokens,
			OutputTokens:        snap.Usage.OutputTokens,
			CacheReadTokens:     snap.Usage.CacheReadTokens,
			Steps:               snap.Usage.Steps,
		})
	}
	return out, rows.Err()
}

// CumulativeUsageRow é uma linha de uso acumulado por conversa.
type CumulativeUsageRow struct {
	UncachedInputTokens int
	OutputTokens        int
	CacheReadTokens     int
	Steps               int
}
