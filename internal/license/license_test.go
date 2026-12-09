package license

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type testKeys struct {
	public  ed25519.PublicKey
	private ed25519.PrivateKey
	pubB64  string
}

func newTestKeys(t *testing.T) testKeys {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("gerar chave: %v", err)
	}
	return testKeys{public: pub, private: priv, pubB64: base64.StdEncoding.EncodeToString(pub)}
}

func (k testKeys) receipt(t *testing.T, r Receipt) (payload, signature string) {
	t.Helper()
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	sig := ed25519.Sign(k.private, raw)
	return encodeBase64URL(raw), base64.StdEncoding.EncodeToString(sig)
}

func encodeBase64URL(raw []byte) string {
	return strings.NewReplacer("+", "-", "/", "_").Replace(base64.StdEncoding.EncodeToString(raw))
}

func staticIdentity(email string) Identity {
	return func() (string, bool) { return email, true }
}

func validReceipt(validUntil time.Time) Receipt {
	return Receipt{
		Licensed:   true,
		Email:      "fulano@example.com",
		Plan:       "default",
		DeviceID:   "device-test-0001",
		ValidUntil: validUntil.UTC().Format(time.RFC3339),
	}
}

func newVerifier(t *testing.T, keys testKeys, baseURL, cachePath string, identity Identity) *Verifier {
	t.Helper()
	return New(Options{
		BaseURL:         baseURL,
		PublicKeyBase64: keys.pubB64,
		Identity:        identity,
		CachePath:       cachePath,
		DeviceID:        "device-test-0001",
		DeviceName:      "test-pc",
	})
}

func TestVerifyLicensedOnline(t *testing.T) {
	keys := newTestKeys(t)
	payload, signature := keys.receipt(t, validReceipt(time.Now().Add(72*time.Hour)))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/license/verify" {
			t.Errorf("caminho inesperado: %s", r.URL.Path)
		}
		if r.Header.Get("X-Gmd-OS") == "" {
			t.Error("cabeçalho X-Gmd-OS ausente")
		}
		_ = json.NewEncoder(w).Encode(verifyResponse{
			Licensed:  true,
			Payload:   payload,
			Signature: signature,
		})
	}))
	defer server.Close()

	cache := filepath.Join(t.TempDir(), "license.json")
	v := newVerifier(t, keys, server.URL, cache, staticIdentity("fulano@example.com"))

	state := v.Verify(context.Background())
	if !state.Licensed || !state.Determined {
		t.Fatalf("esperava licenciado, obteve %+v", state)
	}
	if state.Source != "online" {
		t.Fatalf("esperava source=online, obteve %q", state.Source)
	}
	if state.Email != "fulano@example.com" {
		t.Fatalf("e-mail inesperado: %q", state.Email)
	}
	if _, ok := loadCache(cache); !ok {
		t.Fatal("recibo deveria ter sido cacheado")
	}
}

func TestVerifyNotLicensed(t *testing.T) {
	keys := newTestKeys(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(verifyResponse{Licensed: false, Reason: "not_licensed"})
	}))
	defer server.Close()

	v := newVerifier(t, keys, server.URL, filepath.Join(t.TempDir(), "l.json"), staticIdentity("x@y.com"))
	state := v.Verify(context.Background())
	if !state.Blocked() {
		t.Fatalf("esperava bloqueio, obteve %+v", state)
	}
	if state.Reason != ReasonNotLicensed {
		t.Fatalf("motivo inesperado: %q", state.Reason)
	}
}

func TestVerifyTamperedReceipt(t *testing.T) {
	keys := newTestKeys(t)
	other := newTestKeys(t)
	payload, _ := keys.receipt(t, validReceipt(time.Now().Add(time.Hour)))
	_, wrongSig := other.receipt(t, validReceipt(time.Now().Add(time.Hour)))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(verifyResponse{Licensed: true, Payload: payload, Signature: wrongSig})
	}))
	defer server.Close()

	v := newVerifier(t, keys, server.URL, filepath.Join(t.TempDir(), "l.json"), staticIdentity("a@b.com"))
	state := v.Verify(context.Background())
	if state.Licensed {
		t.Fatalf("recibo com assinatura de outra chave não deveria validar: %+v", state)
	}
}

