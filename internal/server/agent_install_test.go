package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"geminidesktop-go/internal/config"
)

// TestAgentInstallHandler_AlreadyInstalled valida o endpoint no caminho rápido:
// agy já presente (sem download/rede). Roda apenas onde o binário existe.
func TestAgentInstallHandler_AlreadyInstalled(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("instalação automática é específica do Windows")
	}

	local := os.Getenv("LOCALAPPDATA")
	target := filepath.Join(local, "agy", "bin", "agy.exe")
	if fi, err := os.Stat(target); err != nil || fi.IsDir() {
		t.Skip("agy não está instalado nesta máquina")
	}

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	s := NewServerV2(nil, t.TempDir(), nil, nil)
	s.SetConfigPath(cfgPath)

	req := httptest.NewRequest(http.MethodPost, "/api/agent/install", strings.NewReader("{}"))
	rec := httptest.NewRecorder()
	s.handleAgentInstall(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}

	var resp agentInstallResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
	if !resp.OK || resp.Version == "" {
		t.Fatalf("resposta inesperada: %+v", resp)
	}
	if !strings.EqualFold(resp.Path, target) {
		t.Fatalf("path inesperado: %s (esperado %s)", resp.Path, target)
	}

	cfg, err := config.LoadOrInit(cfgPath)
	if err != nil {
		t.Fatalf("falha ao recarregar config: %v", err)
	}
	if cfg.Agent.Command != target {
		t.Fatalf("config não persistiu o agente: %q", cfg.Agent.Command)
	}
	if len(cfg.Agent.Args) != 1 || cfg.Agent.Args[0] != "acp" {
		t.Fatalf("args inesperados: %v", cfg.Agent.Args)
	}
}
