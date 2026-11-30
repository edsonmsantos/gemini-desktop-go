package cachestore_test

import (
	"database/sql"
	"encoding/base64"
	"path/filepath"
	"testing"
	"time"

	"github.com/edsonmsantos/browser-bridge/cachestore"
	_ "modernc.org/sqlite"
)

func TestCacheStore_LegacySchemaAndOperations(t *testing.T) {
	tempDir := t.TempDir()
	dbPath := filepath.Join(tempDir, "cache.db")

	// 1. Cria DB com o schema antigo explicitamente para testar que abre sem migração
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("falha ao criar DB de teste: %v", err)
	}
	_, err = db.Exec(`
		CREATE TABLE page_cache (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			url TEXT NOT NULL,
			domain TEXT NOT NULL,
			title TEXT,
			content_type TEXT NOT NULL,
			payload TEXT,
			image_rel_path TEXT,
			mime_type TEXT,
			size_bytes INTEGER NOT NULL,
			token_estimate INTEGER NOT NULL,
			created_at INTEGER NOT NULL
		);
	`)
	if err != nil {
		t.Fatalf("falha ao inicializar schema legado: %v", err)
	}
	db.Close()

	// 2. Abre o cachestore usando o diretório
	cm, err := cachestore.NewCacheManager(tempDir)
	if err != nil {
		t.Fatalf("falha ao abrir CacheManager: %v", err)
	}
	defer cm.Close()

	// 3. Salva entrada com texto
	id1, err := cm.Save(cachestore.SaveEntry{
		URL:         "https://example.com/test",
		Title:       "Example Test",
		ContentType: "content",
		Payload:     "Hello cache content world",
	})
	if err != nil {
		t.Fatalf("falha no Save id1: %v", err)
	}
	if id1 <= 0 {
		t.Fatalf("id inválido retornado: %d", id1)
	}

	// 4. Teste de Dedupe temporal (2s): segundo save imediato com mesma URL e contentType retorna mesmo ID
	id2, err := cm.Save(cachestore.SaveEntry{
		URL:         "https://example.com/test",
		Title:       "Example Test",
		ContentType: "content",
		Payload:     "Hello duplicate",
	})
	if err != nil {
		t.Fatalf("falha no Save dedupe: %v", err)
	}
	if id1 != id2 {
		t.Fatalf("esperava dedupe retornando mesmo id (%d), obteve %d", id1, id2)
	}

	// 5. Salva imagem PNG com magic bytes
	pngBytes := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00}
	pngB64 := base64.StdEncoding.EncodeToString(pngBytes)

	imgId, err := cm.Save(cachestore.SaveEntry{
		URL:         "https://img.test/pic.png",
		Title:       "PNG Test",
		ContentType: "screenshot",
		ImageBase64: pngB64,
	})
	if err != nil {
		t.Fatalf("falha ao salvar imagem: %v", err)
	}

	// 6. GetByID com imagem
	detail, err := cm.GetByID(imgId, true)
	if err != nil {
		t.Fatalf("falha no GetByID: %v", err)
	}
	if detail == nil {
		t.Fatal("esperava detalhe encontrado, obteve nil")
	}
	if detail.MimeType != "image/png" {
		t.Fatalf("esperava mime image/png, obteve %s", detail.MimeType)
	}
	if detail.ImageBase64 == nil || *detail.ImageBase64 != pngB64 {
		t.Fatalf("esperava imagem base64 preservada")
	}

	// 7. Query e Stats
	stats, err := cm.Stats()
	if err != nil {
		t.Fatalf("falha no Stats: %v", err)
	}
	if stats.TotalEntries != 2 {
		t.Fatalf("esperava 2 entradas, obteve %d", stats.TotalEntries)
	}

	queries, err := cm.Query(cachestore.QueryOpts{Query: "example"})
	if err != nil {
		t.Fatalf("falha no Query: %v", err)
	}
	if len(queries) != 1 {
		t.Fatalf("esperava 1 resultado na query, obteve %d", len(queries))
	}

	// 8. DeleteByID
	deleted, err := cm.DeleteByID(id1)
	if err != nil || !deleted {
		t.Fatalf("falha ao deletar id1: err=%v, deleted=%v", err, deleted)
	}

	detailAfter, err := cm.GetByID(id1, false)
	if err != nil || detailAfter != nil {
		t.Fatalf("esperava id1 deletado, obteve: %+v", detailAfter)
	}
}

func TestCacheStore_TTL(t *testing.T) {
	tempDir := t.TempDir()
	cm, err := cachestore.NewCacheManager(tempDir)
	if err != nil {
		t.Fatalf("falha ao abrir CacheManager: %v", err)
	}
	defer cm.Close()

	// Insere registro diretamente com timestamp antigo (> 48h atrás)
	oldTimestamp := time.Now().Add(-50 * time.Hour).UnixMilli()
	db := cm.DB()
	_, err = db.Exec(`
		INSERT INTO page_cache (url, domain, title, content_type, payload, image_rel_path, mime_type, size_bytes, token_estimate, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, "https://old.test", "old.test", "Old", "content", "old payload", nil, "text/plain", 100, 25, oldTimestamp)
	if err != nil {
		t.Fatalf("falha ao inserir registro expirado: %v", err)
	}

	// Executa limpeza de expirados
	cleaned, err := cm.CleanExpired()
	if err != nil {
		t.Fatalf("CleanExpired falhou: %v", err)
	}
	if cleaned != 1 {
		t.Fatalf("esperava 1 registro limpo, obteve %d", cleaned)
	}
}
