package license

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestE2E_PHPBackend exercita o fluxo real: servidor PHP embutido + cliente Go,
// usando o e-mail da conta como identidade.
func TestE2E_PHPBackend(t *testing.T) {
	if _, err := exec.LookPath("php"); err != nil {
		t.Skip("php não encontrado")
	}
	check := exec.Command("php", "-r", "exit(function_exists('sodium_crypto_sign_detached') && in_array('sqlite', PDO::getAvailableDrivers()) ? 0 : 1);")
	if err := check.Run(); err != nil {
		t.Skip("php sem sodium/pdo_sqlite")
	}

	backendDir, err := filepath.Abs("../../updates-backend")
	if err != nil {
		t.Fatalf("caminho do backend: %v", err)
	}
	if _, err := os.Stat(filepath.Join(backendDir, "public", "index.php")); err != nil {
		t.Skipf("updates-backend indisponível: %v", err)
	}

	dir := t.TempDir()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("gerar Ed25519: %v", err)
	}

	rsaPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("gerar RSA: %v", err)
	}
	jwksJSON, err := json.Marshal(map[string]any{
		"keys": []map[string]any{
			{
				"kty": "RSA",
				"kid": "test-rsa-1",
				"use": "sig",
				"alg": "RS256",
				"n":   base64.RawURLEncoding.EncodeToString(rsaPriv.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(rsaPriv.E)).Bytes()),
			},
		},
	})
	if err != nil {
		t.Fatalf("serializar JWKS: %v", err)
	}
	jwksPath := filepath.Join(dir, "jwks.json")
	if err := os.WriteFile(jwksPath, jwksJSON, 0o600); err != nil {
		t.Fatalf("escrever JWKS: %v", err)
	}

	adminHashOut, err := exec.Command("php", "-r", `echo password_hash("senha-e2e", PASSWORD_DEFAULT);`).Output()
	if err != nil {
		t.Fatalf("gerar hash de senha: %v", err)
	}

	config := "<?php\nreturn [\n" +
		"    'token' => 'e2e-token',\n" +
		"    'data_dir' => " + phpStr(filepath.Join(dir, "data")) + ",\n" +
		"    'db_path' => " + phpStr(filepath.Join(dir, "data", "updates.db")) + ",\n" +
		"    'license_signing_key' => " + phpStr(base64.StdEncoding.EncodeToString(priv)) + ",\n" +
		"    'google_jwks_file' => " + phpStr(jwksPath) + ",\n" +
		"    'offline_grace_hours' => 72,\n" +
		"    'admin_password_hash' => " + phpStr(strings.TrimSpace(string(adminHashOut))) + ",\n" +
		"];\n"

	configPath := filepath.Join(backendDir, "config.php")
	if _, err := os.Stat(configPath); err == nil {
		t.Skip("config.php já existe; pulando para não sobrescrever")
	}
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatalf("escrever config: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(configPath) })

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("porta livre: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	server := exec.Command("php", "-S", "127.0.0.1:"+strconv.Itoa(port), "-t", filepath.Join(backendDir, "public"))
	if err := server.Start(); err != nil {
		t.Fatalf("iniciar php -S: %v", err)
	}
	t.Cleanup(func() {
		_ = server.Process.Kill()
		_, _ = server.Process.Wait()
	})

	baseURL := "http://127.0.0.1:" + strconv.Itoa(port)
	waitForServer(t, baseURL+"/api/health")

	adminSession := loginAdmin(t, baseURL, "senha-e2e")
	createLicense(t, baseURL, adminSession, "licenciado@example.com", 2)

	tokenLicenciado := signTestGoogleJWT(t, rsaPriv, "test-rsa-1", "sub-licenciado-1", "licenciado@example.com")
	tokenOutro := signTestGoogleJWT(t, rsaPriv, "test-rsa-1", "sub-outro-1", "outro@example.com")
	tokenSubDistinto := signTestGoogleJWT(t, rsaPriv, "test-rsa-1", "sub-impostor-999", "licenciado@example.com")

	cache := filepath.Join(dir, "license.json")
	verifier := New(Options{
		BaseURL:           baseURL,
		PublicKeyBase64:   base64.StdEncoding.EncodeToString(pub),
		CachePath:         cache,
		IdentityWithToken: staticIdentityToken("licenciado@example.com", tokenLicenciado),
		DeviceID:          "device-e2e-0001",
		DeviceName:        "pc-1",
	})

	state := verifier.Verify(context.Background())
	if !state.Licensed || state.Source != "online" {
		t.Fatalf("esperava licença online válida, obteve %+v", state)
	}
	if state.Email != "licenciado@example.com" {
		t.Fatalf("e-mail inesperado: %q", state.Email)
	}
	if state.DevicesUsed != 1 || state.MaxDevices != 2 {
		t.Fatalf("esperava 1/2 dispositivos usados, obteve %d/%d", state.DevicesUsed, state.MaxDevices)
	}
	if _, err := os.Stat(cache); err != nil {
		t.Fatalf("recibo deveria ser cacheado: %v", err)
	}

	// Sem ID token deve ser rejeitado pelo backend (401 invalid_token).
	noTokenVerifier := New(Options{
		BaseURL:         baseURL,
		PublicKeyBase64: base64.StdEncoding.EncodeToString(pub),
		CachePath:       filepath.Join(dir, "notok.json"),
		Identity:        staticIdentity("licenciado@example.com"),
		DeviceID:        "device-e2e-0001",
	})
	noTokenState := noTokenVerifier.Verify(context.Background())
	if noTokenState.Licensed || noTokenState.Reason != ReasonInvalidToken {
		t.Fatalf("requisição sem idToken deveria bloquear com invalid_token, obteve %+v", noTokenState)
	}

	// Outro google_sub tentando usar o mesmo e-mail já vinculado deve ser bloqueado.
	spoofVerifier := New(Options{
		BaseURL:           baseURL,
		PublicKeyBase64:   base64.StdEncoding.EncodeToString(pub),
		CachePath:         filepath.Join(dir, "spoof.json"),
		IdentityWithToken: staticIdentityToken("licenciado@example.com", tokenSubDistinto),
		DeviceID:          "device-e2e-0001",
	})
	if spoofState := spoofVerifier.Verify(context.Background()); spoofState.Licensed {
		t.Fatalf("sub divergente do já vinculado não deveria liberar: %+v", spoofState)
	}

	// Conta diferente é bloqueada.
	otherVerifier := New(Options{
		BaseURL:           baseURL,
		PublicKeyBase64:   base64.StdEncoding.EncodeToString(pub),
		CachePath:         filepath.Join(dir, "other.json"),
		IdentityWithToken: staticIdentityToken("outro@example.com", tokenOutro),
		DeviceID:          "device-e2e-0001",
	})
	otherState := otherVerifier.Verify(context.Background())
	if otherState.Licensed {
		t.Fatalf("conta sem licença deveria ser bloqueada: %+v", otherState)
	}
	if otherState.Reason != ReasonNotLicensed {
		t.Fatalf("motivo inesperado: %q", otherState.Reason)
	}

	// E-mail com caixa diferente no mesmo dispositivo mantém 1 dispositivo usado.
	upperVerifier := New(Options{
		BaseURL:           baseURL,
		PublicKeyBase64:   base64.StdEncoding.EncodeToString(pub),
		CachePath:         filepath.Join(dir, "upper.json"),
		IdentityWithToken: staticIdentityToken("Licenciado@Example.com", tokenLicenciado),
		DeviceID:          "device-e2e-0001",
		DeviceName:        "pc-1",
	})
	if upperState := upperVerifier.Verify(context.Background()); !upperState.Licensed || upperState.DevicesUsed != 1 {
		t.Fatalf("mesmo dispositivo com caixa diferente deveria continuar com 1 uso: %+v", upperState)
	}

	// Segundo dispositivo distinto ocupa a vaga 2/2.
	dev2Verifier := New(Options{
		BaseURL:           baseURL,
		PublicKeyBase64:   base64.StdEncoding.EncodeToString(pub),
		CachePath:         filepath.Join(dir, "dev2.json"),
		IdentityWithToken: staticIdentityToken("licenciado@example.com", tokenLicenciado),
		DeviceID:          "device-e2e-0002",
		DeviceName:        "pc-2",
	})
	if dev2State := dev2Verifier.Verify(context.Background()); !dev2State.Licensed || dev2State.DevicesUsed != 2 {
		t.Fatalf("segundo dispositivo deveria ocupar 2/2: %+v", dev2State)
	}

	// Terceiro dispositivo distinto é bloqueado por limite de dispositivos.
	dev3Verifier := New(Options{
		BaseURL:           baseURL,
		PublicKeyBase64:   base64.StdEncoding.EncodeToString(pub),
		CachePath:         filepath.Join(dir, "dev3.json"),
		IdentityWithToken: staticIdentityToken("licenciado@example.com", tokenLicenciado),
		DeviceID:          "device-e2e-0003",
		DeviceName:        "pc-3",
	})
	dev3State := dev3Verifier.Verify(context.Background())
	if dev3State.Licensed || dev3State.Reason != ReasonDeviceLimitReached {
		t.Fatalf("terceiro dispositivo deveria ser bloqueado com device_limit_reached, obteve %+v", dev3State)
	}
	if dev3State.DevicesUsed != 2 || dev3State.MaxDevices != 2 {
		t.Fatalf("esperava 2/2 na resposta de limite, obteve %d/%d", dev3State.DevicesUsed, dev3State.MaxDevices)
	}

	// Cache válido mantém o acesso quando o backend cai.
	state = verifier.Verify(context.Background())
	if !state.Licensed {
		t.Fatalf("recibo em cache deveria manter acesso: %+v", state)
	}
}

func staticIdentityToken(email, idToken string) IdentityToken {
	return func() (string, string, bool) { return email, idToken, true }
}

func signTestGoogleJWT(t *testing.T, priv *rsa.PrivateKey, kid, sub, email string) string {
	t.Helper()
	headerJSON, _ := json.Marshal(map[string]string{
		"alg": "RS256",
		"kid": kid,
		"typ": "JWT",
	})
	now := time.Now().Unix()
	claimsJSON, _ := json.Marshal(map[string]any{
		"iss":            "https://accounts.google.com",
		"sub":            sub,
		"email":          email,
		"email_verified": true,
		"iat":            now,
		"exp":            now + 3600,
	})
	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	sum := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatalf("assinar JWT: %v", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func phpStr(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `\'`) + "'"
}

func waitForServer(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("servidor não respondeu em %s", url)
}

func loginAdmin(t *testing.T, baseURL, password string) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookie jar: %v", err)
	}
	client := &http.Client{
		Jar:     jar,
		Timeout: 10 * time.Second,
		// Não seguir redirects: o teste valida o 303 do painel.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	resp, err := client.Get(baseURL + "/admin")
	if err != nil {
		t.Fatalf("GET /admin: %v", err)
	}
	csrf := extractCSRF(readBody(t, resp))

	form := "csrf=" + csrf + "&password=" + password
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/admin/login", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("POST /admin/login: %v", err)
	}
	loginBody := readBody(t, resp)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login esperava 303, obteve %d; corpo: %.400s", resp.StatusCode, loginBody)
	}
	return client
}

func createLicense(t *testing.T, baseURL string, client *http.Client, email string, maxDevices int) {
	t.Helper()
	resp, err := client.Get(baseURL + "/admin/licenses/new")
	if err != nil {
		t.Fatalf("GET new: %v", err)
	}
	csrf := extractCSRF(readBody(t, resp))

	form := "csrf=" + csrf + "&email=" + email + "&name=E2E&max_devices=" + strconv.Itoa(maxDevices)
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/admin/licenses", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("POST criar: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("criação esperava 303, obteve %d", resp.StatusCode)
	}
}

func extractCSRF(html string) string {
	idx := strings.Index(html, `name="csrf" value="`)
	if idx < 0 {
		return ""
	}
	rest := html[idx+len(`name="csrf" value="`):]
	end := strings.Index(rest, `"`)
	return rest[:end]
}

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("ler corpo: %v", err)
	}
	return string(data)
}
