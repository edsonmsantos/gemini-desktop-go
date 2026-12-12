// Package llmcred obtém e mantém a credencial do modo "Tokens Stivetec".
//
// O backend provisiona uma chave de gateway por conta (licença) e a devolve em
// POST /api/llm/credentials. A inferência NÃO passa pelo backend: o cliente usa
// essa chave direto no gateway (/v1), evitando ocupar workers do PHP-FPM.
package llmcred

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"geminidesktop-go/internal/updater"
)

// Credential é o que o backend devolve e o cliente usa para falar com o gateway.
type Credential struct {
	Email   string `json:"email,omitempty"`
	BaseURL string `json:"baseURL"`
	APIKey  string `json:"apiKey"`
	Plan    string `json:"plan"`
	Combo   string `json:"combo"`
	// DefaultModel é o modelo padrão definido pelo painel admin para o plano da
	// conta (free/essencial/pro). Serve como sugestão: a escolha local do
	// usuário em Engine.DefaultModel continua tendo prioridade.
	DefaultModel string    `json:"defaultModel,omitempty"`
	Usage        Usage     `json:"usage"`
	FetchedAt    time.Time `json:"fetchedAt"`
}

// Usage é o consumo exibido ao usuário. Tokens são a unidade visível; o limite
// interno é de custo e aparece apenas como percentual, nunca em dólar.
type Usage struct {
	Plan         string       `json:"plan"`
	Tokens       int64        `json:"tokens"`
	InputTokens  int64        `json:"inputTokens"`
	CacheTokens  int64        `json:"cacheTokens"`
	OutputTokens int64        `json:"outputTokens"`
	Requests     int64        `json:"requests"`
	CostPercent  int          `json:"costPercent"`
	LimitReached bool         `json:"limitReached"`
	Windows      *UsageWindow `json:"windows,omitempty"`
}

// UsageWindow expõe o consumo de cada janela de cota (percentual apenas; o
// valor em USD é visão interna do backend). ResetAt só vem preenchido quando o
// gateway informa a renovação daquela janela.
type UsageWindow struct {
	Monthly QuotaWindow `json:"monthly"`
	Weekly  QuotaWindow `json:"weekly"`
	Daily   QuotaWindow `json:"daily"`
}

// QuotaWindow é uma janela individual da cota.
type QuotaWindow struct {
	PercentTenths int    `json:"percentTenths"`
	LimitReached  bool   `json:"limitReached"`
	ResetAt       string `json:"resetAt,omitempty"`
}

// AuthPayload fornece as credenciais da licença atual (Google ou e-mail + código
// de ativação) para autenticar no backend.
type AuthPayload struct {
	Email          string
	IDToken        string
	ActivationCode string
}

// AuthProvider devolve a identidade completa da licença atual.
type AuthProvider func() (AuthPayload, bool)

// Identity fornece e-mail e id_token da conta Google logada.
type Identity func() (email, idToken string, ok bool)

// Config configura o cliente de credenciais.
type Config struct {
	// BaseURL do serviço (ex.: https://gemini.stivetec.com).
	BaseURL string
	// CachePath do arquivo local. Vazio usa ~/.geminidesktop/llm_cred.json.
	CachePath string
	// HTTPClient opcional; padrão com timeout curto.
	HTTPClient *http.Client
	// Auth fornece a identidade da licença (Google ou código de ativação).
	// Quando definido, tem prioridade sobre Identity.
	Auth AuthProvider
	// Identity fornece e-mail e id_token (fallback quando Auth é nil).
	Identity Identity
}

// Client busca credenciais com cache local.
type Client struct {
	cfg  Config
	http *http.Client

	mu     sync.Mutex
	cached *Credential
}

// Erro tipado para estados que o chamador precisa distinguir.
var (
	ErrNotAuthenticated = errors.New("identidade indisponível para obter credencial")
	ErrNotLicensed      = errors.New("licença não autoriza o modo de tokens")
	ErrDisabled         = errors.New("modo de tokens desativado no servidor")
	ErrSuspended        = errors.New("conta de tokens suspensa")
	ErrLimitReached     = errors.New("limite do plano atingido")
)

