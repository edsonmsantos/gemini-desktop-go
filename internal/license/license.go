// Package license verifica, junto ao backend online, se a conta Google logada
// no agente tem uma licença ativa para usar o aplicativo.
//
// O servidor valida o ID token do Google e devolve um recibo assinado com
// Ed25519. A chave pública fica embutida no binário, o que permite aceitar o
// recibo por uma janela offline sem guardar segredos no cliente.
package license

import (
	"context"
	"crypto/ed25519"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"geminidesktop-go/internal/updater"
)

//go:embed pubkey.txt
var embeddedPublicKey string

// notConfiguredKey marca o pubkey.txt enquanto o deploy não publicou a chave
// pública real.
const notConfiguredKey = "PLACEHOLDER_NAO_CONFIGURADA"

// Motivos devolvidos à UI quando o acesso não é permitido.
const (
	ReasonNotLicensed           = "not_licensed"
	ReasonSuspended             = "suspended"
	ReasonExpired               = "expired"
	ReasonDeviceLimitReached    = "device_limit_reached"
	ReasonNoIdentity            = "no_identity"
	ReasonInvalidToken          = "invalid_token"
	ReasonExpiredToken          = "expired_token"
	ReasonInvalidActivationCode = "invalid_activation_code"
	ReasonAccountMismatch       = "account_mismatch"
	ReasonOffline               = "offline"
	ReasonNotConfigured         = "not_configured"
)

