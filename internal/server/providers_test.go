package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"geminidesktop-go/internal/config"
)

// TestCustomProvidersCRUD cobre criar, editar, listar, selecionar e excluir
// provedores personalizados — vários simultâneos, não apenas um.
func TestCustomProvidersCRUD(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	if err := os.MkdirAll(filepath.Join(dir, ".geminidesktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, ".geminidesktop", "config.json")

	srv := NewServerV2(nil, dir, nil, nil)
	srv.SetConfigPath(cfgPath)

	do := func(method, path, body string) (*httptest.ResponseRecorder, map[string]any) {
		t.Helper()
		var r *http.Request
		if body == "" {
			r = httptest.NewRequest(method, path, nil)
		} else {
			r = httptest.NewRequest(method, path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, r)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec, out
	}

	// 1. Cria dois provedores distintos.
	rec, out := do(http.MethodPost, "/api/providers/custom",
		`{"name":"OmniRoute Local","baseURL":"http://localhost:20128/v1","apiKey":"sk-aaaaaaaaaaaa1111"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("criar 1: %d %s", rec.Code, rec.Body.String())
	}
	id1, _ := out["id"].(string)
	if id1 == "" {
		t.Fatal("esperava id do provedor 1")
	}

	rec, out = do(http.MethodPost, "/api/providers/custom",
		`{"name":"OpenAI Oficial","baseURL":"https://api.openai.com/v1","apiKey":"sk-bbbbbbbbbbbb2222"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("criar 2: %d %s", rec.Code, rec.Body.String())
	}
	id2, _ := out["id"].(string)
	if id2 == "" || id2 == id1 {
		t.Fatalf("esperava ids distintos, obteve %q e %q", id1, id2)
	}

	// 2. Ambos coexistem na lista.
	rec, out = do(http.MethodGet, "/api/providers/custom", "")
	provs, _ := out["providers"].([]any)
	if rec.Code != http.StatusOK || len(provs) != 2 {
		t.Fatalf("esperava 2 provedores, obteve %d (%s)", len(provs), rec.Body.String())
	}

	// 3. A chave nunca vaza em claro.
	if strings.Contains(rec.Body.String(), "sk-aaaaaaaaaaaa1111") {
		t.Fatal("a API key vazou na listagem")
	}

	// 4. Edita o primeiro sem enviar chave: a chave salva é preservada.
	rec, _ = do(http.MethodPost, "/api/providers/custom",
		`{"id":"`+id1+`","name":"OmniRoute Renomeado","baseURL":"http://127.0.0.1:20128/v1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("editar: %d %s", rec.Code, rec.Body.String())
	}
	cfg, err := config.LoadOrInit(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cp, ok := cfg.FindCustomProvider(id1)
	if !ok {
		t.Fatal("provedor 1 desapareceu após edição")
	}
	if cp.Name != "OmniRoute Renomeado" {
		t.Fatalf("nome não atualizado: %q", cp.Name)
	}
	if cp.APIKey != "sk-aaaaaaaaaaaa1111" {
		t.Fatalf("chave não foi preservada: %q", cp.APIKey)
	}

	// 5. Seleciona o provedor 2 como motor ativo.
	rec, out = do(http.MethodPost, "/api/engines/select",
		`{"engineId":"native:custom:`+id2+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("selecionar: %d %s", rec.Code, rec.Body.String())
	}
	if got, _ := out["activeEngineId"].(string); got != "native:custom:"+id2 {
		t.Fatalf("activeEngineId = %q, esperava native:custom:%s", got, id2)
	}
	if got, _ := out["providerName"].(string); got != "OpenAI Oficial" {
		t.Fatalf("providerName = %q", got)
	}
	if got, _ := out["baseURL"].(string); got != "https://api.openai.com/v1" {
		t.Fatalf("baseURL = %q", got)
	}

	// 6. O catálogo de motores lista os dois provedores.
	rec, out = do(http.MethodGet, "/api/engines", "")
	engines, _ := out["engines"].([]any)
	found := 0
	for _, raw := range engines {
		m, _ := raw.(map[string]any)
		id, _ := m["id"].(string)
		if id == "native:custom:"+id1 || id == "native:custom:"+id2 {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("esperava os 2 provedores no catálogo de motores, obteve %d", found)
	}

	// 7. Excluir o provedor ativo volta o motor para o DeepSeek direto.
	rec, out = do(http.MethodDelete, "/api/providers/custom/"+id2, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("excluir: %d %s", rec.Code, rec.Body.String())
	}
	cfg, _ = config.LoadOrInit(cfgPath)
	if cfg.Engine.Provider != "deepseek" {
		t.Fatalf("esperava fallback para deepseek, obteve %q", cfg.Engine.Provider)
	}
	if len(cfg.CustomProviders) != 1 {
		t.Fatalf("esperava 1 provedor restante, obteve %d", len(cfg.CustomProviders))
	}

	// 8. Excluir inexistente devolve 404.
	rec, _ = do(http.MethodDelete, "/api/providers/custom/nao-existe", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("esperava 404, obteve %d", rec.Code)
	}

	// 9. Validação: nome vazio é rejeitado.
	rec, _ = do(http.MethodPost, "/api/providers/custom", `{"name":"","baseURL":"http://x/v1"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400 para nome vazio, obteve %d", rec.Code)
	}
}
