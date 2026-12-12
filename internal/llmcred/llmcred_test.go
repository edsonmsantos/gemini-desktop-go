package llmcred

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestFetchAndCache(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if r.URL.Path != "/api/llm/credentials" {
			http.NotFound(w, r)
			return
		}
		// Confere que a identidade foi enviada.
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["email"] != "user@exemplo.com" || body["idToken"] != "tok-1" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "sem identidade", "code": "invalid_token"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"baseURL":      "https://llm.exemplo.com/v1",
			"apiKey":       "sk-abc123",
			"plan":         "pro",
			"combo":        "stv/pro",
			"defaultModel": "deepseek/deepseek-v4-pro",
		})
	}))
	defer srv.Close()

	cache := filepath.Join(t.TempDir(), "cred.json")
	c := New(Config{
		BaseURL:   srv.URL,
		CachePath: cache,
		Identity: func() (string, string, bool) {
			return "user@exemplo.com", "tok-1", true
		},
	})

	cred, err := c.Fetch(context.Background(), false)
	if err != nil {
		t.Fatalf("Fetch falhou: %v", err)
	}
	if cred.APIKey != "sk-abc123" || cred.BaseURL != "https://llm.exemplo.com/v1" {
		t.Fatalf("credencial inesperada: %+v", cred)
	}
	if cred.Plan != "pro" || cred.Combo != "stv/pro" {
		t.Fatalf("plano/combo inesperados: %+v", cred)
	}
	// Modelo padrão do plano vem do painel admin.
	if cred.DefaultModel != "deepseek/deepseek-v4-pro" {
		t.Fatalf("defaultModel inesperado: %q", cred.DefaultModel)
	}

	// O campo sobrevive ao cache em disco (leitura por outro cliente).
	cached, ok := New(Config{BaseURL: srv.URL, CachePath: cache}).Cached()
	if !ok || cached.DefaultModel != "deepseek/deepseek-v4-pro" {
		t.Fatalf("defaultModel não persistiu no cache: %+v ok=%v", cached, ok)
	}

	// Segunda chamada usa cache: não deve haver novo hit.
	before := atomic.LoadInt32(&hits)
	if _, err := c.Fetch(context.Background(), false); err != nil {
		t.Fatalf("segundo Fetch falhou: %v", err)
	}
	if atomic.LoadInt32(&hits) != before {
		t.Errorf("deveria usar cache, houve novo request")
	}

	// force=true refaz a chamada.
	if _, err := c.Fetch(context.Background(), true); err != nil {
		t.Fatalf("Fetch forçado falhou: %v", err)
	}
	if atomic.LoadInt32(&hits) != before+1 {
		t.Errorf("force deveria refazer a chamada")
	}

	// Cache em disco existe e tem permissão restrita.
	fi, err := os.Stat(cache)
	if err != nil {
		t.Fatalf("cache não gravado: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("permissão do cache = %o, esperado 600", perm)
	}
}

func TestFetchWithoutIdentity(t *testing.T) {
	c := New(Config{
		BaseURL:   "http://127.0.0.1:1",
		CachePath: filepath.Join(t.TempDir(), "c.json"),
		Identity:  func() (string, string, bool) { return "", "", false },
	})
	_, err := c.Fetch(context.Background(), false)
	if !errors.Is(err, ErrNotAuthenticated) {
		t.Fatalf("esperava ErrNotAuthenticated, obteve %v", err)
	}
}

func TestErrorClassification(t *testing.T) {
	cases := []struct {
		status int
		code   string
		want   error
	}{
		{http.StatusForbidden, "llm_disabled", ErrDisabled},
		{http.StatusForbidden, "llm_suspended", ErrSuspended},
		{http.StatusForbidden, "not_licensed", ErrNotLicensed},
		{http.StatusUnauthorized, "invalid_token", ErrNotAuthenticated},
		{http.StatusForbidden, "", ErrNotLicensed},
		{http.StatusUnauthorized, "", ErrNotAuthenticated},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "msg", "code": tc.code})
		}))
		cache := filepath.Join(t.TempDir(), "c.json")
		c := New(Config{
			BaseURL:   srv.URL,
			CachePath: cache,
			Identity:  func() (string, string, bool) { return "a@b.com", "tok", true },
		})
		_, err := c.Fetch(context.Background(), false)
		srv.Close()
		if !errors.Is(err, tc.want) {
			t.Errorf("status=%d code=%q: esperava %v, obteve %v", tc.status, tc.code, tc.want, err)
		}
	}
}

func TestRefreshUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/llm/usage" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"plan":        "pro",
			"tokens":      1900,
			"costPercent": 12,
		})
	}))
	defer srv.Close()

	c := New(Config{
		BaseURL:   srv.URL,
		CachePath: filepath.Join(t.TempDir(), "c.json"),
		Identity:  func() (string, string, bool) { return "a@b.com", "tok", true },
	})
	u, err := c.RefreshUsage(context.Background())
	if err != nil {
		t.Fatalf("RefreshUsage falhou: %v", err)
	}
	if u.Tokens != 1900 || u.CostPercent != 12 {
		t.Fatalf("uso inesperado: %+v", u)
	}
}

func TestInvalidateClearsCache(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(cache, []byte(`{"baseURL":"https://x/v1","apiKey":"sk-1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := New(Config{BaseURL: "http://127.0.0.1:1", CachePath: cache})
	if _, ok := c.Cached(); !ok {
		t.Fatal("deveria ler o cache existente")
	}
	c.Invalidate()
	if _, ok := c.Cached(); ok {
		t.Error("após Invalidate não deveria haver cache")
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Error("arquivo de cache deveria ter sido removido")
	}
}

func TestFetchAndUsageWithActivationCode(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["email"] != "thiago@example.com" || body["activationCode"] != "GMD-1111-2222-3333" || body["idToken"] != nil {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "credenciais inválidas", "code": "invalid_activation_code"})
			return
		}
		switch r.URL.Path {
		case "/api/llm/credentials":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"baseURL": "https://llm.exemplo.com/v1",
				"apiKey":  "sk-code-123",
				"plan":    "free",
				"combo":   "stv/eco",
			})
		case "/api/llm/usage":
			_ = json.NewEncoder(w).Encode(map[string]any{"plan": "free", "tokens": 500, "costPercent": 1})
		case "/api/llm/usage/report":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Config{
		BaseURL:   srv.URL,
		CachePath: filepath.Join(t.TempDir(), "cred.json"),
		Auth: func() (AuthPayload, bool) {
			return AuthPayload{
				Email:          "thiago@example.com",
				ActivationCode: "GMD-1111-2222-3333",
			}, true
		},
	})

	cred, err := c.Fetch(context.Background(), false)
	if err != nil || cred.APIKey != "sk-code-123" {
		t.Fatalf("Fetch com activationCode falhou: cred=%+v err=%v", cred, err)
	}
	u, err := c.RefreshUsage(context.Background())
	if err != nil || u.Tokens != 500 {
		t.Fatalf("RefreshUsage com activationCode falhou: u=%+v err=%v", u, err)
	}
	if err := c.ReportUsage(context.Background(), 100, 0, 50, 1); err != nil {
		t.Fatalf("ReportUsage com activationCode falhou: %v", err)
	}
	if len(paths) != 3 {
		t.Fatalf("esperava 3 chamadas ao backend, obteve %v", paths)
	}
}

func TestFetchInvalidatesCacheOnEmailChange(t *testing.T) {
	currentEmail := "a@example.com"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"baseURL": "https://llm.exemplo.com/v1",
			"apiKey":  "sk-" + body["email"],
			"plan":    "free",
			"combo":   "stv/eco",
		})
	}))
	defer srv.Close()

	c := New(Config{
		BaseURL:   srv.URL,
		CachePath: filepath.Join(t.TempDir(), "cred.json"),
		Auth: func() (AuthPayload, bool) {
			return AuthPayload{Email: currentEmail, ActivationCode: "GMD-1"}, true
		},
	})

	cred1, err := c.Fetch(context.Background(), false)
	if err != nil || cred1.APIKey != "sk-a@example.com" {
		t.Fatalf("primeira busca falhou: %+v %v", cred1, err)
	}
	currentEmail = "b@example.com"
	cred2, err := c.Fetch(context.Background(), false)
	if err != nil || cred2.APIKey != "sk-b@example.com" {
		t.Fatalf("mudança de conta deveria buscar nova credencial, obteve: %+v %v", cred2, err)
	}
}
