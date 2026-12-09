package agentauth

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestDetect_UnknownAgentNotDetermined(t *testing.T) {
	st := Detect("algum-agente-desconhecido")
	if st.Determined {
		t.Fatalf("agente desconhecido não deveria ser determinado: %+v", st)
	}
}

func TestDetect_GeminiMissingCredentials(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	t.Setenv("ANTIGRAVITY_API_KEY", "")

	st := Detect("gemini")
	if !st.Determined {
		t.Fatalf("gemini deveria ser determinável: %+v", st)
	}
	if st.Authenticated {
		t.Fatalf("sem credenciais não deveria estar autenticado: %+v", st)
	}
}

func TestDetect_GeminiWithOAuthFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	t.Setenv("ANTIGRAVITY_API_KEY", "")

	dir := filepath.Join(home, ".gemini")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "oauth_creds.json"), []byte(`{"access_token":"x","refresh_token":"y"}`), 0o600); err != nil {
		t.Fatalf("creds: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "google_accounts.json"), []byte(`{"active":"dev@example.com"}`), 0o600); err != nil {
		t.Fatalf("account: %v", err)
	}

	st := Detect("gemini")
	if !st.Determined || !st.Authenticated {
		t.Fatalf("esperava autenticado: %+v", st)
	}
	if st.Account != "dev@example.com" {
		t.Fatalf("conta inesperada: %q", st.Account)
	}
}

func TestNormalize(t *testing.T) {
	cases := map[string]string{
		`C:\Users\dev\AppData\Local\agy\bin\agy.exe`: "agy",
		"AGY.EXE":               "agy",
		"/usr/local/bin/gemini": "gemini",
		"gemini.cmd":            "gemini",
		"  agy  ":               "agy",
	}
	for in, want := range cases {
		if got := normalize(in); got != want {
			t.Fatalf("normalize(%q) = %q, esperado %q", in, got, want)
		}
	}
}

func TestParseCredentialBlob(t *testing.T) {
	idTok, email, ok := parseCredentialBlob([]byte(`{"token":"abc","auth_method":"consumer","id_token_email":"user@example.com","id_token":"tok123"}`))
	if !ok || email != "user@example.com" || idTok != "tok123" {
		t.Fatalf("parse falhou: ok=%v email=%q idTok=%q", ok, email, idTok)
	}

	if _, _, ok := parseCredentialBlob([]byte(`raw-non-json-token`)); ok {
		t.Fatal("blob não-JSON não deveria marcar parsedOK=true")
	}

	if _, _, ok := parseCredentialBlob(nil); ok {
		t.Fatal("blob vazio não deveria marcar parsedOK=true")
	}
}

func TestDetect_AgyWithoutDBusFallsBackSafely(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	t.Setenv("ANTIGRAVITY_API_KEY", "")

	st := Detect("agy")
	if st.Determined {
		t.Fatalf("sem keyring disponível e sem oauth_creds.json não deveria bloquear: %+v", st)
	}
}

func TestReadOAuthIDToken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	dir := filepath.Join(home, ".gemini")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "oauth_creds.json"), []byte(`{"access_token":"x","id_token":"tok.header.sig"}`), 0o600); err != nil {
		t.Fatalf("creds: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "google_accounts.json"), []byte(`{"active":"cli@example.com"}`), 0o600); err != nil {
		t.Fatalf("accounts: %v", err)
	}

	tok, email, ok := ReadOAuthIDToken()
	if !ok || tok != "tok.header.sig" || email != "cli@example.com" {
		t.Fatalf("ReadOAuthIDToken falhou: ok=%v tok=%q email=%q", ok, tok, email)
	}
}

func makeTestJWT(email string) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256"}`))
	pay := base64.RawURLEncoding.EncodeToString([]byte(`{"email":"` + email + `"}`))
	return hdr + "." + pay + ".sig"
}

func TestReadOAuthIDToken_PrefersJWTClaimOverAccountsFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	dir := filepath.Join(home, ".gemini")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	jwt := makeTestJWT("TokenUser@Example.com")
	if err := os.WriteFile(filepath.Join(dir, "oauth_creds.json"), []byte(`{"id_token":"`+jwt+`"}`), 0o600); err != nil {
		t.Fatalf("creds: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "google_accounts.json"), []byte(`{"active":"other@example.com"}`), 0o600); err != nil {
		t.Fatalf("accounts: %v", err)
	}

	tok, email, ok := ReadOAuthIDToken()
	if !ok || tok != jwt || email != "tokenuser@example.com" {
		t.Fatalf("esperava email do JWT, obteve ok=%v tok=%q email=%q", ok, tok, email)
	}
}

func TestParseCredentialBlob_PrefersJWTClaim(t *testing.T) {
	jwt := makeTestJWT("real@example.com")
	blob := []byte(`{"id_token_email":"stale@example.com","id_token":"` + jwt + `"}`)
	tok, email, ok := parseCredentialBlob(blob)
	if !ok || tok != jwt || email != "real@example.com" {
		t.Fatalf("esperava email do JWT no blob, obteve ok=%v tok=%q email=%q", ok, tok, email)
	}
}
