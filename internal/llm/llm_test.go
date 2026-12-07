package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestOpenAIChatProvider_StreamThinkingAndToolCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Fatalf("path inesperado: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Fatalf("auth inesperado: %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"pensando \"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"bem\"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"content\":\"Olá \"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\"}}]}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"\\\"a.txt\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n" +
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}}\n\n" +
				"data: [DONE]\n\n",
		))
	}))
	defer srv.Close()

	p := NewOpenAIChatProvider(srv.URL, "test-key")
	var events []StreamEvent
	msg, usage, err := p.Stream(context.Background(), Request{
		Model:           "deepseek-reasoner",
		SystemPrompt:    "sys",
		ReasoningEffort: "high",
		Messages:        []Message{{Role: RoleUser, Content: "oi"}},
	}, func(ev StreamEvent) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("Stream falhou: %v", err)
	}
	if msg.Thinking != "pensando bem" {
		t.Fatalf("thinking inesperado: %q", msg.Thinking)
	}
	if msg.Content != "Olá " {
		t.Fatalf("content inesperado: %q", msg.Content)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Name != "read_file" || msg.ToolCalls[0].Arguments != `{"path":"a.txt"}` {
		t.Fatalf("tool calls inesperadas: %+v", msg.ToolCalls)
	}
	if usage == nil || usage.TotalTokens != 15 {
		t.Fatalf("usage inesperado: %+v", usage)
	}
	if len(events) == 0 {
		t.Fatal("esperava eventos de streaming")
	}
}

// DeepSeek reporta o cache em prompt_cache_hit_tokens (prompt_tokens_details
// fica zerado). O provider precisa ler esse campo e nunca deixar o cache
// exceder o prompt total.
func TestOpenAIChatProvider_DeepSeekCacheFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n" +
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":1000,\"completion_tokens\":10,\"total_tokens\":1010,\"prompt_tokens_details\":{\"cached_tokens\":0},\"prompt_cache_hit_tokens\":900,\"prompt_cache_miss_tokens\":100}}\n\n" +
				"data: [DONE]\n\n",
		))
	}))
	defer srv.Close()

	_, usage, err := NewOpenAIChatProvider(srv.URL, "k").Stream(context.Background(), Request{
		Model:    "deepseek-flash",
		Messages: []Message{{Role: RoleUser, Content: "oi"}},
	}, func(StreamEvent) {})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if usage.CachedTokens != 900 {
		t.Fatalf("esperava cached=900 vindo de prompt_cache_hit_tokens, obteve %d", usage.CachedTokens)
	}
	if usage.CachedTokens > usage.PromptTokens {
		t.Fatalf("cache (%d) não pode exceder prompt (%d)", usage.CachedTokens, usage.PromptTokens)
	}

	// cache inconsistente (maior que prompt) é limitado ao prompt
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":50,\"completion_tokens\":1,\"prompt_cache_hit_tokens\":500}}\n\n" +
				"data: [DONE]\n\n",
		))
	}))
	defer srv2.Close()
	_, u2, _ := NewOpenAIChatProvider(srv2.URL, "k").Stream(context.Background(), Request{
		Model:    "deepseek-flash",
		Messages: []Message{{Role: RoleUser, Content: "oi"}},
	}, func(StreamEvent) {})
	if u2.CachedTokens != 50 {
		t.Fatalf("cache deveria ser limitado ao prompt (50), obteve %d", u2.CachedTokens)
	}
}