func TestOfflineUsesValidCache(t *testing.T) {
	keys := newTestKeys(t)
	cache := filepath.Join(t.TempDir(), "license.json")
	receipt := validReceipt(time.Now().Add(48 * time.Hour))
	saveCache(cache, receipt)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "indisponível", http.StatusInternalServerError)
	}))
	defer server.Close()

	v := newVerifier(t, keys, server.URL, cache, staticIdentity("fulano@example.com"))
	state := v.Verify(context.Background())
	if !state.Licensed || state.Source != "cache" {
		t.Fatalf("esperava cache válido, obteve %+v", state)
	}
}

func TestExpiredCacheBlocksOffline(t *testing.T) {
	keys := newTestKeys(t)
	cache := filepath.Join(t.TempDir(), "license.json")
	saveCache(cache, validReceipt(time.Now().Add(-time.Hour)))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "indisponível", http.StatusInternalServerError)
	}))
	defer server.Close()

	v := newVerifier(t, keys, server.URL, cache, staticIdentity("fulano@example.com"))
	state := v.Verify(context.Background())
	if state.Licensed {
		t.Fatalf("cache expirado não deveria liberar: %+v", state)
	}
	if state.Reason != ReasonOffline {
		t.Fatalf("esperava offline, obteve %q", state.Reason)
	}
}

func TestCacheForOtherAccountIsIgnored(t *testing.T) {
	keys := newTestKeys(t)
	cache := filepath.Join(t.TempDir(), "license.json")
	saveCache(cache, validReceipt(time.Now().Add(48*time.Hour))) // fulano@example.com

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(verifyResponse{Licensed: false, Reason: "not_licensed"})
	}))
	defer server.Close()

	v := newVerifier(t, keys, server.URL, cache, staticIdentity("outro@example.com"))
	state := v.Verify(context.Background())
	if state.Licensed {
		t.Fatalf("cache de outra conta não deveria liberar: %+v", state)
	}
}

func TestNoIdentity(t *testing.T) {
	keys := newTestKeys(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("não deveria consultar o servidor sem identidade")
	}))
	defer server.Close()

	identity := func() (string, bool) { return "", false }
	v := newVerifier(t, keys, server.URL, filepath.Join(t.TempDir(), "l.json"), identity)
	state := v.Verify(context.Background())
	if state.Reason != ReasonNoIdentity {
		t.Fatalf("esperava no_identity, obteve %+v", state)
	}
}

func TestExpiredGoogleTokenKeepsValidReceipt(t *testing.T) {
	keys := newTestKeys(t)
	cache := filepath.Join(t.TempDir(), "license.json")
	saveCache(cache, validReceipt(time.Now().Add(12*time.Hour)))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("não deveria consultar o servidor sem identidade")
	}))
	defer server.Close()

	identity := func() (string, bool) { return "", false }
	v := newVerifier(t, keys, server.URL, cache, identity)

	state := v.Verify(context.Background())
	if !state.Licensed || state.Source != "cache" {
		t.Fatalf("recibo válido deveria manter acesso com token vencido: %+v", state)
	}
}