// State é o estado de licença exposto à UI.
type State struct {
	// Determined indica se a verificação pôde ser concluída. Quando false a UI
	// não deve bloquear (builds sem backend de licença configurado).
	Determined  bool   `json:"determined"`
	Licensed    bool   `json:"licensed"`
	Reason      string `json:"reason,omitempty"`
	Email       string `json:"email,omitempty"`
	Plan        string `json:"plan,omitempty"`
	ExpiresAt   string `json:"expiresAt,omitempty"`
	MaxDevices  int    `json:"maxDevices,omitempty"`
	DevicesUsed int    `json:"devicesUsed,omitempty"`
	DeviceName  string `json:"deviceName,omitempty"`
	// ValidUntil é até quando o recibo em cache dispensa validação online.
	ValidUntil string `json:"validUntil,omitempty"`
	Source     string `json:"source,omitempty"`
	// Legacy indica licença emitida antes do controle de dispositivos. O acesso
	// continua liberado; o próximo refresh vincula o dispositivo atual.
	Legacy    bool      `json:"legacy,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
	// Error descreve falhas técnicas (rede, servidor indisponível).
	Error string `json:"error,omitempty"`
}

// Blocked informa se o uso deve ser impedido.
func (s State) Blocked() bool {
	return s.Determined && !s.Licensed
}

// Identity fornece o e-mail da conta Google logada no agente.
type Identity func() (email string, ok bool)

// Options agrupa as dependências da verificação.
type Options struct {
	BaseURL string
	// PublicKeyBase64 é a chave pública Ed25519. Vazia usa a embutida no binário.
	PublicKeyBase64 string
	// Identity lê o e-mail do agente. Nil usa a detecção padrão do sistema.
	Identity Identity
	// IdentityWithToken lê o e-mail e o ID token do Google do agente.
	// Quando definido, tem precedência sobre Identity.
	IdentityWithToken IdentityToken
	// AllowUnconfigured permite modo fail-open apenas quando explicitamente
	// optado (testes/builds sem backend). O padrão (false) é fail-closed.
	AllowUnconfigured bool
	// CachePath é o arquivo onde o recibo é persistido. Vazio usa o padrão.
	CachePath string
	// CredentialsPath é o arquivo onde e-mail/código digitados são salvos.
	CredentialsPath string
	// IsGoogleAgent indica se o agente ativo usa conta Google (agy/gemini).
	IsGoogleAgent func() bool
	// Now permite substituir o relógio em testes.
	Now func() time.Time
	// HTTPClient permite substituir o cliente em testes.
	HTTPClient *http.Client
	// DeviceID e DeviceName identificam o dispositivo atual (vazio usa o hardware local).
	DeviceID   string
	DeviceName string
}

// Verifier executa a verificação e mantém o último estado conhecido.
type Verifier struct {
	opts Options

	verifyMu sync.Mutex
	mu       sync.RWMutex
	last     State
}

// New cria um verificador.
func New(opts Options) *Verifier {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 8 * time.Second}
	}
	if opts.IdentityWithToken == nil {
		if opts.Identity != nil {
			fn := opts.Identity
			opts.IdentityWithToken = func() (string, string, bool) {
				email, ok := fn()
				return email, "", ok
			}
		} else {
			opts.IdentityWithToken = DefaultIdentityWithToken
		}
	}
	if strings.TrimSpace(opts.PublicKeyBase64) == "" {
		opts.PublicKeyBase64 = strings.TrimSpace(embeddedPublicKey)
	}
	if opts.PublicKeyBase64 == notConfiguredKey {
		opts.PublicKeyBase64 = ""
	}
	if strings.TrimSpace(opts.DeviceID) == "" {
		defID, defName := DefaultDevice()
		opts.DeviceID = defID
		if strings.TrimSpace(opts.DeviceName) == "" {
			opts.DeviceName = defName
		}
	}
	return &Verifier{opts: opts}
}

// Last devolve o último estado calculado.
func (v *Verifier) Last() State {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.last
}

func (v *Verifier) store(state State) State {
	state.CheckedAt = v.opts.Now()
	v.mu.Lock()
	v.last = state
	v.mu.Unlock()
	return state
}

// SetCredentials salva o e-mail e o código de ativação informados pelo usuário
// e limpa o cache local para forçar nova validação na nuvem.
func (v *Verifier) SetCredentials(email, activationCode string) error {
	v.verifyMu.Lock()
	defer v.verifyMu.Unlock()
	email = strings.ToLower(strings.TrimSpace(email))
	activationCode = strings.ToUpper(strings.TrimSpace(activationCode))
	if email == "" && activationCode == "" {
		clearCredentials(v.resolvedCredentialsPath())
	} else if err := saveCredentials(v.resolvedCredentialsPath(), Credentials{
		Email:          email,
		ActivationCode: activationCode,
	}); err != nil {
		return err
	}
	clearCache(v.resolvedCachePath())
	return nil
}

// SavedEmail retorna o e-mail salvo pelo usuário, se houver.
func (v *Verifier) SavedEmail() string {
	creds, ok := loadCredentials(v.resolvedCredentialsPath())
	if !ok {
		return ""
	}
	return creds.Email
}

// AuthPayload devolve a identidade atual (Google ou código de ativação) e o
// deviceId para autenticar chamadas autenticadas de licença no backend.
func (v *Verifier) AuthPayload() (email, idToken, activationCode, deviceID string, ok bool) {
	if v == nil {
		return "", "", "", "", false
	}
	deviceID = v.opts.DeviceID
	id := v.resolveIdentity(v.opts.Now())
	if id.email == "" && id.idToken == "" && id.activationCode == "" {
		return "", "", "", deviceID, false
	}
	return id.email, id.idToken, id.activationCode, deviceID, true
}

type resolvedIdentity struct {
	email          string
	idToken        string
	activationCode string
	typedEmail     string
	googleEmail    string
	googleOK       bool
}

func (v *Verifier) resolveIdentity(now time.Time) resolvedIdentity {
	savedCreds, hasSavedCreds := loadCredentials(v.resolvedCredentialsPath())
	typedEmail := ""
	activationCode := ""
	if hasSavedCreds {
		typedEmail = strings.ToLower(strings.TrimSpace(savedCreds.Email))
		activationCode = strings.TrimSpace(savedCreds.ActivationCode)
	}

	var googleEmail, idToken string
	var googleOK bool
	if v.opts.IdentityWithToken != nil {
		googleEmail, idToken, googleOK = v.opts.IdentityWithToken()
		googleEmail = strings.ToLower(strings.TrimSpace(googleEmail))
		idToken = strings.TrimSpace(idToken)
	}

	var email string
	if typedEmail != "" {
		email = typedEmail
		// Não mistura e-mail digitado com id_token de outra conta Google nem
		// envia id_token vencido quando já existe código de ativação.
		if !(googleOK && googleEmail == typedEmail && idToken != "" && !(activationCode != "" && isJWTExpired(idToken, now))) {
			idToken = ""
		}
	} else if googleOK && googleEmail != "" {
		if strings.Contains(googleEmail, "@") {
			email = googleEmail
		}
	}

	return resolvedIdentity{
		email:          email,
		idToken:        idToken,
		activationCode: activationCode,
		typedEmail:     typedEmail,
		googleEmail:    googleEmail,
		googleOK:       googleOK,
	}
}

func isJWTExpired(token string, now time.Time) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Exp <= 0 {
		return false
	}
	return now.Unix() >= claims.Exp
}

// Verify consulta o servidor e devolve o estado atual.
//
// Ordem: recibo em cache válido -> validação online. Quando a rede falha e há
// recibo dentro da janela offline, o cache prevalece.
func (v *Verifier) Verify(ctx context.Context) State {
	return v.verify(ctx, false)
}

func (v *Verifier) verify(ctx context.Context, bypassCache bool) State {
	v.verifyMu.Lock()
	defer v.verifyMu.Unlock()

	now := v.opts.Now()

	if strings.TrimSpace(v.opts.BaseURL) == "" {
		return v.store(State{
			Determined: !v.opts.AllowUnconfigured,
			Reason:     ReasonNotConfigured,
			Error:      "servidor de licenças não configurado",
		})
	}
	if _, err := v.publicKey(); err != nil {
		return v.store(State{
			Determined: !v.opts.AllowUnconfigured,
			Reason:     ReasonNotConfigured,
			Error:      err.Error(),
		})
	}

	cachePath := v.resolvedCachePath()
	cached, hasCache := loadCache(cachePath)
	cacheUsable := hasCache && cacheValid(cached, now) && cacheMatchesDevice(cached, v.opts.DeviceID)

	id := v.resolveIdentity(now)
	typedEmail := id.typedEmail
	activationCode := id.activationCode
	googleEmail := id.googleEmail
	googleOK := id.googleOK
	email := id.email
	idToken := id.idToken

	isGoogleAgent := v.opts.IsGoogleAgent != nil && v.opts.IsGoogleAgent()
	if isGoogleAgent && googleOK && googleEmail != "" && typedEmail != "" && typedEmail != googleEmail {
		clearCache(cachePath)
		return v.store(State{
			Determined: true,
			Licensed:   false,
			Reason:     ReasonAccountMismatch,
			Email:      typedEmail,
			DeviceName: v.opts.DeviceName,
			Source:     "identity",
			Error:      fmt.Sprintf("O e-mail informado (%s) não confere com a conta Google ativa no Gemini (%s).", typedEmail, googleEmail),
		})
	}

	if email != "" && !strings.Contains(email, "@") && idToken == "" {
		clearCache(cachePath)
		return v.store(State{
			Determined: true,
			Reason:     ReasonNoIdentity,
			DeviceName: v.opts.DeviceName,
			Source:     "identity",
			Error:      "Informe um e-mail válido e seu código de ativação.",
		})
	}

	if email == "" && idToken == "" {
		// Sem conta identificada: se o recibo assinado deste dispositivo ainda
		// cobre a janela offline, mantém o acesso.
		if !bypassCache && cacheUsable {
			return v.store(v.cachedState(cached, ""))
		}
		return v.store(State{
			Determined: true,
			Reason:     ReasonNoIdentity,
			Email:      email,
			DeviceName: v.opts.DeviceName,
			Source:     "identity",
		})
	}

	// Recibos legados (sem deviceId) não são servidos indefinidamente pelo cache:
	// forçam uma revalidação para vincular este dispositivo. Se a rede falhar, o
	// bloco de erro abaixo mantém o acesso pela janela offline.
	if !bypassCache && cacheUsable && email != "" && cached.Email == email && !isLegacyReceipt(cached) {
		return v.store(v.cachedState(cached, ""))
	}

	response, err := v.requestVerification(ctx, email, idToken, activationCode)
	if err != nil {
		var httpErr *verifyHTTPError
		if errors.As(err, &httpErr) && (httpErr.StatusCode == http.StatusUnauthorized ||
			httpErr.Code == ReasonInvalidToken ||
			httpErr.Code == ReasonExpiredToken ||
			httpErr.Code == ReasonInvalidActivationCode ||
			httpErr.Code == "invalid_email") {
			clearCache(cachePath)
			reason := httpErr.Code
			if reason == "invalid_email" {
				reason = ReasonNoIdentity
			} else if reason == "" {
				reason = ReasonInvalidToken
			}
			return v.store(State{
				Determined: true,
				Reason:     reason,
				Email:      email,
				DeviceName: v.opts.DeviceName,
				Error:      httpErr.Message,
			})
		}
		if cacheUsable && (email == "" || cached.Email == email) {
			return v.store(v.cachedState(cached, err.Error()))
		}
		return v.store(State{
			Determined: true,
			Reason:     ReasonOffline,
			Email:      email,
			DeviceName: v.opts.DeviceName,
			Error:      err.Error(),
		})
	}

	if !response.Licensed {
		clearCache(cachePath)
		respEmail := email
		if strings.TrimSpace(response.Email) != "" {
			respEmail = strings.ToLower(strings.TrimSpace(response.Email))
		}
		return v.store(State{
			Determined:  true,
			Reason:      response.Reason,
			Email:       respEmail,
			MaxDevices:  response.MaxDevices,
			DevicesUsed: response.DevicesUsed,
			DeviceName:  v.opts.DeviceName,
		})
	}

	receipt, verifyErr := v.verifyReceipt(response.Payload, response.Signature, v.opts.DeviceID)
	if verifyErr != nil {
		return v.store(State{
			Determined: true,
			Reason:     ReasonNotLicensed,
			Email:      email,
			DeviceName: v.opts.DeviceName,
			Error:      verifyErr.Error(),
		})
	}

	saveCache(cachePath, receipt)
	return v.store(State{
		Determined:  true,
		Licensed:    true,
		Email:       receipt.Email,
		Plan:        receipt.Plan,
		ExpiresAt:   receipt.ExpiresAt,
		MaxDevices:  receipt.MaxDevices,
		DevicesUsed: receipt.DevicesUsed,
		DeviceName:  v.opts.DeviceName,
		ValidUntil:  receipt.ValidUntil,
		Source:      "online",
		Legacy:      receipt.Legacy,
	})
}

// cacheMatchesDevice aceita recibo vinculado a este dispositivo OU recibo legado
// (sem deviceId), emitido antes do controle de dispositivos.
func cacheMatchesDevice(receipt Receipt, deviceID string) bool {
	if isLegacyReceipt(receipt) {
		return true
	}
	return strings.TrimSpace(deviceID) != "" && receipt.DeviceID == deviceID
}

func (v *Verifier) cachedState(cached Receipt, errMsg string) State {
	return State{
		Determined:  true,
		Licensed:    true,
		Email:       cached.Email,
		Plan:        cached.Plan,
		ExpiresAt:   cached.ExpiresAt,
		MaxDevices:  cached.MaxDevices,
		DevicesUsed: cached.DevicesUsed,
		DeviceName:  v.opts.DeviceName,
		ValidUntil:  cached.ValidUntil,
		Source:      "cache",
		Legacy:      isLegacyReceipt(cached),
		Error:       errMsg,
	}
}

// Refresh força a revalidação online sem apagar o recibo de cache antes da
// resposta do servidor (preserva o fallback offline em caso de queda de rede,
// mas remove o cache imediatamente se o servidor revogar ou rejeitar o token).
func (v *Verifier) Refresh(ctx context.Context) State {
	return v.verify(ctx, true)
}

func (v *Verifier) publicKey() ([]byte, error) {
	encoded := strings.TrimSpace(v.opts.PublicKeyBase64)
	if encoded == "" {
		return nil, fmt.Errorf("chave pública de licença não configurada")
	}
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("chave pública de licença inválida")
	}
	return key, nil
}

// verifyRequest/verifyResponse espelham o contrato de /api/license/verify.
type verifyRequest struct {
	Email          string `json:"email,omitempty"`
	IDToken        string `json:"idToken,omitempty"`
	ActivationCode string `json:"activationCode,omitempty"`
	DeviceID       string `json:"deviceId"`
	DeviceName     string `json:"deviceName,omitempty"`
}

type verifyHTTPError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *verifyHTTPError) Error() string {
	return e.Message
}

type verifyResponse struct {
	Licensed    bool   `json:"licensed"`
	Reason      string `json:"reason,omitempty"`
	Email       string `json:"email,omitempty"`
	MaxDevices  int    `json:"maxDevices,omitempty"`
	DevicesUsed int    `json:"devicesUsed,omitempty"`
	Payload     string `json:"payload,omitempty"`
	Signature   string `json:"signature,omitempty"`
	Error       string `json:"error,omitempty"`
	Code        string `json:"code,omitempty"`
}

func (v *Verifier) requestVerification(ctx context.Context, email, idToken, activationCode string) (verifyResponse, error) {
	endpoint := strings.TrimRight(v.opts.BaseURL, "/") + "/api/license/verify"

	body, err := json.Marshal(verifyRequest{
		Email:          email,
		IDToken:        idToken,
		ActivationCode: activationCode,
		DeviceID:       v.opts.DeviceID,
		DeviceName:     v.opts.DeviceName,
	})
	if err != nil {
		return verifyResponse{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return verifyResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Gmd-Version", updater.AppVersion)
	req.Header.Set("X-Gmd-OS", runtime.GOOS)

	resp, err := v.opts.HTTPClient.Do(req)
	if err != nil {
		return verifyResponse{}, fmt.Errorf("servidor de licenças inacessível: %w", err)
	}
	defer resp.Body.Close()

	rawBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		return verifyResponse{}, fmt.Errorf("falha ao ler resposta do servidor de licenças: %w", readErr)
	}

	var parsed verifyResponse
	decodeErr := json.Unmarshal(rawBody, &parsed)

	if resp.StatusCode != http.StatusOK {
		msg := ""
		code := ""
		if decodeErr == nil {
			msg = strings.TrimSpace(parsed.Error)
			code = strings.TrimSpace(parsed.Code)
		}
		if msg == "" {
			msg = fmt.Sprintf("servidor respondeu %d", resp.StatusCode)
		}
		return verifyResponse{}, &verifyHTTPError{
			StatusCode: resp.StatusCode,
			Code:       code,
			Message:    msg,
		}
	}

	if decodeErr != nil {
		return verifyResponse{}, fmt.Errorf("resposta inválida do servidor de licenças: %w", decodeErr)
	}

	return parsed, nil
}