func TestAnthropicMessagesProvider_StreamAndRouter(t *testing.T) {
	var hitPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "claude-sonnet-5-5", "name": "Claude", "supported_endpoints": []string{"/messages"}},
					{"id": "deepseek/deepseek-v4-pro", "name": "DeepSeek", "supported_endpoints": []string{"/chat/completions"}},
				},
			})
			return
		}
		hitPath = r.URL.Path
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":12}}}\n\n" +
				"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\"}}\n\n" +
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"raciocínio\"}}\n\n" +
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"signature_delta\",\"signature\":\"sig123\"}}\n\n" +
				"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"text\"}}\n\n" +
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"Pronto\"}}\n\n" +
				"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":7}}\n\n" +
				"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
		))
	}))
	defer srv.Close()

	router := NewRouterProvider(ProviderConfig{
		Kind:    "commandcode",
		BaseURL: srv.URL,
		APIKey:  "cmd-key",
	})
	models, err := router.ListModels(context.Background())
	if err != nil || len(models) != 2 {
		t.Fatalf("ListModels falhou: err=%v models=%+v", err, models)
	}

	msg, usage, err := router.Stream(context.Background(), Request{
		Model:           "claude-sonnet-5-5",
		ReasoningEffort: "medium",
		Messages:        []Message{{Role: RoleUser, Content: "teste"}},
	}, nil)
	if err != nil {
		t.Fatalf("Stream router falhou: %v", err)
	}
	if hitPath != "/messages" {
		t.Fatalf("esperava roteamento para /messages, foi para %q", hitPath)
	}
	if msg.Thinking != "raciocínio" || msg.ThinkingSignature != "sig123" || msg.Content != "Pronto" {
		t.Fatalf("mensagem Anthropic inesperada: %+v", msg)
	}
	if usage == nil || usage.TotalTokens != 19 {
		t.Fatalf("usage inesperado: %+v", usage)
	}
}

func TestOpenAIChatProvider_RetryOn429(t *testing.T) {
	var attempts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		if n == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limit"}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()

	p := NewOpenAIChatProvider(srv.URL, "k")
	p.MaxRetries = 2
	msg, _, err := p.Stream(context.Background(), Request{
		Model:    "deepseek-chat",
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
	}, nil)
	if err != nil {
		t.Fatalf("esperava retry bem-sucedido: %v", err)
	}
	if !strings.Contains(msg.Content, "ok") || atomic.LoadInt32(&attempts) != 2 {
		t.Fatalf("attempts=%d content=%q", attempts, msg.Content)
	}
}

func TestOpenAIChatProvider_ToolCallNameBeforeIDAndModelsThinkingFlag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"deepseek-chat","name":"DeepSeek Chat"},{"id":"deepseek-reasoner","name":"DeepSeek Reasoner"}]}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"type\":\"function\",\"function\":{\"name\":\"read_file\"}}]}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"real_id\",\"function\":{\"arguments\":\"{\\\"path\\\":\\\"x.txt\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n" +
				"data: [DONE]\n\n",
		))
	}))
	defer srv.Close()

	p := NewOpenAIChatProvider(srv.URL, "k")
	models, err := p.ListModels(context.Background())
	if err != nil || len(models) != 2 {
		t.Fatalf("ListModels falhou: err=%v models=%+v", err, models)
	}
	for _, m := range models {
		if m.ID == "deepseek-chat" && m.SupportsThinking {
			t.Fatal("deepseek-chat não deveria ser marcado como SupportsThinking")
		}
		if m.ID == "deepseek-reasoner" && !m.SupportsThinking {
			t.Fatal("deepseek-reasoner deveria ser marcado como SupportsThinking")
		}
	}

	var startEventID string
	msg, _, err := p.Stream(context.Background(), Request{
		Model:    "deepseek-chat",
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
	}, func(ev StreamEvent) {
		if ev.Type == EventToolCallStart {
			startEventID = ev.ToolCallID
		}
	})
	if err != nil {
		t.Fatalf("Stream falhou: %v", err)
	}
	if startEventID == "" {
		t.Fatal("EventToolCallStart deveria receber ID de fallback não-vazio quando name chega antes de id")
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].ID != "real_id" {
		t.Fatalf("esperava id final real_id na tool call, obteve %+v", msg.ToolCalls)
	}
}
