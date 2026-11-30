package cachestore

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	TTL_MS = int64(48 * 60 * 60 * 1000) // 48 horas em milissegundos
)

type SaveEntry struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	ContentType string `json:"contentType"`
	Payload     any    `json:"payload,omitempty"`
	ImageBase64 string `json:"imageBase64,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

type CacheEntry struct {
	ID             int64  `json:"id"`
	URL            string `json:"url"`
	Domain         string `json:"domain"`
	Title          string `json:"title"`
	ContentType    string `json:"contentType"`
	PayloadSnippet string `json:"payloadSnippet,omitempty"`
	HasImage       bool   `json:"hasImage"`
	ImageRelPath   string `json:"imageRelPath,omitempty"`
	MimeType       string `json:"mimeType"`
	SizeBytes      int64  `json:"sizeBytes"`
	TokenEstimate  int64  `json:"tokenEstimate"`
	CreatedAt      int64  `json:"createdAt"`
	AgeMinutes     int64  `json:"ageMinutes"`
}

type CacheEntryDetail struct {
	ID          int64   `json:"id"`
	URL         string  `json:"url"`
	Domain      string  `json:"domain"`
	Title       string  `json:"title"`
	ContentType string  `json:"contentType"`
	Payload     *string `json:"payload"`
	MimeType    string  `json:"mimeType"`
	SizeBytes   int64   `json:"sizeBytes"`
	CreatedAt   int64   `json:"createdAt"`
	ImageBase64 *string `json:"imageBase64,omitempty"`
}

type CacheStats struct {
	TotalEntries        int            `json:"totalEntries"`
	TotalSizeBytes      int64          `json:"totalSizeBytes"`
	EntriesByType       map[string]int `json:"entriesByType"`
	OldestEntryHoursAgo int            `json:"oldestEntryHoursAgo"`
}

type QueryOpts struct {
	Query       string
	URL         string
	Domain      string
	ContentType string
	Limit       int
}

type CacheManager struct {
	baseDir    string
	storageDir string
	db         *sql.DB
	mu         sync.RWMutex
}

// DefaultBaseDir retorna o diretório base (~/.browser-bridge ou BROWSER_BRIDGE_DIR).
func DefaultBaseDir() string {
	if dir := os.Getenv("BROWSER_BRIDGE_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".browser-bridge"
	}
	return filepath.Join(home, ".browser-bridge")
}

func NewCacheManager(customBaseDir string) (*CacheManager, error) {
	baseDir := customBaseDir
	if baseDir == "" {
		baseDir = DefaultBaseDir()
	}

	storageDir := filepath.Join(baseDir, "storage")
	if err := os.MkdirAll(baseDir, 0700); err != nil {
		return nil, fmt.Errorf("falha ao criar baseDir: %w", err)
	}
	if err := os.MkdirAll(storageDir, 0700); err != nil {
		return nil, fmt.Errorf("falha ao criar storageDir: %w", err)
	}

	dbPath := filepath.Join(baseDir, "cache.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("falha ao abrir SQLite: %w", err)
	}

	cm := &CacheManager{
		baseDir:    baseDir,
		storageDir: storageDir,
		db:         db,
	}

	if err := cm.initDB(); err != nil {
		_ = db.Close()
		return nil, err
	}

	_, _ = cm.CleanExpired()
	return cm, nil
}

func (cm *CacheManager) DB() *sql.DB {
	return cm.db
}

func (cm *CacheManager) Close() error {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	if cm.db != nil {
		return cm.db.Close()
	}
	return nil
}

func (cm *CacheManager) initDB() error {
	_, err := cm.db.Exec(`
		PRAGMA journal_mode = WAL;
		PRAGMA synchronous = NORMAL;

		CREATE TABLE IF NOT EXISTS page_cache (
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

		CREATE INDEX IF NOT EXISTS idx_page_cache_url ON page_cache(url);
		CREATE INDEX IF NOT EXISTS idx_page_cache_domain ON page_cache(domain);
		CREATE INDEX IF NOT EXISTS idx_page_cache_type ON page_cache(content_type);
		CREATE INDEX IF NOT EXISTS idx_page_cache_created ON page_cache(created_at);
	`)
	return err
}

func (cm *CacheManager) CleanExpired() (int, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	cutoff := time.Now().UnixMilli() - TTL_MS
	rows, err := cm.db.Query("SELECT id, image_rel_path FROM page_cache WHERE created_at < ?", cutoff)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	var toDeleteImgs []string
	for rows.Next() {
		var id int64
		var imgRelPath sql.NullString
		if err := rows.Scan(&id, &imgRelPath); err == nil && imgRelPath.Valid && imgRelPath.String != "" {
			toDeleteImgs = append(toDeleteImgs, imgRelPath.String)
		}
	}

	for _, rel := range toDeleteImgs {
		full := filepath.Join(cm.storageDir, rel)
		_ = os.Remove(full)
	}

	res, err := cm.db.Exec("DELETE FROM page_cache WHERE created_at < ?", cutoff)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (cm *CacheManager) Save(entry SaveEntry) (int64, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	now := time.Now().UnixMilli()

	// 1. Deduplicação em janela de 2 segundos
	var recentID int64
	dedupeCutoff := now - 2000
	err := cm.db.QueryRow(`
		SELECT id FROM page_cache
		WHERE url = ? AND content_type = ? AND created_at >= ?
		ORDER BY id DESC LIMIT 1
	`, entry.URL, entry.ContentType, dedupeCutoff).Scan(&recentID)
	if err == nil && recentID > 0 {
		return recentID, nil
	}

	// 2. Extração do domínio
	domain := "unknown"
	if strings.HasPrefix(entry.URL, "http://") || strings.HasPrefix(entry.URL, "https://") {
		if u, err := url.Parse(entry.URL); err == nil && u.Hostname() != "" {
			domain = u.Hostname()
		}
	} else if entry.URL != "" {
		parts := strings.Split(entry.URL, "/")
		if len(parts) > 0 && parts[0] != "" {
			domain = parts[0]
		}
	}

	var imageRelPath sql.NullString
	var imgSizeBytes int64
	finalMime := entry.MimeType
	if finalMime == "" {
		finalMime = "text/plain"
	}

	// 3. Processamento de imagem se fornecida
	if entry.ImageBase64 != "" {
		imgBytes, err := base64.StdEncoding.DecodeString(entry.ImageBase64)
		if err == nil && len(imgBytes) > 0 {
			imgSizeBytes = int64(len(imgBytes))
			ext := "png"
			if len(imgBytes) >= 3 && imgBytes[0] == 0xFF && imgBytes[1] == 0xD8 && imgBytes[2] == 0xFF {
				ext = "jpg"
				finalMime = "image/jpeg"
			} else if len(imgBytes) >= 4 && imgBytes[0] == 0x89 && imgBytes[1] == 0x50 && imgBytes[2] == 0x4E && imgBytes[3] == 0x47 {
				ext = "png"
				finalMime = "image/png"
			} else if len(imgBytes) >= 4 && imgBytes[0] == 0x52 && imgBytes[1] == 0x49 && imgBytes[2] == 0x46 && imgBytes[3] == 0x46 {
				ext = "webp"
				finalMime = "image/webp"
			} else if strings.Contains(entry.MimeType, "jpeg") {
				ext = "jpg"
				finalMime = "image/jpeg"
			} else if strings.Contains(entry.MimeType, "webp") {
				ext = "webp"
				finalMime = "image/webp"
			} else {
				ext = "png"
				finalMime = "image/png"
			}

			today := time.Now().Format("2006-01-02")
			dayDir := filepath.Join(cm.storageDir, today)
			_ = os.MkdirAll(dayDir, 0700)

			rndBytes := make([]byte, 6)
			_, _ = rand.Read(rndBytes)
			fileName := fmt.Sprintf("%d_%s.%s", now, hex.EncodeToString(rndBytes), ext)
			rel := filepath.Join(today, fileName)
			fullPath := filepath.Join(cm.storageDir, rel)

			if writeErr := os.WriteFile(fullPath, imgBytes, 0600); writeErr == nil {
				imageRelPath = sql.NullString{String: rel, Valid: true}
			}
		}
	}

	// 4. Formatação do payload
	var payloadStr sql.NullString
	if entry.Payload != nil {
		switch p := entry.Payload.(type) {
		case string:
			payloadStr = sql.NullString{String: p, Valid: true}
		default:
			if b, err := json.MarshalIndent(p, "", "  "); err == nil {
				payloadStr = sql.NullString{String: string(b), Valid: true}
			}
		}
	}

	payloadLen := 0
	if payloadStr.Valid {
		payloadLen = len(payloadStr.String)
	}

	totalSizeBytes := int64(payloadLen) + imgSizeBytes
	var tokenEstimate int64
	if payloadLen > 0 {
		tokenEstimate = int64(math.Round(float64(payloadLen) / 4.0))
	} else {
		tokenEstimate = int64(math.Round(float64(imgSizeBytes) / 250.0))
	}

	res, err := cm.db.Exec(`
		INSERT INTO page_cache (
			url, domain, title, content_type, payload, image_rel_path, mime_type, size_bytes, token_estimate, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, entry.URL, domain, entry.Title, entry.ContentType, payloadStr, imageRelPath, finalMime, totalSizeBytes, tokenEstimate, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (cm *CacheManager) Query(opts QueryOpts) ([]CacheEntry, error) {
	_, _ = cm.CleanExpired()

	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}

	var conditions []string
	var args []any

	term := opts.Query
	if term == "" {
		term = opts.URL
	}
	if term != "" {
		conditions = append(conditions, "(url LIKE ? OR title LIKE ? OR payload LIKE ?)")
		pattern := "%" + term + "%"
		args = append(args, pattern, pattern, pattern)
	}
	if opts.Domain != "" {
		conditions = append(conditions, "domain LIKE ?")
		args = append(args, "%"+opts.Domain+"%")
	}
	if opts.ContentType != "" {
		conditions = append(conditions, "content_type = ?")
		args = append(args, opts.ContentType)
	}

	where := ""
	if len(conditions) > 0 {
		where = "WHERE " + strings.Join(conditions, " AND ")
	}

	querySQL := fmt.Sprintf(`
		SELECT id, url, domain, title, content_type, payload, image_rel_path, mime_type, size_bytes, token_estimate, created_at
		FROM page_cache
		%s
		ORDER BY created_at DESC
		LIMIT ?
	`, where)
	args = append(args, limit)

	cm.mu.RLock()
	rows, err := cm.db.Query(querySQL, args...)
	cm.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	now := time.Now().UnixMilli()
	var entries []CacheEntry

	for rows.Next() {
		var e CacheEntry
		var title sql.NullString
		var payload sql.NullString
		var imgRel sql.NullString

		if err := rows.Scan(
			&e.ID,
			&e.URL,
			&e.Domain,
			&title,
			&e.ContentType,
			&payload,
			&imgRel,
			&e.MimeType,
			&e.SizeBytes,
			&e.TokenEstimate,
			&e.CreatedAt,
		); err != nil {
			continue
		}

		if title.Valid {
			e.Title = title.String
		}
		if imgRel.Valid && imgRel.String != "" {
			e.HasImage = true
			e.ImageRelPath = imgRel.String
		}
		if payload.Valid && payload.String != "" {
			p := payload.String
			if len(p) > 500 {
				e.PayloadSnippet = p[:500] + "…"
			} else {
				e.PayloadSnippet = p
			}
		}
		e.AgeMinutes = (now - e.CreatedAt) / 60000
		entries = append(entries, e)
	}

	return entries, nil
}

func (cm *CacheManager) GetByID(id int64, includeImage bool) (*CacheEntryDetail, error) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	var d CacheEntryDetail
	var title sql.NullString
	var payload sql.NullString
	var imgRel sql.NullString

	err := cm.db.QueryRow(`
		SELECT id, url, domain, title, content_type, payload, image_rel_path, mime_type, size_bytes, created_at
		FROM page_cache WHERE id = ?
	`, id).Scan(
		&d.ID,
		&d.URL,
		&d.Domain,
		&title,
		&d.ContentType,
		&payload,
		&imgRel,
		&d.MimeType,
		&d.SizeBytes,
		&d.CreatedAt,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}

	if title.Valid {
		d.Title = title.String
	}
	if payload.Valid {
		p := payload.String
		d.Payload = &p
	}

	if includeImage && imgRel.Valid && imgRel.String != "" {
		fullPath := filepath.Join(cm.storageDir, imgRel.String)
		if data, err := os.ReadFile(fullPath); err == nil {
			b64 := base64.StdEncoding.EncodeToString(data)
			d.ImageBase64 = &b64
		}
	}

	return &d, nil
}

