package relay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/edsonmsantos/browser-bridge/crxsign"
	"github.com/gorilla/websocket"
)

type pendingResult struct {
	ok    bool
	data  any
	error string
}

type extConn struct {
	ws      *websocket.Conn
	name    string
	version string
	alive   bool
	mu      sync.Mutex
}

func (c *extConn) writeJSON(v any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ws.WriteJSON(v)
}

type agentConn struct {
	ws    *websocket.Conn
	alive bool
	mu    sync.Mutex
}

func (c *agentConn) writeJSON(v any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ws.WriteJSON(v)
}

// ExtensionFS define o sistema de arquivos global contendo a extensão para compilação CRX.
var ExtensionFS fs.FS

// HostBridge gerencia o servidor WS + HTTP primário.
type HostBridge struct {
	Port                int
	Token               string
	RequireToken        bool
	AllowedExtensionIDs []string
	UpdateBaseURL       string
	CRXBytes            []byte
	ExtensionFS         fs.FS
	GetCRXBytes         func() ([]byte, error)
	server              *http.Server
	listener            net.Listener
	upgrader            websocket.Upgrader
	extConns            map[*websocket.Conn]*extConn
	agentConns          map[*websocket.Conn]*agentConn
	pending             map[string]chan pendingResult
	mu                  sync.RWMutex
	closed              bool
	closeChan           chan struct{}
	heartbeatTicker     *time.Ticker
	OnCommandResult     func(cmd string, args any, data any)
	httpHandler         http.Handler
}

func NewHostBridge(port int, token string, httpHandler http.Handler) (*HostBridge, error) {
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}

	hb := &HostBridge{
		Port:                port,
		Token:               token,
		RequireToken:        false,
		AllowedExtensionIDs: []string{crxsign.ExtensionID()},
		listener:            ln,
		extConns:            make(map[*websocket.Conn]*extConn),
		agentConns:          make(map[*websocket.Conn]*agentConn),
		pending:             make(map[string]chan pendingResult),
		closeChan:           make(chan struct{}),
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool {
				return true
			},
			ReadBufferSize:  64 * 1024,
			WriteBufferSize: 64 * 1024,
		},
		httpHandler: httpHandler,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/extension", hb.handleExtensionWS)
	mux.HandleFunc("/agent", hb.handleAgentWS)
	mux.HandleFunc("/update", hb.handleUpdateManifest)
	mux.HandleFunc("/update/ext.crx", hb.handleUpdateCRX)

	if httpHandler != nil {
		mux.Handle("/", httpHandler)
	}

	hb.server = &http.Server{
		Handler: mux,
	}

	hb.heartbeatTicker = time.NewTicker(25 * time.Second)
	go hb.heartbeatLoop()
	go func() {
		_ = hb.server.Serve(ln)
	}()

	return hb, nil
}

func (hb *HostBridge) SetHTTPHandler(h http.Handler) {
	hb.mu.Lock()
	defer hb.mu.Unlock()
	hb.httpHandler = h
}

func (hb *HostBridge) isOriginAllowed(origin string) bool {
	if !strings.HasPrefix(origin, "chrome-extension://") {
		return false
	}
	id := strings.TrimPrefix(origin, "chrome-extension://")
	id = strings.TrimRight(id, "/")
	hb.mu.RLock()
	defer hb.mu.RUnlock()
	for _, allowed := range hb.AllowedExtensionIDs {
		if id == allowed {
			return true
		}
	}
	return false
}