func TestUnconfiguredBaseURLBlocksByDefault(t *testing.T) {
	keys := newTestKeys(t)
	v := newVerifier(t, keys, "", filepath.Join(t.TempDir(), "l.json"), staticIdentity("a@b.com"))
	state := v.Verify(context.Background())
	if !state.Determined {
		t.Fatalf("sem backend configurado o padrão fail-closed deve ser determinado: %+v", state)
	}
	if !state.Blocked() || state.Reason != ReasonNotConfigured {
		t.Fatalf("sem backend configurado deveria bloquear com not_configured: %+v", state)
	}

	optOut := New(Options{
		BaseURL:           "",
		PublicKeyBase64:   keys.pubB64,
		Identity:          staticIdentity("a@b.com"),
		CachePath:         filepath.Join(t.TempDir(), "l2.json"),
		DeviceID:          "device-test-0001",
		AllowUnconfigured: true,
	})
	optState := optOut.Verify(context.Background())
	if optState.Determined || optState.Blocked() {
		t.Fatalf("com AllowUnconfigured=true não deveria bloquear: %+v", optState)
	}
}

func TestIdentityForBinary_GoogleAccountsFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")

	dir := filepath.Join(home, ".gemini")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "google_accounts.json"), []byte(`{"active":"  cli@example.com  "}`), 0o600); err != nil {
		t.Fatalf("google_accounts: %v", err)
	}

	email, ok := IdentityForBinary("gemini")()
	if !ok || email != "cli@example.com" {
		t.Fatalf("gemini deveria resolver google_accounts.json, obteve ok=%v email=%q", ok, email)
	}

	emailAgy, okAgy := IdentityForBinary("agy")()
	if !okAgy || emailAgy != "cli@example.com" {
		t.Fatalf("agy sem keyring deveria usar fallback de google_accounts.json, obteve ok=%v email=%q", okAgy, emailAgy)
	}
}

func TestDefaultDevice_Stable(t *testing.T) {
	id1, name1 := DefaultDevice()
	id2, name2 := DefaultDevice()
	if len(id1) != 64 || id1 != id2 {
		t.Fatalf("deviceID instável ou tamanho inesperado: %q vs %q", id1, id2)
	}
	if name1 == "" || name1 != name2 {
		t.Fatalf("deviceName inválido: %q vs %q", name1, name2)
	}
}

func TestVerifyDeviceLimitReached(t *testing.T) {
	keys := newTestKeys(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req verifyRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode req: %v", err)
		}
		if req.DeviceID != "dev-hw-004" {
			t.Errorf("esperava deviceId=dev-hw-004, obteve %q", req.DeviceID)
		}
		_ = json.NewEncoder(w).Encode(verifyResponse{
			Licensed:    false,
			Reason:      ReasonDeviceLimitReached,
			Email:       req.Email,
			MaxDevices:  3,
			DevicesUsed: 3,
		})
	}))
	defer server.Close()

	v := New(Options{
		BaseURL:         server.URL,
		PublicKeyBase64: keys.pubB64,
		Identity:        staticIdentity("a@gmail.com"),
		CachePath:       filepath.Join(t.TempDir(), "l.json"),
		DeviceID:        "dev-hw-004",
		DeviceName:      "notebook-04",
	})
	state := v.Verify(context.Background())
	if !state.Blocked() || state.Reason != ReasonDeviceLimitReached {
		t.Fatalf("esperava bloqueio por limite de dispositivos, obteve %+v", state)
	}
	if state.MaxDevices != 3 || state.DevicesUsed != 3 {
		t.Fatalf("esperava 3/3 dispositivos, obteve %d/%d", state.DevicesUsed, state.MaxDevices)
	}
}

func TestCacheFromOtherDeviceIsIgnored(t *testing.T) {
	keys := newTestKeys(t)
	cache := filepath.Join(t.TempDir(), "license.json")
	otherDeviceReceipt := validReceipt(time.Now().Add(48 * time.Hour))
	otherDeviceReceipt.DeviceID = "device-outro"
	saveCache(cache, otherDeviceReceipt)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(verifyResponse{
			Licensed:    false,
			Reason:      ReasonDeviceLimitReached,
			MaxDevices:  1,
			DevicesUsed: 1,
		})
	}))
	defer server.Close()

	v := New(Options{
		BaseURL:         server.URL,
		PublicKeyBase64: keys.pubB64,
		Identity:        staticIdentity("fulano@example.com"),
		CachePath:       cache,
		DeviceID:        "device-atual",
	})
	state := v.Verify(context.Background())
	if state.Licensed {
		t.Fatalf("cache copiado de outro dispositivo não deveria liberar: %+v", state)
	}
}

