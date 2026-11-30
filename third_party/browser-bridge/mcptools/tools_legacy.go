package mcptools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/edsonmsantos/browser-bridge/approval"
	"github.com/edsonmsantos/browser-bridge/cachestore"
	"github.com/edsonmsantos/browser-bridge/relay"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerToolsLegacy(
	register func(toolDef),
	bridge relay.Bridge,
	cache *cachestore.CacheManager,
	approvals *approval.Manager,
) {
	send := func(ctx context.Context, cmd string, args any, timeout time.Duration) (any, error) {
		return bridge.SendCommand(ctx, cmd, args, timeout)
	}

	optTabId := map[string]any{"type": "integer", "description": "ID da aba alvo."}
	optFrame := map[string]any{"description": "Frame alvo."}

	// 1. browser_active_tab (read-only)
	register(toolDef{
		Name:         "browser_active_tab",
		Description:  "Retorna a aba ativa do navegador (a aba que o usuário está vendo, da última janela focada).",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			res, err := send(ctx, "getActiveTab", nil, 15*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			return jsonResult(res), nil
		},
	})

	// 2. browser_list_tabs (read-only)
	register(toolDef{
		Name:         "browser_list_tabs",
		Description:  "Lista todas as abas abertas do navegador (id, título, URL).",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			res, err := send(ctx, "listTabs", nil, 15*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			return jsonResult(res), nil
		},
	})

	// 3. browser_select_tab (read-only)
	register(toolDef{
		Name:         "browser_select_tab",
		Description:  "Define a aba alvo padrão para os próximos comandos (útil com múltiplas janelas).",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId": optTabId,
			},
			"required": []string{"tabId"},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			res, err := send(ctx, "selectTab", args, 15*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			return jsonResult(res), nil
		},
	})

	// 4. browser_get_content (read-only)
	register(toolDef{
		Name:         "browser_get_content",
		Description:  "Conteúdo legível da aba: título, URL, estrutura de títulos, texto e links. Para LER a página atual. Se o texto vier curto/menus, o site provavelmente usa iframes — repita com frame:\"all\".",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId":        optTabId,
				"frame":        optFrame,
				"maxLength":    map[string]any{"type": "integer"},
				"includeLinks": map[string]any{"type": "boolean"},
			},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			raw, err := send(ctx, "getContent", args, 30*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			r := parseMap(raw)
			formatted := formatContent(r)

			if cache != nil {
				title := ""
				if meta, ok := r["meta"].(map[string]any); ok {
					title, _ = meta["title"].(string)
				}
				if title == "" {
					title, _ = r["title"].(string)
				}
				_, _ = cache.Save(cachestore.SaveEntry{
					URL:         fmt.Sprintf("%v", r["url"]),
					Title:       title,
					ContentType: "content",
					Payload:     formatted,
				})
			}

			return textResult(formatted), nil
		},
	})

	// 5. browser_get_interactives (read-only)
	register(toolDef{
		Name:         "browser_get_interactives",
		Description:  "Extrai elementos interativos da tela (botões, campos, links, modais) com IDs numéricos enxutos ([1], [2]...) para uso direto com browser_click(targetId: ...). Economiza até 95% de tokens.",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId":        optTabId,
				"frame":        optFrame,
				"viewportOnly": map[string]any{"type": "boolean"},
				"maxLength":    map[string]any{"type": "integer"},
			},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			raw, err := send(ctx, "getInteractives", args, 25*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			r := parseMap(raw)
			formatted := ""
			if frames, ok := r["frames"].([]any); ok && len(frames) > 0 {
				var sections []string
				for _, fRaw := range frames {
					if f, ok := fRaw.(map[string]any); ok {
						fid := f["frameId"]
						fu := f["url"]
						ft, _ := f["formattedText"].(string)
						if ft == "" {
							ft = "(sem interativos)"
						}
						sections = append(sections, fmt.Sprintf("═══ Frame %v: %v ═══\n%s", fid, fu, ft))
					}
				}
				formatted = strings.Join(sections, "\n\n")
			} else {
				if ft, ok := r["formattedText"].(string); ok && ft != "" {
					formatted = ft
				} else {
					formatted = "(nenhum elemento interativo encontrado)"
				}
			}

			if cache != nil {
				_, _ = cache.Save(cachestore.SaveEntry{
					URL:         fmt.Sprintf("%v", r["url"]),
					Title:       fmt.Sprintf("%v", r["title"]),
					ContentType: "interactives",
					Payload:     formatted,
				})
			}

			return textResult(formatted), nil
		},
	})

	// 6. browser_get_html (read-only)
	register(toolDef{
		Name:         "browser_get_html",
		Description:  "HTML bruto da aba (documentElement.outerHTML), truncado a maxLength caracteres.",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId":     optTabId,
				"frame":     optFrame,
				"maxLength": map[string]any{"type": "integer"},
			},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			raw, err := send(ctx, "getHtml", args, 30*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			r := parseMap(raw)
			htmlStr := ""
			if frames, ok := r["frames"].([]any); ok && len(frames) > 0 {
				var sections []string
				for _, fRaw := range frames {
					if f, ok := fRaw.(map[string]any); ok {
						fid := f["frameId"]
						fu := f["url"]
						h, _ := f["html"].(string)
						sections = append(sections, fmt.Sprintf("<!-- frame %v: %v -->\n%s", fid, fu, h))
					}
				}
				htmlStr = strings.Join(sections, "\n\n")
			} else {
				htmlStr, _ = r["html"].(string)
			}

			if cache != nil {
				_, _ = cache.Save(cachestore.SaveEntry{
					URL:         fmt.Sprintf("%v", r["url"]),
					Title:       fmt.Sprintf("%v", r["title"]),
					ContentType: "html",
					Payload:     htmlStr,
				})
			}

			return textResult(htmlStr), nil
		},
	})

	// 7. browser_som_screenshot (read-only)
	register(toolDef{
		Name:         "browser_som_screenshot",
		Description:  "Screenshot com marcadores visuais Set-of-Mark ([1], [2], [3]...) diretamente sobre os elementos interativos. Remove os marcadores imediatamente após a captura (<50ms).",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId":        optTabId,
				"format":       map[string]any{"type": "string", "enum": []string{"png", "jpeg"}},
				"quality":      map[string]any{"type": "integer"},
				"viewportOnly": map[string]any{"type": "boolean"},
			},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			res, err := send(ctx, "somScreenshot", args, 30*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			r := parseMap(res)
			b64, _ := r["data"].(string)
			mime, _ := r["mimeType"].(string)
			if mime == "" {
				mime = "image/jpeg"
			}
			legend, _ := r["legend"].(string)
			count := 0
			if c, ok := r["count"].(float64); ok {
				count = int(c)
			}

			itemsMsg := "Nenhum marcador interativo detectado."
			if count > 0 {
				itemsMsg = fmt.Sprintf("Marcadores Set-of-Mark inseridos: %d\n\n%s", count, legend)
			}

			if cache != nil {
				_, _ = cache.Save(cachestore.SaveEntry{
					URL:         fmt.Sprintf("%v", r["url"]),
					Title:       fmt.Sprintf("%v", r["title"]),
					ContentType: "som_screenshot",
					ImageBase64: b64,
					MimeType:    mime,
					Payload:     legend,
				})
			}

			return imageResult(b64, mime, itemsMsg), nil
		},
	})

	// 8. browser_evaluate (ação)
	register(toolDef{
		Name:         "browser_evaluate",
		Description:  "Avalia uma expressão JavaScript na página (main world) e retorna o valor. await é suportado.",
		ReadOnlyHint: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"expression": map[string]any{"type": "string", "description": "Expressão JS, ex.: document.title"},
				"tabId":      optTabId,
				"frame":      optFrame,
			},
			"required": []string{"expression"},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			if err := approvals.CheckApproval(ctx, "browser_evaluate", args, ""); err != nil {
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

	// 9. browser_click (ação)
	register(toolDef{
		Name:         "browser_click",
		Description:  "Clica em um elemento da página (eventos trusted com cadência humana por padrão): por targetId, selector ou texto.",
		ReadOnlyHint: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"targetId": map[string]any{"type": "integer"},
				"selector": map[string]any{"type": "string"},
				"text":     map[string]any{"type": "string"},
				"nth":      map[string]any{"type": "integer"},
				"tabId":    optTabId,
				"frame":    optFrame,
			},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			if args["targetId"] == nil && args["selector"] == nil && args["text"] == nil {
				return errResult("Informe targetId, selector ou text."), nil
			}
			if err := approvals.CheckApproval(ctx, "browser_click", args, ""); err != nil {
				return errResult(err.Error()), nil
			}
			res, err := send(ctx, "click", args, 25*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			return jsonResult(res), nil
		},
	})

	// 10. browser_type (ação)
	register(toolDef{
		Name:         "browser_type",
		Description:  "Digita texto em um campo (eventos trusted com cadência humana por padrão): por targetId ou por seletor CSS.",
		ReadOnlyHint: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"targetId":  map[string]any{"type": "integer"},
				"selector":  map[string]any{"type": "string"},
				"textValue": map[string]any{"type": "string"},
				"clear":     map[string]any{"type": "boolean"},
				"submit":    map[string]any{"type": "boolean"},
				"mode":      map[string]any{"type": "string", "enum": []string{"instant", "keystrokes"}},
				"tabId":     optTabId,
				"frame":     optFrame,
			},
			"required": []string{"textValue"},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			if args["targetId"] == nil && args["selector"] == nil {
				return errResult("Informe targetId ou selector."), nil
			}
			if err := approvals.CheckApproval(ctx, "browser_type", args, ""); err != nil {
				return errResult(err.Error()), nil
			}
			res, err := send(ctx, "type", args, 25*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			return jsonResult(res), nil
		},
	})

	// 11. browser_press_key (ação)
	register(toolDef{
		Name:         "browser_press_key",
		Description:  "Aperta uma tecla no elemento focado (ex.: Enter, Tab, Escape, ArrowDown).",
		ReadOnlyHint: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"key":   map[string]any{"type": "string"},
				"tabId": optTabId,
				"frame": optFrame,
			},
			"required": []string{"key"},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			if err := approvals.CheckApproval(ctx, "browser_press_key", args, ""); err != nil {
				return errResult(err.Error()), nil
			}
			res, err := send(ctx, "pressKey", args, 15*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			return jsonResult(res), nil
		},
	})

	// 12. browser_scroll (ação)
	register(toolDef{
		Name:         "browser_scroll",
		Description:  "Rola a página para cima ou para baixo.",
		ReadOnlyHint: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"direction": map[string]any{"type": "string", "enum": []string{"up", "down"}},
				"amount":    map[string]any{"type": "integer"},
				"tabId":     optTabId,
				"frame":     optFrame,
			},
			"required": []string{"direction"},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			if err := approvals.CheckApproval(ctx, "browser_scroll", args, ""); err != nil {
				return errResult(err.Error()), nil
			}
			res, err := send(ctx, "scroll", args, 15*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			return jsonResult(res), nil
		},
	})

	// 13. browser_wait_for (read-only)
	register(toolDef{
		Name:         "browser_wait_for",
		Description:  "Espera (polling) até um texto ou seletor aparecer na página.",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text":      map[string]any{"type": "string"},
				"selector":  map[string]any{"type": "string"},
				"timeoutMs": map[string]any{"type": "integer"},
				"tabId":     optTabId,
				"frame":     optFrame,
			},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			if args["text"] == nil && args["selector"] == nil {
				return errResult("Informe text ou selector."), nil
			}
			res, err := send(ctx, "waitFor", args, 70*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			return jsonResult(res), nil
		},
	})

	// 14. browser_console (ação para start/clear/stop; read-only para get)
	register(toolDef{
		Name:         "browser_console",
		Description:  "Captura de console da aba via depurador. actions: start, get, clear, stop.",
		ReadOnlyHint: false,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":     map[string]any{"type": "string", "enum": []string{"start", "get", "clear", "stop"}},
				"tabId":      optTabId,
				"sinceIndex": map[string]any{"type": "integer"},
				"maxEntries": map[string]any{"type": "integer"},
			},
			"required": []string{"action"},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			act, _ := args["action"].(string)
			if act != "get" {
				if err := approvals.CheckApproval(ctx, "browser_console", args, ""); err != nil {
					return errResult(err.Error()), nil
				}
			}
			res, err := send(ctx, "console", args, 20*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			rm := parseMap(res)
			if act == "start" {
				return textResult(fmt.Sprintf("Gravação de console iniciada na aba %v. Use browser_console (action: get) para ler as entradas.", rm["tabId"])), nil
			}
			return jsonResult(rm), nil
		},
	})

	// 15. browser_get_api_data (read-only)
	register(toolDef{
		Name:         "browser_get_api_data",
		Description:  "Obtém respostas JSON estruturadas de APIs (XHR/Fetch) disparadas pela aplicação na aba.",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tabId":      optTabId,
				"filter":     map[string]any{"type": "string"},
				"maxEntries": map[string]any{"type": "integer"},
				"autoStart":  map[string]any{"type": "boolean"},
				"waitForMs":  map[string]any{"type": "integer"},
			},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := parseMap(req.Params.Arguments)
			res, err := send(ctx, "getApiData", args, 25*time.Second)
			if err != nil {
				return errResult(errMsg(err)), nil
			}
			r := parseMap(res)
			entries, _ := r["entries"].([]any)
			if len(entries) == 0 {
				if autoStarted, _ := r["autoStarted"].(bool); autoStarted {
					return textResult(fmt.Sprintf("Captura de requisições de rede foi ATIVADA na aba %v. Realize a ação e chame browser_get_api_data novamente.", r["tabId"])), nil
				}
				return textResult("Nenhuma resposta de API JSON relevante capturada recentemente nesta aba."), nil
			}

			if cache != nil {
				_, _ = cache.Save(cachestore.SaveEntry{
					URL:         fmt.Sprintf("%v", r["url"]),
					Title:       fmt.Sprintf("%v", r["title"]),
					ContentType: "api_data",
					Payload:     entries,
				})
			}

			lines := []string{
				fmt.Sprintf("# Respostas de API JSON Capturadas (%d encontrada(s))", len(entries)),
				"Consumir diretamente o JSON da API economiza até 95% de tokens e evita erros de parsing de seletores.",
				"",
			}

			for idx, eRaw := range entries {
				if e, ok := eRaw.(map[string]any); ok {
					method, _ := e["method"].(string)
					status := e["status"]
					u, _ := e["url"].(string)
					mime, _ := e["mimeType"].(string)
					lines = append(lines, fmt.Sprintf("═══ [%d] %s %v: %s ═══", idx+1, method, status, u))
					lines = append(lines, fmt.Sprintf("MIME: %s", mime))
					lines = append(lines, "Dados estruturados:")
					lines = append(lines, jsonResult(e["data"]).Content[0].(*mcp.TextContent).Text)
					lines = append(lines, "")
				}
			}

			return textResult(strings.Join(lines, "\n")), nil
		},
	})

	// 16. browser_get_cached (read-only)
	register(toolDef{
		Name:         "browser_get_cached",
		Description:  "Consulta ou recupera conteúdo, dados de API ou imagens salvos no cache SQLite de 48h.",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":           map[string]any{"type": "integer"},
				"query":        map[string]any{"type": "string"},
				"url":          map[string]any{"type": "string"},
				"domain":       map[string]any{"type": "string"},
				"contentType":  map[string]any{"type": "string"},
				"includeImage": map[string]any{"type": "boolean"},
				"limit":        map[string]any{"type": "integer"},
			},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if cache == nil {
				return errResult("cache não disponível"), nil
			}
			args := parseMap(req.Params.Arguments)
			if idF, ok := args["id"].(float64); ok && idF > 0 {
				id := int64(idF)
				includeImg, _ := args["includeImage"].(bool)
				entry, err := cache.GetByID(id, includeImg)
				if err != nil {
					return errResult(err.Error()), nil
				}
				if entry == nil {
					return errResult(fmt.Sprintf("Entrada de cache ID %d não encontrada ou já expirada (>48h).", id)), nil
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
				return textResult(fmt.Sprintf("%s\n\nConteúdo em cache:\n\n%s", header, payload)), nil
			}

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
				return textResult("Nenhum registro encontrado no cache SQLite de 48h para os filtros fornecidos."), nil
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
		},
	})

	// 17. browser_cache_stats (read-only)
	register(toolDef{
		Name:         "browser_cache_stats",
		Description:  "Exibe diagnóstico e estatísticas do cache persistente de 48h.",
		ReadOnlyHint: true,
		Schema: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
		Handler: func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if cache == nil {
				return errResult("cache não disponível"), nil
			}
			stats, err := cache.Stats()
			if err != nil {
				return errResult(err.Error()), nil
			}
			lines := []string{
				"# Diagnóstico do Cache de 48 Horas",
				fmt.Sprintf("• Total de entradas ativas: %d", stats.TotalEntries),
				fmt.Sprintf("• Espaço total ocupado: %.2f MB (%d KB)", float64(stats.TotalSizeBytes)/(1024*1024), stats.TotalSizeBytes/1024),
				fmt.Sprintf("• Entrada mais antiga: %d horas atrás", stats.OldestEntryHoursAgo),
				"• Retenção automática (TTL): 48 horas (limpeza periódica e descarte de arquivos órfãos)",
				"",
				"## Distribuição por Tipo de Conteúdo:",
			}
			if len(stats.EntriesByType) == 0 {
				lines = append(lines, "  (nenhum registro em cache no momento)")
			} else {
				for t, c := range stats.EntriesByType {
					lines = append(lines, fmt.Sprintf("• %s: %d registro(s)", t, c))
				}
			}
			lines = append(lines, "", "Para consultar os registros, utilize a ferramenta browser_get_cached.")
			return textResult(strings.Join(lines, "\n")), nil
		},
	})
}