func (hb *HostBridge) handleExtensionWS(w http.ResponseWriter, r *http.Request) {
	conn, err := hb.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(64 * 1024 * 1024)

	token := r.URL.Query().Get("token")
	origin := r.Header.Get("Origin")

	// 1. Rejeita imediatamente páginas web que tentem se conectar ao endpoint de extensão
	if origin != "" && !strings.HasPrefix(origin, "chrome-extension://") {
		log.Printf("[ponte] /extension recusada (origem não é extensão): %s", origin)
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4003, "origem não permitida"), time.Now().Add(time.Second))
		_ = conn.Close()
		return
	}

	validToken := (token != "" && token == hb.Token)
	originAllowed := hb.isOriginAllowed(origin)

	// 2. Aceita se Origin for da allowlist (sem token) OU se o token for válido (compatibilidade)
	if !originAllowed && !validToken {
		log.Printf("[ponte] /extension recusada origin=%s (sem token válido)", origin)
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4001, "token inválido"), time.Now().Add(time.Second))
		_ = conn.Close()
		return
	}

	auth := "token"
	if originAllowed {
		auth = "origin-pin"
	}
	log.Printf("[ponte] /extension aceita origin=%s auth=%s", origin, auth)

	ext := &extConn{
		ws:      conn,
		name:    "desconhecido",
		version: "?",
		alive:   true,
	}

	hb.mu.Lock()
	hb.extConns[conn] = ext
	hb.mu.Unlock()

	conn.SetPongHandler(func(appData string) error {
		hb.mu.Lock()
		ext.alive = true
		hb.mu.Unlock()
		return nil
	})

	defer func() {
		hb.mu.Lock()
		delete(hb.extConns, conn)
		for id, ch := range hb.pending {
			delete(hb.pending, id)
			select {
			case ch <- pendingResult{
				ok:    false,
				error: "A extensão desconectou durante o comando.",
			}:
			default:
			}
		}
		hb.mu.Unlock()
		_ = conn.Close()
	}()

	for {
		_, msgBytes, err := conn.ReadMessage()
		if err != nil {
			break
		}
		var msg map[string]any
		if err := json.Unmarshal(msgBytes, &msg); err != nil {
			continue
		}
		msgType, _ := msg["type"].(string)
		switch msgType {
		case "ping":
			_ = ext.writeJSON(map[string]any{"type": "pong"})
		case "pong":
			hb.mu.Lock()
			ext.alive = true
			hb.mu.Unlock()
		case "hello":
			hb.mu.Lock()
			if name, ok := msg["name"].(string); ok && name != "" {
				ext.name = name
			}
			if ver, ok := msg["version"].(string); ok && ver != "" {
				ext.version = ver
			}
			hb.mu.Unlock()
			log.Printf("[ponte] extensão identificada: %s v%s", ext.name, ext.version)
		case "result":
			id, _ := msg["id"].(string)
			if id == "" {
				continue
			}
			hb.mu.Lock()
			ch, exists := hb.pending[id]
			if exists {
				delete(hb.pending, id)
			}
			hb.mu.Unlock()
			if exists {
				ok, _ := msg["ok"].(bool)
				var errMsg string
				if !ok {
					if e, hasErr := msg["error"].(string); hasErr {
						errMsg = e
					} else {
						errMsg = "erro desconhecido na extensão"
					}
				}
				ch <- pendingResult{
					ok:    ok,
					data:  msg["data"],
					error: errMsg,
				}
			}
		}
	}
}

func (hb *HostBridge) handleAgentWS(w http.ResponseWriter, r *http.Request) {
	conn, err := hb.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(64 * 1024 * 1024)

	token := r.URL.Query().Get("token")
	origin := r.Header.Get("Origin")

	validToken := (token != "" && token == hb.Token)

	if origin != "" {
		if !validToken {
			log.Printf("[ponte] /agent recusada (com Origin e sem token): %s", origin)
			_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4001, "token inválido"), time.Now().Add(time.Second))
			_ = conn.Close()
			return
		}
	} else {
		if hb.RequireToken && !validToken {
			log.Printf("[ponte] /agent recusada (RequireToken e sem token)")
			_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4001, "token inválido"), time.Now().Add(time.Second))
			_ = conn.Close()
			return
		}
	}

	log.Printf("[ponte] agente conectado (origin=%q)", origin)

	agent := &agentConn{
		ws:    conn,
		alive: true,
	}

	hb.mu.Lock()
	hb.agentConns[conn] = agent
	hb.mu.Unlock()

	conn.SetPongHandler(func(appData string) error {
		hb.mu.Lock()
		agent.alive = true
		hb.mu.Unlock()
		return nil
	})

	defer func() {
		hb.mu.Lock()
		delete(hb.agentConns, conn)
		hb.mu.Unlock()
		_ = conn.Close()
	}()

	for {
		_, msgBytes, err := conn.ReadMessage()
		if err != nil {
			break
		}
		var msg map[string]any
		if err := json.Unmarshal(msgBytes, &msg); err != nil {
			continue
		}
		msgType, _ := msg["type"].(string)
		switch msgType {
		case "ping":
			_ = agent.writeJSON(map[string]any{"type": "pong"})
		case "pong":
			hb.mu.Lock()
			agent.alive = true
			hb.mu.Unlock()
		case "cmd":
			id, _ := msg["id"].(string)
			cmd, _ := msg["cmd"].(string)
			args := msg["args"]
			if id == "" || cmd == "" {
				continue
			}
			go func(reqID, command string, arguments any) {
				ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				defer cancel()
				resData, sendErr := hb.SendCommand(ctx, command, arguments, 60*time.Second)
				resp := map[string]any{
					"type": "result",
					"id":   reqID,
				}
				if sendErr != nil {
					resp["ok"] = false
					resp["error"] = sendErr.Error()
				} else {
					resp["ok"] = true
					resp["data"] = resData
				}
				_ = agent.writeJSON(resp)
			}(id, cmd, args)
		}
	}
}

