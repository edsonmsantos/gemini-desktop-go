package license

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

func TestUnconfiguredBaseURLDoesNotBlock(t *testing.T) {
	keys := newTestKeys(t)
	v := newVerifier(t, keys, "", filepath.Join(t.TempDir(), "l.json"), staticIdentity("a@b.com"))
	state := v.Verify(context.Background())
	if state.Determined {
		t.Fatalf("sem backend configurado o estado deve ser indeterminado: %+v", state)
	}
	if state.Blocked() {
		t.Fatal("estado indeterminado não deve bloquear")
	}
}
