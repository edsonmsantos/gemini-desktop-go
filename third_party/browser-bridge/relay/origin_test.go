package relay_test

import (
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/edsonmsantos/browser-bridge/crxsign"
	"github.com/edsonmsantos/browser-bridge/relay"
	"github.com/gorilla/websocket"
)

func dialWS(t *testing.T, wsURL string, origin string) (*websocket.Conn, error) {
	t.Helper()
	header := http.Header{}
	if origin != "" {
		header.Set("Origin", origin)
	}
	dialer := websocket.Dialer{
		HandshakeTimeout: 2 * time.Second,
	}
	conn, resp, err := dialer.Dial(wsURL, header)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	return conn, err
}

func expectWSClosed(t *testing.T, conn *websocket.Conn, expectedCode int) {
	t.Helper()
	if conn == nil {
		return
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, _, err := conn.ReadMessage()
	if err == nil {
		t.Fatalf("esperava fechamento do WebSocket, mas leu mensagem com sucesso")
	}
	closeErr, ok := err.(*websocket.CloseError)
	if !ok {
		t.Fatalf("esperava *websocket.CloseError, obteve %T: %v", err, err)
	}
	if expectedCode > 0 && closeErr.Code != expectedCode {
		t.Fatalf("esperava close code %d, obteve %d (%s)", expectedCode, closeErr.Code, closeErr.Text)
	}
}

func TestRelay_Extension_OriginAndTokenMatrix(t *testing.T) {
	port := 19230
	token := "valid-secret-token"
	hb, err := relay.NewHostBridge(port, token, nil)
	if err != nil {
		t.Fatalf("falha ao criar HostBridge: %v", err)
	}
	defer hb.Close()

	fixedID := crxsign.ExtensionID()
	fixedOrigin := "chrome-extension://" + fixedID

	// 1. Origin fixo, SEM token -> deve conectar com sucesso
	u1 := url.URL{Scheme: "ws", Host: "127.0.0.1:19230", Path: "/extension"}
	conn1, err := dialWS(t, u1.String(), fixedOrigin)
	if err != nil {
		t.Fatalf("esperava conexão bem-sucedida com origin fixo e sem token: %v", err)
	}
	conn1.Close()

	// 2. Origin fixo, COM token válido -> deve conectar com sucesso
	u2 := url.URL{Scheme: "ws", Host: "127.0.0.1:19230", Path: "/extension", RawQuery: "token=" + token}
	conn2, err := dialWS(t, u2.String(), fixedOrigin)
	if err != nil {
		t.Fatalf("esperava conexão com origin fixo e token válido: %v", err)
	}
	conn2.Close()

	// 3. Origin diferente, COM token válido -> deve aceitar (compatibilidade de transição)
	u3 := url.URL{Scheme: "ws", Host: "127.0.0.1:19230", Path: "/extension", RawQuery: "token=" + token}
	conn3, err := dialWS(t, u3.String(), "chrome-extension://otherid123456789012345678901234")
	if err != nil {
		t.Fatalf("esperava conexão de transição com token válido e origin diferente: %v", err)
	}
	conn3.Close()

	// 4. Origin diferente, SEM token -> deve rejeitar
	u4 := url.URL{Scheme: "ws", Host: "127.0.0.1:19230", Path: "/extension"}
	conn4, err := dialWS(t, u4.String(), "chrome-extension://otherid123456789012345678901234")
	if err == nil {
		expectWSClosed(t, conn4, 4001)
	}

	// 5. Origin de página web http/https, sem token -> deve rejeitar com 4003
	u5 := url.URL{Scheme: "ws", Host: "127.0.0.1:19230", Path: "/extension"}
	conn5, err := dialWS(t, u5.String(), "https://malicious-web-page.com")
	if err == nil {
		expectWSClosed(t, conn5, 4003)
	}

	// 6. Sem origin e sem token -> deve rejeitar com 4001
	u6 := url.URL{Scheme: "ws", Host: "127.0.0.1:19230", Path: "/extension"}
	conn6, err := dialWS(t, u6.String(), "")
	if err == nil {
		expectWSClosed(t, conn6, 4001)
	}
}

func TestRelay_Agent_OriginAndTokenMatrix(t *testing.T) {
	port := 19231
	token := "valid-agent-token"
	hb, err := relay.NewHostBridge(port, token, nil)
	if err != nil {
		t.Fatalf("falha ao criar HostBridge: %v", err)
	}
	defer hb.Close()

	// 1. Sem Origin, sem token (RequireToken=false default) -> deve conectar
	u1 := url.URL{Scheme: "ws", Host: "127.0.0.1:19231", Path: "/agent"}
	conn1, err := dialWS(t, u1.String(), "")
	if err != nil {
		t.Fatalf("esperava conexão do agente sem origin e sem token: %v", err)
	}
	conn1.Close()

	// 2. Sem Origin, com token válido -> deve conectar
	u2 := url.URL{Scheme: "ws", Host: "127.0.0.1:19231", Path: "/agent", RawQuery: "token=" + token}
	conn2, err := dialWS(t, u2.String(), "")
	if err != nil {
		t.Fatalf("esperava conexão do agente com token válido: %v", err)
	}
	conn2.Close()

	// 3. COM Origin (página web), sem token -> deve ser bloqueada (proteção anti-página)
	u3 := url.URL{Scheme: "ws", Host: "127.0.0.1:19231", Path: "/agent"}
	conn3, err := dialWS(t, u3.String(), "https://evil-site.com")
	if err == nil {
		expectWSClosed(t, conn3, 4001)
	}

	// 4. COM Origin, com token válido -> aceita
	u4 := url.URL{Scheme: "ws", Host: "127.0.0.1:19231", Path: "/agent", RawQuery: "token=" + token}
	conn4, err := dialWS(t, u4.String(), "https://authorized-client.com")
	if err != nil {
		t.Fatalf("esperava conexão com origin e token válido: %v", err)
	}
	conn4.Close()

	// 5. Teste com RequireToken=true
	hb.RequireToken = true
	u5 := url.URL{Scheme: "ws", Host: "127.0.0.1:19231", Path: "/agent"}
	conn5, err := dialWS(t, u5.String(), "")
	if err == nil {
		expectWSClosed(t, conn5, 4001)
	}
}

func TestRelay_UpdateEndpoints(t *testing.T) {
	port := 19232
	token := "valid-token"
	hb, err := relay.NewHostBridge(port, token, nil)
	if err != nil {
		t.Fatalf("falha ao criar HostBridge: %v", err)
	}
	defer hb.Close()

	client := &http.Client{Timeout: 3 * time.Second}

	// 1. GET /update -> update_manifest.xml público sem token
	resp, err := client.Get("http://127.0.0.1:19232/update")
	if err != nil {
		t.Fatalf("falha ao requisitar /update: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /update status = %d, esperado 200", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	xmlStr := string(body)
	if !containsString(xmlStr, crxsign.ExtensionID()) {
		t.Fatalf("manifest XML não contém o extension ID: %s", xmlStr)
	}
	if !containsString(xmlStr, "http://127.0.0.1:19232/update/ext.crx") {
		t.Fatalf("codebase no XML não aponta para o endpoint correto: %s", xmlStr)
	}

	// 2. GET /update/ext.crx -> bytes do CRX3 válidos e assinados
	respCRX, err := client.Get("http://127.0.0.1:19232/update/ext.crx")
	if err != nil {
		t.Fatalf("falha ao requisitar /update/ext.crx: %v", err)
	}
	defer respCRX.Body.Close()
	if respCRX.StatusCode != http.StatusOK {
		t.Fatalf("GET /update/ext.crx status = %d, esperado 200", respCRX.StatusCode)
	}
	crxData, _ := io.ReadAll(respCRX.Body)
	if len(crxData) < 16 {
		t.Fatalf("CRX baixado muito pequeno: %d bytes", len(crxData))
	}
	pub, err := crxsign.DefaultPublicKey()
	if err != nil {
		t.Fatalf("erro ao obter pubKey: %v", err)
	}
	if err := crxsign.VerifyCRX(crxData, pub); err != nil {
		t.Fatalf("VerifyCRX no arquivo baixado falhou: %v", err)
	}
}

func containsString(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) == 0 || (len(s) > 0 && len(substr) > 0 && indexOf(s, substr) >= 0))
}

func indexOf(s, substr string) int {
	for i := 0; i+len(substr) <= len(s); i++ {
		if s[i:i+len(substr)] == substr {
			return i
		}
	}
	return -1
}
