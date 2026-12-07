package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// AnthropicMessagesProvider implementa o protocolo Anthropic Messages (/messages),
// usado pelos modelos Claude e pelo endpoint Anthropic da DeepSeek (api.deepseek.com/anthropic).
type AnthropicMessagesProvider struct {
	BaseURL          string
	APIKey           string
	AnthropicVersion string
	HTTPClient       *http.Client
	MaxRetries       int
}

// NewAnthropicMessagesProvider cria um provedor compatível com /messages.
func NewAnthropicMessagesProvider(baseURL, apiKey string) *AnthropicMessagesProvider {
	return &AnthropicMessagesProvider{
		BaseURL:          strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		APIKey:           strings.TrimSpace(apiKey),
		AnthropicVersion: "2023-06-01",
		HTTPClient:       newStreamingHTTPClient(),
		MaxRetries:       3,
	}
}

func (p *AnthropicMessagesProvider) httpClient() *http.Client {
	if p.HTTPClient != nil {
		return p.HTTPClient
	}
	return newStreamingHTTPClient()
}

// Stream envia a requisição em streaming SSE no formato Messages.
func (p *AnthropicMessagesProvider) Stream(ctx context.Context, req Request, onEvent func(StreamEvent)) (*Message, *Usage, error) {
	endpoint := p.BaseURL + "/messages"

	var systemParts []string
	if strings.TrimSpace(req.SystemPrompt) != "" {
		systemParts = append(systemParts, strings.TrimSpace(req.SystemPrompt))
	}

	wireMsgs := make([]map[string]any, 0, len(req.Messages))
	appendUserBlocks := func(newBlocks []map[string]any) {
		if len(newBlocks) == 0 {
			return
		}
		if n := len(wireMsgs); n > 0 && wireMsgs[n-1]["role"] == "user" {
			switch existing := wireMsgs[n-1]["content"].(type) {
			case []map[string]any:
				wireMsgs[n-1]["content"] = append(existing, newBlocks...)
			case string:
				merged := make([]map[string]any, 0, 1+len(newBlocks))
				if existing != "" {
					merged = append(merged, map[string]any{"type": "text", "text": existing})
				}
				merged = append(merged, newBlocks...)
				wireMsgs[n-1]["content"] = merged
			default:
				wireMsgs = append(wireMsgs, map[string]any{"role": "user", "content": newBlocks})
			}
			return
		}
		wireMsgs = append(wireMsgs, map[string]any{
			"role":    "user",
			"content": newBlocks,
		})
	}

	var pendingToolResults []map[string]any

	flushToolResults := func() {
		if len(pendingToolResults) == 0 {
			return
		}
		appendUserBlocks(pendingToolResults)
		pendingToolResults = nil
	}

	for _, m := range req.Messages {
		if m.Role == RoleSystem || m.Role == RoleDeveloper {
			if strings.TrimSpace(m.Content) != "" {
				systemParts = append(systemParts, strings.TrimSpace(m.Content))
			}
			continue
		}
		if m.Role == RoleTool {
			pendingToolResults = append(pendingToolResults, map[string]any{
				"type":        "tool_result",
				"tool_use_id": m.ToolCallID,
				"content":     m.Content,
				"is_error":    m.IsError,
			})
			continue
		}
		flushToolResults()

		if m.Role == RoleAssistant {
			blocks := make([]map[string]any, 0, 2+len(m.ToolCalls))
			if m.Thinking != "" {
				tb := map[string]any{
					"type":     "thinking",
					"thinking": m.Thinking,
				}
				if m.ThinkingSignature != "" {
					tb["signature"] = m.ThinkingSignature
				}
				blocks = append(blocks, tb)
			}
			if m.Content != "" {
				blocks = append(blocks, map[string]any{
					"type": "text",
					"text": m.Content,
				})
			}
			for _, tc := range m.ToolCalls {
				var inputObj any = map[string]any{}
				if strings.TrimSpace(tc.Arguments) != "" {
					if err := json.Unmarshal([]byte(tc.Arguments), &inputObj); err != nil {
						inputObj = map[string]any{}
					}
				}
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    tc.ID,
					"name":  tc.Name,
					"input": inputObj,
				})
			}
			if len(blocks) == 0 {
				continue
			}
			wireMsgs = append(wireMsgs, map[string]any{
				"role":    "assistant",
				"content": blocks,
			})
			continue
		}

		appendUserBlocks([]map[string]any{{
			"type": "text",
			"text": m.Content,
		}})
	}
	flushToolResults()

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 8192
	}

	payload := map[string]any{
		"model":      req.Model,
		"messages":   wireMsgs,
		"max_tokens": maxTokens,
		"stream":     true,
	}
	if len(systemParts) > 0 {
		payload["system"] = strings.Join(systemParts, "\n\n")
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	if effort := strings.ToLower(strings.TrimSpace(req.ReasoningEffort)); effort != "" && effort != "off" {
		budget := 4096
		switch effort {
		case "low":
			budget = 2048
		case "medium":
			budget = 8192
		case "high", "max":
			budget = 16384
		}
		if budget >= maxTokens {
			budget = maxTokens / 2
		}
		if budget >= 1024 {
			payload["thinking"] = map[string]any{
				"type":          "enabled",
				"budget_tokens": budget,
			}
		}
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			params := t.Parameters
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, map[string]any{
				"name":         t.Name,
				"description":  t.Description,
				"input_schema": params,
			})
		}
		payload["tools"] = tools
	}

	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, fmt.Errorf("serializar requisição Anthropic: %w", err)
	}

	resp, err := doWithRetry(ctx, p.httpClient(), func() (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "text/event-stream")
		httpReq.Header.Set("anthropic-version", p.AnthropicVersion)
		if p.APIKey != "" {
			httpReq.Header.Set("x-api-key", p.APIKey)
			httpReq.Header.Set("Authorization", "Bearer "+p.APIKey)
		}
		return httpReq, nil
	}, p.MaxRetries)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	return parseAnthropicSSE(resp.Body, onEvent)
}