// New cria o cliente.
func New(cfg Config) *Client {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &Client{cfg: cfg, http: cfg.HTTPClient}
}

func (c *Client) cachePath() string {
	if strings.TrimSpace(c.cfg.CachePath) != "" {
		return strings.TrimSpace(c.cfg.CachePath)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	// Escopo por servidor: trocar de backend não pode reutilizar a credencial
	// do anterior (uma chave do ambiente de teste não vale em produção).
	sum := sha256.Sum256([]byte(strings.TrimRight(strings.TrimSpace(c.cfg.BaseURL), "/")))
	return filepath.Join(home, ".geminidesktop", fmt.Sprintf("llm_cred-%x.json", sum[:6]))
}

// Cached devolve a credencial em cache, se existir e não estiver vazia.
func (c *Client) Cached() (*Credential, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cached != nil && c.cached.APIKey != "" {
		return c.cached, true
	}
	cred, ok := loadCache(c.cachePath())
	if !ok {
		return nil, false
	}
	c.cached = cred
	return cred, true
}

func (c *Client) authFields() (AuthPayload, error) {
	var auth AuthPayload
	var ok bool
	switch {
	case c.cfg.Auth != nil:
		auth, ok = c.cfg.Auth()
	case c.cfg.Identity != nil:
		var em, tok string
		em, tok, ok = c.cfg.Identity()
		auth = AuthPayload{Email: em, IDToken: tok}
	default:
		return AuthPayload{}, ErrNotAuthenticated
	}

	auth.Email = strings.TrimSpace(auth.Email)
	auth.IDToken = strings.TrimSpace(auth.IDToken)
	auth.ActivationCode = strings.TrimSpace(auth.ActivationCode)
	if !ok || (auth.Email == "" && auth.IDToken == "" && auth.ActivationCode == "") {
		return AuthPayload{}, ErrNotAuthenticated
	}
	return auth, nil
}

func authPayloadMap(auth AuthPayload, extra map[string]any) map[string]any {
	payload := make(map[string]any, len(extra)+3)
	for k, v := range extra {
		payload[k] = v
	}
	if auth.Email != "" {
		payload["email"] = auth.Email
	}
	if auth.IDToken != "" {
		payload["idToken"] = auth.IDToken
	}
	if auth.ActivationCode != "" {
		payload["activationCode"] = auth.ActivationCode
	}
	return payload
}

// Fetch busca uma credencial nova. Se force=false e houver cache válido para a
// conta atual, usa o cache para evitar tráfego desnecessário.
func (c *Client) Fetch(ctx context.Context, force bool) (*Credential, error) {
	auth, err := c.authFields()
	if err != nil {
		return nil, err
	}

	if !force {
		if cred, ok := c.Cached(); ok {
			if cred.Email == "" || auth.Email == "" || strings.EqualFold(cred.Email, auth.Email) {
				return cred, nil
			}
		}
	}

	cred, err := c.post(ctx, "/api/llm/credentials", authPayloadMap(auth, nil))
	if err != nil {
		return nil, err
	}
	if auth.Email != "" {
		cred.Email = strings.ToLower(auth.Email)
	}
	cred.FetchedAt = time.Now()
	c.storeCache(cred)
	return cred, nil
}

// RefreshUsage atualiza o consumo exibido, mantendo a mesma identidade.
func (c *Client) RefreshUsage(ctx context.Context) (*Usage, error) {
	auth, err := c.authFields()
	if err != nil {
		return nil, err
	}

	body, status, err := c.doJSON(ctx, "/api/llm/usage", authPayloadMap(auth, nil))
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, classify(status, body)
	}
	var usage Usage
	if err := json.Unmarshal(body, &usage); err != nil {
		return nil, fmt.Errorf("resposta inválida do servidor: %w", err)
	}
	return &usage, nil
}

