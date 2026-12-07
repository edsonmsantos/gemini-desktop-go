// Package telemetry envia heartbeats de dispositivo e eventos de erro
// anonimizados para o servidor de updates. Nunca envia conteúdo de conversa,
// prompts ou caminhos absolutos.
package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"geminidesktop-go/internal/updater"
)

// Limites e intervalos do coletor.
const (
	// HeartbeatInterval é o intervalo entre heartbeats em execução contínua.
	HeartbeatInterval = 6 * time.Hour
	// FirstHeartbeatDelay evita competir com o startup da UI.
	FirstHeartbeatDelay = 45 * time.Second
	// RequestTimeout limita cada POST individual.
	RequestTimeout = 15 * time.Second
	// MaxMessageLen espelha o limite aplicado no servidor.
	MaxMessageLen = 500
	// maxQueuedEvents evita crescimento ilimitado da fila offline.
	maxQueuedEvents = 100
)

// Envelope define os dados do dispositivo enviados no heartbeat.
type Envelope struct {
	DeviceID   string `json:"deviceId"`
	DeviceName string `json:"deviceName,omitempty"`
	Email      string `json:"email,omitempty"`
	Platform   string `json:"platform,omitempty"`
	Arch       string `json:"arch,omitempty"`
	AppVersion string `json:"appVersion,omitempty"`
	Channel    string `json:"channel,omitempty"`
	Engine     string `json:"engine,omitempty"`
	Provider   string `json:"provider,omitempty"`
	OSVersion  string `json:"osVersion,omitempty"`
	DayUsage   *Usage `json:"usage,omitempty"`
}

// Usage é o agregado diário (nunca por mensagem).
type Usage struct {
	Day           string `json:"day,omitempty"`
	Turns         int    `json:"turns"`
	InputTokens   int    `json:"input_tokens"`
	CacheTokens   int    `json:"cache_tokens"`
	OutputTokens  int    `json:"output_tokens"`
	ToolCalls     int    `json:"tool_calls"`
	Conversations int    `json:"conversations"`
}

// Event é um erro anonimizado.
type Event struct {
	DeviceID   string `json:"deviceId"`
	Kind       string `json:"kind"`
	Message    string `json:"message"`
	AppVersion string `json:"appVersion,omitempty"`
}

// Collector envia telemetria em background com fila limitada.
type Collector struct {
	baseURL  string
	device   func() Envelope
	client   *http.Client
	enabled  func() bool
	mu       sync.Mutex
	queue    []Event
	lastSent time.Time
}

// New cria um coletor. device deve devolver os dados atuais do dispositivo.
func New(baseURL string, device func() Envelope, enabled func() bool) *Collector {
	if enabled == nil {
		enabled = func() bool { return true }
	}
	return &Collector{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		device:  device,
		client:  &http.Client{Timeout: RequestTimeout},
		enabled: enabled,
	}
}

// Start dispara o loop de heartbeats até o contexto ser cancelado.
func (c *Collector) Start(ctx context.Context) {
	if c == nil || c.baseURL == "" || c.device == nil {
		return
	}
	go func() {
		timer := time.NewTimer(FirstHeartbeatDelay)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if c.isEnabled() {
					if err := c.SendHeartbeat(ctx); err != nil && !errors.Is(err, context.Canceled) {
						log.Printf("[telemetry] heartbeat falhou: %v", err)
					}
				}
				timer.Reset(HeartbeatInterval)
			}
		}
	}()
}

func (c *Collector) isEnabled() bool {
	return c != nil && c.enabled != nil && c.enabled()
}

// SendHeartbeat envia os dados do dispositivo (e o uso do dia, se houver).
func (c *Collector) SendHeartbeat(ctx context.Context) error {
	if c == nil || c.baseURL == "" || c.device == nil {
		return nil
	}
	env := c.device()
	if strings.TrimSpace(env.DeviceID) == "" {
		return errors.New("deviceId ausente")
	}
	if env.AppVersion == "" {
		env.AppVersion = updater.AppVersion
	}
	if env.Platform == "" {
		env.Platform = runtime.GOOS
	}
	if env.Arch == "" {
		env.Arch = runtime.GOARCH
	}
	if _, err := c.post(ctx, "/api/telemetry/heartbeat", env); err != nil {
		return err
	}
	return c.flushEvents(ctx)
}

