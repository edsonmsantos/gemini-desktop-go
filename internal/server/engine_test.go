package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/store"
)

func TestHybridEngine_SelectAndNativeTurn(t *testing.T) {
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
	if err := os.WriteFile(filepath.Join(wsDir, "segredo.txt"), []byte("conteudo-native-ok"), 0o600); err != nil {
		t.Fatal(err)
	}

	var step int32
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
		n := atomic.AddInt32(&step, 1)
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			_, _ = w.Write([]byte(
				"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"tc_1\",\"type\":\"function\",\"function\":{\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\\\"segredo.txt\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n" +
					"data: [DONE]\n\n",
			))
			return
		}
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"delta\":{\"content\":\"Li o arquivo: conteudo-native-ok\"},\"finish_reason\":\"stop\"}]}\n\n" +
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

	// 1. GET /api/engines
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/engines", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/engines status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"activeEngineId":"native:deepseek"`) {
		t.Fatalf("esperava activeEngineId native:deepseek: %s", rec.Body.String())
	}

	// 2. GET /api/models
	recModels := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recModels, httptest.NewRequest(http.MethodGet, "/api/models", nil))
	if recModels.Code != http.StatusOK || !strings.Contains(recModels.Body.String(), "deepseek-chat") {
		t.Fatalf("GET /api/models falhou: %d %s", recModels.Code, recModels.Body.String())
	}

	// 3. Criar conversa e rodar turno headless nativo com ferramenta read_file
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := srv.RunPromptHeadless(ctx, HeadlessTurnRequest{
		CWD:           wsDir,
		ModelID:       "deepseek-chat",
		ExecutionMode: config.ExecutionModeTotal,
		Text:          "leia segredo.txt",
	})
	if err != nil {
		t.Fatalf("RunPromptHeadless falhou: %v", err)
	}
	if !strings.Contains(res.Text, "conteudo-native-ok") {
		t.Fatalf("resposta inesperada: %+v", res)
	}

	// 4. Histórico nativo durável foi persistido no SQLite
	nativeHist, err := st.GetNativeMessages(res.ConversationID)
	if err != nil || len(nativeHist) < 3 {
		t.Fatalf("esperava >=3 itens no histórico nativo, obteve %d err=%v", len(nativeHist), err)
	}

	// 5. POST /api/engines/select (atualiza config)
	selBody, _ := json.Marshal(map[string]any{
		"engineId":        "native:custom",
		"baseURL":         mockLLM.URL,
		"apiKey":          "sk-custom",
		"reasoningEffort": "medium",
	})
	recSel := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recSel, httptest.NewRequest(http.MethodPost, "/api/engines/select", bytes.NewReader(selBody)))
	if recSel.Code != http.StatusOK || !strings.Contains(recSel.Body.String(), `"activeEngineId":"native:custom"`) {
		t.Fatalf("POST /api/engines/select falhou: %d %s", recSel.Code, recSel.Body.String())
	}
}

