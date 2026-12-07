package agentloop

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/llm"
	"geminidesktop-go/internal/skills"
	"geminidesktop-go/internal/systemprompt"
	"geminidesktop-go/internal/tools"
)

var validSubagentNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// SubagentManager coordena a execução paralela e isolada de subagentes nativos.
type SubagentManager struct {
	provider         llm.Provider
	defaultModel     string
	defaultEffort    string
	cwd              string
	userSkillsDir    string
	managedSkillDirs []skills.ManagedDir
	mcpInstructions  []string
	baseRegistry     *tools.Registry
	policy           tools.ApprovalPolicy
	approve          tools.ApprovalFunc
	sessionID        string
	conversationID   string
	eventCh          chan<- acp.Event
	currentDepth     int
	maxDepth         int
	maxStepsPerChild int

	sem chan struct{}

	mu    sync.Mutex
	seq   int
	items []tools.SubagentSummary
	byID  map[string]int
}

// SubagentManagerConfig configura o gestor de subagentes para uma conversa/turno.
type SubagentManagerConfig struct {
	Provider         llm.Provider
	DefaultModel     string
	DefaultEffort    string
	CWD              string
	UserSkillsDir    string
	ManagedSkillDirs []skills.ManagedDir
	MCPInstructions  []string
	BaseRegistry     *tools.Registry
	Policy           tools.ApprovalPolicy
	Approve          tools.ApprovalFunc
	SessionID        string
	ConversationID   string
	EventCh          chan<- acp.Event
	CurrentDepth     int
	MaxDepth         int
	MaxConcurrent    int
	MaxStepsPerChild int
}

// NewSubagentManager cria um gestor de subagentes com controle de profundidade e concorrência.
func NewSubagentManager(cfg SubagentManagerConfig) *SubagentManager {
	maxConcurrent := cfg.MaxConcurrent
	if maxConcurrent <= 0 {
		maxConcurrent = 4
	}
	maxDepth := cfg.MaxDepth
	if maxDepth <= 0 {
		maxDepth = 1
	}
	maxSteps := cfg.MaxStepsPerChild
	if maxSteps <= 0 {
		maxSteps = 20
	}
	return &SubagentManager{
		provider:         cfg.Provider,
		defaultModel:     cfg.DefaultModel,
		defaultEffort:    cfg.DefaultEffort,
		cwd:              cfg.CWD,
		userSkillsDir:    cfg.UserSkillsDir,
		managedSkillDirs: cfg.ManagedSkillDirs,
		mcpInstructions:  cfg.MCPInstructions,
		baseRegistry:     cfg.BaseRegistry,
		policy:           cfg.Policy,
		approve:          cfg.Approve,
		sessionID:        cfg.SessionID,
		conversationID:   cfg.ConversationID,
		eventCh:          cfg.EventCh,
		currentDepth:     cfg.CurrentDepth,
		maxDepth:         maxDepth,
		maxStepsPerChild: maxSteps,
		sem:              make(chan struct{}, maxConcurrent),
		byID:             make(map[string]int),
	}
}

func (m *SubagentManager) allocateNameAndID(requested string) (id, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	id = fmt.Sprintf("%s-sub-%d", m.conversationID, m.seq)
	cand := strings.ToLower(strings.TrimSpace(requested))
	if cand == "lead" || !validSubagentNameRe.MatchString(cand) {
		cand = fmt.Sprintf("agent-%d", m.seq)
	}
	return id, cand
}

func (m *SubagentManager) upsertSummary(s tools.SubagentSummary) {
	m.mu.Lock()
	if idx, ok := m.byID[s.ID]; ok {
		m.items[idx] = s
	} else {
		m.byID[s.ID] = len(m.items)
		m.items = append(m.items, s)
	}
	m.mu.Unlock()

	if m.eventCh != nil {
		ev := acp.Event{
			Type:           "subagent_update",
			SessionID:      m.sessionID,
			ConversationID: m.conversationID,
			Subagent: &acp.SubagentEvent{
				ID:          s.ID,
				Name:        s.Name,
				Description: s.Description,
				Model:       s.Model,
				Preset:      s.Preset,
				Status:      s.Status,
				Steps:       s.Steps,
				Summary:     truncateRunes(s.Output, 320),
				Error:       s.Error,
			},
		}
		select {
		case m.eventCh <- ev:
		default:
		}
	}
}

// List retorna um snapshot dos subagentes iniciados até agora.
func (m *SubagentManager) List() []tools.SubagentSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]tools.SubagentSummary, len(m.items))
	copy(out, m.items)
	return out
}

