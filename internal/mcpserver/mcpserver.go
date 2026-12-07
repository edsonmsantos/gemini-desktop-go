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
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"

	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/skillpacks"
	"geminidesktop-go/internal/skills"
	"geminidesktop-go/internal/skillvault"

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

	vault := skillvault.New("")
	interceptor := func(_ context.Context, _ string, rawArgs json.RawMessage, tabURL string) (json.RawMessage, func(string) string, error) {
		userDir := ""
		if cfg, cfgErr := config.LoadOrInit(""); cfgErr == nil && cfg != nil {
			userDir = cfg.GetUserSkillsDir()
		}
		managedDirs := skillpacks.New(skillpacks.Config{}).ActiveManagedDirs()
		sc := skills.Scanner{
			ManagedDirs: managedDirs,
			UserDir:     userDir,
		}
		list, _ := sc.Scan()
		specs := skills.BuildVaultSpecs(list)
		resolved, used, resErr := vault.ResolveString(string(rawArgs), specs, tabURL, true)
		if resErr != nil {
			return nil, nil, resErr
		}
		return json.RawMessage(resolved), func(s string) string {
			return skillvault.Redact(s, used)
		}, nil
	}

	server := mcptools.NewServerWithOptions(bridge, cache, appr, "gemini-desktop", mcptools.ServerOptions{
		SecretInterceptor: interceptor,
	})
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
