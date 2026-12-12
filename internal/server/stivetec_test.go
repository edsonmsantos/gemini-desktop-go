package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/license"
	"geminidesktop-go/internal/store"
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
				"baseURL":      "http://127.0.0.1:1/v1",
				"apiKey":       "sk-stivetec-test",
				"plan":         "pro",
				"combo":        "stv/pro",
				"defaultModel": "deepseek/deepseek-v4-pro",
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
	if status["defaultModel"] != "deepseek/deepseek-v4-pro" {
		t.Fatalf("defaultModel = %v", status["defaultModel"])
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
				"baseURL":      "http://127.0.0.1:1/v1",
				"apiKey":       "sk-thiago",
				"plan":         "free",
				"combo":        "stv/eco",
				"defaultModel": "deepseek/deepseek-flash",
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
	if st["defaultModel"] != "deepseek/deepseek-flash" {
		t.Fatalf("defaultModel = %v", st["defaultModel"])
	}
}

// novoServidorStivetecTeste monta um servidor com backend falso (credencial +
// catálogo de modelos do gateway) e um verificador de licença com identidade
// determinística, para os testes do motor padrão automático.
func novoServidorStivetecTeste(t *testing.T, dir, cfgPath string, defaultModel string) (*Server, *int32) {
	t.Helper()

	var credHits int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/llm/credentials":
			atomic.AddInt32(&credHits, 1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"baseURL":      backendURL(r) + "/v1",
				"apiKey":       "sk-default-engine",
				"plan":         "pro",
				"combo":        "stv/pro",
				"defaultModel": defaultModel,
			})
		case "/api/llm/usage":
			_ = json.NewEncoder(w).Encode(map[string]any{"plan": "pro", "tokens": 10, "costPercent": 1})
		case "/v1/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": defaultModel, "name": "Modelo do plano", "supported_endpoints": []string{"/chat/completions"}},
					{"id": "stv/pro", "name": "Combo do plano", "supported_endpoints": []string{"/chat/completions"}},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(backend.Close)

	cfg, err := config.LoadOrInit(cfgPath)
	if err != nil || cfg == nil {
		t.Fatalf("config inválida: %v", err)
	}
	cfg.LicenseBaseURL = backend.URL
	cfg.DefaultCWD = dir
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatal(err)
	}

	srv := NewServerV2(nil, dir, nil, nil)
	srv.SetConfigPath(cfgPath)

	v := license.New(license.Options{
		BaseURL:           backend.URL,
		CachePath:         filepath.Join(dir, ".geminidesktop", "license_cache.json"),
		CredentialsPath:   filepath.Join(dir, ".geminidesktop", "license_auth.json"),
		DeviceID:          "device-default-engine",
		IdentityWithToken: func() (string, string, bool) { return "cliente@example.com", "", true },
	})
	if err := v.SetCredentials("cliente@example.com", "GMD-AAAA-BBBB-CCCC"); err != nil {
		t.Fatal(err)
	}
	srv.SetLicenseVerifier(v)

	return srv, &credHits
}

// backendURL devolve a URL do backend a partir da requisição recebida.
func backendURL(r *http.Request) string {
	return "http://" + r.Host
}

// TestEnsureDefaultEngineForLicense cobre a adoção automática de native:stivetec
// quando a licença tem Tokens Stivetec e o usuário nunca escolheu um motor.
func TestEnsureDefaultEngineForLicense(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, ".geminidesktop"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(dir, ".geminidesktop", "config.json")
	srv, credHits := novoServidorStivetecTeste(t, dir, cfgPath, "deepseek/deepseek-flash")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	srv.EnsureDefaultEngineForLicense(ctx)

	cfg, err := config.LoadOrInit(cfgPath)
	if err != nil || cfg == nil {
		t.Fatalf("config após a chamada: %v", err)
	}
	if cfg.Engine.Type != "native" || cfg.Engine.Provider != "stivetec" {
		t.Fatalf("motor esperado native:stivetec, obteve %q:%q", cfg.Engine.Type, cfg.Engine.Provider)
	}
	if cfg.Engine.DefaultModel != "deepseek/deepseek-flash" {
		t.Fatalf("defaultModel = %q", cfg.Engine.DefaultModel)
	}
	if !srv.IsStivetecEngine() || !srv.IsNativeEngine() {
		t.Fatalf("servidor não aplicou o motor: native=%v stivetec=%v", srv.IsNativeEngine(), srv.IsStivetecEngine())
	}

	// 2. Idempotente: com Engine.Type já definido, não busca credencial de novo.
	before := atomic.LoadInt32(credHits)
	srv.EnsureDefaultEngineForLicense(ctx)
	if atomic.LoadInt32(credHits) != before {
		t.Errorf("segunda chamada deveria ser no-op, houve nova busca de credencial")
	}
	cfg2, _ := config.LoadOrInit(cfgPath)
	if cfg2 == nil || cfg2.Engine.Type != "native" || cfg2.Engine.DefaultModel != "deepseek/deepseek-flash" {
		t.Fatalf("config mudou na segunda chamada: %+v", cfg2)
	}
}

