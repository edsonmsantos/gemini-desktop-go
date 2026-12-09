package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/license"
)

// TestStivetecEngineIntegration exercita o modo "Tokens Stivetec" ponta a ponta:
// backend falso emite a credencial, o servidor a usa no motor nativo e as rotas
// de status refletem o estado real.
func TestStivetecEngineIntegration(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, ".geminidesktop"), 0o755); err != nil {
		t.Fatal(err)
	}

	var credHits, usageHits int
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/llm/credentials":
			credHits++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"baseURL": "http://127.0.0.1:1/v1",
				"apiKey":  "sk-stivetec-test",
				"plan":    "pro",
				"combo":   "stv/pro",
			})
		case "/api/llm/usage":
			usageHits++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"plan": "pro", "tokens": 4200, "costPercent": 7,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	cfgPath := filepath.Join(dir, ".geminidesktop", "config.json")
	cfg := &config.Config{
		Engine: config.EngineConfig{
			Type:     "native",
			Provider: "stivetec",
		},
		DefaultCWD:     dir,
		Port:           8399,
		LicenseBaseURL: backend.URL,
		UpdateBaseURL:  backend.URL,
	}
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatal(err)
	}

	srv := NewServerV2(nil, dir, nil, nil)
	srv.SetConfigPath(cfgPath)
	srv.ConfigureEngine(cfg)

	if !srv.IsStivetecEngine() {
		t.Fatal("servidor deveria reconhecer o motor stivetec")
	}

	// 1. Status: busca a credencial e o consumo.
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stivetec/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
	var status map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("status inválido: %v", err)
	}
	if status["available"] != true {
		t.Fatalf("esperava available=true, obteve %v (%v)", status["available"], status["error"])
	}
	if status["plan"] != "pro" {
		t.Fatalf("plano = %v", status["plan"])
	}
	usage, _ := status["usage"].(map[string]any)
	if usage == nil || usage["tokens"] != float64(4200) {
		t.Fatalf("uso inesperado: %v", status["usage"])
	}
	if usage["limitReached"] != false {
		t.Fatalf("limitReached deveria ser false: %v", usage["limitReached"])
	}

	// 2. O provider nativo usa a credencial (não o config local).
	prov := srv.newNativeProvider()
	if prov == nil {
		t.Fatal("provider nativo nulo")
	}
	srv.engineMu.RLock()
	base := srv.engineBaseURL
	srv.engineMu.RUnlock()
	if strings.Contains(base, "stivetec-test") {
		t.Error("a chave não deveria estar no campo de config")
	}

	// 3. Sync força nova busca.
	before := credHits
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/stivetec/sync", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync: %d %s", rec.Code, rec.Body.String())
	}
	if credHits <= before {
		t.Error("sync deveria refazer a chamada de credencial")
	}

	// 4. A opção aparece no catálogo de motores.
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/engines", nil))
	if !strings.Contains(rec.Body.String(), "native:stivetec") {
		t.Error("catálogo deveria listar native:stivetec")
	}

	// 5. Backend fora do ar → erro claro, sem pânico.
	srv2 := NewServerV2(nil, dir, nil, nil)
	srv2.SetConfigPath(filepath.Join(dir, ".geminidesktop", "outro.json"))
	srv2.ConfigureEngine(&config.Config{
		Engine:         config.EngineConfig{Type: "native", Provider: "stivetec"},
		LicenseBaseURL: "http://127.0.0.1:1",
	})
	rec = httptest.NewRecorder()
	srv2.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stivetec/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status com backend fora: %d", rec.Code)
	}
	var off map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &off)
	if off["available"] != false || off["error"] == "" {
		t.Errorf("esperava available=false com erro claro, obteve %v", off)
	}

	// 6. Uso registrado pela rota.
	if usageHits == 0 {
		t.Error("a rota de uso deveria ter sido chamada")
	}

	_ = context.Background()
}

func TestStivetecWithActivationCodeAndGoogleMismatch(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, ".geminidesktop"), 0o755); err != nil {
		t.Fatal(err)
	}

	var gotEmail, gotCode, gotTok string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotEmail = body["email"]
		gotCode = body["activationCode"]
		gotTok = body["idToken"]

		if gotEmail != "thiago.saul.agy@gmail.com" || gotCode != "GMD-1111-2222-3333" || gotTok != "" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error": "E-mail informado não confere com a conta do token Google",
				"code":  "invalid_token",
			})
			return
		}
		switch r.URL.Path {
		case "/api/llm/credentials":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"baseURL": "http://127.0.0.1:1/v1",
				"apiKey":  "sk-thiago",
				"plan":    "free",
				"combo":   "stv/eco",
			})
		case "/api/llm/usage":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"plan": "free", "tokens": 0, "costPercent": 0,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	cfgPath := filepath.Join(dir, ".geminidesktop", "config.json")
	cfg := &config.Config{
		Engine:         config.EngineConfig{Type: "native", Provider: "stivetec"},
		DefaultCWD:     dir,
		Port:           8399,
		LicenseBaseURL: backend.URL,
	}
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatal(err)
	}

	v := license.New(license.Options{
		BaseURL:           backend.URL,
		CachePath:         filepath.Join(dir, ".geminidesktop", "license_cache.json"),
		CredentialsPath:   filepath.Join(dir, ".geminidesktop", "license_auth.json"),
		DeviceID:          "device-win-01",
		IdentityWithToken: func() (string, string, bool) { return "outra@gmail.com", "tok.stale", true },
	})
	if err := v.SetCredentials("thiago.saul.agy@gmail.com", "GMD-1111-2222-3333"); err != nil {
		t.Fatal(err)
	}

	srv := NewServerV2(nil, dir, nil, nil)
	srv.SetConfigPath(cfgPath)
	srv.SetLicenseVerifier(v)
	srv.ConfigureEngine(cfg)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stivetec/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var st map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st["available"] != true || st["plan"] != "free" {
		t.Fatalf("esperava available=true plan=free, obteve %+v (email=%q code=%q tok=%q)", st, gotEmail, gotCode, gotTok)
	}
}
