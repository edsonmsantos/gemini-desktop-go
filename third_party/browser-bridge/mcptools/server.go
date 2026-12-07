package mcptools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/edsonmsantos/browser-bridge/approval"
	"github.com/edsonmsantos/browser-bridge/cachestore"
	"github.com/edsonmsantos/browser-bridge/relay"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// SecretInterceptor resolve placeholders confidenciais apenas em tempo de
// execução dentro do mcp-bridge, validando contra a URL atual da aba.
type SecretInterceptor func(ctx context.Context, toolName string, rawArgs json.RawMessage, tabURL string) (resolvedArgs json.RawMessage, redact func(string) string, err error)

// ServerOptions configura integrações extras do servidor MCP.
type ServerOptions struct {
	SecretInterceptor SecretInterceptor
}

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
	return NewServerWithOptions(bridge, cache, approvals, version, ServerOptions{})
}

// NewServerWithOptions inicializa o servidor MCP com opções avançadas (ex.: Vault).
func NewServerWithOptions(bridge relay.Bridge, cache *cachestore.CacheManager, approvals *approval.Manager, version string, opts ServerOptions) *mcp.Server {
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
		handler := td.Handler
		if opts.SecretInterceptor != nil {
			handler = wrapWithSecretInterceptor(td.Name, td.Handler, bridge, opts.SecretInterceptor)
		}
		tool := &mcp.Tool{
			Name:        td.Name,
			Description: td.Description,
			InputSchema: td.Schema,
			Annotations: &mcp.ToolAnnotations{
				ReadOnlyHint: td.ReadOnlyHint,
			},
		}
		server.AddTool(tool, handler)
		dispatchMap[td.Name] = handler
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

func wrapWithSecretInterceptor(toolName string, next mcp.ToolHandler, bridge relay.Bridge, interceptor SecretInterceptor) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if req == nil || req.Params == nil {
			return next(ctx, req)
		}
		rawBytes, _ := json.Marshal(req.Params.Arguments)
		rawStr := string(rawBytes)
		if !strings.Contains(rawStr, "{{VAULT:") && !strings.Contains(rawStr, "{{SECRET_") {
			return next(ctx, req)
		}

		tabURL := extractURLFromArgs(rawBytes)
		if tabURL == "" && bridge != nil {
			tabURL = lookupActiveTabURL(ctx, bridge, rawBytes)
		}

		resolvedRaw, redact, err := interceptor(ctx, toolName, json.RawMessage(rawBytes), tabURL)
		if err != nil {
			return errResult(err.Error()), nil
		}

		paramsCopy := *req.Params
		paramsCopy.Arguments = resolvedRaw
		reqCopy := *req
		reqCopy.Params = &paramsCopy

		res, callErr := next(ctx, &reqCopy)
		if redact != nil {
			if callErr != nil {
				callErr = fmt.Errorf("%s", redact(callErr.Error()))
			}
			if res != nil {
				for _, c := range res.Content {
					if tc, ok := c.(*mcp.TextContent); ok && tc.Text != "" {
						tc.Text = redact(tc.Text)
					}
				}
			}
		}
		return res, callErr
	}
}

func extractURLFromArgs(raw []byte) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	if u, ok := m["url"].(string); ok && strings.TrimSpace(u) != "" {
		return strings.TrimSpace(u)
	}
	return ""
}

func lookupActiveTabURL(ctx context.Context, bridge relay.Bridge, raw []byte) string {
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	var targetTabID float64
	if tid, ok := m["tabId"].(float64); ok && tid > 0 {
		targetTabID = tid
	}
	if targetTabID > 0 {
		if res, err := bridge.SendCommand(ctx, "list_tabs", map[string]any{}, 5*time.Second); err == nil {
			if rm, ok := res.(map[string]any); ok {
				if tabs, ok := rm["tabs"].([]any); ok {
					for _, item := range tabs {
						if tm, ok := item.(map[string]any); ok {
							if id, ok := tm["id"].(float64); ok && id == targetTabID {
								if u, ok := tm["url"].(string); ok {
									return strings.TrimSpace(u)
								}
							}
						}
					}
				}
			}
		}
	}
	res, err := bridge.SendCommand(ctx, "active_tab", map[string]any{}, 5*time.Second)
	if err != nil {
		return ""
	}
	if rm, ok := res.(map[string]any); ok {
		if u, ok := rm["url"].(string); ok {
			return strings.TrimSpace(u)
		}
	}
	return ""
}
