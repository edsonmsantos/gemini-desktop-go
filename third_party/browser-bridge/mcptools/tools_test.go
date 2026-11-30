package mcptools_test

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edsonmsantos/browser-bridge/approval"
	"github.com/edsonmsantos/browser-bridge/cachestore"
	"github.com/edsonmsantos/browser-bridge/mcptools"
	"github.com/edsonmsantos/browser-bridge/relay"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type FakeBridge struct {
	OnSend func(cmd string, args any, timeout time.Duration) (any, error)
	info   relay.BridgeInfo
}

func (fb *FakeBridge) SendCommand(ctx context.Context, cmd string, args any, timeout time.Duration) (any, error) {
	if fb.OnSend != nil {
		return fb.OnSend(cmd, args, timeout)
	}
	return map[string]any{"ok": true}, nil
}

func (fb *FakeBridge) Info() relay.BridgeInfo {
	return fb.info
}

func (fb *FakeBridge) Close() error {
	return nil
}

func TestMCPTools_RegisteredTools(t *testing.T) {
	tempDir := t.TempDir()
	cm, _ := cachestore.NewCacheManager(tempDir)
	defer cm.Close()
	appr := approval.NewManagerWithConfig(approval.Config{Mode: "allow"})
	fakeBridge := &FakeBridge{}

	server := mcptools.NewServer(fakeBridge, cm, appr, "0.2.0")

	// 14 v2 tools (incluindo BB5: browser_fetch e browser_viewport)
	v2Tools := []string{
		"browser_status", "browser_tab", "browser_navigate", "browser_snapshot",
		"browser_act", "browser_watch", "browser_extract", "browser_screenshot", "browser_save",
		"browser_eval", "browser_network", "browser_cache", "browser_fetch", "browser_viewport",
	}

	// 21 legacy tools
	legacyTools := []string{
		"browser_status", "browser_active_tab", "browser_list_tabs", "browser_select_tab",
		"browser_get_content", "browser_get_interactives", "browser_get_html", "browser_screenshot",
		"browser_som_screenshot", "browser_evaluate", "browser_click", "browser_type",
		"browser_press_key", "browser_scroll", "browser_navigate", "browser_wait_for",
		"browser_console", "browser_network", "browser_get_api_data", "browser_get_cached",
		"browser_cache_stats",
	}

	for _, name := range v2Tools {
		if _, err := mcptools.CallToolDirect(server, context.Background(), name, nil); err != nil && strings.Contains(err.Error(), "não encontrada") {
			t.Errorf("ferramenta v2 %q não está registrada", name)
		}
	}

	for _, name := range legacyTools {
		if _, err := mcptools.CallToolDirect(server, context.Background(), name, nil); err != nil && strings.Contains(err.Error(), "não encontrada") {
			t.Errorf("ferramenta legada %q não está registrada", name)
		}
	}
}