// Compatibilidade de transição: recibo assinado SEM deviceId (emissão anterior
// ao controle de dispositivos) continua liberando o acesso e é marcado como
// legado. A assinatura Ed25519 permanece obrigatória.
func TestVerifyAcceptsLegacyReceiptWithoutDevice(t *testing.T) {
	keys := newTestKeys(t)
	r := validReceipt(time.Now().Add(time.Hour))
	r.DeviceID = ""
	payload, signature := keys.receipt(t, r)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(verifyResponse{
			Licensed:  true,
			Payload:   payload,
			Signature: signature,
		})
	}))
	defer server.Close()

	v := newVerifier(t, keys, server.URL, filepath.Join(t.TempDir(), "l.json"), staticIdentity("fulano@example.com"))
	state := v.Verify(context.Background())
	if !state.Licensed || state.Blocked() {
		t.Fatalf("recibo legado sem deviceId deveria liberar: %+v", state)
	}
	if !state.Legacy {
		t.Fatalf("recibo sem deviceId deveria ser marcado como legado: %+v", state)
	}
}

func TestLegacyReceiptCacheIsAcceptedOfflineButRevalidates(t *testing.T) {
	keys := newTestKeys(t)
	cache := filepath.Join(t.TempDir(), "license.json")
	legacy := validReceipt(time.Now().Add(48 * time.Hour))
	legacy.DeviceID = ""
	saveCache(cache, legacy)

	// Sem identidade: o cache legado dentro da janela offline mantém o acesso.
	v := New(Options{
		BaseURL:         "http://127.0.0.1:1",
		PublicKeyBase64: keys.pubB64,
		Identity:        staticIdentity(""),
		CachePath:       cache,
		DeviceID:        "device-atual",
	})
	state := v.Verify(context.Background())
	if !state.Licensed || state.Source != "cache" || !state.Legacy {
		t.Fatalf("cache legado deveria liberar offline e ser sinalizado: %+v", state)
	}

	// Com identidade, o cache legado NÃO é servido direto: tenta revalidar.
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		var req verifyRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.DeviceID != "device-atual" {
			t.Errorf("revalidação deveria enviar o deviceId, obteve %q", req.DeviceID)
		}
		_ = json.NewEncoder(w).Encode(verifyResponse{Licensed: false, Reason: ReasonNotLicensed})
	}))
	defer server.Close()
	v2 := New(Options{
		BaseURL:         server.URL,
		PublicKeyBase64: keys.pubB64,
		Identity:        staticIdentity("fulano@example.com"),
		CachePath:       cache,
		DeviceID:        "device-atual",
	})
	_ = v2.Verify(context.Background())
	if !called {
		t.Fatal("recibo legado deveria forçar revalidação online para vincular o dispositivo")
	}
}

func TestVerifySendsIDTokenAndHandles401(t *testing.T) {
	keys := newTestKeys(t)
	var gotToken string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req verifyRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotToken = req.IDToken
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(verifyResponse{
			Code:  ReasonInvalidToken,
			Error: "token inválido",
		})
	}))
	defer server.Close()

	cache := filepath.Join(t.TempDir(), "license.json")
	saveCache(cache, validReceipt(time.Now().Add(24*time.Hour)))

	v := New(Options{
		BaseURL:         server.URL,
		PublicKeyBase64: keys.pubB64,
		IdentityWithToken: func() (string, string, bool) {
			return "fulano@example.com", "jwt.abc.xyz", true
		},
		CachePath: cache,
		DeviceID:  "device-test-0001",
	})
	// Refresh deve enviar idToken e, diante de 401, limpar cache e bloquear.
	state := v.Refresh(context.Background())
	if gotToken != "jwt.abc.xyz" {
		t.Fatalf("esperava idToken enviado no POST, obteve %q", gotToken)
	}
	if !state.Blocked() || state.Reason != ReasonInvalidToken {
		t.Fatalf("esperava bloqueio com invalid_token após 401, obteve %+v", state)
	}
	if _, ok := loadCache(cache); ok {
		t.Fatal("cache deveria ter sido removido após 401 invalid_token")
	}
}

