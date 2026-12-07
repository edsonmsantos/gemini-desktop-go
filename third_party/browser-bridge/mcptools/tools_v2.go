package mcptools

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/edsonmsantos/browser-bridge/approval"
	"github.com/edsonmsantos/browser-bridge/cachestore"
	"github.com/edsonmsantos/browser-bridge/relay"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerToolsV2(
	register func(toolDef),
	bridge relay.Bridge,
	cache *cachestore.CacheManager,
	approvals *approval.Manager,
) {
	send := func(ctx context.Context, cmd string, args any, timeout time.Duration) (any, error) {
		return bridge.SendCommand(ctx, cmd, args, timeout)
	}

	// 1. browser_status (read-only)
	register(toolDef{
		Name:         "browser_status",
		Description:  "Diagnóstico da ponte: modo do daemon, status da extensão, porta e aprovações pendentes.",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			info := bridge.Info()
			extStatus := "extensão: NÃO conectada — abra o navegador e confira o token nas opções da extensão"
			if info.ExtensionConnected == nil {
				extStatus = "extensão: desconhecida (este processo repassa ao daemon primário)"
			} else if *info.ExtensionConnected {
				extNames := make([]string, 0, len(info.Extensions))
				for _, e := range info.Extensions {
					extNames = append(extNames, fmt.Sprintf("%s v%s", e.Name, e.Version))
				}
				extStatus = fmt.Sprintf("extensão: conectada (%s)", strings.Join(extNames, ", "))
			}

			pendingCount := 0
			if approvals != nil {
				pendingCount = approvals.PendingCount()
			}

			lines := []string{
				fmt.Sprintf("modo: %s (porta %d)", info.Mode, info.Port),
				extStatus,
				fmt.Sprintf("aprovações pendentes: %d", pendingCount),
			}
			return textResult(strings.Join(lines, "\n")), nil
		},
	})

	// 2. browser_tab (list/current read-only; resto ação)
	register(toolDef{
		Name:         "browser_tab",
		Description:  "Gerencia abas do navegador: listar, abrir nova, fechar, focar, consultar aba atual, voltar, avançar ou recarregar.",
		ReadOnlyHint: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"op":          map[string]any{"type": "string", "enum": []string{"list", "new", "close", "activate", "current", "back", "forward", "reload"}, "description": "Operação de aba."},
				"tabId":       map[string]any{"type": "integer", "description": "ID da aba alvo."},
				"url":         map[string]any{"type": "string", "description": "URL para abrir nova aba."},
				"background":  map[string]any{"type": "boolean", "description": "Abrir aba em background."},
				"bypassCache": map[string]any{"type": "boolean", "description": "Ignorar cache no reload."},
			},
			"required": []string{"op"},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			op, _ := args["op"].(string)

			if op != "list" && op != "current" {
				targetURL, _ := args["url"].(string)
				if err := approvals.CheckApproval(ctx, "browser_tab", args, targetURL); err != nil {
					return errResult(err.Error()), nil
				}
			}

			var res any
			var err error
			switch op {
			case "list":
				res, err = send(ctx, "listTabs", nil, 15*time.Second)
			case "current":
				res, err = send(ctx, "getActiveTab", nil, 15*time.Second)
			case "new":
				res, err = send(ctx, "newTab", args, 20*time.Second)
			case "close":
				res, err = send(ctx, "closeTab", args, 15*time.Second)
			case "activate":
				res, err = send(ctx, "selectTab", args, 15*time.Second)
			case "back":
				res, err = send(ctx, "tab", args, 35*time.Second)
			case "forward":
				res, err = send(ctx, "tab", args, 35*time.Second)
			case "reload":
				res, err = send(ctx, "tab", args, 35*time.Second)
			default:
				return errResult(fmt.Sprintf("operação desconhecida %q (use list, new, close, activate, current, back, forward ou reload)", op)), nil
			}

			if err != nil {
				return errResult(errMsg(err)), nil
			}
			return jsonResult(res), nil
		},
	})

	// 3. browser_navigate (ação; valida http/https)
	register(toolDef{
		Name:         "browser_navigate",
		Description:  "Navega a aba para uma URL HTTP/HTTPS e aguarda o carregamento.",
		ReadOnlyHint: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url":   map[string]any{"type": "string", "description": "URL completa (http:// ou https://)."},
				"tabId": map[string]any{"type": "integer", "description": "ID da aba opcional."},
			},
			"required": []string{"url"},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			targetURL, _ := args["url"].(string)
			if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") {
				return errResult("URL deve iniciar com http:// ou https://"), nil
			}

			if err := approvals.CheckApproval(ctx, "browser_navigate", args, targetURL); err != nil {
				return errResult(err.Error()), nil
			}

			res, err := send(ctx, "navigate", args, 60*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			return jsonResult(res), nil
		},
	})

	// 4. browser_snapshot (read-only; grava no cache snapshot)
	register(toolDef{
		Name:         "browser_snapshot",
		Description:  "Captura snapshot contextual da página: cabeçalho, estrutura de frames, elementos interativos e texto.",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId":         map[string]any{"type": "integer"},
				"textMaxChars":  map[string]any{"type": "integer", "description": "Limite máximo de caracteres do texto visível."},
				"viewportOnly":  map[string]any{"type": "boolean"},
				"scopeSelector": map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			rawRes, err := send(ctx, "snapshot", args, 30*time.Second)
			if err != nil {
				// Fallback caso a extensão não possua comando 'snapshot' nativo: reúne getContent + getInteractives
				contentRes, cErr := send(ctx, "getContent", args, 20*time.Second)
				if cErr != nil {
					return errResult(errMsg(err)), nil
				}
				rawRes = contentRes
			}

			r := parseMap(rawRes)
			title, _ := r["title"].(string)
			if title == "" {
				title = "(sem título)"
			}
			u, _ := r["url"].(string)

			var lines []string
			lines = append(lines, fmt.Sprintf("# %s — %s", title, u))

			if frames, ok := r["frames"].([]any); ok && len(frames) > 0 {
				var frameSummaries []string
				for _, f := range frames {
					if fm, ok := f.(map[string]any); ok {
						fid := fm["frameId"]
						fu := fm["url"]
						frameSummaries = append(frameSummaries, fmt.Sprintf("Frame %v: %v", fid, fu))
					}
				}
				lines = append(lines, fmt.Sprintf("═══ Frames (%d) ═══\n%s", len(frames), strings.Join(frameSummaries, "\n")))
			}

			interactivesText, _ := r["interactives"].(string)
			if interactivesText != "" {
				lines = append(lines, "═══ INTERATIVOS ═══\n"+interactivesText)
			}

			bodyText, _ := r["text"].(string)
			if bodyText == "" {
				bodyText, _ = r["content"].(string)
			}
			maxChars := 20000
			if mc, ok := args["textMaxChars"].(float64); ok && mc > 0 {
				maxChars = int(mc)
			}
			if len(bodyText) > maxChars {
				bodyText = bodyText[:maxChars] + "… (truncado)"
			}
			if bodyText != "" {
				lines = append(lines, "═══ TEXTO ═══\n"+bodyText)
			}

			formatted := strings.Join(lines, "\n\n")

			if cache != nil {
				_, _ = cache.Save(cachestore.SaveEntry{
					URL:         u,
					Title:       title,
					ContentType: "snapshot",
					Payload:     formatted,
				})
			}

			return textResult(formatted), nil
		},
	})

	// 5. browser_act (ação)
	register(toolDef{
		Name:         "browser_act",
		Description:  "Executa sequência interativa de passos na página com eventos trusted e cadência humana por padrão.",
		ReadOnlyHint: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId":    map[string]any{"type": "integer"},
				"return":   map[string]any{"type": "string", "enum": []string{"diff", "full", "none"}},
				"humanize": map[string]any{"type": "boolean", "description": "Ativa cadência humana por padrão nos passos (default true)."},
				"steps": map[string]any{
					"type":        "array",
					"description": "Passos de ação interativa (click, type, fill, select, press, hover, scroll, drag, upload, watch, wait, etc.).",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"op": map[string]any{
								"type": "string",
								"enum": []string{"click", "type", "fill", "select", "press", "hover", "scroll", "drag", "upload", "watch", "wait", "waitFor", "navigate"},
							},
							"ref":      map[string]any{"type": "string", "description": "Referência do elemento obtida no snapshot."},
							"selector": map[string]any{"type": "string", "description": "Seletor CSS alternativo."},
							"text":     map[string]any{"type": "string", "description": "Texto do elemento ou texto a digitar."},
							"value":    map[string]any{"type": "string", "description": "Valor para preencher ou selecionar."},
							"key":      map[string]any{"type": "string", "description": "Tecla a pressionar (Enter, Tab, etc.)."},
							"from":     map[string]any{"description": "Origem do drag (ref, seletor ou coordenadas {x, y})."},
							"to":       map[string]any{"description": "Destino do drag (ref, seletor ou coordenadas {x, y})."},
							"files":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Caminhos absolutos dos arquivos para upload."},
							"until":    map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Lista de condições para watch ({appear, gone, settle})."},
							"humanize": map[string]any{"type": "boolean", "description": "Eventos trusted com cadência humana (default true)."},
							"once":     map[string]any{"type": "boolean", "description": "Desabilita o elemento após o clique."},
							"exact":    map[string]any{"type": "boolean", "description": "Match exato por nome acessível."},
							"budgetMs": map[string]any{"type": "integer", "description": "Tempo máximo de espera em ms."},
							"pollMs":   map[string]any{"type": "integer", "description": "Intervalo de polling em ms."},
							"ms":       map[string]any{"type": "integer", "description": "Tempo de espera em ms para wait."},
							"clicks":   map[string]any{"type": "integer", "description": "Quantidade de cliques."},
						},
						"required": []string{"op"},
					},
				},
			},
			"required": []string{"steps"},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			if err := approvals.CheckApproval(ctx, "browser_act", args, ""); err != nil {
				return errResult(err.Error()), nil
			}

			timeout := 70 * time.Second
			if stepsArr, ok := args["steps"].([]any); ok {
				for _, s := range stepsArr {
					if sm, ok := s.(map[string]any); ok {
						if bMs, ok := sm["budgetMs"].(float64); ok && bMs > 0 {
							stepTimeout := time.Duration(bMs)*time.Millisecond + 30*time.Second
							if stepTimeout > timeout {
								timeout = stepTimeout
							}
						}
					}
				}
			}

			res, err := send(ctx, "act", args, timeout)
			if err != nil {
				return errResult(errMsg(err)), nil
			}

			if cache != nil {
				if rMap, ok := res.(map[string]any); ok {
					if snap, ok := rMap["snapshot"].(string); ok && snap != "" {
						_, _ = cache.Save(cachestore.SaveEntry{
							URL:         fmt.Sprintf("%v", rMap["url"]),
							Title:       fmt.Sprintf("%v", rMap["title"]),
							ContentType: "snapshot",
							Payload:     snap,
						})
					}
				}
			}

			return jsonResult(res), nil
		},
	})

	// 5b. browser_watch (leitura / sentido)
	register(toolDef{
		Name:         "browser_watch",
		Description:  "Aguarda até que condições na página sejam satisfeitas (appear, gone ou settle) com budget longo. Ideal para sistemas lentos ou transições assíncronas.",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId":    map[string]any{"type": "integer", "description": "ID da aba alvo opcional."},
				"until":    map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Lista de condições para aguardar ({appear: sel|texto}, {gone: sel|texto}, {settle: true})."},
				"budgetMs": map[string]any{"type": "integer", "description": "Tempo limite em ms (máx 120000, padrão 30000)."},
				"pollMs":   map[string]any{"type": "integer", "description": "Intervalo de polling em ms (padrão 400)."},
			},
			"required": []string{"until"},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			timeout := 70 * time.Second
			if bMs, ok := args["budgetMs"].(float64); ok && bMs > 0 {
				cand := time.Duration(bMs)*time.Millisecond + 30*time.Second
				if cand > timeout {
					timeout = cand
				}
			}

			res, err := send(ctx, "watch", args, timeout)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			return jsonResult(res), nil
		},
	})

	// 6. browser_extract (read-only)
	register(toolDef{
		Name:         "browser_extract",
		Description:  "Extrai dados estruturados ou tabelas da página em formato JSON.",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId": map[string]any{"type": "integer"},
				"spec":  map[string]any{"type": "object", "description": "Especificação dos campos a extrair."},
				"table": map[string]any{"type": "string", "description": "Seletor ou índice da tabela."},
				"frame": map[string]any{"description": "Frame alvo."},
			},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			res, err := send(ctx, "extract", args, 30*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			return jsonResult(res), nil
		},
	})

	// 7. browser_screenshot (read-only)
	register(toolDef{
		Name:         "browser_screenshot",
		Description:  "Screenshot da área visível da aba, retornado como imagem com suporte a Set-of-Mark.",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId":    map[string]any{"type": "integer"},
				"format":   map[string]any{"type": "string", "enum": []string{"png", "jpeg"}},
				"quality":  map[string]any{"type": "integer"},
				"maxWidth": map[string]any{"type": "integer"},
				"som":      map[string]any{"type": "boolean", "description": "Ativar marcadores visuais Set-of-Mark."},
				"fullPage": map[string]any{"type": "boolean", "description": "Captura a página inteira além da viewport (via CDP; incompatível com som)."},
			},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			isSom, _ := args["som"].(bool)
			cmd := "screenshot"
			if isSom {
				cmd = "somScreenshot"
			}

			res, err := send(ctx, cmd, args, 30*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			r := parseMap(res)
			b64, _ := r["data"].(string)
			mime, _ := r["mimeType"].(string)
			if mime == "" {
				mime = "image/png"
			}

			caption := ""
			if legend, ok := r["legend"].(string); ok && legend != "" {
				caption = legend
			}

			if cache != nil {
				cType := "screenshot"
				if isSom {
					cType = "som_screenshot"
				}
				_, _ = cache.Save(cachestore.SaveEntry{
					URL:         fmt.Sprintf("%v", r["url"]),
					Title:       fmt.Sprintf("%v", r["title"]),
					ContentType: cType,
					ImageBase64: b64,
					MimeType:    mime,
					Payload:     caption,
				})
			}

			return imageResult(b64, mime, caption), nil
		},
	})

	// 8. browser_save (ação: grava arquivo e NÃO devolve conteúdo)
	register(toolDef{
		Name:         "browser_save",
		Description:  "Salva a página como arquivo no disco (html, pdf, screenshot ou mhtml) e retorna o caminho.",
		ReadOnlyHint: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId": map[string]any{"type": "integer"},
				"kind":  map[string]any{"type": "string", "enum": []string{"html", "pdf", "screenshot", "mhtml"}},
				"path":  map[string]any{"type": "string", "description": "Caminho do arquivo (absoluto ou relativo a ~/Downloads/browser-bridge)."},
			},
			"required": []string{"kind", "path"},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			if err := approvals.CheckApproval(ctx, "browser_save", args, ""); err != nil {
				return errResult(err.Error()), nil
			}

			kind, _ := args["kind"].(string)
			targetPath, _ := args["path"].(string)
			if targetPath == "" {
				return errResult("path obrigatório"), nil
			}

			var absPath string
			if filepath.IsAbs(targetPath) {
				absPath = targetPath
			} else {
				home, _ := os.UserHomeDir()
				absPath = filepath.Join(home, "Downloads", "browser-bridge", targetPath)
			}

			if err := os.MkdirAll(filepath.Dir(absPath), 0755); err != nil {
				return errResult(fmt.Sprintf("falha ao criar diretório para salvar: %v", err)), nil
			}

			var fileBytes []byte
			switch kind {
			case "html":
				r, err := send(ctx, "getHtml", args, 30*time.Second)
				if err != nil {
					return errResult(errMsg(err)), nil
				}
				rm := parseMap(r)
				htmlStr, _ := rm["html"].(string)
				fileBytes = []byte(htmlStr)
			case "screenshot":
				r, err := send(ctx, "screenshot", args, 30*time.Second)
				if err != nil {
					return errResult(errMsg(err)), nil
				}
				rm := parseMap(r)
				b64, _ := rm["data"].(string)
				fileBytes, _ = base64.StdEncoding.DecodeString(b64)
			default:
				// PDF ou outro kind
				r, err := send(ctx, "savePage", args, 45*time.Second)
				if err != nil {
					return errResult(errMsg(err)), nil
				}
				rm := parseMap(r)
				if b64, ok := rm["data"].(string); ok && b64 != "" {
					fileBytes, _ = base64.StdEncoding.DecodeString(b64)
				} else if content, ok := rm["content"].(string); ok {
					fileBytes = []byte(content)
				}
			}

			if err := os.WriteFile(absPath, fileBytes, 0644); err != nil {
				return errResult(fmt.Sprintf("falha ao gravar arquivo no disco: %v", err)), nil
			}

			result := map[string]any{
				"path":  absPath,
				"bytes": len(fileBytes),
				"kind":  kind,
			}
			return jsonResult(result), nil
		},
	})

	// 9. browser_eval (ação)
	register(toolDef{
		Name:         "browser_eval",
		Description:  "Avalia expressão JavaScript na página e retorna o valor resultante (timeout 45s).",
		ReadOnlyHint: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"expression": map[string]any{"type": "string", "description": "Expressão JS para avaliar."},
				"tabId":      map[string]any{"type": "integer"},
				"frame":      map[string]any{"description": "Frame alvo."},
			},
			"required": []string{"expression"},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			if err := approvals.CheckApproval(ctx, "browser_eval", args, ""); err != nil {
				return errResult(err.Error()), nil
			}

			res, err := send(ctx, "evaluate", args, 45*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			rm := parseMap(res)
			if okVal, exists := rm["ok"].(bool); exists && !okVal {
				return errResult(fmt.Sprintf("Erro na expressão: %v", rm["error"])), nil
			}
			return jsonResult(rm["value"]), nil
		},
	})

	// 10. browser_network (get read-only; resto ação)
	register(toolDef{
		Name:         "browser_network",
		Description:  "Captura de rede da aba via depurador (start, get, clear, stop).",
		ReadOnlyHint: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":      map[string]any{"type": "string", "enum": []string{"start", "get", "clear", "stop"}},
				"tabId":       map[string]any{"type": "integer"},
				"captureBody": map[string]any{"type": "boolean"},
				"includeBody": map[string]any{"type": "boolean"},
				"maxEntries":  map[string]any{"type": "integer"},
			},
			"required": []string{"action"},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			act, _ := args["action"].(string)

			if act != "get" {
				if err := approvals.CheckApproval(ctx, "browser_network", args, ""); err != nil {
					return errResult(err.Error()), nil
				}
			}

			res, err := send(ctx, "network", args, 30*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}

			rm := parseMap(res)
			if act == "start" {
				return textResult(fmt.Sprintf("Gravação de rede iniciada na aba %v.", rm["tabId"])), nil
			}
			return jsonResult(rm), nil
		},
	})

	// 11. browser_cache (read-only)
	register(toolDef{
		Name:         "browser_cache",
		Description:  "Gerencia o cache persistente de 48h (query, get, stats).",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"op":           map[string]any{"type": "string", "enum": []string{"query", "get", "stats"}},
				"id":           map[string]any{"type": "integer"},
				"includeImage": map[string]any{"type": "boolean"},
				"query":        map[string]any{"type": "string"},
				"url":          map[string]any{"type": "string"},
				"domain":       map[string]any{"type": "string"},
				"contentType":  map[string]any{"type": "string"},
				"limit":        map[string]any{"type": "integer"},
			},
			"required": []string{"op"},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if cache == nil {
				return errResult("cache não disponível"), nil
			}
			args := parseMap(req.Params.Arguments)
			op, _ := args["op"].(string)

			switch op {
			case "stats":
				stats, err := cache.Stats()
				if err != nil {
					return errResult(err.Error()), nil
				}
				lines := []string{
					"# Diagnóstico do Cache de 48 Horas",
					fmt.Sprintf("• Total de entradas ativas: %d", stats.TotalEntries),
					fmt.Sprintf("• Espaço total ocupado: %.2f MB (%d KB)", float64(stats.TotalSizeBytes)/(1024*1024), stats.TotalSizeBytes/1024),
					fmt.Sprintf("• Entrada mais antiga: %d horas atrás", stats.OldestEntryHoursAgo),
				}
				return textResult(strings.Join(lines, "\n")), nil

			case "get":
				var id int64
				if idF, ok := args["id"].(float64); ok {
					id = int64(idF)
				}
				if id <= 0 {
					return errResult("id obrigatório para op get"), nil
				}
				includeImg, _ := args["includeImage"].(bool)
				entry, err := cache.GetByID(id, includeImg)
				if err != nil {
					return errResult(err.Error()), nil
				}
				if entry == nil {
					return errResult(fmt.Sprintf("Entrada de cache ID %d não encontrada ou expirada.", id)), nil
				}
				header := fmt.Sprintf("# Cache [ID: %d] — %s\n• URL: %s\n• Título: %s\n• Domínio: %s",
					entry.ID, strings.ToUpper(entry.ContentType), entry.URL, entry.Title, entry.Domain)

				if entry.ImageBase64 != nil && *entry.ImageBase64 != "" {
					caption := header
					if entry.Payload != nil {
						caption += "\nPayload / Legenda:\n" + *entry.Payload
					}
					return imageResult(*entry.ImageBase64, entry.MimeType, caption), nil
				}
				payload := "(sem payload)"
				if entry.Payload != nil {
					payload = *entry.Payload
				}
				return textResult(fmt.Sprintf("%s\n\n%s", header, payload)), nil

			case "query":
				q, _ := args["query"].(string)
				if q == "" {
					q, _ = args["url"].(string)
				}
				dom, _ := args["domain"].(string)
				ct, _ := args["contentType"].(string)
				lim := 5
				if l, ok := args["limit"].(float64); ok && l > 0 {
					lim = int(l)
				}
				entries, err := cache.Query(cachestore.QueryOpts{
					Query:       q,
					Domain:      dom,
					ContentType: ct,
					Limit:       lim,
				})
				if err != nil {
					return errResult(err.Error()), nil
				}
				if len(entries) == 0 {
					return textResult("Nenhum registro encontrado no cache SQLite de 48h."), nil
				}
				var lines []string
				lines = append(lines, fmt.Sprintf("# Entradas no Cache SQLite (48h) — %d resultado(s)", len(entries)))
				for _, e := range entries {
					imgNotice := ""
					if e.HasImage {
						imgNotice = " [Possui Imagem]"
					}
					lines = append(lines, fmt.Sprintf("═══ ID %d: [%s]%s — %d min atrás (~%d KB, ~%d tokens) ═══",
						e.ID, e.ContentType, imgNotice, e.AgeMinutes, e.SizeBytes/1024, e.TokenEstimate))
					lines = append(lines, fmt.Sprintf("URL: %s", e.URL))
					if e.Title != "" {
						lines = append(lines, fmt.Sprintf("Título: %s", e.Title))
					}
					if e.PayloadSnippet != "" {
						lines = append(lines, fmt.Sprintf("Prévia: %s", e.PayloadSnippet))
					}
					lines = append(lines, "")
				}
				return textResult(strings.Join(lines, "\n")), nil

			default:
				return errResult(fmt.Sprintf("operação desconhecida %q", op)), nil
			}
		},
	})

	// 12. browser_fetch (ação: download in-page com sessão e grava no disco)
	register(toolDef{
		Name:         "browser_fetch",
		Description:  "Realiza requisição HTTP no contexto/sessão da página (cookies incluídos) e grava o arquivo em disco. Retorna metadados sem carregar o conteúdo na conversa.",
		ReadOnlyHint: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url":      map[string]any{"type": "string", "description": "URL completa do arquivo para baixar."},
				"tabId":    map[string]any{"type": "integer", "description": "ID da aba alvo (opcional)."},
				"method":   map[string]any{"type": "string", "enum": []string{"GET", "POST", "HEAD"}, "description": "Método HTTP (default GET)."},
				"headers":  map[string]any{"type": "object", "description": "Cabeçalhos HTTP adicionais."},
				"body":     map[string]any{"type": "string", "description": "Corpo da requisição."},
				"saveTo":   map[string]any{"type": "string", "description": "Caminho no disco (absoluto ou relativo a ~/Downloads/browser-bridge). Se omitido, usa filenameSuggestion em ~/Downloads/browser-bridge."},
				"maxBytes": map[string]any{"type": "integer", "description": "Tamanho máximo em bytes (padrão 20MB / 20971520)."},
			},
			"required": []string{"url"},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			targetURL, _ := args["url"].(string)
			if targetURL == "" {
				return errResult("url obrigatória"), nil
			}
			if err := approvals.CheckApproval(ctx, "browser_fetch", args, targetURL); err != nil {
				return errResult(err.Error()), nil
			}

			res, err := send(ctx, "fetch", args, 60*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			rm := parseMap(res)
			if okVal, exists := rm["ok"].(bool); exists && !okVal {
				errMsgStr, _ := rm["error"].(string)
				if errMsgStr == "" {
					errMsgStr = fmt.Sprintf("fetch falhou com status %v", rm["status"])
				}
				return errResult(errMsgStr), nil
			}

			b64, _ := rm["dataBase64"].(string)
			fileBytes, decErr := base64.StdEncoding.DecodeString(b64)
			if decErr != nil {
				return errResult(fmt.Sprintf("falha ao decodificar base64 do download: %v", decErr)), nil
			}

			saveTo, _ := args["saveTo"].(string)
			var absPath string
			if saveTo != "" {
				if filepath.IsAbs(saveTo) {
					absPath = saveTo
				} else {
					home, _ := os.UserHomeDir()
					absPath = filepath.Join(home, "Downloads", "browser-bridge", saveTo)
				}
			} else {
				fn, _ := rm["filenameSuggestion"].(string)
				if fn == "" {
					fn = "download"
				}
				home, _ := os.UserHomeDir()
				absPath = filepath.Join(home, "Downloads", "browser-bridge", fn)
			}

			if err := os.MkdirAll(filepath.Dir(absPath), 0755); err != nil {
				return errResult(fmt.Sprintf("falha ao criar diretório para salvar arquivo: %v", err)), nil
			}

			if err := os.WriteFile(absPath, fileBytes, 0644); err != nil {
				return errResult(fmt.Sprintf("falha ao gravar arquivo no disco: %v", err)), nil
			}

			status := rm["status"]
			if status == nil {
				status = 200
			}
			mimeType, _ := rm["mimeType"].(string)
			if mimeType == "" {
				mimeType = "application/octet-stream"
			}

			out := map[string]any{
				"path":     absPath,
				"bytes":    len(fileBytes),
				"mimeType": mimeType,
				"status":   status,
			}
			return jsonResult(out), nil
		},
	})

	// 13. browser_viewport (ação: altera resolução ou emula dispositivo)
	register(toolDef{
		Name:         "browser_viewport",
		Description:  "Controla a resolução da viewport da aba (emulação de dispositivo móvel/desktop ou reset).",
		ReadOnlyHint: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId":  map[string]any{"type": "integer", "description": "ID da aba alvo (opcional)."},
				"width":  map[string]any{"type": "integer", "description": "Largura da viewport em pixels."},
				"height": map[string]any{"type": "integer", "description": "Altura da viewport em pixels."},
				"mobile": map[string]any{"type": "boolean", "description": "Emular dispositivo móvel."},
				"reset":  map[string]any{"type": "boolean", "description": "Restaurar dimensões originais da janela."},
			},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			if err := approvals.CheckApproval(ctx, "browser_viewport", args, ""); err != nil {
				return errResult(err.Error()), nil
			}
			res, err := send(ctx, "viewport", args, 20*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			return jsonResult(res), nil
		},
	})
}

// IsActionTool classifica se uma ferramenta MCP v2 é de ação (não somente leitura).
func IsActionTool(name string) bool {
	return approval.IsActionTool(name)
}
