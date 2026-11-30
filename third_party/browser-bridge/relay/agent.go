package relay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// AgentClientBridge gerencia o modo agente quando outro processo já é o primário na porta.
type AgentClientBridge struct {
	Port           int
	Token          string
	onPrimaryRetry func()
	ws             *websocket.Conn
	mu             sync.RWMutex
	pending        map[string]chan pendingResult
	closed         bool
	closeChan      chan struct{}
	failures       int
}

func NewAgentClientBridge(port int, token string, onPrimaryRetry func()) (*AgentClientBridge, error) {
	ab := &AgentClientBridge{
		Port:           port,
		Token:          token,
		onPrimaryRetry: onPrimaryRetry,
		pending:        make(map[string]chan pendingResult),
		closeChan:      make(chan struct{}),
	}

	// Primeira tentativa de conexão rápida
	_ = ab.tryConnect()
	go ab.reconnectLoop()

	return ab, nil
}

func (ab *AgentClientBridge) tryConnect() bool {
	ab.mu.Lock()
	if ab.closed || (ab.ws != nil) {
		ab.mu.Unlock()
		return true
	}
	ab.mu.Unlock()

	u := url.URL{
		Scheme:   "ws",
		Host:     fmt.Sprintf("127.0.0.1:%d", ab.Port),
		Path:     "/agent",
		RawQuery: url.Values{"token": []string{ab.Token}}.Encode(),
	}

	dialer := websocket.Dialer{
		HandshakeTimeout: 3 * time.Second,
	}

	conn, _, err := dialer.Dial(u.String(), nil)
	if err != nil {
		ab.mu.Lock()
		ab.failures++
		ab.mu.Unlock()
		return false
	}
	conn.SetReadLimit(64 * 1024 * 1024)

	ab.mu.Lock()
	ab.ws = conn
	ab.failures = 0
	ab.mu.Unlock()

	go ab.readLoop(conn)
	return true
}

func (ab *AgentClientBridge) readLoop(conn *websocket.Conn) {
	defer func() {
		ab.mu.Lock()
		if ab.ws == conn {
			ab.ws = nil
		}
		for id, ch := range ab.pending {
			delete(ab.pending, id)
			select {
			case ch <- pendingResult{ok: false, error: "Conexão com o daemon primário foi perdida."}:
			default:
			}
		}
		ab.mu.Unlock()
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
			ab.mu.Lock()
			if ab.ws != nil {
				_ = ab.ws.WriteJSON(map[string]any{"type": "pong"})
			}
			ab.mu.Unlock()
		case "result":
			id, _ := msg["id"].(string)
			if id == "" {
				continue
			}
			ab.mu.Lock()
			ch, exists := ab.pending[id]
			if exists {
				delete(ab.pending, id)
			}
			ab.mu.Unlock()

			if exists {
				ok, _ := msg["ok"].(bool)
				var errMsg string
				if !ok {
					if e, hasErr := msg["error"].(string); hasErr {
						errMsg = e
					} else {
						errMsg = "erro desconhecido no daemon primário"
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

func (ab *AgentClientBridge) reconnectLoop() {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ab.closeChan:
			return
		case <-ticker.C:
			ab.mu.RLock()
			isConnected := ab.ws != nil
			fails := ab.failures
			ab.mu.RUnlock()

			if isConnected {
				continue
			}

			if fails >= 5 {
				if ab.onPrimaryRetry != nil {
					ab.onPrimaryRetry()
					return
				}
			}

			ab.tryConnect()
		}
	}
}

func (ab *AgentClientBridge) SendCommand(ctx context.Context, cmd string, args any, timeout time.Duration) (any, error) {
	ab.mu.RLock()
	ws := ab.ws
	ab.mu.RUnlock()

	if ws == nil {
		return nil, &BridgeError{
			Code: "NO_DAEMON",
			Message: "Este processo está em modo agente e o daemon primário não está acessível. " +
				"Feche e reabra o cliente de IA para reconectar.",
		}
	}

	b := make([]byte, 16)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)

	resChan := make(chan pendingResult, 1)
	ab.mu.Lock()
	ab.pending[id] = resChan
	ab.mu.Unlock()

	reqFrame := map[string]any{
		"type": "cmd",
		"id":   id,
		"cmd":  cmd,
		"args": args,
	}

	ab.mu.Lock()
	err := ws.WriteJSON(reqFrame)
	ab.mu.Unlock()

	if err != nil {
		ab.mu.Lock()
		delete(ab.pending, id)
		ab.mu.Unlock()
		return nil, &BridgeError{Code: "NO_DAEMON", Message: "Falha ao enviar comando para o daemon primário."}
	}

	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		ab.mu.Lock()
		delete(ab.pending, id)
		ab.mu.Unlock()
		return nil, ctx.Err()
	case <-timer.C:
		ab.mu.Lock()
		delete(ab.pending, id)
		ab.mu.Unlock()
		return nil, &BridgeError{
			Code:    "TIMEOUT",
			Message: fmt.Sprintf("Comando %q expirou após %ds.", cmd, int(timeout.Seconds())),
		}
	case res := <-resChan:
		if !res.ok {
			return nil, &BridgeError{Code: "CMD_FAILED", Message: res.error}
		}
		return res.data, nil
	}
}

func (ab *AgentClientBridge) Info() BridgeInfo {
	ab.mu.RLock()
	defer ab.mu.RUnlock()

	return BridgeInfo{
		Mode:               "agente",
		Port:               ab.Port,
		ExtensionConnected: nil,
		Extensions:         nil,
	}
}

func (ab *AgentClientBridge) Close() error {
	ab.mu.Lock()
	if ab.closed {
		ab.mu.Unlock()
		return nil
	}
	ab.closed = true
	close(ab.closeChan)

	for id, ch := range ab.pending {
		delete(ab.pending, id)
		select {
		case ch <- pendingResult{ok: false, error: "daemon encerrando"}:
		default:
		}
	}

	if ab.ws != nil {
		_ = ab.ws.Close()
		ab.ws = nil
	}
	ab.mu.Unlock()
	return nil
}