func TestRefreshPreservesCacheOnNetworkOrServerFailure(t *testing.T) {
	keys := newTestKeys(t)
	cache := filepath.Join(t.TempDir(), "license.json")
	saveCache(cache, validReceipt(time.Now().Add(24*time.Hour)))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("<html>502 Bad Gateway</html>"))
	}))
	defer server.Close()

	v := newVerifier(t, keys, server.URL, cache, staticIdentity("fulano@example.com"))
	state := v.Refresh(context.Background())
	if !state.Licensed || state.Source != "cache" {
		t.Fatalf("Refresh com erro 502 HTML deveria preservar cache offline válido: %+v", state)
	}
	if !strings.Contains(state.Error, "502") {
		t.Fatalf("esperava menção ao status 502 no erro, obteve %q", state.Error)
	}
}

func TestHybridActivationCodeAndGoogleMismatch(t *testing.T) {
	keys := newTestKeys(t)
	r := validReceipt(time.Now().Add(24 * time.Hour))
	r.Email = "cliente@example.com"
	payload, signature := keys.receipt(t, r)

	var gotEmail, gotCode, gotTok string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body verifyRequest
		_ = json.NewDecoder(req.Body).Decode(&body)
		gotEmail = body.Email
		gotCode = body.ActivationCode
		gotTok = body.IDToken
		_ = json.NewEncoder(w).Encode(verifyResponse{
			Licensed:  true,
			Payload:   payload,
			Signature: signature,
		})
	}))
	defer server.Close()

	dir := t.TempDir()
	// 1. Motor não-Google confia no e-mail digitado + envia activationCode.
	vNonGoogle := New(Options{
		BaseURL:           server.URL,
		PublicKeyBase64:   keys.pubB64,
		CachePath:         filepath.Join(dir, "lic1.json"),
		CredentialsPath:   filepath.Join(dir, "creds1.json"),
		DeviceID:          "device-test-0001",
		IdentityWithToken: func() (string, string, bool) { return "outra@gmail.com", "tok.google", true },
		IsGoogleAgent:     func() bool { return false },
	})
	if err := vNonGoogle.SetCredentials("Cliente@Example.com", "gmd-abcd-efgh-ijkl"); err != nil {
		t.Fatalf("SetCredentials: %v", err)
	}
	st := vNonGoogle.Verify(context.Background())
	if !st.Licensed || gotEmail != "cliente@example.com" || gotCode != "GMD-ABCD-EFGH-IJKL" || gotTok != "" {
		t.Fatalf("falha no fluxo não-Google: st=%+v email=%q code=%q tok=%q", st, gotEmail, gotCode, gotTok)
	}

	// 2. Motor Google rejeita localmente quando o e-mail digitado difere da conta Google ativa.
	vGoogle := New(Options{
		BaseURL:           server.URL,
		PublicKeyBase64:   keys.pubB64,
		CachePath:         filepath.Join(dir, "lic2.json"),
		CredentialsPath:   filepath.Join(dir, "creds2.json"),
		DeviceID:          "device-test-0001",
		IdentityWithToken: func() (string, string, bool) { return "outra@gmail.com", "tok.google", true },
		IsGoogleAgent:     func() bool { return true },
	})
	_ = vGoogle.SetCredentials("cliente@example.com", "GMD-ABCD-EFGH-IJKL")
	stMismatch := vGoogle.Verify(context.Background())
	if stMismatch.Licensed || stMismatch.Reason != ReasonAccountMismatch {
		t.Fatalf("esperava account_mismatch no motor Google, obteve %+v", stMismatch)
	}
}

