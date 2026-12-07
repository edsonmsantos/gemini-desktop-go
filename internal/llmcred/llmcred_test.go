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
			"baseURL": "https://llm.exemplo.com/v1",
			"apiKey":  "sk-abc123",
			"plan":    "pro",
			"combo":   "stv/pro",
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
