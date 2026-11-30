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

// RegisterBrowserBridgeMCP garante que o agy conheça o browser-bridge como MCP
// stdio, apontando para este executável com o subcomando "mcp-bridge".
//
// É idempotente: se já estiver registrado, não faz nada. Retorna (registered,
// err): registered=true quando o registro foi criado/confirmado nesta chamada.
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
		if errors.Is(err, mcp.ErrMCPUnavailable) {
			return false, err
		}
		return false, err
	}
	for _, srv := range list {
		if srv.Name == mcpBridgeServerName {
			return false, nil // já registrado
		}
	}

	exePath, err := os.Executable()
	if err != nil {
		return false, err
	}
	// Evita registrar a cópia temporária usada pelo gerador de bindings.
	if base := filepath.Base(exePath); base == "wailsbindings.exe" {
		return false, errors.New("executável temporário de bindings; registro ignorado")
	}

	if err := client.Add(ctx, mcpBridgeServerName, exePath, "mcp-bridge"); err != nil {
		return false, err
	}
	log.Printf("[mcp] browser-bridge registrado no agy (%s mcp-bridge)", exePath)
	return true, nil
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
