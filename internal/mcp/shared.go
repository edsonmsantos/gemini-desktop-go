package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"geminidesktop-go/internal/acp"
)

// SharedConfigEntry descreve um servidor MCP compartilhado entre todos os motores
// (agy, commandcode ACP e motor nativo).
type SharedConfigEntry struct {
	Name      string            `json:"name"`
	Transport string            `json:"transport"` // "stdio" | "http"
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	URL       string            `json:"url,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Enabled   bool              `json:"enabled"`
	Builtin   bool              `json:"builtin,omitempty"`
	// DisabledInNative mantém o servidor para os motores ACP mas não o injeta no
	// motor nativo. Cada servidor MCP adiciona dezenas de schemas ao prompt em
	// TODA chamada ao modelo; deixar todos ativos infla o custo (ex.: 168 tools
	// ≈ 37K tokens por passo). Use para MCPs pesados que você só usa às vezes.
	DisabledInNative bool `json:"disabledInNative,omitempty"`
}

// SharedConfigFile é o esquema persistido em ~/.geminidesktop/mcp.json.
type SharedConfigFile struct {
	Servers []SharedConfigEntry `json:"servers"`
}

// DefaultSharedConfigPath retorna ~/.geminidesktop/mcp.json.
func DefaultSharedConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", err
	}
	return filepath.Join(home, ".geminidesktop", "mcp.json"), nil
}

// LoadSharedConfig lê ~/.geminidesktop/mcp.json (ou retorna lista vazia se ausente).
func LoadSharedConfig(path string) (*SharedConfigFile, error) {
	if path == "" {
		p, err := DefaultSharedConfigPath()
		if err != nil {
			return &SharedConfigFile{}, err
		}
		path = p
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &SharedConfigFile{Servers: []SharedConfigEntry{}}, nil
		}
		return &SharedConfigFile{}, err
	}
	var cfg SharedConfigFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		return &SharedConfigFile{Servers: []SharedConfigEntry{}}, err
	}
	return &cfg, nil
}

// SaveSharedConfig grava atomicamente a configuração compartilhada de MCPs.
func SaveSharedConfig(path string, cfg *SharedConfigFile) error {
	if path == "" {
		p, err := DefaultSharedConfigPath()
		if err != nil {
			return err
		}
		path = p
	}
	if cfg == nil {
		cfg = &SharedConfigFile{}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// MergeFromAgyServers importa servidores listados pelo agy para o catálogo compartilhado,
// preservando configurações existentes.
func MergeFromAgyServers(cfg *SharedConfigFile, agyServers []Server) bool {
	if cfg == nil {
		return false
	}
	existing := make(map[string]int, len(cfg.Servers))
	for i, s := range cfg.Servers {
		existing[strings.ToLower(s.Name)] = i
	}
	changed := false
	for _, s := range agyServers {
		key := strings.ToLower(strings.TrimSpace(s.Name))
		if key == "" {
			continue
		}
		enabled := s.Status == "enabled"
		if idx, ok := existing[key]; ok {
			if cfg.Servers[idx].Enabled != enabled && !cfg.Servers[idx].Builtin {
				cfg.Servers[idx].Enabled = enabled
				changed = true
			}
			continue
		}
		entry := SharedConfigEntry{
			Name:    s.Name,
			Enabled: enabled,
		}
		if s.Type == "http" || s.Type == "sse" || strings.HasPrefix(s.Command, "http://") || strings.HasPrefix(s.Command, "https://") {
			entry.Transport = "http"
			entry.URL = strings.TrimSpace(s.Command)
		} else {
			entry.Transport = "stdio"
			fields := strings.Fields(s.Command)
			if len(fields) > 0 {
				entry.Command = fields[0]
				if len(fields) > 1 {
					entry.Args = fields[1:]
				}
			}
		}
		if entry.Command != "" || entry.URL != "" {
			cfg.Servers = append(cfg.Servers, entry)
			existing[key] = len(cfg.Servers) - 1
			changed = true
		}
	}
	return changed
}

// UpsertBuiltinServers garante que os servidores embutidos do app (browser-bridge e
// geminidesktop-telegram) existam e apontem para o executável atual.
func UpsertBuiltinServers(cfg *SharedConfigFile, exePath string, specs []struct{ Name, Subcommand string }) {
	if cfg == nil || strings.TrimSpace(exePath) == "" {
		return
	}
	byName := make(map[string]int, len(cfg.Servers))
	for i, s := range cfg.Servers {
		byName[strings.ToLower(s.Name)] = i
	}
	for _, sp := range specs {
		entry := SharedConfigEntry{
			Name:      sp.Name,
			Transport: "stdio",
			Command:   exePath,
			Args:      []string{sp.Subcommand},
			Enabled:   true,
			Builtin:   true,
		}
		if idx, ok := byName[strings.ToLower(sp.Name)]; ok {
			entry.Enabled = cfg.Servers[idx].Enabled
			cfg.Servers[idx] = entry
		} else {
			cfg.Servers = append(cfg.Servers, entry)
		}
	}
}

// ToACPSpecs converte entradas stdio habilitadas para o formato mcpServers do session/new ACP.
func ToACPSpecs(cfg *SharedConfigFile) []acp.MCPServerSpec {
	if cfg == nil {
		return nil
	}
	out := make([]acp.MCPServerSpec, 0, len(cfg.Servers))
	for _, s := range cfg.Servers {
		if !s.Enabled {
			continue
		}
		if s.Transport == "http" && s.URL != "" {
			// O ACP exige arrays não nulos também em headers/env/args; agentes
			// como o opencode rejeitam session/new (-32602) quando faltam.
			hdrKeys := make([]string, 0, len(s.Headers))
			for k := range s.Headers {
				hdrKeys = append(hdrKeys, k)
			}
			sort.Strings(hdrKeys)
			headers := make([]acp.MCPServerHeader, 0, len(hdrKeys))
			for _, k := range hdrKeys {
				headers = append(headers, acp.MCPServerHeader{Name: k, Value: s.Headers[k]})
			}
			out = append(out, acp.MCPServerSpec{
				Name:    s.Name,
				Type:    "http",
				URL:     s.URL,
				Args:    []string{},
				Env:     []acp.MCPServerEnv{},
				Headers: headers,
			})
			continue
		}
		if s.Command == "" {
			continue
		}
		envList := make([]acp.MCPServerEnv, 0, len(s.Env))
		keys := make([]string, 0, len(s.Env))
		for k := range s.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			envList = append(envList, acp.MCPServerEnv{Name: k, Value: s.Env[k]})
		}
		args := append([]string{}, s.Args...)
		out = append(out, acp.MCPServerSpec{
			Name:    s.Name,
			Command: s.Command,
			Args:    args,
			Env:     envList,
		})
	}
	return out
}
