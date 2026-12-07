package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"geminidesktop-go/internal/sysproc"
	"geminidesktop-go/internal/tools"
)

// NativeManager gerencia conexões MCP reais (stdio / HTTP) para o motor nativo,
// registrando ferramentas no tools.Registry como mcp__<server>__<tool>.
type NativeManager struct {
	mu           sync.Mutex
	conns        map[string]*stdioMCPConn
	startLocks   map[string]*sync.Mutex
	instructions []string
}

// NewNativeManager cria um gerenciador de conexões MCP para o motor nativo.
func NewNativeManager() *NativeManager {
	return &NativeManager{
		conns:      make(map[string]*stdioMCPConn),
		startLocks: make(map[string]*sync.Mutex),
	}
}

func (m *NativeManager) serverStartLock(name string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.startLocks == nil {
		m.startLocks = make(map[string]*sync.Mutex)
	}
	lk := m.startLocks[name]
	if lk == nil {
		lk = &sync.Mutex{}
		m.startLocks[name] = lk
	}
	return lk
}

// ConnectAndRegister conecta aos servidores habilitados em cfg, coleta suas ferramentas
// e as registra em reg. Falhas em um servidor individual não impedem os demais.
func (m *NativeManager) ConnectAndRegister(ctx context.Context, cfg *SharedConfigFile, reg *tools.Registry) ([]string, []string) {
	return m.ConnectAndRegisterOpts(ctx, cfg, reg, false)
}

// ConnectAndRegisterOpts é ConnectAndRegister com controle de carregamento dinâmico.
// Com dynamic=true, as ferramentas MCP entram como "deferred": executáveis, mas
// fora dos schemas enviados em cada passo — só o índice compacto é exposto e a
// ativação acontece via a ferramenta mcp_tools.
func (m *NativeManager) ConnectAndRegisterOpts(ctx context.Context, cfg *SharedConfigFile, reg *tools.Registry, dynamic bool) ([]string, []string) {
	if m == nil || cfg == nil || reg == nil {
		return nil, nil
	}

	reg.UnregisterPrefix("mcp__")

	var (
		instrs []string
		errs   []string
	)
	for _, entry := range cfg.Servers {
		if !entry.Enabled {
			continue
		}
		if entry.DisabledInNative {
			// Mantém o servidor para os motores ACP, mas não infla o prompt nativo.
			continue
		}
		if entry.Transport == "http" && entry.URL != "" {
			toolList, instr, err := m.listHTTPTools(ctx, entry)
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", entry.Name, err))
				continue
			}
			if instr != "" {
				instrs = append(instrs, fmt.Sprintf("### %s\n%s", entry.Name, instr))
			}
			for _, td := range toolList {
				reg.RegisterDeferred(&httpMCPTool{entry: entry, def: td}, dynamic)
			}
			continue
		}

		if entry.Command == "" {
			continue
		}
		conn, err := m.ensureStdioConn(ctx, entry)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", entry.Name, err))
			continue
		}
		if conn.instructions != "" {
			instrs = append(instrs, fmt.Sprintf("### %s\n%s", entry.Name, conn.instructions))
		}
		toolList, err := conn.listTools(ctx)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s tools/list: %v", entry.Name, err))
			continue
		}
		for _, td := range toolList {
			reg.RegisterDeferred(&stdioMCPTool{serverName: entry.Name, conn: conn, def: td}, dynamic)
		}
	}

	m.mu.Lock()
	m.instructions = instrs
	m.mu.Unlock()
	return instrs, errs
}

// Close encerra todos os subprocessos MCP abertos.
func (m *NativeManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	conns := make([]*stdioMCPConn, 0, len(m.conns))
	for _, c := range m.conns {
		conns = append(conns, c)
	}
	m.conns = make(map[string]*stdioMCPConn)
	m.mu.Unlock()

	for _, c := range conns {
		c.close()
	}
}

func (m *NativeManager) ensureStdioConn(ctx context.Context, entry SharedConfigEntry) (*stdioMCPConn, error) {
	srvLock := m.serverStartLock(entry.Name)
	srvLock.Lock()
	defer srvLock.Unlock()

	m.mu.Lock()
	existing := m.conns[entry.Name]
	m.mu.Unlock()

	if existing != nil && existing.alive() {
		return existing, nil
	}
	if existing != nil {
		existing.close()
	}

	conn, err := startStdioMCP(ctx, entry)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	m.conns[entry.Name] = conn
	m.mu.Unlock()
	return conn, nil
}

type mcpToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// ---------------------------------------------------------------- stdio MCP

