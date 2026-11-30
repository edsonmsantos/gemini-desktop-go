package main_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  any             `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   any             `json:"error,omitempty"`
}

func TestIntegration_MCPEndToEndAndEOFShutdown(t *testing.T) {
	tempDir := t.TempDir()
	binPath := filepath.Join(tempDir, "browser-bridge-test")

	// Compila o binário para o teste de integração
	buildCmd := exec.Command("go", "build", "-o", binPath, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("falha ao compilar binário: %v\n%s", err, string(out))
	}

	port := 19345
	cmd := exec.Command(binPath, "mcp", "--port", fmt.Sprintf("%d", port), "--dir", tempDir)

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("falha ao criar stdin pipe: %v", err)
	}

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("falha ao criar stdout pipe: %v", err)
	}

	if err := cmd.Start(); err != nil {
		t.Fatalf("falha ao iniciar processo mcp: %v", err)
	}

	reader := bufio.NewReader(stdoutPipe)

	sendJSON := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = stdinPipe.Write(b)
		_, _ = stdinPipe.Write([]byte("\n"))
	}

	readJSON := func(timeout time.Duration) (*rpcMessage, error) {
		type readRes struct {
			msg *rpcMessage
			err error
		}
		ch := make(chan readRes, 1)
		go func() {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				ch <- readRes{err: err}
				return
			}
			var m rpcMessage
			if err := json.Unmarshal(line, &m); err != nil {
				ch <- readRes{err: err}
				return
			}
			ch <- readRes{msg: &m}
		}()

		select {
		case res := <-ch:
			return res.msg, res.err
		case <-time.After(timeout):
			return nil, fmt.Errorf("timeout aguardando resposta JSON-RPC")
		}
	}

	// 1. Envia initialize
	sendJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "test-client", "version": "1.0"},
		},
	})

	initResp, err := readJSON(3 * time.Second)
	if err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("falha ao ler resposta de initialize: %v", err)
	}
	if initResp == nil || initResp.Result == nil {
		_ = cmd.Process.Kill()
		t.Fatalf("resposta de initialize inválida: %+v", initResp)
	}

	// 2. Envia notifications/initialized
	sendJSON(map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/initialized",
	})

	// 3. Envia tools/list
	sendJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/list",
		"params":  map[string]any{},
	})

	toolsResp, err := readJSON(3 * time.Second)
	if err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("falha ao listar tools: %v", err)
	}

	var toolsData struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(toolsResp.Result, &toolsData); err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("falha ao decodificar tools list: %v", err)
	}

	foundTools := make(map[string]bool)
	for _, tool := range toolsData.Tools {
		foundTools[tool.Name] = true
	}

	// Verifica presença de tools v2 fundamentais
	v2Expected := []string{"browser_status", "browser_tab", "browser_navigate", "browser_snapshot", "browser_act", "browser_save", "browser_eval", "browser_cache"}
	for _, name := range v2Expected {
		if !foundTools[name] {
			t.Errorf("ferramenta v2 esperada %q não encontrada em tools/list", name)
		}
	}

	// Verifica presença de tools legadas fundamentais
	legacyExpected := []string{"browser_get_content", "browser_get_interactives", "browser_get_html", "browser_click", "browser_type", "browser_get_api_data", "browser_get_cached"}
	for _, name := range legacyExpected {
		if !foundTools[name] {
			t.Errorf("ferramenta legada esperada %q não encontrada em tools/list", name)
		}
	}

	// 4. Executa tools/call para browser_status
	sendJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "browser_status",
			"arguments": map[string]any{},
		},
	})

	callResp, err := readJSON(3 * time.Second)
	if err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("falha ao executar browser_status: %v", err)
	}
	var callData struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(callResp.Result, &callData); err != nil || len(callData.Content) == 0 {
		_ = cmd.Process.Kill()
		t.Fatalf("resposta inválida de browser_status: %s", string(callResp.Result))
	}
	if !strings.Contains(callData.Content[0].Text, "modo:") {
		_ = cmd.Process.Kill()
		t.Fatalf("texto retornado de browser_status não contém 'modo:': %s", callData.Content[0].Text)
	}

	// 5. Teste de shutdown gracioso no EOF do stdin (< 2s sem processos órfãos)
	shutdownStart := time.Now()
	_ = stdinPipe.Close()

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- cmd.Wait()
	}()

	select {
	case waitErr := <-doneCh:
		elapsed := time.Since(shutdownStart)
		if elapsed > 2*time.Second {
			t.Errorf("shutdown demorou mais que 2s: %v", elapsed)
		}
		if waitErr != nil && waitErr.Error() != "exit status 0" {
			t.Logf("cmd.Wait finalizado com: %v (elapsed: %v)", waitErr, elapsed)
		}
	case <-time.After(2 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("processo não encerrou em menos de 2s após EOF no stdin (processo órfão detectado)")
	}
}

func init() {
	_ = io.EOF
	_ = context.Background()
}
