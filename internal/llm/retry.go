package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// newStreamingHTTPClient cria um cliente HTTP adequado para streams SSE longos:
// limita conexão, TLS e espera pelo cabeçalho de resposta, sem impor Client.Timeout
// global sobre a leitura contínua do corpo (o cancelamento é controlado pelo ctx).
func newStreamingHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   30 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 2 * time.Minute,
			IdleConnTimeout:       90 * time.Second,
		},
	}
}

// APIError encapsula respostas HTTP não-2xx do provedor.
type APIError struct {
	StatusCode int
	Body       string
	RetryAfter time.Duration
}

func (e *APIError) Error() string {
	msg := strings.TrimSpace(e.Body)
	if len(msg) > 400 {
		msg = msg[:400] + "…"
	}
	if msg == "" {
		return fmt.Sprintf("erro HTTP %d do provedor LLM", e.StatusCode)
	}
	return fmt.Sprintf("erro HTTP %d do provedor LLM: %s", e.StatusCode, msg)
}

func (e *APIError) Retryable() bool {
	return e.StatusCode == http.StatusTooManyRequests ||
		e.StatusCode == http.StatusBadGateway ||
		e.StatusCode == http.StatusServiceUnavailable ||
		e.StatusCode == http.StatusGatewayTimeout
}

// FriendlyError devolve o texto exibido ao usuário para erros do provedor.
// Respostas de cota do gateway são traduzidas para uma mensagem clara (com o
// tempo de renovação); qualquer outro erro mantém o texto técnico.
func FriendlyError(err error) string {
	if err == nil {
		return ""
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		if msg, ok := apiErr.quotaMessage(); ok {
			return msg
		}
	}
	return err.Error()
}

// quotaMessage reconhece o bloqueio de cota do OmniRoute e o traduz. O gateway
// responde no formato:
//
//	{"error":{"message":"... daily usage quota (104%) ...","code":"usage_limit_exceeded","retry_after":6017,"reset_at":"..."}}
type quotaErrorBody struct {
	Error struct {
		Message    string  `json:"message"`
		Type       string  `json:"type"`
		Code       string  `json:"code"`
		RetryAfter float64 `json:"retry_after"`
		ResetAt    string  `json:"reset_at"`
	} `json:"error"`
}

func (e *APIError) quotaMessage() (string, bool) {
	raw := strings.TrimSpace(e.Body)
	if raw == "" {
		return "", false
	}
	var parsed quotaErrorBody
	if json.Unmarshal([]byte(raw), &parsed) != nil {
		return "", false
	}
	lower := strings.ToLower(parsed.Error.Message)
	if parsed.Error.Code != "usage_limit_exceeded" && !strings.Contains(lower, "usage quota") {
		return "", false
	}

	window := ""
	switch {
	case strings.Contains(lower, "daily"):
		window = "diário"
	case strings.Contains(lower, "weekly"):
		window = "semanal"
	case strings.Contains(lower, "monthly"):
		window = "mensal"
	case strings.Contains(lower, "five-hour"), strings.Contains(lower, "5-hour"):
		window = "de 5 horas"
	}

	wait := time.Duration(0)
	if parsed.Error.RetryAfter > 0 {
		wait = time.Duration(parsed.Error.RetryAfter * float64(time.Second))
	}
	if wait <= 0 {
		wait = e.RetryAfter
	}
	if wait <= 0 {
		if reset, perr := time.Parse(time.RFC3339, parsed.Error.ResetAt); perr == nil {
			wait = time.Until(reset)
		}
	}

	var sb strings.Builder
	if window == "" {
		sb.WriteString("O limite de uso do seu plano foi atingido.")
	} else {
		fmt.Fprintf(&sb, "O limite %s de uso do seu plano foi atingido.", window)
	}
	if wait > 0 {
		fmt.Fprintf(&sb, " A cota renova em %s — depois disso você pode continuar normalmente.", humanDuration(wait))
	}
	return sb.String(), true
}

func humanDuration(d time.Duration) string {
	if d < time.Minute {
		return "menos de 1 minuto"
	}
	totalMinutes := int(math.Ceil(d.Minutes()))
	hours := totalMinutes / 60
	minutes := totalMinutes % 60
	switch {
	case hours == 0:
		return fmt.Sprintf("%d min", minutes)
	case minutes == 0:
		return fmt.Sprintf("%dh", hours)
	default:
		return fmt.Sprintf("%dh%02d", hours, minutes)
	}
}

// doWithRetry executa a criação + envio da requisição HTTP com backoff em 429/5xx.
func doWithRetry(ctx context.Context, client *http.Client, makeReq func() (*http.Request, error), maxRetries int) (*http.Response, error) {
	if maxRetries < 0 {
		maxRetries = 0
	}
	delay := 700 * time.Millisecond
	for attempt := 0; attempt <= maxRetries; attempt++ {
		req, err := makeReq()
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			if attempt == maxRetries || ctx.Err() != nil {
				return nil, err
			}
			if !sleepCtx(ctx, delay) {
				return nil, ctx.Err()
			}
			delay *= 2
			continue
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return resp, nil
		}

		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		apiErr := &APIError{
			StatusCode: resp.StatusCode,
			Body:       string(raw),
			RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
		}
		if !apiErr.Retryable() || attempt == maxRetries {
			return nil, apiErr
		}
		wait := delay
		if apiErr.RetryAfter > wait && apiErr.RetryAfter <= 15*time.Second {
			wait = apiErr.RetryAfter
		}
		if !sleepCtx(ctx, wait) {
			return nil, ctx.Err()
		}
		delay *= 2
	}
	return nil, context.DeadlineExceeded
}

func parseRetryAfter(val string) time.Duration {
	val = strings.TrimSpace(val)
	if val == "" {
		return 0
	}
	if sec, err := strconv.Atoi(val); err == nil && sec > 0 {
		return time.Duration(sec) * time.Second
	}
	return 0
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
