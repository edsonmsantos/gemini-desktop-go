package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/store"

	"github.com/gorilla/websocket"
)

// TestTurnDoneQueuePending garante que, quando há prompt de steering na fila, o
// turn_done do turno corrente sinaliza queuePending=true — e que o endpoint de
// estado reporta running=true nessa janela. Sem isso a UI apagava o indicador de
// trabalho entre turnos encadeados e parecia travada.
func TestTurnDoneQueuePending(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)

	wsDir := filepath.Join(dir, "ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".geminidesktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".geminidesktop", "mcp.json"), []byte(`{"servers":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var calls int32
	release := make(chan struct{})
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "deepseek-chat", "name": "DeepSeek Chat", "supported_endpoints": []string{"/chat/completions"}},
				},
			})
			return
		}
		if r.URL.Path != "/chat/completions" {
			http.NotFound(w, r)
			return
		}
		// Segura a primeira resposta para dar tempo de enfileirar o steering
		// enquanto o turno 1 ainda está em andamento.
		if atomic.AddInt32(&calls, 1) == 1 {
			select {
			case <-release:
			case <-time.After(10 * time.Second):
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n" +
				"data: [DONE]\n\n",
		))
	}))
	defer mockLLM.Close()

	st, err := store.NewStore(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServerV2(nil, wsDir, nil, st)
	srv.SetConfigPath(filepath.Join(dir, "config.json"))
	srv.ConfigureEngine(&config.Config{
		Engine: config.EngineConfig{
			Type:     "native",
			Provider: "deepseek",
			BaseURL:  mockLLM.URL,
			APIKey:   "sk-test",
		},
	})
	srv.SetDefaultExecutionMode(config.ExecutionModeTotal)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	now := time.Now().UnixMilli()
	created := &store.Conversation{
		ID: "conv-queue-test", Title: "Queue", Agent: "native", ModelID: "deepseek-chat",
		CWD: wsDir, ACPSessionID: "native-conv-queue-test", CreatedAt: now, UpdatedAt: now,
	}
	if err := st.CreateConversation(created); err != nil {
		t.Fatal(err)
	}

	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	wsConn, _, err := websocket.DefaultDialer.Dial("ws://"+u.Host+"/api/stream", nil)
	if err != nil {
		t.Fatalf("dial WS: %v", err)
	}
	defer wsConn.Close()

	// Dispara o turno 1 (bloqueado no mock até release).
	body, _ := json.Marshal(map[string]any{"text": "primeira pergunta"})
	resp, err := http.Post(ts.URL+"/api/conversations/"+created.ID+"/prompt", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("prompt 1: %v", err)
	}
	resp.Body.Close()

	// Enfileira o steering enquanto o turno 1 está em andamento.
	body2, _ := json.Marshal(map[string]any{"text": "segunda pergunta"})
	resp2, err := http.Post(ts.URL+"/api/conversations/"+created.ID+"/prompt", "application/json", strings.NewReader(string(body2)))
	if err != nil {
		t.Fatalf("prompt 2: %v", err)
	}
	var queued struct {
		Status string `json:"status"`
	}
	_ = json.NewDecoder(resp2.Body).Decode(&queued)
	resp2.Body.Close()
	if queued.Status != "queued" {
		t.Fatalf("esperava status=queued no 2o prompt, obteve %q", queued.Status)
	}

	// Libera o turno 1.
	close(release)

	// Coleta dois turn_done.
	var firstQueuePending *bool
	done := 0
	deadline := time.Now().Add(40 * time.Second)
	for done < 2 && time.Now().Before(deadline) {
		_ = wsConn.SetReadDeadline(time.Now().Add(40 * time.Second))
		_, msg, err := wsConn.ReadMessage()
		if err != nil {
			t.Fatalf("erro lendo WS após %d turn_done: %v", done, err)
		}
		var frame struct {
			Type     string `json:"type"`
			TurnDone *struct {
				QueuePending bool `json:"queuePending"`
			} `json:"turnDone"`
		}
		if json.Unmarshal(msg, &frame) != nil {
			continue
		}
		if frame.Type != "turn_done" || frame.TurnDone == nil {
			continue
		}
		done++
		if done == 1 {
			v := frame.TurnDone.QueuePending
			firstQueuePending = &v
		}
	}

	if done < 2 {
		t.Fatalf("esperava 2 turn_done, obteve %d", done)
	}
	if firstQueuePending == nil || !*firstQueuePending {
		t.Fatalf("primeiro turn_done deveria ter queuePending=true, obteve %v", firstQueuePending)
	}
	if srv.hasPendingSteer(created.ID) {
		t.Fatal("fila deveria ter sido consumida após o encadeamento")
	}
	if srv.hasWorkPending(created.ID) {
		t.Fatal("hasWorkPending deveria ser false ao final dos turnos")
	}
	if got := atomic.LoadInt32(&calls); got < 2 {
		t.Fatalf("esperava >=2 chamadas ao LLM (turno + steering), obteve %d", got)
	}

	// turnRunning não deve considerar a fila (guarda do runQueuedSteer).
	srv.enqueueSteer(created.ID, "x", nil)
	if srv.turnRunning(created.ID) {
		t.Fatal("turnRunning deve ignorar a fila de steering")
	}
	if !srv.hasWorkPending(created.ID) {
		t.Fatal("hasWorkPending deveria refletir a fila pendente")
	}
	srv.clearSteerQueue(created.ID)
}
