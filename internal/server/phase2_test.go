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
	"testing"
	"time"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/store"
	"geminidesktop-go/internal/tools"
)

func TestPhase2PlanAskUserSubagentAndCompact(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	workDir := filepath.Join(home, "ws")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".geminidesktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".geminidesktop", "mcp.json"), []byte(`{"servers":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var (
		mu       sync.Mutex
		requests []string
		step     int
	)
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"deepseek-chat","name":"DeepSeek Chat","contextLength":128000}]}`))
			return
		case "/chat/completions":
			var body struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastMsg := body.Messages[len(body.Messages)-1].Content

			mu.Lock()
			requests = append(requests, lastMsg)
			curStep := step
			if !strings.Contains(lastMsg, "compaction engine") && !strings.Contains(body.Messages[0].Content, "Papel de Subagente") {
				step++
			}
			mu.Unlock()

			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)

			// Requisição de /compact manual
			if strings.Contains(lastMsg, "compaction engine") {
				chunk := map[string]any{
					"choices": []any{map[string]any{"delta": map[string]any{"content": "## Primary Request and Intent\n- Compact test\n## Key Technical Concepts\n- Go\n## Files and Code\n- (none)\n## Errors and Fixes\n- (none)\n## Pending Jobs\n- (none)\n## Current Work\n- Done\n## Next Step\n- (none)\n## Critical Context\n- (none)"}, "index": 0}},
				}
				b, _ := json.Marshal(chunk)
				_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":120,"completion_tokens":30,"total_tokens":150}}`)
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
				flusher.Flush()
				return
			}

			// Chamada de subagente research
			if strings.Contains(body.Messages[0].Content, "Papel de Subagente") {
				chunk := map[string]any{
					"choices": []any{map[string]any{"delta": map[string]any{"content": "Subagente OK"}, "index": 0}},
				}
				b, _ := json.Marshal(chunk)
				_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":60,"completion_tokens":8,"total_tokens":68}}`)
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
				flusher.Flush()
				return
			}

			switch curStep {
			case 0:
				tc1, _ := json.Marshal(map[string]any{
					"choices": []any{map[string]any{
						"delta": map[string]any{
							"tool_calls": []any{
								map[string]any{
									"index": 0,
									"id":    "call_todo",
									"type":  "function",
									"function": map[string]any{
										"name":      "todo_write",
										"arguments": `{"todos":[{"content":"Planejar","status":"completed"},{"content":"Pesquisar","status":"in_progress"}]}`,
									},
								},
								map[string]any{
									"index": 1,
									"id":    "call_exit_plan",
									"type":  "function",
									"function": map[string]any{
										"name":      "exit_plan_mode",
										"arguments": `{"plan":"# Plano Aprovável\n- Executar pesquisa"}`,
									},
								},
								map[string]any{
									"index": 2,
									"id":    "call_sub",
									"type":  "function",
									"function": map[string]any{
										"name":      "subagent",
										"arguments": `{"name":"scout","description":"Analisar dados","prompt":"Diga OK","preset":"research"}`,
									},
								},
							},
						},
					}},
				})
				_, _ = fmt.Fprintf(w, "data: %s\n\n", tc1)
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":300,"completion_tokens":40,"total_tokens":340,"prompt_cache_hit_tokens":100}}`)
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
				flusher.Flush()
			default:
				chunk := map[string]any{
					"choices": []any{map[string]any{"delta": map[string]any{"content": "Plano aprovado e subagente concluído."}, "index": 0}},
				}
				b, _ := json.Marshal(chunk)
				_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":380,"completion_tokens":20,"total_tokens":400,"prompt_cache_hit_tokens":250}}`)
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
				flusher.Flush()
			}
		}
	}))
	defer mockLLM.Close()

	st, err := store.NewStore(filepath.Join(home, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	srv := NewServerV2(nil, workDir, nil, st)
	srv.SetConfigPath(filepath.Join(home, "config.json"))
	srv.ConfigureEngine(&config.Config{
		Engine: config.EngineConfig{
			Type:     "native",
			Provider: "custom",
			BaseURL:  mockLLM.URL,
			APIKey:   "sk-test",
		},
	})

	conv, err := srv.CreateHeadlessConversation(context.Background(), HeadlessConversationOptions{
		CWD:           workDir,
		ModelID:       "deepseek-chat",
		ExecutionMode: "total",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Ativa modo plano via endpoint HTTP
	planBody, _ := json.Marshal(map[string]bool{"active": true})
	reqPlan := httptest.NewRequest(http.MethodPost, "/api/conversations/"+conv.ID+"/plan", bytes.NewReader(planBody))
	recPlan := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recPlan, reqPlan)
	if recPlan.Code != 200 {
		t.Fatalf("esperava 200 em /plan, obteve %d: %s", recPlan.Code, recPlan.Body.String())
	}

	// Executa turno headless (AutoApprovePermissions=true aprova o plan_review automaticamente)
	res, err := srv.RunPromptHeadless(context.Background(), HeadlessTurnRequest{
		ConversationID:         conv.ID,
		Text:                   "Planeje e pesquise",
		AutoApprovePermissions: true,
	})
	if err != nil {
		t.Fatalf("RunPromptHeadless falhou: %v", err)
	}
	if !strings.Contains(res.Text, "Plano aprovado") {
		t.Fatalf("resposta inesperada: %q", res.Text)
	}

	// Verifica que exit_plan_mode desativou o modo plano
	if act, err := st.GetPlanActive(conv.ID); err != nil || act {
		t.Fatalf("esperava planActive=false após exit_plan_mode aprovado, obteve %v (%v)", act, err)
	}

	// Verifica snapshot de tokens persistido
	reqState := httptest.NewRequest(http.MethodGet, "/api/conversations/"+conv.ID+"/state", nil)
	recState := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recState, reqState)
	if recState.Code != 200 || !strings.Contains(recState.Body.String(), "contextWindow") {
		t.Fatalf("esperava estado com tokenUsage, obteve %d: %s", recState.Code, recState.Body.String())
	}

	// Compactação manual via HTTP
	reqComp := httptest.NewRequest(http.MethodPost, "/api/conversations/"+conv.ID+"/compact", bytes.NewReader([]byte(`{"focus":"arquivos"}`)))
	recComp := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recComp, reqComp)
	if recComp.Code != 200 || !strings.Contains(recComp.Body.String(), `"compacted":true`) {
		t.Fatalf("compactação HTTP falhou: %d %s", recComp.Code, recComp.Body.String())
	}

	// Verifica ask_user interativo direto via requestNativeQuestion + /api/question/respond
	qResCh := make(chan error, 1)
	go func() {
		qOut, qErr := srv.requestNativeQuestion(context.Background(), conv.ID, "native-"+conv.ID, tools.QuestionRequest{
			Kind:      "question",
			Questions: []tools.QuestionItem{{ID: "q1", Question: "Confirmar?"}},
		}, nil)
		if qErr != nil {
			qResCh <- qErr
			return
		}
		if len(qOut.Answers) != 1 || len(qOut.Answers[0].Selected) == 0 || qOut.Answers[0].Selected[0] != "OK" {
			qResCh <- fmt.Errorf("resposta inesperada: %+v", qOut)
			return
		}
		qResCh <- nil
	}()

	var callID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		srv.engineMu.Lock()
		for k := range srv.nativeQuestions {
			callID = k
			break
		}
		srv.engineMu.Unlock()
		if callID != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if callID == "" {
		t.Fatal("ask_user_question não registrou pergunta pendente")
	}

	ansBody, _ := json.Marshal(map[string]any{
		"callId":  callID,
		"answers": []map[string]any{{"id": "q1", "selected": []string{"OK"}}},
	})
	reqAns := httptest.NewRequest(http.MethodPost, "/api/question/respond", bytes.NewReader(ansBody))
	recAns := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recAns, reqAns)
	if recAns.Code != 200 {
		t.Fatalf("esperava 200 em /api/question/respond, obteve %d", recAns.Code)
	}
	if qErr := <-qResCh; qErr != nil {
		t.Fatalf("erro na resposta ask_user: %v", qErr)
	}

	_ = acp.Event{}
}