// ReportUsage envia ao backend os tokens que o cliente metrificou neste turno.
//
// Necessário porque o gateway não expõe tokens por chave: `/api/usage/analytics`
// agrega todas e ignora filtro, `/api/usage/logs` é texto sem chave nem tokens.
// O desktop, porém, conta tokens com precisão no tokenmeter. O backend soma o
// delta e mantém o custo vindo do gateway — o limite continua sobre o custo.
//
// Falha aqui nunca deve interromper o turno: é métrica, não caminho crítico.
func (c *Client) ReportUsage(ctx context.Context, in, cache, out, requests int) error {
	auth, err := c.authFields()
	if err != nil {
		return err
	}
	if in <= 0 && cache <= 0 && out <= 0 {
		return nil
	}

	payload := authPayloadMap(auth, map[string]any{
		"inputTokens":  in,
		"cacheTokens":  cache,
		"outputTokens": out,
		"requests":     requests,
	})

	body, status, err := c.doJSON(ctx, "/api/llm/usage/report", payload)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return classify(status, body)
	}
	return nil
}

func (c *Client) post(ctx context.Context, path string, payload map[string]any) (*Credential, error) {
	body, status, err := c.doJSON(ctx, path, payload)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, classify(status, body)
	}
	var cred Credential
	if err := json.Unmarshal(body, &cred); err != nil {
		return nil, fmt.Errorf("resposta inválida do servidor: %w", err)
	}
	if cred.APIKey == "" || cred.BaseURL == "" {
		return nil, errors.New("servidor não devolveu chave/baseURL para o modo de tokens")
	}
	return &cred, nil
}

// doJSON é a variante que aceita payload arbitrário (não só strings).
func (c *Client) doJSON(ctx context.Context, path string, payload map[string]any) ([]byte, int, error) {
	base := strings.TrimRight(strings.TrimSpace(c.cfg.BaseURL), "/")
	if base == "" {
		return nil, 0, errors.New("servidor de tokens não configurado")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, strings.NewReader(string(raw)))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Gmd-Version", updater.AppVersion)
	req.Header.Set("X-Gmd-OS", runtime.GOOS)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("servidor de tokens inacessível: %w", err)
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		return nil, 0, fmt.Errorf("falha ao ler resposta do servidor: %w", readErr)
	}
	return body, resp.StatusCode, nil
}

// classify traduz o erro HTTP do backend num erro que o chamador entende.
func classify(status int, body []byte) error {
	var parsed struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	_ = json.Unmarshal(body, &parsed)
	msg := strings.TrimSpace(parsed.Error)
	if msg == "" {
		msg = fmt.Sprintf("servidor respondeu HTTP %d", status)
	}

	switch parsed.Code {
	case "llm_disabled":
		return fmt.Errorf("%w: %s", ErrDisabled, msg)
	case "llm_suspended":
		return fmt.Errorf("%w: %s", ErrSuspended, msg)
	case "not_licensed", "suspended", "expired":
		return fmt.Errorf("%w: %s", ErrNotLicensed, msg)
	case "invalid_token", "expired_token", "invalid_activation_code":
		return fmt.Errorf("%w: %s", ErrNotAuthenticated, msg)
	}

	if status == http.StatusUnauthorized {
		return fmt.Errorf("%w: %s", ErrNotAuthenticated, msg)
	}
	if status == http.StatusForbidden {
		return fmt.Errorf("%w: %s", ErrNotLicensed, msg)
	}
	return errors.New(msg)
}

func loadCache(path string) (*Credential, bool) {
	if path == "" {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var cred Credential
	if err := json.Unmarshal(data, &cred); err != nil {
		return nil, false
	}
	if cred.APIKey == "" || cred.BaseURL == "" {
		return nil, false
	}
	return &cred, true
}

func (c *Client) storeCache(cred *Credential) {
	c.mu.Lock()
	c.cached = cred
	c.mu.Unlock()

	path := c.cachePath()
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	data, err := json.MarshalIndent(cred, "", "  ")
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

// Invalidate descarta o cache (após 401/403 do gateway, por exemplo).
func (c *Client) Invalidate() {
	c.mu.Lock()
	c.cached = nil
	c.mu.Unlock()
	if path := c.cachePath(); path != "" {
		_ = os.Remove(path)
	}
}
