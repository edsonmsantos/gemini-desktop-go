package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// OpenAIChatProvider implementa o protocolo OpenAI Chat Completions (/chat/completions),
// compatível com DeepSeek API, Command Code Provider API, OpenRouter, OpenAI, vLLM e Ollama.
type OpenAIChatProvider struct {
	BaseURL    string
	APIKey     string
	HTTPClient *http.Client
	MaxRetries int
}

// NewOpenAIChatProvider cria um provedor compatível com Chat Completions.
func NewOpenAIChatProvider(baseURL, apiKey string) *OpenAIChatProvider {
	return &OpenAIChatProvider{
		BaseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		APIKey:     strings.TrimSpace(apiKey),
		HTTPClient: newStreamingHTTPClient(),
		MaxRetries: 3,
	}
}

func (p *OpenAIChatProvider) httpClient() *http.Client {
	if p.HTTPClient != nil {
		return p.HTTPClient
	}
	return newStreamingHTTPClient()
}

// Stream envia a requisição em streaming SSE e normaliza deltas de texto, raciocínio e tool calls.
func (p *OpenAIChatProvider) Stream(ctx context.Context, req Request, onEvent func(StreamEvent)) (*Message, *Usage, error) {
	endpoint := p.BaseURL + "/chat/completions"

	wireMsgs := make([]map[string]any, 0, len(req.Messages)+1)
	if strings.TrimSpace(req.SystemPrompt) != "" {
		wireMsgs = append(wireMsgs, map[string]any{
			"role":    "system",
			"content": req.SystemPrompt,
		})
	}
	for _, m := range req.Messages {
		wireMsgs = append(wireMsgs, toOpenAIMessage(m))
	}

	payload := map[string]any{
		"model":    req.Model,
		"messages": wireMsgs,
		"stream":   true,
		"stream_options": map[string]any{
			"include_usage": true,
		},
	}
	if req.MaxTokens > 0 {
		payload["max_tokens"] = req.MaxTokens
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	if effort := strings.ToLower(strings.TrimSpace(req.ReasoningEffort)); effort != "" && effort != "off" {
		if effort == "max" {
			effort = "high"
		}
		payload["reasoning_effort"] = effort
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			params := t.Parameters
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        t.Name,
					"description": t.Description,
					"parameters":  params,
				},
			})
		}
		payload["tools"] = tools
	}

	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, fmt.Errorf("serializar requisição OpenAI: %w", err)
	}

	resp, err := doWithRetry(ctx, p.httpClient(), func() (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "text/event-stream")
		if p.APIKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+p.APIKey)
		}
		return httpReq, nil
	}, p.MaxRetries)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	return parseOpenAISSE(resp.Body, onEvent)
}

func toOpenAIMessage(m Message) map[string]any {
	switch m.Role {
	case RoleTool:
		return map[string]any{
			"role":         "tool",
			"tool_call_id": m.ToolCallID,
			"content":      m.Content,
		}
	case RoleAssistant:
		msg := map[string]any{
			"role": "assistant",
		}
		if m.Content != "" {
			msg["content"] = m.Content
		} else if len(m.ToolCalls) == 0 {
			msg["content"] = ""
		}
		if m.Thinking != "" {
			msg["reasoning_content"] = m.Thinking
		}
		if len(m.ToolCalls) > 0 {
			tcs := make([]map[string]any, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				args := tc.Arguments
				if strings.TrimSpace(args) == "" {
					args = "{}"
				}
				tcs = append(tcs, map[string]any{
					"id":   tc.ID,
					"type": "function",
					"function": map[string]any{
						"name":      tc.Name,
						"arguments": args,
					},
				})
			}
			msg["tool_calls"] = tcs
		}
		return msg
	case RoleDeveloper:
		return map[string]any{
			"role":    "system",
			"content": m.Content,
		}
	default:
		return map[string]any{
			"role":    string(m.Role),
			"content": m.Content,
		}
	}
}

