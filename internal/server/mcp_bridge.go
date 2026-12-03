package server

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	"geminidesktop-go/internal/mcp"
)

// mcpBridgeServerName é o nome com que o browser-bridge é registrado no agy.
const mcpBridgeServerName = "browser-bridge"

// mcpTelegramServerName é o nome com que a ponte do Telegram é registrada no agy.
const mcpTelegramServerName = "geminidesktop-telegram"

type builtinMCPServer struct {
	name       string
	subcommand string
}

var builtinMCPServers = []builtinMCPServer{
	{name: mcpBridgeServerName, subcommand: "mcp-bridge"},
	{name: mcpTelegramServerName, subcommand: "mcp-telegram"},
}

// RegisterBrowserBridgeMCP garante que o agy conheça os servidores MCP embutidos
// (browser-bridge e geminidesktop-telegram) via stdio. Mantém a assinatura
// original para compatibilidade com chamadas existentes.
func (s *Server) RegisterBrowserBridgeMCP(ctx context.Context) (bool, error) {
	s.mcpMu.Lock()
	client := s.mcpClient
	if client == nil {
		client = mcp.NewClient(s.mcpServerBinary())
		s.mcpClient = client
	}
	s.mcpMu.Unlock()

	list, err := client.List(ctx)
	if err != nil {
		return false, err
	}
	existing := make(map[string]bool, len(list))
	for _, srv := range list {
		existing[srv.Name] = true
	}

	exePath, err := os.Executable()
	if err != nil {
		return false, err
	}
	// Evita registrar a cópia temporária usada pelo gerador de bindings.
	if base := filepath.Base(exePath); base == "wailsbindings.exe" {
		return false, errors.New("executável temporário de bindings; registro ignorado")
	}

	registeredAny := false
	for _, spec := range builtinMCPServers {
		if existing[spec.name] {
			continue
		}
		if err := client.Add(ctx, spec.name, exePath, spec.subcommand); err != nil {
			return registeredAny, err
		}
		log.Printf("[mcp] %s registrado no agy (%s %s)", spec.name, exePath, spec.subcommand)
		registeredAny = true
	}
	return registeredAny, nil
}

// EnsureBrowserBridgeMCP registra com timeout próprio e apenas loga falhas
// (chamado no boot e ao abrir a aba MCP). Também injeta as instruções de uso
// do browser-bridge em ~/.gemini/AGENTS.md (lido pelo agy em toda sessão).
func (s *Server) EnsureBrowserBridgeMCP() {
	ensureAgentInstructions()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := s.RegisterBrowserBridgeMCP(ctx); err != nil && !errors.Is(err, mcp.ErrMCPUnavailable) {
		log.Printf("[mcp] aviso ao garantir browser-bridge: %v", err)
	}
}

// mcpServerBinary retorna o binário do agy para comandos MCP.
func (s *Server) mcpServerBinary() string {
	s.mu.Lock()
	bin := s.agentBinary
	s.mu.Unlock()
	if bin != "" {
		return bin
	}
	return "agy"
}