func (hb *HostBridge) pickExtension() *extConn {
	hb.mu.RLock()
	defer hb.mu.RUnlock()
	for _, ext := range hb.extConns {
		return ext
	}
	return nil
}

func (hb *HostBridge) SendCommand(ctx context.Context, cmd string, args any, timeout time.Duration) (any, error) {
	ext := hb.pickExtension()
	if ext == nil {
		return nil, &BridgeError{
			Code: "NO_BROWSER",
			Message: "Nenhuma extensão do navegador está conectada ao daemon. " +
				"Abra o Brave e verifique: 1) a extensão Browser Bridge está carregada e ativa; " +
				"2) o token nas opções da extensão confere com o do daemon; " +
				"3) não há erro na página brave://extensions.",
		}
	}

	b := make([]byte, 16)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)

	resChan := make(chan pendingResult, 1)
	hb.mu.Lock()
	hb.pending[id] = resChan
	hb.mu.Unlock()

	reqFrame := map[string]any{
		"type": "cmd",
		"id":   id,
		"cmd":  cmd,
		"args": args,
	}

	if err := ext.writeJSON(reqFrame); err != nil {
		hb.mu.Lock()
		delete(hb.pending, id)
		hb.mu.Unlock()
		return nil, &BridgeError{Code: "NO_BROWSER", Message: "A extensão desconectou durante o envio."}
	}

	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		hb.mu.Lock()
		delete(hb.pending, id)
		hb.mu.Unlock()
		return nil, ctx.Err()
	case <-timer.C:
		hb.mu.Lock()
		delete(hb.pending, id)
		hb.mu.Unlock()
		return nil, &BridgeError{
			Code:    "TIMEOUT",
			Message: fmt.Sprintf("Comando %q expirou após %ds.", cmd, int(timeout.Seconds())),
		}
	case res := <-resChan:
		if !res.ok {
			return nil, &BridgeError{Code: "CMD_FAILED", Message: res.error}
		}
		if hb.OnCommandResult != nil {
			hb.OnCommandResult(cmd, args, res.data)
		}
		return res.data, nil
	}
}

func (hb *HostBridge) heartbeatLoop() {
	for {
		select {
		case <-hb.closeChan:
			return
		case <-hb.heartbeatTicker.C:
			hb.sweep()
		}
	}
}

func (hb *HostBridge) sweep() {
	hb.mu.Lock()
	defer hb.mu.Unlock()

	for ws, ext := range hb.extConns {
		if !ext.alive {
			_ = ws.Close()
			delete(hb.extConns, ws)
			continue
		}
		ext.alive = false
		_ = ext.ws.WriteControl(websocket.PingMessage, []byte{}, time.Now().Add(5*time.Second))
	}

	for ws, agent := range hb.agentConns {
		if !agent.alive {
			_ = ws.Close()
			delete(hb.agentConns, ws)
			continue
		}
		agent.alive = false
		_ = agent.ws.WriteControl(websocket.PingMessage, []byte{}, time.Now().Add(5*time.Second))
	}
}

func (hb *HostBridge) Info() BridgeInfo {
	hb.mu.RLock()
	defer hb.mu.RUnlock()

	connected := len(hb.extConns) > 0
	exts := make([]ExtensionInfo, 0, len(hb.extConns))
	for _, e := range hb.extConns {
		exts = append(exts, ExtensionInfo{
			Name:    e.name,
			Version: e.version,
		})
	}

	return BridgeInfo{
		Mode:               "primary",
		Port:               hb.Port,
		ExtensionConnected: &connected,
		Extensions:         exts,
	}
}

