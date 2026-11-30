// Package mcpserver expõe o browser-bridge (rodando in-process no Gemini
// Desktop) como um servidor MCP via stdio. É o que o `agy` registra com:
//
//	agy mcp add browser-bridge <caminho-do-exe> mcp-bridge
//
// O processo conecta-se ao daemon já em execução na porta 9223 como "agente"
// (websocket /agent) e reenvia as tools browser_* ao agente ACP.
package mcpserver

import (
	"context"
	"errors"
	"io"
	"os"
	"strconv"

	"github.com/edsonmsantos/browser-bridge/approval"
	"github.com/edsonmsantos/browser-bridge/cachestore"
	"github.com/edsonmsantos/browser-bridge/mcptools"
	"github.com/edsonmsantos/browser-bridge/relay"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Serve conecta ao daemon na porta informada e serve MCP por stdio.
// Bloqueia até o stdin fechar (EOF) ou o contexto ser cancelado.
func Serve(ctx context.Context, port int) error {
	if port <= 0 {
		port = 9223
	}

	token, err := relay.LoadOrCreateToken()
	if err != nil {
		return err
	}

	cache, err := cachestore.NewCacheManager(relay.BaseDir())
	if err != nil {
		return err
	}
	defer cache.Close()

	bridge, err := relay.NewAgentClientBridge(port, token, nil)
	if err != nil {
		return err
	}
	defer bridge.Close()

	appr := approval.NewManager()
	appr.NotifyOnStderr = false

	server := mcptools.NewServer(bridge, cache, appr, "gemini-desktop")
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil &&
		!errors.Is(err, context.Canceled) && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// Run é o entrypoint usado pelo subcomando "mcp-bridge".
// Argumentos aceitos: --port <num>.
func Run(args []string) {
	port := 9223
	for i := 0; i < len(args); i++ {
		if args[i] == "--port" && i+1 < len(args) {
			if p, err := strconv.Atoi(args[i+1]); err == nil {
				port = p
			}
			i++
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := Serve(ctx, port); err != nil {
		_, _ = os.Stderr.WriteString("mcp-bridge: " + err.Error() + "\n")
		os.Exit(1)
	}
}
