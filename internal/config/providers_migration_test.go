package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMigrateLegacyCustomProvider garante que a configuração antiga (um único
// provedor customizado inline) vira um registro em CustomProviders sem perder
// a chave, e que a migração é idempotente.
func TestMigrateLegacyCustomProvider(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	legacy := map[string]any{
		"agent": map[string]any{"command": "/usr/bin/agy"},
		"engine": map[string]any{
			"type":     "native",
			"provider": "custom",
			"baseURL":  "http://localhost:20128/v1",
			"apiKey":   "sk-legado-123456",
		},
		"defaultCwd": dir,
		"port":       8399,
	}
	data, _ := json.MarshalIndent(legacy, "", "  ")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadOrInit(path)
	if err != nil {
		t.Fatal(err)
	}

	if len(cfg.CustomProviders) != 1 {
		t.Fatalf("esperava 1 provedor migrado, obteve %d", len(cfg.CustomProviders))
	}
	cp := cfg.CustomProviders[0]
	if cp.BaseURL != "http://localhost:20128/v1" {
		t.Fatalf("base URL perdida: %q", cp.BaseURL)
	}
	if cp.APIKey != "sk-legado-123456" {
		t.Fatalf("chave perdida na migração: %q", cp.APIKey)
	}
	if !strings.HasPrefix(cfg.Engine.Provider, "custom:") {
		t.Fatalf("engine deveria apontar para o registro, obteve %q", cfg.Engine.Provider)
	}
	if cfg.Engine.BaseURL != "" || cfg.Engine.APIKey != "" {
		t.Fatalf("campos inline deveriam ser limpos, obteve baseURL=%q apiKey=%q", cfg.Engine.BaseURL, cfg.Engine.APIKey)
	}

	// A migração foi persistida em disco.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "customProviders") {
		t.Fatalf("config em disco não contém customProviders: %s", raw)
	}
	if strings.Contains(string(raw), "sk-legado-123456\"") && strings.Count(string(raw), "sk-legado-123456") > 1 {
		t.Fatal("a chave ficou duplicada (inline + registro)")
	}

	// Idempotente: recarregar não cria outro registro.
	cfg2, err := LoadOrInit(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg2.CustomProviders) != 1 {
		t.Fatalf("migração não é idempotente: %d provedores", len(cfg2.CustomProviders))
	}
}

// TestMigrateLegacyCustomProvider_NoOp garante que um provedor nomeado não é
// tocado pela migração.
func TestMigrateLegacyCustomProvider_NoOp(t *testing.T) {
	cfg := &Config{
		Engine: EngineConfig{Provider: "deepseek", BaseURL: "https://api.deepseek.com/v1", APIKey: "sk-x"},
	}
	if cfg.migrateLegacyCustomProvider() {
		t.Fatal("não deveria migrar provider não-custom")
	}
	if len(cfg.CustomProviders) != 0 {
		t.Fatal("não deveria criar registro")
	}
	if cfg.Engine.BaseURL == "" {
		t.Fatal("não deveria limpar base URL de provedor nomeado")
	}
}
