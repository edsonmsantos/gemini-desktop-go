package llm

import (
	"context"
	"strings"
	"sync"
)

// ProviderConfig descreve a configuração de um provedor nativo.
type ProviderConfig struct {
	Kind            string // "deepseek", "commandcode", "custom"
	BaseURL         string
	APIKey          string
	DefaultEndpoint EndpointType
}

// RouterProvider roteia automaticamente cada modelo para /chat/completions ou /messages
// usando os metadados de /models (espelhando o comportamento de multi-endpoint do Command Code).
type RouterProvider struct {
	cfg       ProviderConfig
	openai    *OpenAIChatProvider
	anthropic *AnthropicMessagesProvider

	mu      sync.RWMutex
	catalog map[string]ModelSpec
}

// NewRouterProvider cria um provedor multi-endpoint a partir da configuração.
func NewRouterProvider(cfg ProviderConfig) *RouterProvider {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		switch strings.ToLower(strings.TrimSpace(cfg.Kind)) {
		case "deepseek":
			baseURL = "https://api.deepseek.com/v1"
		case "commandcode":
			baseURL = "https://api.commandcode.ai/provider/v1"
		}
	}
	cfg.BaseURL = baseURL
	return &RouterProvider{
		cfg:       cfg,
		openai:    NewOpenAIChatProvider(baseURL, cfg.APIKey),
		anthropic: NewAnthropicMessagesProvider(baseURL, cfg.APIKey),
		catalog:   make(map[string]ModelSpec),
	}
}

// Stream seleciona o transporte ideal para req.Model e executa a chamada.
func (r *RouterProvider) Stream(ctx context.Context, req Request, onEvent func(StreamEvent)) (*Message, *Usage, error) {
	ep := r.endpointForModel(req.Model)
	if ep == EndpointMessages {
		return r.anthropic.Stream(ctx, req, onEvent)
	}
	return r.openai.Stream(ctx, req, onEvent)
}

// ListModels busca o catálogo remoto e aplica fallback curado para DeepSeek oficial.
func (r *RouterProvider) ListModels(ctx context.Context) ([]ModelSpec, error) {
	models, err := r.openai.ListModels(ctx)
	if err == nil && len(models) > 0 {
		r.mu.Lock()
		for _, m := range models {
			r.catalog[m.ID] = m
		}
		r.mu.Unlock()
		return models, nil
	}

	if strings.EqualFold(r.cfg.Kind, "deepseek") {
		defaults := DefaultDeepSeekModels()
		r.mu.Lock()
		for _, m := range defaults {
			r.catalog[m.ID] = m
		}
		r.mu.Unlock()
		return defaults, nil
	}
	return nil, err
}

func (r *RouterProvider) endpointForModel(modelID string) EndpointType {
	r.mu.RLock()
	spec, ok := r.catalog[modelID]
	r.mu.RUnlock()
	if ok {
		return spec.PreferredEndpoint(r.cfg.DefaultEndpoint)
	}
	if r.cfg.DefaultEndpoint != "" {
		return r.cfg.DefaultEndpoint
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(modelID)), "claude-") {
		return EndpointMessages
	}
	return EndpointChatCompletions
}

// DefaultDeepSeekModels lista os modelos oficiais da API da DeepSeek.
func DefaultDeepSeekModels() []ModelSpec {
	return []ModelSpec{
		{
			ID:                 "deepseek-chat",
			Name:               "DeepSeek Chat (V3/V4)",
			ContextWindow:      128000,
			SupportedEndpoints: []string{string(EndpointChatCompletions)},
		},
		{
			ID:                 "deepseek-reasoner",
			Name:               "DeepSeek Reasoner (Thinking)",
			ContextWindow:      128000,
			SupportedEndpoints: []string{string(EndpointChatCompletions)},
			SupportsThinking:   true,
		},
	}
}