type stdioMCPConn struct {
	name         string
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	pendingMu    sync.Mutex
	pending      map[int64]chan jsonRPCResp
	writeMu      sync.Mutex
	nextID       atomic.Int64
	instructions string
	closed       atomic.Bool
}

type jsonRPCResp struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func startStdioMCP(ctx context.Context, entry SharedConfigEntry) (*stdioMCPConn, error) {
	cmd := exec.Command(entry.Command, entry.Args...)
	sysproc.HideConsole(cmd)
	if len(entry.Env) > 0 {
		env := os.Environ()
		for k, v := range entry.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, err
	}

	c := &stdioMCPConn{
		name:    entry.Name,
		cmd:     cmd,
		stdin:   stdin,
		pending: make(map[int64]chan jsonRPCResp),
	}

	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			var msg struct {
				ID     *int64          `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal([]byte(line), &msg) != nil || msg.ID == nil {
				continue
			}
			c.pendingMu.Lock()
			ch := c.pending[*msg.ID]
			delete(c.pending, *msg.ID)
			c.pendingMu.Unlock()
			if ch != nil {
				ch <- jsonRPCResp{Result: msg.Result, Error: msg.Error}
			}
		}
		c.closed.Store(true)
		c.pendingMu.Lock()
		for id, ch := range c.pending {
			close(ch)
			delete(c.pending, id)
		}
		c.pendingMu.Unlock()
		_ = cmd.Wait()
	}()

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	rawInit, err := c.call(initCtx, "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "geminidesktop-go", "version": "1.0.0"},
	})
	if err != nil {
		c.close()
		return nil, err
	}
	var initRes struct {
		Instructions string `json:"instructions"`
	}
	_ = json.Unmarshal(rawInit, &initRes)
	c.instructions = strings.TrimSpace(initRes.Instructions)
	_ = c.notify("notifications/initialized", map[string]any{})
	return c, nil
}

func (c *stdioMCPConn) alive() bool {
	return c != nil && !c.closed.Load()
}

func (c *stdioMCPConn) close() {
	c.closed.Store(true)
	if c.stdin != nil {
		_ = c.stdin.Close()
	}
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
}

func (c *stdioMCPConn) notify(method string, params any) error {
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.stdin.Write(append(payload, '\n'))
	return err
}

func (c *stdioMCPConn) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if c.closed.Load() {
		return nil, fmt.Errorf("servidor MCP %s encerrado", c.name)
	}
	id := c.nextID.Add(1)
	ch := make(chan jsonRPCResp, 1)
	c.pendingMu.Lock()
	c.pending[id] = ch
	c.pendingMu.Unlock()

	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return nil, err
	}

	c.writeMu.Lock()
	_, wErr := c.stdin.Write(append(payload, '\n'))
	c.writeMu.Unlock()
	if wErr != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, wErr
	}

	select {
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, ctx.Err()
	case resp, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("conexão MCP %s fechada", c.name)
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("MCP %s erro %d: %s", c.name, resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	}
}

func (c *stdioMCPConn) listTools(ctx context.Context) ([]mcpToolDef, error) {
	raw, err := c.call(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var res struct {
		Tools []mcpToolDef `json:"tools"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return res.Tools, nil
}

func (c *stdioMCPConn) callTool(ctx context.Context, name string, args json.RawMessage) (string, error) {
	var parsed any = map[string]any{}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &parsed)
	}
	raw, err := c.call(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": parsed,
	})
	if err != nil {
		return "", err
	}
	return extractMCPToolText(raw)
}

type stdioMCPTool struct {
	serverName string
	conn       *stdioMCPConn
	def        mcpToolDef
}

func (t *stdioMCPTool) Name() string {
	return sanitizeToolSegment("mcp__" + t.serverName + "__" + t.def.Name)
}
func (t *stdioMCPTool) Description() string { return t.def.Description }
func (t *stdioMCPTool) Parameters() map[string]any {
	if t.def.InputSchema != nil {
		return t.def.InputSchema
	}
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (t *stdioMCPTool) ParallelSafe() bool { return false }
func (t *stdioMCPTool) Kind() string       { return "mcp" }
func (t *stdioMCPTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	return t.conn.callTool(ctx, t.def.Name, args)
}

// ---------------------------------------------------------------- HTTP MCP

func (m *NativeManager) listHTTPTools(ctx context.Context, entry SharedConfigEntry) ([]mcpToolDef, string, error) {
	initRaw, sessionID, err := callHTTPMCP(ctx, entry, "", "initialize", map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "geminidesktop-go", "version": "1.0.0"},
	})
	if err != nil {
		return nil, "", err
	}
	var initRes struct {
		Instructions string `json:"instructions"`
	}
	_ = json.Unmarshal(initRaw, &initRes)

	listRaw, _, err := callHTTPMCP(ctx, entry, sessionID, "tools/list", map[string]any{})
	if err != nil {
		return nil, initRes.Instructions, err
	}
	var res struct {
		Tools []mcpToolDef `json:"tools"`
	}
	if err := json.Unmarshal(listRaw, &res); err != nil {
		return nil, initRes.Instructions, err
	}
	return res.Tools, strings.TrimSpace(initRes.Instructions), nil
}

