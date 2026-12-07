package acp

// Status de chamadas de ferramenta suportados
type ToolCallStatus string

const (
	ToolCallPending    ToolCallStatus = "pending"
	ToolCallInProgress ToolCallStatus = "in_progress"
	ToolCallCompleted  ToolCallStatus = "completed"
	ToolCallFailed     ToolCallStatus = "failed"
)

// MessageChunk representa um pedaço de texto gerado pelo agente
type MessageChunk struct {
	Text string `json:"text"`
}

// ThoughtChunk representa um pedaço de pensamento interno ("thinking")
type ThoughtChunk struct {
	Text string `json:"text"`
}

// ToolCall representa a invocação ou atualização de uma ferramenta
type ToolCall struct {
	ID        string                 `json:"id"`
	Status    ToolCallStatus         `json:"status"`
	Title     string                 `json:"title"`
	Kind      string                 `json:"kind,omitempty"`
	Name      string                 `json:"name,omitempty"`
	RawInput  map[string]interface{} `json:"rawInput,omitempty"`
	RawOutput string                 `json:"rawOutput,omitempty"`
}

// PlanEntry representa uma etapa do plano de execução
type PlanEntry struct {
	Content  string `json:"content"`
	Status   string `json:"status"`
	Priority string `json:"priority,omitempty"`
}

// Plan representa o plano de ação geral
type Plan struct {
	Entries []PlanEntry `json:"entries"`
}

// PermissionOption define uma opção disponível em um pedido de confirmação
type PermissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

// PermissionRequest representa o pedido do agente para executar uma ferramenta
type PermissionRequest struct {
	CallID   string             `json:"callId"`
	Options  []PermissionOption `json:"options,omitempty"`
	ToolCall ToolCall           `json:"toolCall"`
}

// ContextBreakdown traz a composição estimada do contexto (system, tools, messages).
type ContextBreakdown struct {
	SystemTokens  int `json:"systemTokens"`
	ToolsTokens   int `json:"toolsTokens"`
	MessageTokens int `json:"messageTokens"`
}

// ContextCumulativeUsage acumula tokens reportados pelo provedor na conversa.
type ContextCumulativeUsage struct {
	UncachedInputTokens int `json:"uncachedInputTokens"`
	OutputTokens        int `json:"outputTokens"`
	CacheReadTokens     int `json:"cacheReadTokens"`
	ReasoningTokens     int `json:"reasoningTokens"`
	Steps               int `json:"steps"`
}

// ContextUsageEvent reporta ocupação da janela de contexto em tempo real (TokenMeter).
type ContextUsageEvent struct {
	UsedTokens      int                    `json:"usedTokens"`
	ProjectedTokens int                    `json:"projectedTokens"`
	ContextWindow   int                    `json:"contextWindow"`
	Percent         float64                `json:"percent"`
	Anchored        bool                   `json:"anchored"`
	Breakdown       ContextBreakdown       `json:"breakdown"`
	Usage           ContextCumulativeUsage `json:"usage"`
}

// UserQuestionOption define uma opção em ask_user_question / revisão de plano.
type UserQuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// UserQuestionItem descreve uma pergunta interativa enviada ao usuário.
type UserQuestionItem struct {
	ID          string               `json:"id"`
	Header      string               `json:"header,omitempty"`
	Question    string               `json:"question"`
	Detail      string               `json:"detail,omitempty"`
	Options     []UserQuestionOption `json:"options,omitempty"`
	MultiSelect bool                 `json:"multiSelect,omitempty"`
}

// UserQuestionRequest pausa uma ferramenta interativa aguardando resposta humana na UI.
type UserQuestionRequest struct {
	CallID    string             `json:"callId"`
	Kind      string             `json:"kind,omitempty"` // "question" | "plan_review"
	Title     string             `json:"title,omitempty"`
	Questions []UserQuestionItem `json:"questions"`
}

// PlanModeEvent sinaliza ativação ou desativação do Modo Plano na conversa.
type PlanModeEvent struct {
	Active bool `json:"active"`
}

// SubagentEvent reporta criação, progresso ou término de um subagente nativo.
type SubagentEvent struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Model       string `json:"model,omitempty"`
	Preset      string `json:"preset,omitempty"`
	Status      string `json:"status"` // "running" | "completed" | "failed"
	Steps       int    `json:"steps,omitempty"`
	CurrentTool string `json:"currentTool,omitempty"`
	Summary     string `json:"summary,omitempty"`
	Error       string `json:"error,omitempty"`
}

// TurnDone indica a conclusão de um turno de interação
type TurnDone struct {
	StopReason string `json:"stopReason"`
	// QueuePending indica que há prompt de steering enfileirado que será
	// executado logo após este turno. A UI deve manter o indicador de trabalho
	// em vez de encerrá-lo, para não parecer travada na janela entre turnos.
	QueuePending bool `json:"queuePending,omitempty"`
}

// ErrorEvent reporta falhas durante o processamento do turno
type ErrorEvent struct {
	Msg string `json:"msg"`
}

// Event encapsula todos os tipos de eventos transmitidos para a UI
type Event struct {
	Type              string               `json:"type"` // message_chunk, thought_chunk, tool_call, plan, permission_request, context_usage, user_question, plan_mode_updated, subagent_update, turn_done, error
	SessionID         string               `json:"sessionId,omitempty"`
	ConversationID    string               `json:"conversationId,omitempty"`
	MessageChunk      *MessageChunk        `json:"messageChunk,omitempty"`
	ThoughtChunk      *ThoughtChunk        `json:"thoughtChunk,omitempty"`
	ToolCall          *ToolCall            `json:"toolCall,omitempty"`
	Plan              *Plan                `json:"plan,omitempty"`
	PermissionRequest *PermissionRequest   `json:"permissionRequest,omitempty"`
	ContextUsage      *ContextUsageEvent   `json:"contextUsage,omitempty"`
	UserQuestion      *UserQuestionRequest `json:"userQuestion,omitempty"`
	PlanMode          *PlanModeEvent       `json:"planMode,omitempty"`
	Subagent          *SubagentEvent       `json:"subagent,omitempty"`
	TurnDone          *TurnDone            `json:"turnDone,omitempty"`
	Error             *ErrorEvent          `json:"error,omitempty"`
}
