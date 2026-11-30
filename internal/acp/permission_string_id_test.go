package acp

import (
	"encoding/json"
	"net"
	"testing"
	"time"
)

// Regressão: o agy envia session/request_permission com id STRING. Antes,
// o unmarshal quebrava a mensagem inteira (ID era *int64) e o pedido de
// permissão era descartado — o turno travava até o timeout na UI.
func TestFramer_StringIDPermissionRequestIsDelivered(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	framer := NewFramer(clientConn, clientConn)
	got := make(chan IncomingMessage, 1)
	framer.SetNotificationHandler(func(m IncomingMessage) { got <- m })
	framer.Start()
	defer framer.Close()

	line := `{"jsonrpc":"2.0","id":"req-abc","method":"session/request_permission","params":{"sessionId":"S","options":[{"optionId":"allow_once","name":"Permitir","kind":"allow_once"}],"toolCall":{"toolCallId":"call_1","title":"rodar","kind":"execute"}}}` + "\n"
	if _, err := serverConn.Write([]byte(line)); err != nil {
		t.Fatalf("write: %v", err)
	}

	select {
	case m := <-got:
		if m.Method != "session/request_permission" {
			t.Fatalf("método inesperado: %q", m.Method)
		}
		if m.ID == nil || !m.ID.validID() || !m.ID.isStr || m.ID.str != "req-abc" {
			t.Fatalf("id string não preservado: %+v", m.ID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("permission_request com id string não foi entregue ao handler")
	}
}

func TestJSONRPCID_Unmarshal(t *testing.T) {
	cases := []struct {
		in    string
		isStr bool
		str   string
		num   int64
		valid bool
	}{
		{`"abc"`, true, "abc", 0, true},
		{`42`, false, "", 42, true},
		{`null`, false, "", 0, false},
	}
	for _, c := range cases {
		var id jsonRPCID
		if err := json.Unmarshal([]byte(c.in), &id); err != nil {
			t.Fatalf("unmarshal %s: %v", c.in, err)
		}
		if id.valid != c.valid || id.isStr != c.isStr || id.str != c.str || id.num != c.num {
			t.Fatalf("id %s => %+v, esperado {%v %v %q %d}", c.in, id, c.valid, c.isStr, c.str, c.num)
		}
	}
}

func TestJSONRPCID_StringRoundTrip(t *testing.T) {
	if got := (jsonRPCID{valid: true, isStr: true, str: "x1"}).String(); got != `"x1"` {
		t.Fatalf("string id roundtrip: %s", got)
	}
	if got := (jsonRPCID{valid: true, num: 7}).String(); got != "7" {
		t.Fatalf("num id roundtrip: %s", got)
	}
}
