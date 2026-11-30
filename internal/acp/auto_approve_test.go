package acp

import (
	"encoding/json"
	"net"
	"testing"
	"time"
)

// Com autoApprove ligado, handlePermissionRequest deve responder a permissão
// (enviar a resposta JSON-RPC ao agente) e NÃO emitir evento para a UI.
func TestClient_AutoApprovePermission(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	framer := NewFramer(clientConn, clientConn)
	events := make(chan Event, 10)
	framer.SetNotificationHandler(func(m IncomingMessage) {})
	framer.Start()
	defer framer.Close()

	c := &Client{
		framer:        framer,
		pendingPerms:  make(map[string]pendingPermission),
		sessionChans:  make(map[string]chan<- Event),
		sessionQueues: make(map[string]*sessionQueue),
		errorEmitted:  make(map[string]bool),
	}
	c.activePromptCh = events
	c.SetAutoApprovePermissions(true)

	// Lê a resposta que o client enviar ao "agente".
	respCh := make(chan map[string]any, 1)
	go func() {
		buf := make([]byte, 4096)
		n, err := serverConn.Read(buf)
		if err != nil {
			close(respCh)
			return
		}
		var resp map[string]any
		_ = json.Unmarshal(buf[:n], &resp)
		respCh <- resp
	}()

	id := jsonRPCID{valid: true, isStr: true, str: "req-1"}
	params := json.RawMessage(`{"sessionId":"S","options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}],"toolCall":{"toolCallId":"call_9","title":"browser_list_tabs","kind":"execute"}}`)
	c.handlePermissionRequest(IncomingMessage{ID: &id, Method: "session/request_permission", Params: params})

	select {
	case resp := <-respCh:
		if resp == nil {
			t.Fatal("nenhuma resposta enviada ao agente")
		}
		if resp["id"] != "req-1" {
			t.Fatalf("id inesperado: %v", resp["id"])
		}
		res, _ := resp["result"].(map[string]any)
		outcome, _ := res["outcome"].(map[string]any)
		if outcome == nil || outcome["outcome"] != "selected" {
			t.Fatalf("esperava outcome.selected, obteve %+v", resp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout aguardando resposta automática")
	}

	// Não deve ter emitido permission_request para a UI.
	select {
	case ev := <-events:
		if ev.Type == "permission_request" {
			t.Fatalf("não deveria emitir permission_request em acesso total")
		}
	case <-time.After(150 * time.Millisecond):
		// ok: nada emitido
	}
}
