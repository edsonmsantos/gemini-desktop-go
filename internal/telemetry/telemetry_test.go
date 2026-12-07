package telemetry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestSanitize_RemoveDadosSensiveis(t *testing.T) {
	cases := []struct {
		in       string
		mustNot  []string
		mustHave []string
	}{
		{
			in:       "erro ao abrir /home/edson/Documentos/x.go",
			mustNot:  []string{"edson", "Documentos", "x.go"},
			mustHave: []string{"erro ao abrir", "<path>"},
		},
		{
			in:       "login de edsonlucianoms@gmail.com falhou",
			mustNot:  []string{"edsonlucianoms"},
			mustHave: []string{"[EMAIL]"},
		},
		{
			in:       "Authorization: Bearer sk-abcdef123456789",
			mustNot:  []string{"sk-abcdef123456789"},
			mustHave: []string{"[REDACTED]"},
		},
		{
			in:       `C:\Users\edson\AppData\Local\Gemini falhou`,
			mustNot:  []string{"edson"},
			mustHave: []string{"falhou"},
		},
		{
			in:       "conectando em http://127.0.0.1:8399/api",
			mustNot:  []string{"127.0.0.1", "8399"},
			mustHave: []string{"http:"},
		},
	}
	for _, c := range cases {
		got := Sanitize(c.in)
		for _, bad := range c.mustNot {
			if contains(got, bad) {
				t.Errorf("Sanitize(%q) manteve %q: %q", c.in, bad, got)
			}
		}
		for _, good := range c.mustHave {
			if !contains(got, good) {
				t.Errorf("Sanitize(%q) perdeu %q: %q", c.in, good, got)
			}
		}
	}
}

func TestSanitize_LimitaTamanho(t *testing.T) {
	long := make([]rune, 2000)
	for i := range long {
		long[i] = 'x'
	}
	got := Sanitize(string(long))
	if n := len([]rune(got)); n > MaxMessageLen+1 {
		t.Fatalf("mensagem não foi limitada: %d runas", n)
	}
}

func TestCollector_SendHeartbeatEEventos(t *testing.T) {
	var heartbeats, events int32
	var gotEvent Event
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/telemetry/heartbeat":
			atomic.AddInt32(&heartbeats, 1)
			var env Envelope
			_ = json.NewDecoder(r.Body).Decode(&env)
			if env.DeviceID == "" || env.AppVersion == "" {
				t.Errorf("heartbeat sem deviceId/versão: %+v", env)
			}
		case "/api/telemetry/event":
			atomic.AddInt32(&events, 1)
			_ = json.NewDecoder(r.Body).Decode(&gotEvent)
		default:
			http.NotFound(w, r)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	var enabled int32 = 1
	c := New(srv.URL, func() Envelope {
		return Envelope{DeviceID: "device-unit-0001", Platform: "linux", Arch: "amd64", AppVersion: "0.5.15"}
	}, func() bool { return atomic.LoadInt32(&enabled) == 1 })

	if err := c.SendHeartbeat(context.Background()); err != nil {
		t.Fatalf("SendHeartbeat: %v", err)
	}
	if atomic.LoadInt32(&heartbeats) != 1 {
		t.Fatalf("esperava 1 heartbeat, obteve %d", heartbeats)
	}

	c.ReportEvent(context.Background(), "llm_error", "HTTP 400 em /home/edson/x.go")
	if atomic.LoadInt32(&events) != 1 {
		t.Fatalf("esperava 1 evento, obteve %d", events)
	}
	if contains(gotEvent.Message, "edson") || contains(gotEvent.Message, "/home") {
		t.Fatalf("evento enviado sem anonimizar: %q", gotEvent.Message)
	}
	if gotEvent.Kind != "llm_error" {
		t.Fatalf("kind inesperado: %q", gotEvent.Kind)
	}
}

func TestCollector_RespeitaOptOut(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := New(srv.URL, func() Envelope {
		return Envelope{DeviceID: "device-unit-0002"}
	}, func() bool { return false })

	c.ReportEvent(context.Background(), "crash", "falhou")
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatal("evento não deveria ser enviado com telemetria desativada")
	}
}

func TestCollector_FilaOfflineReenviaNoProximoHeartbeat(t *testing.T) {
	var fail int32 = 1
	var received int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/telemetry/event" {
			if atomic.LoadInt32(&fail) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			atomic.AddInt32(&received, 1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := New(srv.URL, func() Envelope {
		return Envelope{DeviceID: "device-unit-0003", AppVersion: "0.5.15"}
	}, nil)

	c.ReportEvent(context.Background(), "agent_error", "falhou ao iniciar")
	atomic.StoreInt32(&fail, 0)
	if err := c.SendHeartbeat(context.Background()); err != nil {
		t.Fatalf("SendHeartbeat: %v", err)
	}
	if atomic.LoadInt32(&received) != 1 {
		t.Fatal("evento enfileirado deveria ter sido reenviado no heartbeat seguinte")
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
