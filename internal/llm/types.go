package llm

import "context"

// Role define o papel de uma mensagem no histórico enviado ao modelo.
type Role string

const (
	RoleSystem    Role = "system"
	RoleDeveloper Role = "developer"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// EndpointType identifica o protocolo HTTP/SSE usado por um modelo.
type EndpointType string

const (
	EndpointChatCompletions EndpointType = "/chat/completions"
	EndpointMessages        EndpointType = "/messages"
)

// ModelSpec descreve um modelo disponível em um provedor LLM.
type ModelSpec struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	ContextWindow      int      `json:"contextLength,omitempty"`
	MaxTokens          int      `json:"maxTokens,omitempty"`
	SupportedEndpoints []string `json:"supportedEndpoints,omitempty"`
	SupportsThinking   bool     `json:"supportsThinking,omitempty"`
}

// PreferredEndpoint escolhe o protocolo suportado pelo modelo.
func (m ModelSpec) PreferredEndpoint(defaultEP EndpointType) EndpointType {
	for _, ep := range m.SupportedEndpoints {
		if ep == string(EndpointMessages) && defaultEP == EndpointMessages {
			return EndpointMessages
		}
	}
	for _, ep := range m.SupportedEndpoints {
		if ep == string(EndpointChatCompletions) {
			return EndpointChatCompletions
		}
	}
	for _, ep := range m.SupportedEndpoints {
		if ep == string(EndpointMessages) {
			return EndpointMessages
		}
	}
	if defaultEP != "" {
		return defaultEP
	}
	return EndpointChatCompletions
}

// ToolCall representa uma chamada de ferramenta emitida pelo modelo.
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// Message representa uma mensagem durável e serializável da conversa.
type Message struct {
	Role              Role       `json:"role"`
	Content           string     `json:"content,omitempty"`
	Thinking          string     `json:"thinking,omitempty"`
	ThinkingSignature string     `json:"thinkingSignature,omitempty"`
	ToolCalls         []ToolCall `json:"toolCalls,omitempty"`
	ToolCallID        string     `json:"toolCallId,omitempty"`
	ToolName          string     `json:"toolName,omitempty"`
	IsError           bool       `json:"isError,omitempty"`
}

// ToolSchema descreve uma ferramenta exposta ao modelo.
type ToolSchema struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// Usage contabiliza tokens consumidos em um passo.
type Usage struct {
	PromptTokens     int `json:"promptTokens"`
	CompletionTokens int `json:"completionTokens"`
	TotalTokens      int `json:"totalTokens"`
	ReasoningTokens  int `json:"reasoningTokens,omitempty"`
	CachedTokens     int `json:"cachedTokens,omitempty"`
}

// StreamEventType identifica eventos normalizados durante o streaming.
type StreamEventType string

const (
	EventTextDelta         StreamEventType = "text_delta"
	EventThinkingDelta     StreamEventType = "thinking_delta"
	EventThinkingSignature StreamEventType = "thinking_signature"
	EventToolCallStart     StreamEventType = "tool_call_start"
	EventToolCallDelta     StreamEventType = "tool_call_delta"
	EventUsage             StreamEventType = "usage"
	EventDone              StreamEventType = "done"
	EventError             StreamEventType = "error"
)

// StreamEvent transporta um delta normalizado independente do protocolo.
type StreamEvent struct {
	Type           StreamEventType `json:"type"`
	Text           string          `json:"text,omitempty"`
	Signature      string          `json:"signature,omitempty"`
	ToolCallID     string          `json:"toolCallId,omitempty"`
	ToolName       string          `json:"toolName,omitempty"`
	ArgumentsDelta string          `json:"argumentsDelta,omitempty"`
	StopReason     string          `json:"stopReason,omitempty"`
	Usage          *Usage          `json:"usage,omitempty"`
	Err            error           `json:"-"`
}

// Request agrupa os parâmetros de uma chamada ao modelo.
type Request struct {
	Model           string
	SystemPrompt    string
	Messages        []Message
	Tools           []ToolSchema
	MaxTokens       int
	ReasoningEffort string // "", "off", "low", "medium", "high", "max"
	Temperature     *float64
}

// Provider abstrai um provedor LLM com streaming normalizado e catálogo.
type Provider interface {
	Stream(ctx context.Context, req Request, onEvent func(StreamEvent)) (*Message, *Usage, error)
	ListModels(ctx context.Context) ([]ModelSpec, error)
}