func parseOpenAISSE(body io.Reader, onEvent func(StreamEvent)) (*Message, *Usage, error) {
	type tcAcc struct {
		ID   string
		Name string
		Args strings.Builder
	}
	var (
		textBuf     strings.Builder
		thinkingBuf strings.Builder
		tcMap       = make(map[int]*tcAcc)
		usage       *Usage
		stopReason  string
	)

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}

		var chunk struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					Reasoning        string `json:"reasoning"`
					ToolCalls        []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Type     string `json:"type"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens        int `json:"prompt_tokens"`
				CompletionTokens    int `json:"completion_tokens"`
				TotalTokens         int `json:"total_tokens"`
				PromptTokensDetails *struct {
					CachedTokens int `json:"cached_tokens"`
				} `json:"prompt_tokens_details"`
				CompletionTokensDetails *struct {
					ReasoningTokens int `json:"reasoning_tokens"`
				} `json:"completion_tokens_details"`
				// DeepSeek expõe o cache apenas nesses dois campos (não preenche
				// prompt_tokens_details.cached_tokens). Sem eles o cache sería 0.
				PromptCacheHitTokens  *int `json:"prompt_cache_hit_tokens"`
				PromptCacheMissTokens *int `json:"prompt_cache_miss_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}

		if chunk.Usage != nil {
			u := &Usage{
				PromptTokens:     chunk.Usage.PromptTokens,
				CompletionTokens: chunk.Usage.CompletionTokens,
				TotalTokens:      chunk.Usage.TotalTokens,
			}
			if chunk.Usage.PromptTokensDetails != nil && chunk.Usage.PromptTokensDetails.CachedTokens > 0 {
				u.CachedTokens = chunk.Usage.PromptTokensDetails.CachedTokens
			}
			// DeepSeek: cache hit explícito; miss é o restante do prompt.
			if chunk.Usage.PromptCacheHitTokens != nil && *chunk.Usage.PromptCacheHitTokens > 0 {
				u.CachedTokens = *chunk.Usage.PromptCacheHitTokens
			} else if chunk.Usage.PromptCacheMissTokens != nil && u.CachedTokens == 0 {
				if miss := *chunk.Usage.PromptCacheMissTokens; miss > 0 && miss <= chunk.Usage.PromptTokens {
					u.CachedTokens = chunk.Usage.PromptTokens - miss
				}
			}
			// Sanidade: cache nunca excede o prompt (evita contagem dobrada na UI).
			if u.CachedTokens > u.PromptTokens {
				u.CachedTokens = u.PromptTokens
			}
			if chunk.Usage.CompletionTokensDetails != nil {
				u.ReasoningTokens = chunk.Usage.CompletionTokensDetails.ReasoningTokens
			}
			usage = u
			if onEvent != nil {
				onEvent(StreamEvent{Type: EventUsage, Usage: u})
			}
		}

		for _, choice := range chunk.Choices {
			if choice.FinishReason != "" {
				stopReason = choice.FinishReason
			}
			reasoning := choice.Delta.ReasoningContent
			if reasoning == "" {
				reasoning = choice.Delta.Reasoning
			}
			if reasoning != "" {
				thinkingBuf.WriteString(reasoning)
				if onEvent != nil {
					onEvent(StreamEvent{Type: EventThinkingDelta, Text: reasoning})
				}
			}
			if choice.Delta.Content != "" {
				textBuf.WriteString(choice.Delta.Content)
				if onEvent != nil {
					onEvent(StreamEvent{Type: EventTextDelta, Text: choice.Delta.Content})
				}
			}
			for _, tc := range choice.Delta.ToolCalls {
				acc, exists := tcMap[tc.Index]
				if !exists {
					acc = &tcAcc{}
					tcMap[tc.Index] = acc
				}
				if tc.ID != "" {
					acc.ID = tc.ID
				}
				effID := acc.ID
				if effID == "" {
					effID = fmt.Sprintf("call_%d", tc.Index)
				}
				if tc.Function.Name != "" {
					acc.Name = tc.Function.Name
					if onEvent != nil {
						onEvent(StreamEvent{
							Type:       EventToolCallStart,
							ToolCallID: effID,
							ToolName:   acc.Name,
						})
					}
				}
				if tc.Function.Arguments != "" {
					acc.Args.WriteString(tc.Function.Arguments)
					if onEvent != nil {
						onEvent(StreamEvent{
							Type:           EventToolCallDelta,
							ToolCallID:     effID,
							ToolName:       acc.Name,
							ArgumentsDelta: tc.Function.Arguments,
						})
					}
				}
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, usage, fmt.Errorf("erro ao ler stream OpenAI: %w", err)
	}

	indices := make([]int, 0, len(tcMap))
	for idx := range tcMap {
		indices = append(indices, idx)
	}
	sort.Ints(indices)

	toolCalls := make([]ToolCall, 0, len(indices))
	for _, idx := range indices {
		acc := tcMap[idx]
		id := acc.ID
		if id == "" {
			id = fmt.Sprintf("call_%d", idx)
		}
		args := strings.TrimSpace(acc.Args.String())
		if args == "" {
			args = "{}"
		}
		toolCalls = append(toolCalls, ToolCall{
			ID:        id,
			Name:      acc.Name,
			Arguments: args,
		})
	}

	msg := &Message{
		Role:      RoleAssistant,
		Content:   textBuf.String(),
		Thinking:  thinkingBuf.String(),
		ToolCalls: toolCalls,
	}
	if onEvent != nil {
		onEvent(StreamEvent{Type: EventDone, StopReason: stopReason})
	}
	return msg, usage, nil
}

// ListModels consulta GET /models e retorna o catálogo declarado pelo provedor.
func (p *OpenAIChatProvider) ListModels(ctx context.Context) ([]ModelSpec, error) {
	return fetchOpenAIStyleModels(ctx, p.httpClient(), p.BaseURL, p.APIKey)
}

func fetchOpenAIStyleModels(ctx context.Context, client *http.Client, baseURL, apiKey string) ([]ModelSpec, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s retornou %d", endpoint, resp.StatusCode)
	}
	var parsed struct {
		Data []struct {
			ID                 string   `json:"id"`
			Name               string   `json:"name"`
			ContextLength      int      `json:"context_length"`
			SupportedEndpoints []string `json:"supported_endpoints"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&parsed); err != nil {
		return nil, err
	}
	out := make([]ModelSpec, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = m.ID
		}
		lowerID := strings.ToLower(m.ID)
		supportsThinking := strings.Contains(lowerID, "reason") ||
			strings.Contains(lowerID, "thinking") ||
			strings.Contains(lowerID, "-r1") ||
			strings.Contains(lowerID, "claude-3-7") ||
			strings.Contains(lowerID, "claude-sonnet-4") ||
			strings.Contains(lowerID, "claude-opus-4") ||
			strings.HasPrefix(lowerID, "o3") ||
			strings.HasPrefix(lowerID, "o4")
		out = append(out, ModelSpec{
			ID:                 m.ID,
			Name:               name,
			ContextWindow:      m.ContextLength,
			SupportedEndpoints: m.SupportedEndpoints,
			SupportsThinking:   supportsThinking,
		})
	}
	return out, nil
}