// ReportEvent anonimiza e enfileira um evento. Envia em best-effort; se falhar,
// fica na fila para o próximo heartbeat.
func (c *Collector) ReportEvent(ctx context.Context, kind, message string) {
	if c == nil || !c.isEnabled() || c.baseURL == "" {
		return
	}
	clean := Sanitize(message)
	if clean == "" {
		return
	}
	env := c.device()
	ev := Event{
		DeviceID:   env.DeviceID,
		Kind:       normalizeKind(kind),
		Message:    clean,
		AppVersion: env.AppVersion,
	}
	if ev.AppVersion == "" {
		ev.AppVersion = updater.AppVersion
	}
	if strings.TrimSpace(ev.DeviceID) == "" {
		return
	}

	if _, err := c.post(ctx, "/api/telemetry/event", ev); err != nil {
		c.enqueue(ev)
	}
}

func (c *Collector) enqueue(ev Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.queue) >= maxQueuedEvents {
		c.queue = c.queue[1:]
	}
	c.queue = append(c.queue, ev)
}

func (c *Collector) flushEvents(ctx context.Context) error {
	c.mu.Lock()
	pending := append([]Event(nil), c.queue...)
	c.queue = nil
	c.mu.Unlock()

	for _, ev := range pending {
		if _, err := c.post(ctx, "/api/telemetry/event", ev); err != nil {
			c.enqueue(ev)
			return err
		}
	}
	return nil
}

func (c *Collector) post(ctx context.Context, path string, payload any) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Gmd-Version", updater.AppVersion)
	req.Header.Set("X-Gmd-OS", runtime.GOOS)
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("telemetria respondeu %d", resp.StatusCode)
	}
	return nil, nil
}

var (
	reTokens   = regexp.MustCompile(`(?i)(sk-[A-Za-z0-9_\-]{8,}|AIza[0-9A-Za-z_\-]{20,}|gh[pousr]_[A-Za-z0-9]{10,}|xox[baprs]-[A-Za-z0-9\-]{10,}|Bearer\s+[A-Za-z0-9._\-]{8,})`)
	reEmail    = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	reHomeUnix = regexp.MustCompile(`(?:/home|/Users)/[^/\s"']+`)
	reRoot     = regexp.MustCompile(`/root(?:/|\s|$)`)
	reWinUser  = regexp.MustCompile(`[A-Za-z]:\\Users\\[^\\\s"']+`)
	// Caminhos (absolutos ou iniciados por ~/<path>) viram <path>: preserva o
	// erro, mas esconde nomes de projeto e arquivos do usuário.
	reAbsPath   = regexp.MustCompile(`(?:~|<path>)?/(?:[^\s"']+/)*[^\s"']*`)
	// Esquemas de URL: mantém "https:" e reduz o resto do endereço.
	reScheme    = regexp.MustCompile(`\b((?:https?|wss?|ftp|file):)//\S*`)
	reFileNames = regexp.MustCompile(`\b[\w.\-]+\.(?:go|ts|tsx|js|jsx|py|php|json|md|css|html|sql|ya?ml|sh)\b`)
	reLocal     = regexp.MustCompile(`(?i)(?:127\.0\.0\.1|localhost|\[::1\])(?::\d+)?`)
	reSpaces    = regexp.MustCompile(`\s+`)
	reCtrl      = regexp.MustCompile(`[\x00-\x08\x0B\x0C\x0E-\x1F\x7F]`)
)

// Sanitize remove dados pessoais/sensíveis de uma mensagem de erro.
// Espelha TelemetrySanitizer (backend) para o texto chegar já limpo.
func Sanitize(text string) string {
	t := strings.TrimSpace(text)
	if t == "" {
		return ""
	}
	t = reCtrl.ReplaceAllString(t, "")
	t = reTokens.ReplaceAllString(t, "[REDACTED]")
	t = reEmail.ReplaceAllString(t, "[EMAIL]")
	t = reLocal.ReplaceAllString(t, "local")
	t = reHomeUnix.ReplaceAllString(t, "~")
	t = reRoot.ReplaceAllString(t, "~")
	t = reWinUser.ReplaceAllString(t, "~")
	// URLs (esquema://...) antes de caminhos: o "//" de uma URL não é um
	// caminho absoluto e não pode ser tratado como tal.
	t = reScheme.ReplaceAllString(t, "$1<path>")
	t = reAbsPath.ReplaceAllString(t, "<path>")
	t = reFileNames.ReplaceAllString(t, "<file>")
	t = reSpaces.ReplaceAllString(t, " ")
	if len([]rune(t)) > MaxMessageLen {
		t = string([]rune(t)[:MaxMessageLen]) + "…"
	}
	return t
}

func normalizeKind(kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	switch k {
	case "agent_error", "llm_error", "update_error", "license_error",
		"mcp_error", "tool_error", "crash", "startup":
		return k
	default:
		return "other"
	}
}