func (cm *CacheManager) Stats() (*CacheStats, error) {
	_, _ = cm.CleanExpired()

	cm.mu.RLock()
	defer cm.mu.RUnlock()

	var totalEntries int
	var totalSizeBytes sql.NullInt64
	err := cm.db.QueryRow("SELECT COUNT(*), SUM(size_bytes) FROM page_cache").Scan(&totalEntries, &totalSizeBytes)
	if err != nil {
		return nil, err
	}

	byType := make(map[string]int)
	rows, err := cm.db.Query("SELECT content_type, COUNT(*) FROM page_cache GROUP BY content_type")
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var cType string
			var count int
			if err := rows.Scan(&cType, &count); err == nil {
				byType[cType] = count
			}
		}
	}

	var oldestTS sql.NullInt64
	_ = cm.db.QueryRow("SELECT MIN(created_at) FROM page_cache").Scan(&oldestTS)

	oldestHours := 0
	if oldestTS.Valid && oldestTS.Int64 > 0 {
		oldestHours = int((time.Now().UnixMilli() - oldestTS.Int64) / 3600000)
	}

	var size int64
	if totalSizeBytes.Valid {
		size = totalSizeBytes.Int64
	}

	return &CacheStats{
		TotalEntries:        totalEntries,
		TotalSizeBytes:      size,
		EntriesByType:       byType,
		OldestEntryHoursAgo: oldestHours,
	}, nil
}