func TestMCPTools_Handlers(t *testing.T) {
	tempDir := t.TempDir()
	cm, err := cachestore.NewCacheManager(tempDir)
	if err != nil {
		t.Fatalf("falha ao criar CacheManager: %v", err)
	}
	defer cm.Close()

	appr := approval.NewManagerWithConfig(approval.Config{Mode: "allow"})
	connected := true
	fakeBridge := &FakeBridge{
		info: relay.BridgeInfo{
			Mode:               "primary",
			Port:               9223,
			ExtensionConnected: &connected,
			Extensions: []relay.ExtensionInfo{
				{Name: "FakeExt", Version: "1.0"},
			},
		},
	}

	server := mcptools.NewServer(fakeBridge, cm, appr, "0.2.0")
	if server == nil {
		t.Fatal("esperava servidor MCP criado")
	}

	// 1. Testa browser_status
	ctx := context.Background()
	res, err := mcptools.CallToolDirect(server, ctx, "browser_status", nil)
	if err != nil {
		t.Fatalf("browser_status falhou: %v", err)
	}
	textCont, ok := res.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(textCont.Text, "modo: primary") {
		t.Fatalf("saída inesperada de browser_status: %+v", res.Content)
	}

	// 2. Testa browser_snapshot
	fakeBridge.OnSend = func(cmd string, args any, timeout time.Duration) (any, error) {
		if cmd == "snapshot" {
			return map[string]any{
				"title": "Minha Pagina",
				"url":   "https://example.com/dash",
				"frames": []any{
					map[string]any{"frameId": 0, "url": "https://example.com/dash"},
				},
				"interactives": "[1] Botão Entrar\n[2] Campo Usuário",
				"text":         "Bem vindo ao painel de controle.",
			}, nil
		}
		return nil, nil
	}

	res, err = mcptools.CallToolDirect(server, ctx, "browser_snapshot", map[string]any{
		"textMaxChars": 500,
	})
	if err != nil {
		t.Fatalf("browser_snapshot falhou: %v", err)
	}
	snapText := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(snapText, "# Minha Pagina — https://example.com/dash") ||
		!strings.Contains(snapText, "INTERATIVOS") ||
		!strings.Contains(snapText, "[1] Botão Entrar") {
		t.Fatalf("formatação de snapshot inválida:\n%s", snapText)
	}

	// Confere se salvou no cache como "snapshot"
	cached, _ := cm.Query(cachestore.QueryOpts{ContentType: "snapshot"})
	if len(cached) == 0 {
		t.Fatal("browser_snapshot deveria gravar no cache com contentType snapshot")
	}

	// 3. Testa browser_save grava arquivo e NÃO devolve conteúdo
	fakeBridge.OnSend = func(cmd string, args any, timeout time.Duration) (any, error) {
		if cmd == "getHtml" {
			return map[string]any{
				"html": "<html><body>Conteudo Salvo</body></html>",
			}, nil
		}
		return nil, nil
	}

	savePath := filepath.Join(tempDir, "exports", "pagina.html")
	res, err = mcptools.CallToolDirect(server, ctx, "browser_save", map[string]any{
		"kind": "html",
		"path": savePath,
	})
	if err != nil {
		t.Fatalf("browser_save falhou: %v", err)
	}
	saveResultText := res.Content[0].(*mcp.TextContent).Text
	if strings.Contains(saveResultText, "<html>") {
		t.Fatalf("browser_save NÃO deve retornar o conteúdo do arquivo! Retornou: %s", saveResultText)
	}
	if !strings.Contains(saveResultText, savePath) || !strings.Contains(saveResultText, `"kind": "html"`) {
		t.Fatalf("browser_save deve retornar path e kind: %s", saveResultText)
	}
	data, readErr := os.ReadFile(savePath)
	if readErr != nil || !strings.Contains(string(data), "Conteudo Salvo") {
		t.Fatalf("arquivo salvo no disco não confere: %v, data=%s", readErr, string(data))
	}

	// 4. Testa browser_screenshot retorna ImageContent
	pngBytes := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
	pngB64 := base64.StdEncoding.EncodeToString(pngBytes)
	fakeBridge.OnSend = func(cmd string, args any, timeout time.Duration) (any, error) {
		if cmd == "screenshot" {
			return map[string]any{
				"url":      "https://example.com",
				"title":    "Ex",
				"data":     pngB64,
				"mimeType": "image/png",
			}, nil
		}
		return nil, nil
	}

	res, err = mcptools.CallToolDirect(server, ctx, "browser_screenshot", nil)
	if err != nil {
		t.Fatalf("browser_screenshot falhou: %v", err)
	}
	imgCont, ok := res.Content[0].(*mcp.ImageContent)
	if !ok || imgCont.MIMEType != "image/png" {
		t.Fatalf("esperava ImageContent image/png, obteve %+v", res.Content)
	}

	// 5. Testa tools legadas: formatContent multi-frame de browser_get_content
	fakeBridge.OnSend = func(cmd string, args any, timeout time.Duration) (any, error) {
		if cmd == "getContent" {
			return map[string]any{
				"url":   "https://legacy.com",
				"title": "Legacy Portal",
				"frames": []any{
					map[string]any{
						"frameId": 0,
						"url":     "https://legacy.com/main",
						"text":    "Corpo principal",
					},
					map[string]any{
						"frameId": 1,
						"url":     "https://legacy.com/iframe",
						"text":    "Conteudo iframe",
					},
				},
			}, nil
		}
		return nil, nil
	}

	res, err = mcptools.CallToolDirect(server, ctx, "browser_get_content", map[string]any{"frame": "all"})
	if err != nil {
		t.Fatalf("browser_get_content falhou: %v", err)
	}
	contentFormatted := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(contentFormatted, "═══ Frame 0: https://legacy.com/main ═══") ||
		!strings.Contains(contentFormatted, "═══ Frame 1: https://legacy.com/iframe ═══") {
		t.Fatalf("formatContent legado multi-frame incorreto:\n%s", contentFormatted)
	}
}