// TestEnsureDefaultEngineForLicenseKeepsUserChoice garante que uma escolha
// explícita do usuário (aqui acp) nunca é sobrescrita.
func TestEnsureDefaultEngineForLicenseKeepsUserChoice(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, ".geminidesktop"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(dir, ".geminidesktop", "config.json")
	srv, credHits := novoServidorStivetecTeste(t, dir, cfgPath, "deepseek/deepseek-flash")

	// Simula motor já escolhido pelo usuário.
	cfg, err := config.LoadOrInit(cfgPath)
	if err != nil || cfg == nil {
		t.Fatalf("config inválida: %v", err)
	}
	cfg.Engine = config.EngineConfig{Type: "acp", Provider: "deepseek", DefaultModel: "modelo-do-usuario"}
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	srv.EnsureDefaultEngineForLicense(ctx)

	after, err := config.LoadOrInit(cfgPath)
	if err != nil || after == nil {
		t.Fatalf("config após a chamada: %v", err)
	}
	if after.Engine.Type != "acp" || after.Engine.Provider != "deepseek" || after.Engine.DefaultModel != "modelo-do-usuario" {
		t.Fatalf("escolha do usuário foi alterada: %+v", after.Engine)
	}
	if atomic.LoadInt32(credHits) != 0 {
		t.Errorf("não deveria buscar credencial quando o motor já está escolhido")
	}
}

// TestNativeTurnStivetecDefaultModelFallback verifica a cadeia de fallback do
// turno nativo: sem modelo na conversa e sem escolha local, o modelo padrão do
// plano (cred.DefaultModel) vence o combo do plano.
func TestNativeTurnStivetecDefaultModelFallback(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)

	wsDir := filepath.Join(dir, "ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".geminidesktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".geminidesktop", "mcp.json"), []byte(`{"servers":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var (
		mu       sync.Mutex
		gotModel string
	)

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/llm/credentials":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"baseURL":      "http://" + r.Host + "/v1",
				"apiKey":       "sk-gateway",
				"plan":         "free",
				"combo":        "stv/eco",
				"defaultModel": "deepseek/deepseek-flash",
			})
		case "/api/llm/usage":
			_ = json.NewEncoder(w).Encode(map[string]any{"plan": "free", "tokens": 1, "costPercent": 0})
		case "/v1/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "deepseek/deepseek-flash", "name": "Flash", "supported_endpoints": []string{"/chat/completions"}},
					{"id": "stv/eco", "name": "Combo eco", "supported_endpoints": []string{"/chat/completions"}},
				},
			})
		case "/v1/chat/completions":
			var body struct {
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotModel = body.Model
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(
				"data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n",
			))
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	st, err := store.NewStore(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfgPath := filepath.Join(dir, ".geminidesktop", "config.json")
	cfg := &config.Config{
		Engine:         config.EngineConfig{Type: "native", Provider: "stivetec"},
		DefaultCWD:     wsDir,
		Port:           8399,
		LicenseBaseURL: backend.URL,
	}
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatal(err)
	}

	srv := NewServerV2(nil, wsDir, nil, st)
	srv.SetConfigPath(cfgPath)
	// Nenhum Engine.DefaultModel: a escolha local não existe.
	srv.ConfigureEngine(cfg)
	srv.SetDefaultExecutionMode(config.ExecutionModeTotal)

	v := license.New(license.Options{
		BaseURL:           backend.URL,
		CachePath:         filepath.Join(dir, ".geminidesktop", "license_cache.json"),
		CredentialsPath:   filepath.Join(dir, ".geminidesktop", "license_auth.json"),
		DeviceID:          "device-fallback",
		IdentityWithToken: func() (string, string, bool) { return "cliente@example.com", "", true },
	})
	if err := v.SetCredentials("cliente@example.com", "GMD-AAAA-BBBB-CCCC"); err != nil {
		t.Fatal(err)
	}
	srv.SetLicenseVerifier(v)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := srv.RunPromptHeadless(ctx, HeadlessTurnRequest{
		CWD:           wsDir,
		ExecutionMode: config.ExecutionModeTotal,
		Text:          "olá",
	})
	if err != nil {
		t.Fatalf("RunPromptHeadless falhou: %v", err)
	}
	if !strings.Contains(res.Text, "ok") {
		t.Fatalf("resposta inesperada: %+v", res)
	}

	mu.Lock()
	model := gotModel
	mu.Unlock()
	if model != "deepseek/deepseek-flash" {
		t.Fatalf("modelo usado = %q, esperado o defaultModel da credencial", model)
	}
}
