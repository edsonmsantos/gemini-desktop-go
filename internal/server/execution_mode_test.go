package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"geminidesktop-go/internal/config"
)

func TestConfig_DefaultExecutionMode(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	srv := &Server{mux: http.NewServeMux()}
	srv.SetConfigPath(cfgPath)
	srv.setupRoutes()

	// Padrão inicial: "ask"
	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	rec := httptest.NewRecorder()
	srv.handleGetConfig(rec, req)

	var got configResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
	if got.DefaultExecutionMode != config.ExecutionModeAsk {
		t.Fatalf("esperado ask, obteve %q", got.DefaultExecutionMode)
	}

	// Atualiza para "full"
	body, _ := json.Marshal(map[string]string{"defaultExecutionMode": "full"})
	req = httptest.NewRequest(http.MethodPost, "/api/config", bytes.NewReader(body))
	rec = httptest.NewRecorder()
	srv.handleUpdateConfig(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, obteve %d: %s", rec.Code, rec.Body.String())
	}

	if got := srv.GetDefaultExecutionMode(); got != config.ExecutionModeFull {
		t.Fatalf("memória não atualizou: %q", got)
	}

	// Persistiu no disco?
	loaded, err := config.LoadOrInit(cfgPath)
	if err != nil {
		t.Fatalf("recarregar config: %v", err)
	}
	if loaded.GetDefaultExecutionMode() != config.ExecutionModeFull {
		t.Fatalf("config em disco não persistiu: %q", loaded.DefaultExecutionMode)
	}
}

func TestConfig_RejectsInvalidExecutionMode(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	srv := &Server{mux: http.NewServeMux()}
	srv.SetConfigPath(cfgPath)
	srv.setupRoutes()

	body, _ := json.Marshal(map[string]string{"defaultExecutionMode": "turbo"})
	req := httptest.NewRequest(http.MethodPost, "/api/config", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.handleUpdateConfig(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400 para valor inválido, obteve %d", rec.Code)
	}
}

func TestConfig_AcceptsTotalExecutionMode(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	srv := &Server{mux: http.NewServeMux()}
	srv.SetConfigPath(cfgPath)
	srv.setupRoutes()

	body, _ := json.Marshal(map[string]string{"defaultExecutionMode": "total"})
	req := httptest.NewRequest(http.MethodPost, "/api/config", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.handleUpdateConfig(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200 para 'total', obteve %d: %s", rec.Code, rec.Body.String())
	}
	if got := srv.GetDefaultExecutionMode(); got != config.ExecutionModeTotal {
		t.Fatalf("esperava total, obteve %q", got)
	}
}
