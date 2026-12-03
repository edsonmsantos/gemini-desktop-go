package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// TelegramChat representa um chat autorizado a controlar o Gemini Desktop via Telegram.
type TelegramChat struct {
	ChatID               int64  `json:"chatId"`
	Username             string `json:"username,omitempty"`
	FirstName            string `json:"firstName,omitempty"`
	ActiveConversationID string `json:"activeConversationId,omitempty"`
	DefaultCWD           string `json:"defaultCwd,omitempty"`
	ExecutionMode        string `json:"executionMode"`
	ModelID              string `json:"modelId,omitempty"`
	PairedAt             int64  `json:"pairedAt"`
	LastMessageAt        int64  `json:"lastMessageAt"`
}

func (s *Store) migrateTelegram() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	query := `CREATE TABLE IF NOT EXISTS telegram_chats (
		chat_id INTEGER PRIMARY KEY,
		username TEXT DEFAULT '',
		first_name TEXT DEFAULT '',
		active_conversation_id TEXT DEFAULT '',
		default_cwd TEXT DEFAULT '',
		execution_mode TEXT DEFAULT 'ask',
		model_id TEXT DEFAULT '',
		paired_at INTEGER,
		last_message_at INTEGER
	);`
	if _, err := s.db.Exec(query); err != nil {
		return err
	}
	// Migração incremental para bancos existentes antes da coluna model_id
	_, _ = s.db.Exec(`ALTER TABLE telegram_chats ADD COLUMN model_id TEXT DEFAULT ''`)
	return nil
}

// ListTelegramChats retorna todos os chats autorizados ordenados pelo mais recente.
func (s *Store) ListTelegramChats() ([]*TelegramChat, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`
		SELECT chat_id, COALESCE(username, ''), COALESCE(first_name, ''),
		       COALESCE(active_conversation_id, ''), COALESCE(default_cwd, ''),
		       COALESCE(execution_mode, 'ask'), COALESCE(model_id, ''),
		       COALESCE(paired_at, 0), COALESCE(last_message_at, 0)
		FROM telegram_chats
		ORDER BY last_message_at DESC, paired_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]*TelegramChat, 0)
	for rows.Next() {
		var c TelegramChat
		if err := rows.Scan(&c.ChatID, &c.Username, &c.FirstName, &c.ActiveConversationID, &c.DefaultCWD, &c.ExecutionMode, &c.ModelID, &c.PairedAt, &c.LastMessageAt); err != nil {
			return nil, err
		}
		list = append(list, &c)
	}
	return list, rows.Err()
}

// GetTelegramChat busca um chat autorizado pelo ID. Retorna erro se não estiver pareado.
func (s *Store) GetTelegramChat(chatID int64) (*TelegramChat, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	row := s.db.QueryRow(`
		SELECT chat_id, COALESCE(username, ''), COALESCE(first_name, ''),
		       COALESCE(active_conversation_id, ''), COALESCE(default_cwd, ''),
		       COALESCE(execution_mode, 'ask'), COALESCE(model_id, ''),
		       COALESCE(paired_at, 0), COALESCE(last_message_at, 0)
		FROM telegram_chats WHERE chat_id = ?`, chatID)
	var c TelegramChat
	err := row.Scan(&c.ChatID, &c.Username, &c.FirstName, &c.ActiveConversationID, &c.DefaultCWD, &c.ExecutionMode, &c.ModelID, &c.PairedAt, &c.LastMessageAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("chat %d não autorizado", chatID)
	}
	return &c, err
}

// UpsertTelegramChat insere ou atualiza um chat autorizado.
func (s *Store) UpsertTelegramChat(c *TelegramChat) error {
	if c == nil || c.ChatID == 0 {
		return errors.New("chat_id inválido")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UnixMilli()
	if c.PairedAt == 0 {
		c.PairedAt = now
	}
	if c.LastMessageAt == 0 {
		c.LastMessageAt = now
	}
	if strings.TrimSpace(c.ExecutionMode) == "" {
		c.ExecutionMode = "ask"
	}

	_, err := s.db.Exec(`
		INSERT INTO telegram_chats (
			chat_id, username, first_name, active_conversation_id,
			default_cwd, execution_mode, model_id, paired_at, last_message_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(chat_id) DO UPDATE SET
			username = excluded.username,
			first_name = excluded.first_name,
			active_conversation_id = CASE WHEN excluded.active_conversation_id != '' THEN excluded.active_conversation_id ELSE telegram_chats.active_conversation_id END,
			default_cwd = CASE WHEN excluded.default_cwd != '' THEN excluded.default_cwd ELSE telegram_chats.default_cwd END,
			execution_mode = CASE WHEN excluded.execution_mode != '' THEN excluded.execution_mode ELSE telegram_chats.execution_mode END,
			model_id = CASE WHEN excluded.model_id != '' THEN excluded.model_id ELSE telegram_chats.model_id END,
			last_message_at = excluded.last_message_at
	`, c.ChatID, c.Username, c.FirstName, c.ActiveConversationID, c.DefaultCWD, c.ExecutionMode, c.ModelID, c.PairedAt, c.LastMessageAt)
	return err
}

// UpdateTelegramChatSession atualiza a conversa ativa vinculada ao chat.
func (s *Store) UpdateTelegramChatSession(chatID int64, convID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`UPDATE telegram_chats SET active_conversation_id = ?, last_message_at = ? WHERE chat_id = ?`,
		convID, time.Now().UnixMilli(), chatID)
	return err
}

// UpdateTelegramChatCWD atualiza o diretório de trabalho padrão do chat.
func (s *Store) UpdateTelegramChatCWD(chatID int64, cwd string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`UPDATE telegram_chats SET default_cwd = ?, last_message_at = ? WHERE chat_id = ?`,
		cwd, time.Now().UnixMilli(), chatID)
	return err
}

// UpdateTelegramChatMode atualiza o modo de execução do chat.
func (s *Store) UpdateTelegramChatMode(chatID int64, mode string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`UPDATE telegram_chats SET execution_mode = ?, last_message_at = ? WHERE chat_id = ?`,
		mode, time.Now().UnixMilli(), chatID)
	return err
}

// UpdateTelegramChatModel atualiza o modelo preferido vinculado ao chat.
func (s *Store) UpdateTelegramChatModel(chatID int64, modelID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`UPDATE telegram_chats SET model_id = ?, last_message_at = ? WHERE chat_id = ?`,
		modelID, time.Now().UnixMilli(), chatID)
	return err
}

// TouchTelegramChat atualiza metadados e timestamp de última mensagem do chat.
func (s *Store) TouchTelegramChat(chatID int64, username, firstName string, ts int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ts == 0 {
		ts = time.Now().UnixMilli()
	}
	_, err := s.db.Exec(`UPDATE telegram_chats SET username = ?, first_name = ?, last_message_at = ? WHERE chat_id = ?`,
		username, firstName, ts, chatID)
	return err
}

// DeleteTelegramChat remove a autorização de um chat.
func (s *Store) DeleteTelegramChat(chatID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM telegram_chats WHERE chat_id = ?`, chatID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("chat %d não encontrado", chatID)
	}
	return nil
}
