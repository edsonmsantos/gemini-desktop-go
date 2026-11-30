package relay

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// ElectionBridge gerencia a eleição automática entre modo primário (HostBridge) e agente (AgentClientBridge).
type ElectionBridge struct {
	Port                int
	Token               string
	RequireToken        bool
	AllowedExtensionIDs []string
	UpdateBaseURL       string
	httpHandler         http.Handler
	onCommandResult     func(cmd string, args any, data any)

	mu     sync.RWMutex
	active Bridge
	closed bool
}

func ElectAndRun(port int, token string, httpHandler http.Handler, onCommandResult func(cmd string, args any, data any)) (*ElectionBridge, error) {
	return ElectAndRunWithConfig(port, token, httpHandler, onCommandResult, false, nil, "")
}

func ElectAndRunWithConfig(
	port int,
	token string,
	httpHandler http.Handler,
	onCommandResult func(cmd string, args any, data any),
	requireToken bool,
	allowedExtensionIDs []string,
	updateBaseURL string,
) (*ElectionBridge, error) {
	eb := &ElectionBridge{
		Port:                port,
		Token:               token,
		RequireToken:        requireToken,
		AllowedExtensionIDs: allowedExtensionIDs,
		UpdateBaseURL:       updateBaseURL,
		httpHandler:         httpHandler,
		onCommandResult:     onCommandResult,
	}

	// Tenta assumir a porta como primário
	hb, err := NewHostBridge(port, token, httpHandler)
	if err == nil {
		hb.RequireToken = requireToken
		if len(allowedExtensionIDs) > 0 {
			hb.AllowedExtensionIDs = allowedExtensionIDs
		}
		hb.UpdateBaseURL = updateBaseURL
		hb.OnCommandResult = onCommandResult
		eb.active = hb
		return eb, nil
	}

	// Porta ocupada: inicia como agente
	ab, err := NewAgentClientBridge(port, token, eb.tryPromoteToPrimary)
	if err != nil {
		return nil, err
	}
	eb.active = ab
	return eb, nil
}

func (eb *ElectionBridge) tryPromoteToPrimary() {
	eb.mu.Lock()
	if eb.closed {
		eb.mu.Unlock()
		return
	}
	// Tenta subir HostBridge
	hb, err := NewHostBridge(eb.Port, eb.Token, eb.httpHandler)
	if err == nil {
		hb.RequireToken = eb.RequireToken
		if len(eb.AllowedExtensionIDs) > 0 {
			hb.AllowedExtensionIDs = eb.AllowedExtensionIDs
		}
		hb.UpdateBaseURL = eb.UpdateBaseURL
		hb.OnCommandResult = eb.onCommandResult
		old := eb.active
		eb.active = hb
		eb.mu.Unlock()
		if old != nil {
			_ = old.Close()
		}
		return
	}
	eb.mu.Unlock()

	// Se falhou tentar subir primário, agenda nova tentativa em 5 segundos
	go func() {
		time.Sleep(5 * time.Second)
		eb.tryPromoteToPrimary()
	}()
}

func (eb *ElectionBridge) SendCommand(ctx context.Context, cmd string, args any, timeout time.Duration) (any, error) {
	eb.mu.RLock()
	active := eb.active
	eb.mu.RUnlock()
	if active == nil {
		return nil, &BridgeError{Code: "NO_BRIDGE", Message: "Nenhuma ponte ativa."}
	}
	return active.SendCommand(ctx, cmd, args, timeout)
}

func (eb *ElectionBridge) Info() BridgeInfo {
	eb.mu.RLock()
	defer eb.mu.RUnlock()
	if eb.active == nil {
		return BridgeInfo{Mode: "unknown", Port: eb.Port}
	}
	return eb.active.Info()
}

func (eb *ElectionBridge) Close() error {
	eb.mu.Lock()
	if eb.closed {
		eb.mu.Unlock()
		return nil
	}
	eb.closed = true
	active := eb.active
	eb.active = nil
	eb.mu.Unlock()

	if active != nil {
		return active.Close()
	}
	return nil
}