func TestMCPTools_BrowserActAndWatch_BB4(t *testing.T) {
	tempDir := t.TempDir()
	cm, _ := cachestore.NewCacheManager(tempDir)
	defer cm.Close()
	appr := approval.NewManagerWithConfig(approval.Config{Mode: "allow"})
	fakeBridge := &FakeBridge{}

	server := mcptools.NewServer(fakeBridge, cm, appr, "0.3.1")
	ctx := context.Background()

	// 1. Testa browser_watch e timeout
	var lastCmd string
	var lastTimeout time.Duration
	fakeBridge.OnSend = func(cmd string, args any, timeout time.Duration) (any, error) {
		lastCmd = cmd
		lastTimeout = timeout
		return map[string]any{"ok": true, "waitedMs": 1200}, nil
	}

	watchArgs := map[string]any{
		"until":    []any{map[string]any{"appear": "#modal"}},
		"budgetMs": 50000,
	}
	res, err := mcptools.CallToolDirect(server, ctx, "browser_watch", watchArgs)
	if err != nil {
		t.Fatalf("browser_watch falhou: %v", err)
	}
	if lastCmd != "watch" {
		t.Errorf("esperava cmd 'watch', obteve %q", lastCmd)
	}
	// budgetMs 50s -> 50s + 30s = 80s (> 70s)
	expectedTimeout := 80 * time.Second
	if lastTimeout != expectedTimeout {
		t.Errorf("esperava timeout %v, obteve %v", expectedTimeout, lastTimeout)
	}
	resText := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(resText, `"ok": true`) || !strings.Contains(resText, `"waitedMs": 1200`) {
		t.Errorf("resultado inesperado de browser_watch: %s", resText)
	}

	// 2. Testa browser_act com novos ops (drag, upload, watch) e timeout dinâmico
	actArgs := map[string]any{
		"steps": []any{
			map[string]any{"op": "drag", "from": "001ab", "to": "002ab", "humanize": true},
			map[string]any{"op": "upload", "selector": "input[type=file]", "files": []any{"/tmp/test.pdf"}},
			map[string]any{"op": "watch", "until": []any{map[string]any{"gone": ".loading"}}, "budgetMs": 60000},
			map[string]any{"op": "click", "ref": "001ab", "once": true, "exact": true},
		},
	}
	res, err = mcptools.CallToolDirect(server, ctx, "browser_act", actArgs)
	if err != nil {
		t.Fatalf("browser_act falhou: %v", err)
	}
	if lastCmd != "act" {
		t.Errorf("esperava cmd 'act', obteve %q", lastCmd)
	}
	// budgetMs 60s -> 60s + 30s = 90s (> 70s)
	expectedActTimeout := 90 * time.Second
	if lastTimeout != expectedActTimeout {
		t.Errorf("esperava timeout de act %v, obteve %v", expectedActTimeout, lastTimeout)
	}
}

