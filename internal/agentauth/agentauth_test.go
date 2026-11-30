package agentauth

import (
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
