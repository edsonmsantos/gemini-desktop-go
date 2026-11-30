package mcptools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"

	"github.com/edsonmsantos/browser-bridge/approval"
	"github.com/edsonmsantos/browser-bridge/cachestore"
	"github.com/edsonmsantos/browser-bridge/relay"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var (
	registryMu sync.RWMutex
	registry   = make(map[*mcp.Server]map[string]mcp.ToolHandler)
	schemas    = make(map[*mcp.Server]map[string]map[string]any)
)

type toolDef struct {
	Name         string
	Description  string
	ReadOnlyHint bool
	Schema       map[string]any
	Handler      mcp.ToolHandler
}

// NewServer inicializa o servidor MCP com as 11 ferramentas v2 e as 21 legadas.
func NewServer(bridge relay.Bridge, cache *cachestore.CacheManager, approvals *approval.Manager, version string) *mcp.Server {
	instructions := "DIRETRIZ DE OPERAÇÃO DO BROWSER-BRIDGE:\n" +
		"1. Controle transparente da aba ativa do usuário com economia de tokens.\n" +
		"2. Priorize browser_get_api_data para JSON puro e browser_snapshot / browser_get_interactives para ações compactas.\n" +
		"3. Use browser_act para fluxos interativos e ferramentas legadas para compatibilidade."

	server := mcp.NewServer(&mcp.Implementation{
		Name:    "browser-bridge",
		Version: version,
	}, &mcp.ServerOptions{
		Instructions: instructions,
	})

	dispatchMap := make(map[string]mcp.ToolHandler)
	schemaMap := make(map[string]map[string]any)

	register := func(td toolDef) {
		tool := &mcp.Tool{
			Name:        td.Name,
			Description: td.Description,
			InputSchema: td.Schema,
			Annotations: &mcp.ToolAnnotations{
				ReadOnlyHint: td.ReadOnlyHint,
			},
		}
		server.AddTool(tool, td.Handler)
		dispatchMap[td.Name] = td.Handler
		schemaMap[td.Name] = td.Schema
	}

	// 1. Registra tools v2 (14 ferramentas)
	registerToolsV2(register, bridge, cache, approvals)

	// 2. Registra tools legadas (17 ferramentas) apenas se o profile não for "compact" (Emenda E1: padrão "full")
	profile := os.Getenv("BROWSER_BRIDGE_TOOL_PROFILE")
	if profile != "compact" {
		registerToolsLegacy(register, bridge, cache, approvals)
	}

	registryMu.Lock()
	registry[server] = dispatchMap
	schemas[server] = schemaMap
	registryMu.Unlock()

	return server
}

// GetToolSchema retorna o schema de entrada de uma tool pelo nome (usado em testes).
func GetToolSchema(server *mcp.Server, name string) map[string]any {
	registryMu.RLock()
	defer registryMu.RUnlock()
	if sm, ok := schemas[server]; ok {
		return sm[name]
	}
	return nil
}

// CallToolDirect executa um handler diretamente pelo nome (usado em testes).
func CallToolDirect(server *mcp.Server, ctx context.Context, name string, args any) (*mcp.CallToolResult, error) {
	registryMu.RLock()
	dispatchMap, ok := registry[server]
	registryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("servidor não registrado no dispatcher")
	}

	handler, ok := dispatchMap[name]
	if !ok {
		return nil, fmt.Errorf("ferramenta %q não encontrada no servidor MCP", name)
	}

	var argsRaw json.RawMessage
	if args != nil {
		argsRaw, _ = json.Marshal(args)
	}

	req := &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{
			Name:      name,
			Arguments: argsRaw,
		},
	}
	return handler(ctx, req)
}