func TestMCPTools_BB5(t *testing.T) {
	tempDir := t.TempDir()
	cm, _ := cachestore.NewCacheManager(tempDir)
	defer cm.Close()
	appr := approval.NewManagerWithConfig(approval.Config{Mode: "allow"})
	fakeBridge := &FakeBridge{}

	server := mcptools.NewServer(fakeBridge, cm, appr, "0.4.1")
	ctx := context.Background()

	// 1. Schemas das tools novas e atualizadas (BB5)
	shotSchema := mcptools.GetToolSchema(server, "browser_screenshot")
	if props, ok := shotSchema["properties"].(map[string]any); !ok || props["fullPage"] == nil {
		t.Errorf("browser_screenshot deve conter 'fullPage' no schema: %+v", shotSchema)
	}

	tabSchema := mcptools.GetToolSchema(server, "browser_tab")
	if props, ok := tabSchema["properties"].(map[string]any); !ok {
		t.Errorf("browser_tab schema inválido: %+v", tabSchema)
	} else if opProp, ok := props["op"].(map[string]any); !ok {
		t.Errorf("browser_tab schema op inválido: %+v", props)
	} else if enums, ok := opProp["enum"].([]string); !ok {
		t.Errorf("browser_tab op enums ausentes: %+v", opProp)
	} else {
		enumStr := strings.Join(enums, ",")
		for _, requiredOp := range []string{"back", "forward", "reload"} {
			if !strings.Contains(enumStr, requiredOp) {
				t.Errorf("browser_tab op enum deve conter %q, obteve %s", requiredOp, enumStr)
			}
		}
	}

	fetchSchema := mcptools.GetToolSchema(server, "browser_fetch")
	if fetchSchema == nil {
		t.Fatal("browser_fetch deve possuir schema registrado")
	}
	if props, ok := fetchSchema["properties"].(map[string]any); !ok || props["url"] == nil || props["saveTo"] == nil {
		t.Errorf("browser_fetch schema incompleto: %+v", fetchSchema)
	}

	viewportSchema := mcptools.GetToolSchema(server, "browser_viewport")
	if viewportSchema == nil {
		t.Fatal("browser_viewport deve possuir schema registrado")
	}
	if props, ok := viewportSchema["properties"].(map[string]any); !ok || props["width"] == nil || props["reset"] == nil {
		t.Errorf("browser_viewport schema incompleto: %+v", viewportSchema)
	}

	// 2. Classificação AÇÃO
	actionTools := []string{"browser_fetch", "browser_viewport", "browser_tab", "browser_navigate", "browser_act"}
	for _, name := range actionTools {
		if !mcptools.IsActionTool(name) {
			t.Errorf("esperava %q classificada como AÇÃO em mcptools", name)
		}
	}
	readTools := []string{"browser_status", "browser_snapshot", "browser_watch", "browser_extract"}
	for _, name := range readTools {
		if mcptools.IsActionTool(name) {
			t.Errorf("ferramenta %q não deveria ser AÇÃO", name)
		}
	}

	// 3. browser_tab back/forward/reload
	var lastCmd string
	fakeBridge.OnSend = func(cmd string, args any, timeout time.Duration) (any, error) {
		lastCmd = cmd
		return map[string]any{"tabId": 1, "url": "https://example.com", "title": "Exemplo"}, nil
	}

	tabOps := []string{"back", "forward", "reload"}
	for _, op := range tabOps {
		res, err := mcptools.CallToolDirect(server, ctx, "browser_tab", map[string]any{"op": op})
		if err != nil {
			t.Fatalf("browser_tab op %q falhou: %v", op, err)
		}
		if lastCmd != "tab" {
			t.Errorf("esperava cmd 'tab', obteve %q", lastCmd)
		}
		resText := res.Content[0].(*mcp.TextContent).Text
		if !strings.Contains(resText, "https://example.com") {
			t.Errorf("retorno inesperado para op %q: %s", op, resText)
		}
	}

	// 3. browser_fetch grava em disco e NÃO retorna conteúdo
	sampleContent := "PDF-FAKE-BYTES-TEST"
	b64Sample := base64.StdEncoding.EncodeToString([]byte(sampleContent))
	fakeBridge.OnSend = func(cmd string, args any, timeout time.Duration) (any, error) {
		lastCmd = cmd
		if cmd == "fetch" {
			return map[string]any{
				"ok":                 true,
				"status":             200,
				"mimeType":           "application/pdf",
				"sizeBytes":          len(sampleContent),
				"dataBase64":         b64Sample,
				"url":                "https://example.com/relatorio.pdf",
				"filenameSuggestion": "relatorio.pdf",
			}, nil
		}
		return nil, nil
	}

	fetchTarget := filepath.Join(tempDir, "downloads", "relatorio.pdf")
	res, err := mcptools.CallToolDirect(server, ctx, "browser_fetch", map[string]any{
		"url":    "https://example.com/relatorio.pdf",
		"saveTo": fetchTarget,
	})
	if err != nil {
		t.Fatalf("browser_fetch falhou: %v", err)
	}
	if lastCmd != "fetch" {
		t.Errorf("esperava cmd 'fetch', obteve %q", lastCmd)
	}
	fetchResText := res.Content[0].(*mcp.TextContent).Text
	if strings.Contains(fetchResText, sampleContent) || strings.Contains(fetchResText, b64Sample) {
		t.Fatalf("browser_fetch NUNCA deve devolver conteúdo no resultado! Retornou: %s", fetchResText)
	}
	if !strings.Contains(fetchResText, fetchTarget) || !strings.Contains(fetchResText, "application/pdf") {
		t.Errorf("browser_fetch deve retornar path e mimeType: %s", fetchResText)
	}
	savedData, readErr := os.ReadFile(fetchTarget)
	if readErr != nil || string(savedData) != sampleContent {
		t.Fatalf("arquivo gravado pelo browser_fetch incorreto: err=%v, data=%s", readErr, string(savedData))
	}

	// 4. browser_viewport
	fakeBridge.OnSend = func(cmd string, args any, timeout time.Duration) (any, error) {
		lastCmd = cmd
		if cmd == "viewport" {
			return map[string]any{
				"ok":     true,
				"width":  375,
				"height": 667,
			}, nil
		}
		return nil, nil
	}

	res, err = mcptools.CallToolDirect(server, ctx, "browser_viewport", map[string]any{
		"width":  375,
		"height": 667,
		"mobile": true,
	})
	if err != nil {
		t.Fatalf("browser_viewport falhou: %v", err)
	}
	if lastCmd != "viewport" {
		t.Errorf("esperava cmd 'viewport', obteve %q", lastCmd)
	}
	vpResText := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(vpResText, "375") || !strings.Contains(vpResText, "667") {
		t.Errorf("resultado de browser_viewport inesperado: %s", vpResText)
	}

	// 5. Approval em modo 'ask' segura browser_fetch e browser_viewport
	apprAsk := approval.NewManagerWithConfig(approval.Config{Mode: "ask"})
	apprAsk.Timeout = 100 * time.Millisecond
	serverAsk := mcptools.NewServer(fakeBridge, cm, apprAsk, "0.4.1")

	// browser_fetch deve solicitar aprovação (e falhar por timeout em modo ask quando não aprovado)
	res, err = mcptools.CallToolDirect(serverAsk, ctx, "browser_fetch", map[string]any{"url": "https://example.com/file"})
	if err == nil {
		// Retornou erro no payload textResult ou errorResult
		resText := res.Content[0].(*mcp.TextContent).Text
		if !strings.Contains(resText, "modo ask") && !strings.Contains(resText, "approve") && !strings.Contains(resText, "timeout") {
			t.Errorf("esperava bloqueio de approval para browser_fetch em modo ask, obteve: %s", resText)
		}
	}
}
