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
	"fmt"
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
	ReasonNotLicensed        = "not_licensed"
	ReasonSuspended          = "suspended"
	ReasonExpired            = "expired"
	ReasonDeviceLimitReached = "device_limit_reached"
	ReasonNoIdentity         = "no_identity"
	ReasonOffline            = "offline"
	ReasonNotConfigured      = "not_configured"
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
	ValidUntil string    `json:"validUntil,omitempty"`
	Source     string    `json:"source,omitempty"`
	CheckedAt  time.Time `json:"checkedAt"`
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
	// CachePath é o arquivo onde o recibo é persistido. Vazio usa o padrão.
	CachePath string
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

	mu   sync.RWMutex
	last State
}

// New cria um verificador.
func New(opts Options) *Verifier {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 8 * time.Second}
	}
	if opts.Identity == nil {
		opts.Identity = DefaultIdentity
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

// Verify consulta o servidor e devolve o estado atual.
//
// Ordem: recibo em cache válido -> validação online. Quando a rede falha e há
// recibo dentro da janela offline, o cache prevalece.
func (v *Verifier) Verify(ctx context.Context) State {
	now := v.opts.Now()

	if strings.TrimSpace(v.opts.BaseURL) == "" {
		return v.store(State{Determined: false, Reason: ReasonNotConfigured})
	}
	if _, err := v.publicKey(); err != nil {
		return v.store(State{Determined: false, Reason: ReasonNotConfigured, Error: err.Error()})
	}

	cachePath := v.resolvedCachePath()
	cached, hasCache := loadCache(cachePath)
	cacheUsable := hasCache && cacheValid(cached, now) && cacheMatchesDevice(cached, v.opts.DeviceID)

	email, ok := v.opts.Identity()
	email = strings.ToLower(strings.TrimSpace(email))
	if !ok || email == "" {
		// Sem conta identificada: se o recibo assinado deste dispositivo ainda
		// cobre a janela offline, mantém o acesso.
		if cacheUsable {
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

	if cacheUsable && cached.Email == email {
		return v.store(v.cachedState(cached, ""))
	}

	response, err := v.requestVerification(ctx, email)
	if err != nil {
		if cacheUsable {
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
		return v.store(State{
			Determined:  true,
			Reason:      response.Reason,
			Email:       email,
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
	})
}

func cacheMatchesDevice(receipt Receipt, deviceID string) bool {
	return receipt.DeviceID == "" || deviceID == "" || receipt.DeviceID == deviceID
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
		Error:       errMsg,
	}
}

// Refresh força a revalidação online, ignorando o cache.
func (v *Verifier) Refresh(ctx context.Context) State {
	clearCache(v.resolvedCachePath())
	return v.Verify(ctx)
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
	Email      string `json:"email"`
	DeviceID   string `json:"deviceId"`
	DeviceName string `json:"deviceName,omitempty"`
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

func (v *Verifier) requestVerification(ctx context.Context, email string) (verifyResponse, error) {
	endpoint := strings.TrimRight(v.opts.BaseURL, "/") + "/api/license/verify"

	body, err := json.Marshal(verifyRequest{
		Email:      email,
		DeviceID:   v.opts.DeviceID,
		DeviceName: v.opts.DeviceName,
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

	var parsed verifyResponse
	if decodeErr := json.NewDecoder(resp.Body).Decode(&parsed); decodeErr != nil {
		return verifyResponse{}, fmt.Errorf("resposta inválida do servidor de licenças: %w", decodeErr)
	}

	if resp.StatusCode != http.StatusOK {
		msg := parsed.Error
		if msg == "" {
			msg = fmt.Sprintf("servidor respondeu %d", resp.StatusCode)
		}
		return verifyResponse{}, fmt.Errorf("%s", msg)
	}

	return parsed, nil
}