type httpMCPTool struct {
	entry     SharedConfigEntry
	def       mcpToolDef
	mu        sync.Mutex
	sessionID string
}

func (t *httpMCPTool) Name() string {
	return sanitizeToolSegment("mcp__" + t.entry.Name + "__" + t.def.Name)
}
func (t *httpMCPTool) Description() string { return t.def.Description }
func (t *httpMCPTool) Parameters() map[string]any {
	if t.def.InputSchema != nil {
		return t.def.InputSchema
	}
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (t *httpMCPTool) ParallelSafe() bool { return false }
func (t *httpMCPTool) Kind() string       { return "mcp" }
func (t *httpMCPTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var parsed any = map[string]any{}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &parsed)
	}
	t.mu.Lock()
	sess := t.sessionID
	if sess == "" {
		if _, sid, err := callHTTPMCP(ctx, t.entry, "", "initialize", map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]string{"name": "geminidesktop-go", "version": "1.0.0"},
		}); err == nil && sid != "" {
			sess = sid
			t.sessionID = sid
		}
	}
	t.mu.Unlock()

	raw, newSID, err := callHTTPMCP(ctx, t.entry, sess, "tools/call", map[string]any{
		"name":      t.def.Name,
		"arguments": parsed,
	})
	if newSID != "" && newSID != sess {
		t.mu.Lock()
		t.sessionID = newSID
		t.mu.Unlock()
	}
	if err != nil {
		return "", err
	}
	return extractMCPToolText(raw)
}

func callHTTPMCP(ctx context.Context, entry SharedConfigEntry, sessionID, method string, params any) (json.RawMessage, string, error) {
	reqBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, entry.URL, bytes.NewReader(reqBody))
	if err != nil {
		return nil, sessionID, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
	for k, v := range entry.Headers {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{Timeout: 2 * time.Minute}).Do(req)
	if err != nil {
		return nil, sessionID, err
	}
	defer resp.Body.Close()

	if newSID := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); newSID != "" {
		sessionID = newSID
	}
	if resp.StatusCode >= 400 {
		bodySnippet, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, sessionID, fmt.Errorf("MCP HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(bodySnippet)))
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") {
		rpc, err := decodeMCPSSEResponse(resp.Body)
		if err != nil {
			return nil, sessionID, err
		}
		if rpc.Error != nil {
			return nil, sessionID, fmt.Errorf("MCP SSE erro %d: %s", rpc.Error.Code, rpc.Error.Message)
		}
		return rpc.Result, sessionID, nil
	}

	var rpc jsonRPCResp
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rpc); err != nil {
		return nil, sessionID, err
	}
	if rpc.Error != nil {
		return nil, sessionID, fmt.Errorf("MCP HTTP erro %d: %s", rpc.Error.Code, rpc.Error.Message)
	}
	return rpc.Result, sessionID, nil
}

func decodeMCPSSEResponse(r io.Reader) (jsonRPCResp, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var lastErr error
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var rpc jsonRPCResp
		if err := json.Unmarshal([]byte(payload), &rpc); err != nil {
			lastErr = err
			continue
		}
		if rpc.Result != nil || rpc.Error != nil {
			return rpc, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return jsonRPCResp{}, err
	}
	if lastErr != nil {
		return jsonRPCResp{}, lastErr
	}
	return jsonRPCResp{}, fmt.Errorf("stream SSE MCP encerrou sem resposta JSON-RPC")
}

func extractMCPToolText(raw json.RawMessage) (string, error) {
	var res struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return string(raw), nil
	}
	var parts []string
	for _, c := range res.Content {
		if c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	out := strings.Join(parts, "\n")
	if res.IsError {
		if out == "" {
			out = "erro na ferramenta MCP"
		}
		return "", fmt.Errorf("%s", out)
	}
	return out, nil
}

func sanitizeToolSegment(name string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, name)
}
