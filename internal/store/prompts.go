package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// SavedPrompt representa um prompt reutilizável salvo pelo usuário
type SavedPrompt struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	Scope     string `json:"scope,omitempty"` // "user" (default) ou "dev"
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

// migratePrompts cria a tabela saved_prompts e índices necessários
func (s *Store) migratePrompts() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	query := `CREATE TABLE IF NOT EXISTS saved_prompts (
		id TEXT PRIMARY KEY,
		title TEXT NOT NULL,
		content TEXT NOT NULL,
		scope TEXT DEFAULT 'user',
		created_at INTEGER,
		updated_at INTEGER
	);
	CREATE INDEX IF NOT EXISTS idx_saved_prompts_updated ON saved_prompts(updated_at DESC);`

	if _, err := s.db.Exec(query); err != nil {
		return err
	}

	// Adiciona coluna scope caso tabela já existisse
	_, _ = s.db.Exec(`ALTER TABLE saved_prompts ADD COLUMN scope TEXT DEFAULT 'user';`)
	_, _ = s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_saved_prompts_scope ON saved_prompts(scope);`)

	return nil
}

// SeedDevPrompts insere os prompts dev de sistema caso ainda não existam
func (s *Store) SeedDevPrompts() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seedDevPromptsLocked()
}

func (s *Store) seedDevPromptsLocked() error {
	seeds := []struct {
		id      string
		title   string
		content string
	}{
		{"seed-dev-plan", "/plan", "Crie um plano de implementação detalhado em fases, com análise de impacto, riscos e critérios de teste."},
		{"seed-dev-review", "/review", "Revise as alterações recentes do código procurando por vulnerabilidades, regressões, edge cases e conformidade arquitetural."},
		{"seed-dev-test", "/test", "Escreva uma bateria completa de testes unitários e de integração cobrindo os caminhos felizes e de erro para o módulo recente."},
		{"seed-dev-commit", "/commit", "Gere uma mensagem de commit convencional (Conventional Commits) clara e descritiva para as alterações preparadas."},
	}
	now := time.Now().UnixMilli()
	for _, seed := range seeds {
		query := `INSERT OR IGNORE INTO saved_prompts (id, title, content, scope, created_at, updated_at) VALUES (?, ?, ?, 'dev', ?, ?)`
		_, _ = s.db.Exec(query, seed.id, seed.title, seed.content, now, now)
	}
	return nil
}

// ListSavedPrompts retorna todos os prompts salvos ordenados por updated_at DESC.
// Retorna slice vazio não-nulo caso nenhum prompt exista.
func (s *Store) ListSavedPrompts() ([]*SavedPrompt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	query := `SELECT id, title, content, COALESCE(scope, 'user'), created_at, updated_at FROM saved_prompts ORDER BY updated_at DESC`
	rows, err := s.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]*SavedPrompt, 0)
	for rows.Next() {
		var p SavedPrompt
		if err := rows.Scan(&p.ID, &p.Title, &p.Content, &p.Scope, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		list = append(list, &p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return list, nil
}

// GetSavedPrompt busca um prompt salvo pelo seu ID
func (s *Store) GetSavedPrompt(id string) (*SavedPrompt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	query := `SELECT id, title, content, COALESCE(scope, 'user'), created_at, updated_at FROM saved_prompts WHERE id = ?`
	row := s.db.QueryRow(query, id)

	var p SavedPrompt
	err := row.Scan(&p.ID, &p.Title, &p.Content, &p.Scope, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("prompt %s não encontrado", id)
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// SaveSavedPrompt insere se ID for vazio ou atualiza o registro caso contrário
func (s *Store) SaveSavedPrompt(p *SavedPrompt) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UnixMilli()
	scope := p.Scope
	if scope == "" {
		scope = "user"
	}
	p.Scope = scope

	if p.ID == "" {
		p.ID = uuid.New().String()
		if p.CreatedAt == 0 {
			p.CreatedAt = now
		}
		if p.UpdatedAt == 0 {
			p.UpdatedAt = now
		}
		query := `INSERT INTO saved_prompts (id, title, content, scope, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`
		_, err := s.db.Exec(query, p.ID, p.Title, p.Content, scope, p.CreatedAt, p.UpdatedAt)
		return err
	}

	p.UpdatedAt = now
	query := `UPDATE saved_prompts SET title = ?, content = ?, scope = ?, updated_at = ? WHERE id = ?`
	res, err := s.db.Exec(query, p.Title, p.Content, scope, p.UpdatedAt, p.ID)
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err == nil && rows == 0 {
		// Se não existia, tenta inserir com o ID fornecido
		if p.CreatedAt == 0 {
			p.CreatedAt = now
		}
		insertQuery := `INSERT INTO saved_prompts (id, title, content, scope, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`
		_, err = s.db.Exec(insertQuery, p.ID, p.Title, p.Content, scope, p.CreatedAt, p.UpdatedAt)
		return err
	}
	return nil
}

// DeleteSavedPrompt remove o prompt pelo ID
func (s *Store) DeleteSavedPrompt(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, err := s.db.Exec(`DELETE FROM saved_prompts WHERE id = ?`, id)
	return err
}
