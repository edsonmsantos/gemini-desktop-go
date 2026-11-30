package approval

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// BaseDir retorna o diretório base (~/.browser-bridge ou BROWSER_BRIDGE_DIR).
func BaseDir() string {
	if dir := os.Getenv("BROWSER_BRIDGE_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".browser-bridge"
	}
	return filepath.Join(home, ".browser-bridge")
}

// Config representa as configurações de aprovação e portas.
type Config struct {
	Port          int      `json:"port,omitempty"`
	Mode          string   `json:"mode,omitempty"` // "allow" | "ask"
	DeniedDomains []string `json:"deniedDomains,omitempty"`
}

// LoadConfig carrega as configurações do arquivo ~/.browser-bridge/config.json com override por env.
func LoadConfig() Config {
	cfg := Config{
		Mode:          "allow",
		DeniedDomains: []string{},
	}

	configPath := filepath.Join(BaseDir(), "config.json")
	if data, err := os.ReadFile(configPath); err == nil {
		_ = json.Unmarshal(data, &cfg)
	}

	if envMode := os.Getenv("BROWSER_BRIDGE_MODE"); envMode != "" {
		cfg.Mode = envMode
	}
	if cfg.Mode == "" {
		cfg.Mode = "allow"
	}

	return cfg
}

// ApprovalItem representa uma requisição de aprovação pendente.
type ApprovalItem struct {
	ID        string    `json:"id"`
	Tool      string    `json:"tool"`
	Summary   string    `json:"summary"`
	URL       string    `json:"url,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	ch        chan bool
}

// Manager controla as barreiras de aprovação e verificação de domínios negados.
type Manager struct {
	Config         Config
	Timeout        time.Duration
	NotifyOnStderr bool
	OnPending      func(item *ApprovalItem)

	pending map[string]*ApprovalItem
	mu      sync.RWMutex
}

func NewManager() *Manager {
	return NewManagerWithConfig(LoadConfig())
}

func NewManagerWithConfig(cfg Config) *Manager {
	return &Manager{
		Config:         cfg,
		Timeout:        90 * time.Second,
		NotifyOnStderr: true,
		pending:        make(map[string]*ApprovalItem),
	}
}

// IsActionTool determina se a ferramenta realiza ação ou apenas leitura.
func IsActionTool(tool string) bool {
	switch tool {
	case "browser_navigate",
		"browser_act",
		"browser_save",
		"browser_eval",
		"browser_input",
		"browser_click",
		"browser_type",
		"browser_press_key",
		"browser_scroll",
		"browser_evaluate",
		"browser_fetch",
		"browser_viewport",
		"browser_tab":
		return true
	default:
		return false
	}
}

func extractURL(targetURL string, args any) string {
	if targetURL != "" {
		return targetURL
	}
	if m, ok := args.(map[string]any); ok {
		if u, exists := m["url"].(string); exists {
			return u
		}
	}
	return ""
}

func isDomainDenied(targetURL string, deniedDomains []string) bool {
	if targetURL == "" || len(deniedDomains) == 0 {
		return false
	}
	var hostname string
	if strings.HasPrefix(targetURL, "http://") || strings.HasPrefix(targetURL, "https://") {
		if parsed, err := url.Parse(targetURL); err == nil {
			hostname = strings.ToLower(parsed.Hostname())
		}
	}
	if hostname == "" {
		parts := strings.Split(targetURL, "/")
		if len(parts) > 0 {
			hostname = strings.ToLower(parts[0])
		}
	}
	for _, d := range deniedDomains {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" {
			continue
		}
		if hostname == d || strings.HasSuffix(hostname, "."+d) || strings.Contains(hostname, d) {
			return true
		}
	}
	return false
}

// CheckApproval verifica se a ferramenta pode ser executada ou se necessita aprovação/bloqueio.
func (m *Manager) CheckApproval(ctx context.Context, tool string, args any, targetURL string) error {
	u := extractURL(targetURL, args)

	// 1. Verificação de domínios negados (bloqueia mesmo em modo allow)
	if isDomainDenied(u, m.Config.DeniedDomains) {
		return fmt.Errorf("acesso ao domínio %q bloqueado por deniedDomains no config", u)
	}

	// Se não for ferramenta de ação ou estiver em modo allow, libera imediatamente
	if !IsActionTool(tool) || strings.ToLower(m.Config.Mode) != "ask" {
		return nil
	}

	// 2. Modo ask: cria requisição de aprovação e aguarda
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)

	summary := ""
	if args != nil {
		if b, err := json.Marshal(args); err == nil {
			summary = string(b)
			if len(summary) > 200 {
				summary = summary[:200] + "…"
			}
		}
	}

	item := &ApprovalItem{
		ID:        id,
		Tool:      tool,
		Summary:   summary,
		URL:       u,
		CreatedAt: time.Now(),
		ch:        make(chan bool, 1),
	}

	m.mu.Lock()
	m.pending[id] = item
	onPending := m.OnPending
	m.mu.Unlock()

	if onPending != nil {
		go onPending(item)
	}

	if m.NotifyOnStderr {
		fmt.Fprintf(os.Stderr, "[browser-bridge approval] Ação pendente [%s]: %s (args: %s) -> autorize via POST /api/approvals/%s\n", id, tool, summary, id)
	}

	timer := time.NewTimer(m.Timeout)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		m.mu.Lock()
		delete(m.pending, id)
		m.mu.Unlock()
		return ctx.Err()
	case <-timer.C:
		m.mu.Lock()
		delete(m.pending, id)
		m.mu.Unlock()
		return fmt.Errorf("negado por modo ask; approve via REST ou mude mode no config")
	case approved := <-item.ch:
		m.mu.Lock()
		delete(m.pending, id)
		m.mu.Unlock()
		if !approved {
			return fmt.Errorf("negado por modo ask; approve via REST ou mude mode no config")
		}
		return nil
	}
}

// ListPending retorna todas as aprovações pendentes atuais.
func (m *Manager) ListPending() []ApprovalItem {
	m.mu.RLock()
	defer m.mu.RUnlock()

	items := make([]ApprovalItem, 0, len(m.pending))
	for _, it := range m.pending {
		items = append(items, ApprovalItem{
			ID:        it.ID,
			Tool:      it.Tool,
			Summary:   it.Summary,
			URL:       it.URL,
			CreatedAt: it.CreatedAt,
		})
	}
	return items
}

// PendingCount retorna o número de aprovações pendentes.
func (m *Manager) PendingCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.pending)
}

// Resolve aprova ou nega uma solicitação pendente.
func (m *Manager) Resolve(id string, approve bool) bool {
	m.mu.RLock()
	item, ok := m.pending[id]
	m.mu.RUnlock()
	if !ok {
		return false
	}

	select {
	case item.ch <- approve:
		return true
	default:
		return false
	}
}
