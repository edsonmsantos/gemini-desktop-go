package server

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"geminidesktop-go/internal/mcp"
)

// syncAgyBuiltinMCP garante que o agy aponte os servidores embutidos para o
// executável atual do aplicativo.
//
// Por que isso existe: o agy mantém seu próprio registro de MCPs
// (~/.gemini/config/mcp_config.json). Antes, esse arquivo era editado à mão e
// podia apontar para um binário avulso do browser-bridge — que envelhece sem ser
// atualizado e derruba turnos em modelos Gemini ao declarar schemas inválidos
// (INVALID_ARGUMENT em `array` sem `items`).
//
// A escrita é feita pela CLI do próprio agy (`agy mcp add`), nunca editando o
// JSON: assim respeitamos o formato dele e ganhamos a semântica de upsert.
// A operação é idempotente — repetir não duplica entradas.
//
// Falhas são apenas registradas: sem agy instalado, não há o que sincronizar.
func (s *Server) syncAgyBuiltinMCP(ctx context.Context) {
	exePath, err := os.Executable()
	if err != nil || exePath == "" {
		return
	}
	// Builds de teste e o binário do Wails não devem se registrar como MCP.
	base := filepath.Base(exePath)
	if base == "wailsbindings.exe" || strings.HasSuffix(base, ".test") {
		return
	}
	if _, err := os.Stat(exePath); err != nil {
		return
	}

	s.mcpMu.Lock()
	agyClient := s.mcpClient
	if agyClient == nil {
		agyClient = mcp.NewClient("agy")
		s.mcpClient = agyClient
	}
	s.mcpMu.Unlock()

	// BinaryPath pode ser um nome ("agy") e não um caminho: os.Stat falharia.
	// Resolvemos pelo PATH sem alterar o cliente (ele executa pelo nome).
	agyBin := strings.TrimSpace(agyClient.BinaryPath)
	if agyBin == "" {
		return
	}
	if !strings.ContainsAny(agyBin, `/\`) {
		resolved, err := exec.LookPath(agyBin)
		if err != nil {
			log.Printf("[mcp] agy não encontrado no PATH; servidores embutidos não sincronizados")
			return
		}
		agyBin = resolved
	}
	if _, err := os.Stat(agyBin); err != nil {
		return
	}

	for _, sp := range builtinMCPServers {
		addCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		err := agyClient.Add(addCtx, sp.name, exePath, sp.subcommand)
		cancel()
		if err != nil {
			log.Printf("[mcp] não foi possível registrar %q no agy: %v", sp.name, err)
			continue
		}
		log.Printf("[mcp] %s registrado no agy (%s %s)", sp.name, exePath, sp.subcommand)
	}
}