func TestVerifyNonEmailUsernameFallsBackToNoIdentity(t *testing.T) {
	keys := newTestKeys(t)
	dir := t.TempDir()

	// Simula detecção de username sem @ (ex.: Command Code auth.json) sem idToken:
	// não deve bater no servidor com e-mail inválido nem retornar offline.
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "E-mail inválido",
			"code":  "invalid_email",
		})
	}))
	defer server.Close()

	v := New(Options{
		BaseURL:           server.URL,
		PublicKeyBase64:   keys.pubB64,
		CachePath:         filepath.Join(dir, "lic.json"),
		CredentialsPath:   filepath.Join(dir, "creds.json"),
		DeviceID:          "device-test-0001",
		IdentityWithToken: func() (string, string, bool) { return "edsonlucianomsqhoe", "", true },
	})

	st := v.Verify(context.Background())
	if called {
		t.Fatal("não deveria consultar o servidor com username sem @")
	}
	if st.Reason != ReasonNoIdentity {
		t.Fatalf("esperava reason=%q para habilitar formulário de ativação, obteve %+v", ReasonNoIdentity, st)
	}
	if st.Email != "" {
		t.Fatalf("não deveria preencher Email com username sem @, obteve %q", st.Email)
	}
}

func TestAuthPayloadPrefersSavedCredentialsOverMismatchedGoogle(t *testing.T) {
	keys := newTestKeys(t)
	dir := t.TempDir()
	v := New(Options{
		BaseURL:           "https://license.exemplo.com",
		PublicKeyBase64:   keys.pubB64,
		CachePath:         filepath.Join(dir, "lic.json"),
		CredentialsPath:   filepath.Join(dir, "creds.json"),
		DeviceID:          "device-test-0001",
		IdentityWithToken: func() (string, string, bool) { return "outra@gmail.com", "jwt.other", true },
	})
	if err := v.SetCredentials("Thiago.Saul.Agy@gmail.com", "gmd-1111-2222-3333"); err != nil {
		t.Fatalf("SetCredentials: %v", err)
	}

	email, tok, code, dev, ok := v.AuthPayload()
	if !ok {
		t.Fatal("esperava ok=true")
	}
	if email != "thiago.saul.agy@gmail.com" || tok != "" || code != "GMD-1111-2222-3333" || dev != "device-test-0001" {
		t.Fatalf("AuthPayload inesperado: email=%q tok=%q code=%q dev=%q", email, tok, code, dev)
	}
}

func TestAuthPayloadClearsExpiredJWTWhenActivationCodePresent(t *testing.T) {
	keys := newTestKeys(t)
	dir := t.TempDir()
	now := time.Unix(1700000000, 0)

	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`))
	pay := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"thiago@example.com","exp":1699999000}`))
	expiredJWT := hdr + "." + pay + ".sig"

	v := New(Options{
		BaseURL:           "https://license.exemplo.com",
		PublicKeyBase64:   keys.pubB64,
		CachePath:         filepath.Join(dir, "lic.json"),
		CredentialsPath:   filepath.Join(dir, "creds.json"),
		DeviceID:          "device-test-0001",
		Now:               func() time.Time { return now },
		IdentityWithToken: func() (string, string, bool) { return "thiago@example.com", expiredJWT, true },
	})
	if err := v.SetCredentials("thiago@example.com", "GMD-AAAA-BBBB-CCCC"); err != nil {
		t.Fatalf("SetCredentials: %v", err)
	}

	email, tok, code, _, ok := v.AuthPayload()
	if !ok || email != "thiago@example.com" || tok != "" || code != "GMD-AAAA-BBBB-CCCC" {
		t.Fatalf("esperava idToken vencido limpo quando há código de ativação: ok=%v email=%q tok=%q code=%q", ok, email, tok, code)
	}
}