func (hb *HostBridge) Close() error {
	hb.mu.Lock()
	if hb.closed {
		hb.mu.Unlock()
		return nil
	}
	hb.closed = true
	close(hb.closeChan)
	hb.heartbeatTicker.Stop()

	for id, ch := range hb.pending {
		delete(hb.pending, id)
		select {
		case ch <- pendingResult{ok: false, error: "daemon encerrando"}:
		default:
		}
	}

	for ws := range hb.extConns {
		_ = ws.Close()
	}
	for ws := range hb.agentConns {
		_ = ws.Close()
	}
	hb.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = hb.server.Shutdown(ctx)
	_ = hb.listener.Close()
	return nil
}

// manifestVersion lê o campo "version" do manifest da extensão (instância ou
// FS global), tentando os layouts de embed ("extension/manifest.json") e de
// DirFS ("manifest.json"). Fallback "0.0.0" se o FS não estiver setado.
func manifestVersion(fsys fs.FS) string {
	if fsys == nil {
		return "0.0.0"
	}
	for _, path := range []string{"extension/manifest.json", "manifest.json"} {
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			continue
		}
		var m struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(data, &m) == nil && m.Version != "" {
			return m.Version
		}
	}
	return "0.0.0"
}

func (hb *HostBridge) handleUpdateManifest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "método não permitido", http.StatusMethodNotAllowed)
		return
	}
	baseURL := hb.UpdateBaseURL
	if baseURL == "" {
		baseURL = fmt.Sprintf("http://127.0.0.1:%d/update", hb.Port)
	}
	fsys := hb.ExtensionFS
	if fsys == nil {
		fsys = ExtensionFS
	}
	xml := crxsign.GenerateUpdateXML(crxsign.ExtensionID(), baseURL, manifestVersion(fsys))
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(xml))
}

func (hb *HostBridge) handleUpdateCRX(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "método não permitido", http.StatusMethodNotAllowed)
		return
	}
	data, err := hb.getOrBuildCRX()
	if err != nil {
		http.Error(w, fmt.Sprintf("falha ao carregar extensão: %v", err), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-chrome-extension")
	w.Header().Set("Content-Disposition", `attachment; filename="ext.crx"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (hb *HostBridge) getOrBuildCRX() ([]byte, error) {
	hb.mu.RLock()
	if len(hb.CRXBytes) > 0 {
		b := hb.CRXBytes
		hb.mu.RUnlock()
		return b, nil
	}
	getter := hb.GetCRXBytes
	hb.mu.RUnlock()

	if getter != nil {
		data, err := getter()
		if err == nil && len(data) > 0 {
			hb.mu.Lock()
			hb.CRXBytes = data
			hb.mu.Unlock()
			return data, nil
		}
	}

	data, err := hb.buildCRX()
	if err != nil {
		return nil, err
	}
	hb.mu.Lock()
	hb.CRXBytes = data
	hb.mu.Unlock()
	return data, nil
}

func (hb *HostBridge) buildCRX() ([]byte, error) {
	priv, err := crxsign.DefaultPrivateKey()
	if err != nil {
		return nil, err
	}
	files := make(map[string][]byte)

	sourceFS := hb.ExtensionFS
	if sourceFS == nil {
		sourceFS = ExtensionFS
	}
	if sourceFS != nil {
		err := fs.WalkDir(sourceFS, ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			relPath := path
			if strings.HasPrefix(relPath, "extension/") {
				relPath = strings.TrimPrefix(relPath, "extension/")
			} else if relPath == "extension" || relPath == "." {
				return nil
			}
			data, readErr := fs.ReadFile(sourceFS, path)
			if readErr != nil {
				return readErr
			}
			files[relPath] = data
			return nil
		})
		if err == nil && len(files) > 0 {
			return crxsign.PackCRX(files, priv)
		}
	}

	// Fallback para pasta extension no disco (procura no cwd ou níveis superiores)
	extDirs := []string{"extension", "../extension", "../../extension"}
	for _, extDir := range extDirs {
		if fi, err := os.Stat(extDir); err == nil && fi.IsDir() {
			err := filepath.Walk(extDir, func(path string, info os.FileInfo, err error) error {
				if err != nil || info.IsDir() {
					return err
				}
				rel, relErr := filepath.Rel(extDir, path)
				if relErr != nil {
					return relErr
				}
				data, readErr := os.ReadFile(path)
				if readErr != nil {
					return readErr
				}
				files[filepath.ToSlash(rel)] = data
				return nil
			})
			if err == nil && len(files) > 0 {
				return crxsign.PackCRX(files, priv)
			}
		}
	}

	return nil, errors.New("nenhum arquivo de extensão encontrado para empacotar CRX")
}