func (cm *CacheManager) ImagePath(id int64) (string, bool) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	var imgRel sql.NullString
	err := cm.db.QueryRow("SELECT image_rel_path FROM page_cache WHERE id = ?", id).Scan(&imgRel)
	if err != nil || !imgRel.Valid || imgRel.String == "" {
		return "", false
	}

	full := filepath.Join(cm.storageDir, imgRel.String)
	if _, err := os.Stat(full); err == nil {
		return full, true
	}
	return "", false
}

func (cm *CacheManager) DeleteByID(id int64) (bool, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	var imgRel sql.NullString
	_ = cm.db.QueryRow("SELECT image_rel_path FROM page_cache WHERE id = ?", id).Scan(&imgRel)
	if imgRel.Valid && imgRel.String != "" {
		full := filepath.Join(cm.storageDir, imgRel.String)
		_ = os.Remove(full)
	}

	res, err := cm.db.Exec("DELETE FROM page_cache WHERE id = ?", id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (cm *CacheManager) ClearAll() (int, int, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	rows, err := cm.db.Query("SELECT image_rel_path FROM page_cache WHERE image_rel_path IS NOT NULL AND image_rel_path != ''")
	deletedFiles := 0
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var imgRel string
			if err := rows.Scan(&imgRel); err == nil {
				full := filepath.Join(cm.storageDir, imgRel)
				if err := os.Remove(full); err == nil {
					deletedFiles++
				}
			}
		}
	}

	res, err := cm.db.Exec("DELETE FROM page_cache")
	if err != nil {
		return 0, deletedFiles, err
	}
	deletedEntries, _ := res.RowsAffected()
	return int(deletedEntries), deletedFiles, nil
}