func parseAnthropicSSE(body io.Reader, onEvent func(StreamEvent)) (*Message, *Usage, error) {
	type blockAcc struct {
		Type string
		ID   string
		Name string
		Buf  strings.Builder
		Sig  strings.Builder
	}

	var (
		textBuf     strings.Builder
		thinkingBuf strings.Builder
		sigBuf      strings.Builder
		blocks      = make(map[int]*blockAcc)
		blockOrder  []int
		usage       Usage
		stopReason  string
	)

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var currentEvent string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			currentEvent = ""
			continue
		}
		if strings.HasPrefix(line, "event:") {
			currentEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}

		var ev map[string]any
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
		}
		evType := currentEvent
		if t, ok := ev["type"].(string); ok && t != "" {
			evType = t
		}

		switch evType {
		case "error":
			errMsg := "erro no stream Anthropic"
			if errObj, ok := ev["error"].(map[string]any); ok {
				if m, ok := errObj["message"].(string); ok && m != "" {
					errMsg = m
				}
			}
			return nil, &usage, fmt.Errorf("%s", errMsg)

		case "message_start":
			if msgObj, ok := ev["message"].(map[string]any); ok {
				if u, ok := msgObj["usage"].(map[string]any); ok {
					usage.PromptTokens = intFromAny(u["input_tokens"])
					usage.CachedTokens = intFromAny(u["cache_read_input_tokens"])
				}
			}

		case "content_block_start":
			idx := intFromAny(ev["index"])
			cb, _ := ev["content_block"].(map[string]any)
			cbType, _ := cb["type"].(string)
			acc := &blockAcc{
				Type: cbType,
				ID:   strFromAny(cb["id"]),
				Name: strFromAny(cb["name"]),
			}
			blocks[idx] = acc
			blockOrder = append(blockOrder, idx)
			if cbType == "tool_use" && onEvent != nil {
				onEvent(StreamEvent{
					Type:       EventToolCallStart,
					ToolCallID: acc.ID,
					ToolName:   acc.Name,
				})
			}

		case "content_block_delta":
			idx := intFromAny(ev["index"])
			delta, _ := ev["delta"].(map[string]any)
			dType := strFromAny(delta["type"])
			acc := blocks[idx]
			switch dType {
			case "text_delta":
				txt := strFromAny(delta["text"])
				if txt != "" {
					textBuf.WriteString(txt)
					if onEvent != nil {
						onEvent(StreamEvent{Type: EventTextDelta, Text: txt})
					}
				}
			case "thinking_delta":
				th := strFromAny(delta["thinking"])
				if th != "" {
					thinkingBuf.WriteString(th)
					if onEvent != nil {
						onEvent(StreamEvent{Type: EventThinkingDelta, Text: th})
					}
				}
			case "signature_delta":
				sig := strFromAny(delta["signature"])
				if sig != "" {
					sigBuf.WriteString(sig)
					if onEvent != nil {
						onEvent(StreamEvent{Type: EventThinkingSignature, Signature: sig})
					}
				}
			case "input_json_delta":
				part := strFromAny(delta["partial_json"])
				if acc != nil && part != "" {
					acc.Buf.WriteString(part)
					if onEvent != nil {
						onEvent(StreamEvent{
							Type:           EventToolCallDelta,
							ToolCallID:     acc.ID,
							ToolName:       acc.Name,
							ArgumentsDelta: part,
						})
					}
				}
			}

		case "message_delta":
			if d, ok := ev["delta"].(map[string]any); ok {
				if sr := strFromAny(d["stop_reason"]); sr != "" {
					stopReason = sr
				}
			}
			if u, ok := ev["usage"].(map[string]any); ok {
				if outTok := intFromAny(u["output_tokens"]); outTok > 0 {
					usage.CompletionTokens = outTok
				}
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, &usage, fmt.Errorf("erro ao ler stream Anthropic: %w", err)
	}

	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	if onEvent != nil && usage.TotalTokens > 0 {
		onEvent(StreamEvent{Type: EventUsage, Usage: &usage})
	}

	var toolCalls []ToolCall
	for _, idx := range blockOrder {
		acc := blocks[idx]
		if acc == nil || acc.Type != "tool_use" {
			continue
		}
		args := strings.TrimSpace(acc.Buf.String())
		if args == "" {
			args = "{}"
		}
		toolCalls = append(toolCalls, ToolCall{
			ID:        acc.ID,
			Name:      acc.Name,
			Arguments: args,
		})
	}

	msg := &Message{
		Role:              RoleAssistant,
		Content:           textBuf.String(),
		Thinking:          thinkingBuf.String(),
		ThinkingSignature: sigBuf.String(),
		ToolCalls:         toolCalls,
	}
	if onEvent != nil {
		onEvent(StreamEvent{Type: EventDone, StopReason: stopReason})
	}
	return msg, &usage, nil
}

// ListModels consulta GET /models no gateway compatível.
func (p *AnthropicMessagesProvider) ListModels(ctx context.Context) ([]ModelSpec, error) {
	return fetchOpenAIStyleModels(ctx, p.httpClient(), p.BaseURL, p.APIKey)
}

func intFromAny(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	default:
		return 0
	}
}

func strFromAny(v any) string {
	s, _ := v.(string)
	return s
}