// Run executa um subagente isolado com seu próprio contexto de mensagens e catálogo filtrado de ferramentas.
func (m *SubagentManager) Run(ctx context.Context, req tools.SubagentRequest) (tools.SubagentSummary, error) {
	if m.currentDepth >= m.maxDepth {
		return tools.SubagentSummary{}, fmt.Errorf("limite máximo de profundidade de subagentes atingido (%d)", m.maxDepth)
	}
	if m.provider == nil {
		return tools.SubagentSummary{}, fmt.Errorf("provedor LLM indisponível para subagente")
	}

	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-ctx.Done():
		return tools.SubagentSummary{}, ctx.Err()
	}

	id, name := m.allocateNameAndID(req.Name)
	preset := strings.ToLower(strings.TrimSpace(req.Preset))
	if preset != "research" {
		preset = "default"
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = m.defaultModel
	}
	effort := strings.TrimSpace(req.ReasoningEffort)
	if effort == "" {
		effort = m.defaultEffort
	}

	summary := tools.SubagentSummary{
		ID:          id,
		Name:        name,
		Description: req.Description,
		Model:       model,
		Preset:      preset,
		Status:      "running",
	}
	m.upsertSummary(summary)

	childReg := m.buildChildRegistry(preset)
	childPipe := &tools.Pipeline{
		Registry:      childReg,
		Policy:        m.policy,
		Approve:       m.approve,
		WorkspaceRoot: m.cwd,
	}

	roleNote := fmt.Sprintf(
		"## Papel de Subagente (%s)\n"+
			"Você está executando uma subtarefa delegada (%s) em contexto isolado do agente principal.\n"+
			"- Foque estritamente na tarefa pedida e devolva uma resposta objetiva com achados, arquivos alterados e resultados de verificações.\n"+
			"- Preset ativo: `%s`.",
		name, req.Description, preset,
	)

	childSys := systemprompt.Build(systemprompt.Options{
		CWD:              m.cwd,
		UserSkillsDir:    m.userSkillsDir,
		ManagedSkillDirs: m.managedSkillDirs,
		MCPInstructions:  m.mcpInstructions,
		ExtraSections: []systemprompt.Section{
			{Name: "subagent-role", Order: 460, Text: roleNote},
		},
	})

	childCh := make(chan acp.Event, 64)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for ev := range childCh {
			if ev.Type == "tool_call" && ev.ToolCall != nil && m.eventCh != nil {
				update := acp.Event{
					Type:           "subagent_update",
					SessionID:      m.sessionID,
					ConversationID: m.conversationID,
					Subagent: &acp.SubagentEvent{
						ID:          id,
						Name:        name,
						Description: req.Description,
						Model:       model,
						Preset:      preset,
						Status:      "running",
						CurrentTool: ev.ToolCall.Title,
					},
				}
				select {
				case m.eventCh <- update:
				default:
				}
			}
		}
	}()

	history := []llm.Message{
		{Role: llm.RoleUser, Content: req.Prompt},
	}

	res, err := Run(ctx, Config{
		Provider:             m.provider,
		Model:                model,
		ReasoningEffort:      effort,
		MaxSteps:             m.maxStepsPerChild,
		SystemPrompt:         childSys,
		Pipeline:             childPipe,
		SessionID:            id,
		ConversationID:       m.conversationID,
		EmitSuppressTurnDone: true,
	}, history, childCh)
	close(childCh)
	wg.Wait()

	var finalText string
	for i := len(res.Messages) - 1; i >= 0; i-- {
		if res.Messages[i].Role == llm.RoleAssistant && strings.TrimSpace(res.Messages[i].Content) != "" {
			finalText = strings.TrimSpace(res.Messages[i].Content)
			break
		}
	}

	if err != nil {
		summary.Status = "failed"
		summary.Steps = res.Steps
		summary.Error = err.Error()
		summary.Output = finalText
		m.upsertSummary(summary)
		return summary, err
	}

	if finalText == "" {
		finalText = "(subagente concluiu sem saída textual)"
	}
	summary.Status = "completed"
	summary.Steps = res.Steps
	summary.Output = finalText
	m.upsertSummary(summary)
	return summary, nil
}

func (m *SubagentManager) buildChildRegistry(preset string) *tools.Registry {
	child := tools.NewRegistry()
	if m.baseRegistry == nil {
		return child
	}
	for _, sc := range m.baseRegistry.Schemas() {
		t, ok := m.baseRegistry.Get(sc.Name)
		if !ok {
			continue
		}
		switch t.Name() {
		case "ask_user_question", "exit_plan_mode", "todo_write", "subagent", "list_subagents":
			continue
		}
		if preset == "research" {
			k := t.Kind()
			if k != "read" && k != "fetch" {
				continue
			}
		}
		child.Register(t)
	}
	return child
}

func truncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