func TestNativeEngine_UserMessageMultiTurnRegenerateAndConcurrency(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	wsDir := filepath.Join(home, "ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".geminidesktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".geminidesktop", "mcp.json"), []byte(`{"servers":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	type reqSnap struct {
		Msgs []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		}
	}
	var (
		mu          sync.Mutex
		captured    []reqSnap
		inFlight    int32
		maxInFlight int32
	)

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
		cur := atomic.AddInt32(&inFlight, 1)
		for {
			prev := atomic.LoadInt32(&maxInFlight)
			if cur <= prev || atomic.CompareAndSwapInt32(&maxInFlight, prev, cur) {
				break
			}
		}
		defer atomic.AddInt32(&inFlight, -1)

		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		captured = append(captured, reqSnap{Msgs: body.Messages})
		reqNum := len(captured)
		mu.Unlock()

		// Pequeno atraso para testar serialização em chamadas concorrentes
		time.Sleep(40 * time.Millisecond)

		w.Header().Set("Content-Type", "text/event-stream")
		reply := fmt.Sprintf("Resp #%d", reqNum)
		chunk, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"delta": map[string]any{"content": reply}, "finish_reason": "stop"}},
		})
		_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", chunk)
	}))
	defer mockLLM.Close()

	st, err := store.NewStore(filepath.Join(home, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServerV2(nil, wsDir, nil, st)
	srv.SetConfigPath(filepath.Join(home, "config.json"))
	srv.ConfigureEngine(&config.Config{
		Engine: config.EngineConfig{
			Type:     "native",
			Provider: "deepseek",
			BaseURL:  mockLLM.URL,
			APIKey:   "sk-test",
		},
	})
	srv.SetDefaultExecutionMode(config.ExecutionModeTotal)

	conv, err := srv.CreateHeadlessConversation(context.Background(), HeadlessConversationOptions{
		CWD:           wsDir,
		ModelID:       "deepseek-chat",
		ExecutionMode: config.ExecutionModeTotal,
	})
	if err != nil {
		t.Fatal(err)
	}

	waitForAssistantCount := func(want int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			msgs, _ := st.GetMessages(conv.ID)
			got := 0
			for _, m := range msgs {
				if m.Role == "assistant" {
					got++
				}
			}
			if got >= want {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timeout aguardando %d respostas do assistente", want)
	}

	// 1. Turno 1 via HTTP /prompt
	rec1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec1, httptest.NewRequest(http.MethodPost, "/api/conversations/"+conv.ID+"/prompt", strings.NewReader(`{"text":"Primeira pergunta"}`)))
	if rec1.Code != http.StatusOK {
		t.Fatalf("POST /prompt turno 1 falhou: %d %s", rec1.Code, rec1.Body.String())
	}
	waitForAssistantCount(1)

	// 2. Turno 2 via HTTP /prompt
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/api/conversations/"+conv.ID+"/prompt", strings.NewReader(`{"text":"Segunda pergunta"}`)))
	if rec2.Code != http.StatusOK {
		t.Fatalf("POST /prompt turno 2 falhou: %d %s", rec2.Code, rec2.Body.String())
	}
	waitForAssistantCount(2)

	mu.Lock()
	if len(captured) != 2 {
		mu.Unlock()
		t.Fatalf("esperava 2 chamadas LLM, obteve %d", len(captured))
	}
	t1Msgs := captured[0].Msgs
	t2Msgs := captured[1].Msgs
	mu.Unlock()

	// Verifica que Turno 1 recebeu "Primeira pergunta" (e não vazio)
	if len(t1Msgs) != 2 || t1Msgs[1].Role != "user" || t1Msgs[1].Content != "Primeira pergunta" {
		t.Fatalf("turno 1 não recebeu mensagem do usuário correta: %+v", t1Msgs)
	}
	// Verifica que Turno 2 recebeu [sys, user1, assistant1, user2] sem duplicar assistant1
	if len(t2Msgs) != 4 || t2Msgs[1].Content != "Primeira pergunta" || t2Msgs[2].Content != "Resp #1" || t2Msgs[3].Content != "Segunda pergunta" {
		t.Fatalf("turno 2 recebeu histórico inesperado: %+v", t2Msgs)
	}

	// 3. Regenerate com edição do último turno
	recRegen := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recRegen, httptest.NewRequest(http.MethodPost, "/api/conversations/"+conv.ID+"/regenerate", strings.NewReader(`{"text":"Segunda pergunta EDITADA"}`)))
	if recRegen.Code != http.StatusOK {
		t.Fatalf("POST /regenerate falhou: %d %s", recRegen.Code, recRegen.Body.String())
	}
	waitForAssistantCount(2)
	// Aguarda a 3ª chamada LLM concluir
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(captured)
		mu.Unlock()
		if n >= 3 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	mu.Lock()
	t3Msgs := captured[2].Msgs
	mu.Unlock()
	if len(t3Msgs) != 4 || t3Msgs[1].Content != "Primeira pergunta" || t3Msgs[2].Content != "Resp #1" || t3Msgs[3].Content != "Segunda pergunta EDITADA" {
		t.Fatalf("regenerate deveria rebobinar turno 2 e enviar pergunta editada; obteve %+v", t3Msgs)
	}

	// 4. Concorrência: dois turnos simultâneos na mesma conversa devem ser serializados (maxInFlight == 1)
	atomic.StoreInt32(&maxInFlight, 0)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			evCh := make(chan acp.Event, 64)
			go func() {
				for range evCh {
				}
			}()
			srv.runNativeTurn(context.Background(), conv, conv.ACPSessionID, fmt.Sprintf("Concorrente %d", idx), nil, evCh, nil, nil)
			close(evCh)
		}(i)
	}
	wg.Wait()
	if gotMax := atomic.LoadInt32(&maxInFlight); gotMax != 1 {
		t.Fatalf("turnos concorrentes na mesma conversa não foram serializados: maxInFlight=%d", gotMax)
	}

	// 5. Compactação concorrente com runNativeTurn também deve ser serializada (maxInFlight == 1)
	atomic.StoreInt32(&maxInFlight, 0)
	var wgCompact sync.WaitGroup
	wgCompact.Add(2)
	go func() {
		defer wgCompact.Done()
		evCh := make(chan acp.Event, 64)
		go func() {
			for range evCh {
			}
		}()
		srv.runNativeTurn(context.Background(), conv, conv.ACPSessionID, "Turno com compact paralelo", nil, evCh, nil, nil)
		close(evCh)
	}()
	go func() {
		defer wgCompact.Done()
		_, _, _ = srv.compactNativeConversation(context.Background(), conv, "foco")
	}()
	wgCompact.Wait()
	if gotMax := atomic.LoadInt32(&maxInFlight); gotMax != 1 {
		t.Fatalf("compactNativeConversation concorrente com runNativeTurn não foi serializado: maxInFlight=%d", gotMax)
	}
}
