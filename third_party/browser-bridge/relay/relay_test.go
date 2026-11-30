package relay_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/edsonmsantos/browser-bridge/relay"
	"github.com/gorilla/websocket"
)

type FakeExtension struct {
	ws    *websocket.Conn
	done  chan struct{}
	OnCmd func(id string, cmd string, args any) (any, error)
}

func (fe *FakeExtension) Run() {
	defer close(fe.done)
	for {
		_, msg, err := fe.ws.ReadMessage()
		if err != nil {
			return
		}
		var frame struct {
			Type string `json:"type"`
			ID   string `json:"id"`
			Cmd  string `json:"cmd"`
			Args any    `json:"args"`
		}
		if err := json.Unmarshal(msg, &frame); err != nil {
			continue
		}
		if frame.Type == "ping" {
			_ = fe.ws.WriteJSON(map[string]any{"type": "pong"})
			continue
		}
		if frame.Type == "cmd" && fe.OnCmd != nil {
			data, cmdErr := fe.OnCmd(frame.ID, frame.Cmd, frame.Args)
			resp := map[string]any{
				"type": "result",
				"id":   frame.ID,
			}
			if cmdErr != nil {
				resp["ok"] = false
				resp["error"] = cmdErr.Error()
			} else {
				resp["ok"] = true
				resp["data"] = data
			}
			_ = fe.ws.WriteJSON(resp)
		}
	}
}

func TestRelay_RoundtripAndAuth(t *testing.T) {
	token := "test-secret-token-12345678901234567890"
	port := 19223

	host, err := relay.NewHostBridge(port, token, nil)
	if err != nil {
		t.Fatalf("falha ao criar HostBridge: %v", err)
	}
	defer host.Close()

	// 1. Conexão com token inválido deve fechar com code 4001
	badURL := url.URL{Scheme: "ws", Host: "127.0.0.1:19223", Path: "/extension", RawQuery: "token=wrong-token"}
	badConn, _, err := websocket.DefaultDialer.Dial(badURL.String(), nil)
	if err == nil {
		_, _, readErr := badConn.ReadMessage()
		if readErr == nil {
			t.Fatal("esperava erro de leitura com token inválido")
		}
		closeErr, ok := readErr.(*websocket.CloseError)
		if !ok || closeErr.Code != 4001 {
			t.Fatalf("esperava close code 4001, obteve %v", readErr)
		}
		_ = badConn.Close()
	}

	// 2. Conexão com Origin inválida deve fechar com code 4003
	extURL := url.URL{Scheme: "ws", Host: "127.0.0.1:19223", Path: "/extension", RawQuery: "token=" + token}
	badHeaders := http.Header{"Origin": []string{"https://malicious.site"}}
	badOriginConn, _, err := websocket.DefaultDialer.Dial(extURL.String(), badHeaders)
	if err == nil {
		_, _, readErr := badOriginConn.ReadMessage()
		if readErr == nil {
			t.Fatal("esperava erro de leitura com origin inválida")
		}
		closeErr, ok := readErr.(*websocket.CloseError)
		if !ok || closeErr.Code != 4003 {
			t.Fatalf("esperava close code 4003, obteve %v", readErr)
		}
		_ = badOriginConn.Close()
	}

	// 3. Conexão válida de extensão
	validHeaders := http.Header{"Origin": []string{"chrome-extension://abcdefghijklmnop"}}
	extConn, _, err := websocket.DefaultDialer.Dial(extURL.String(), validHeaders)
	if err != nil {
		t.Fatalf("falha ao conectar extensão válida: %v", err)
	}
	defer extConn.Close()

	fakeExt := &FakeExtension{
		ws:   extConn,
		done: make(chan struct{}),
		OnCmd: func(id, cmd string, args any) (any, error) {
			if cmd == "echo" {
				return map[string]any{"echo": args}, nil
			}
			return map[string]any{"status": "ok"}, nil
		},
	}
	go fakeExt.Run()

	_ = extConn.WriteJSON(map[string]any{
		"type":    "hello",
		"name":    "FakeBrowserBridgeExt",
		"version": "2.0.0",
	})
	time.Sleep(50 * time.Millisecond)

	info := host.Info()
	if info.ExtensionConnected == nil || !*info.ExtensionConnected {
		t.Fatalf("esperava extensionConnected=true, obteve %+v", info)
	}

	// 4. Executa SendCommand a partir do Host
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	res, err := host.SendCommand(ctx, "echo", map[string]any{"hello": "world"}, 2*time.Second)
	if err != nil {
		t.Fatalf("falha no SendCommand: %v", err)
	}
	resMap, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("esperava map[string]any, obteve %T", res)
	}
	echoVal, ok := resMap["echo"].(map[string]any)
	if !ok || echoVal["hello"] != "world" {
		t.Fatalf("retorno inesperado: %+v", resMap)
	}
}

func TestRelay_AgentForwardingAndElection(t *testing.T) {
	token := "test-agent-token-12345678901234567890"
	port := 19224

	primary, err := relay.NewHostBridge(port, token, nil)
	if err != nil {
		t.Fatalf("falha ao criar primary HostBridge: %v", err)
	}
	defer primary.Close()

	// Conecta fake extension no primary
	extURL := url.URL{Scheme: "ws", Host: "127.0.0.1:19224", Path: "/extension", RawQuery: "token=" + token}
	extConn, _, err := websocket.DefaultDialer.Dial(extURL.String(), http.Header{"Origin": []string{"chrome-extension://xyz"}})
	if err != nil {
		t.Fatalf("falha ao conectar extensão no primary: %v", err)
	}
	defer extConn.Close()

	fakeExt := &FakeExtension{
		ws:   extConn,
		done: make(chan struct{}),
		OnCmd: func(id, cmd string, args any) (any, error) {
			return map[string]any{"source": "primary_ext", "cmd": cmd}, nil
		},
	}
	go fakeExt.Run()
	_ = extConn.WriteJSON(map[string]any{"type": "hello", "name": "PrimaryExt", "version": "1.0"})
	time.Sleep(50 * time.Millisecond)

	// Inicia segunda ponte na mesma porta via ElectAndRun: deve detectar porta ocupada e iniciar em modo agente
	eb, err := relay.ElectAndRun(port, token, nil, nil)
	if err != nil {
		t.Fatalf("falha no ElectAndRun: %v", err)
	}
	defer eb.Close()

	time.Sleep(100 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	agentRes, err := eb.SendCommand(ctx, "test_cmd", map[string]any{"foo": "bar"}, 2*time.Second)
	if err != nil {
		t.Fatalf("eb.SendCommand falhou: %v", err)
	}
	resMap, ok := agentRes.(map[string]any)
	if !ok || resMap["source"] != "primary_ext" {
		t.Fatalf("resposta inesperada do agent: %+v", agentRes)
	}
}
