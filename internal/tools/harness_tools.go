package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// TodoItem representa uma tarefa da lista de trabalho do agente.
type TodoItem struct {
	Content string `json:"content"`
	Status  string `json:"status"` // "pending" | "in_progress" | "completed"
}

// QuestionOption define uma escolha apresentada em ask_user_question ou revisão de plano.
type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// QuestionItem define uma pergunta enviada ao usuário pela tool ask_user_question.
type QuestionItem struct {
	ID          string           `json:"id"`
	Header      string           `json:"header,omitempty"`
	Question    string           `json:"question"`
	Detail      string           `json:"detail,omitempty"`
	Options     []QuestionOption `json:"options,omitempty"`
	MultiSelect bool             `json:"multi_select,omitempty"`
}

// QuestionRequest representa um pedido interativo ao usuário.
type QuestionRequest struct {
	Kind      string         `json:"kind,omitempty"` // "question" | "plan_review"
	Title     string         `json:"title,omitempty"`
	Questions []QuestionItem `json:"questions"`
}

// QuestionAnswer representa a resposta fornecida pelo usuário.
type QuestionAnswer struct {
	ID       string   `json:"id"`
	Selected []string `json:"selected"`
	Custom   string   `json:"custom,omitempty"`
}

// AskUserResult encapsula as respostas do usuário ou cancelamento/dispensa.
type AskUserResult struct {
	Skipped bool             `json:"skipped,omitempty"`
	Answers []QuestionAnswer `json:"answers,omitempty"`
}

// SubagentRequest define os parâmetros enviados à ferramenta subagent.
type SubagentRequest struct {
	Name            string `json:"name,omitempty"`
	Description     string `json:"description"`
	Prompt          string `json:"prompt"`
	Preset          string `json:"preset,omitempty"` // "default" | "research"
	Model           string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

// SubagentSummary descreve o estado atual ou final de um subagente.
type SubagentSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Model       string `json:"model,omitempty"`
	Preset      string `json:"preset,omitempty"`
	Status      string `json:"status"` // "running" | "completed" | "failed"
	Steps       int    `json:"steps"`
	Output      string `json:"output,omitempty"`
	Error       string `json:"error,omitempty"`
}

// HarnessHooks conecta ferramentas avançadas (todo, ask_user, plan, subagent) ao loop/servidor.
type HarnessHooks struct {
	OnTodoUpdate            func(items []TodoItem)
	AllowParallelInProgress bool

	AskUser func(ctx context.Context, req QuestionRequest) (AskUserResult, error)

	IsPlanActive    func() bool
	OnApprovePlan   func(planMarkdown string) error

	RunSubagent   func(ctx context.Context, req SubagentRequest) (SubagentSummary, error)
	ListSubagents func() []SubagentSummary
	MaxDepth      int
	CurrentDepth  int
}

// RegisterHarnessTools registra todo_write, ask_user_question, exit_plan_mode (se plano ativo),
// subagent e list_subagents conforme os hooks configurados.
func RegisterHarnessTools(reg *Registry, hooks *HarnessHooks) {
	if reg == nil || hooks == nil {
		return
	}
	if hooks.OnTodoUpdate != nil {
		reg.Register(&todoWriteTool{
			allowParallel: hooks.AllowParallelInProgress,
			onUpdate:      hooks.OnTodoUpdate,
		})
	}
	if hooks.AskUser != nil {
		reg.Register(&askUserQuestionTool{ask: hooks.AskUser})
	}
	if hooks.IsPlanActive != nil && hooks.IsPlanActive() {
		reg.Register(NewExitPlanModeTool(hooks))
	}
	if hooks.RunSubagent != nil && hooks.CurrentDepth < hooks.MaxDepth {
		reg.Register(&subagentTool{run: hooks.RunSubagent})
	}
	if hooks.ListSubagents != nil {
		reg.Register(&listSubagentsTool{list: hooks.ListSubagents})
	}
}

// NewExitPlanModeTool cria a ferramenta exit_plan_mode para revelação progressiva ao entrar no modo plano.
func NewExitPlanModeTool(hooks *HarnessHooks) Tool {
	return &exitPlanModeTool{hooks: hooks}
}

// ---------------------------------------------------------------- todo_write

type todoWriteTool struct {
	allowParallel bool
	onUpdate      func([]TodoItem)
}

func (t *todoWriteTool) Name() string       { return "todo_write" }
func (t *todoWriteTool) Kind() string       { return "todo" }
func (t *todoWriteTool) ParallelSafe() bool { return false }
func (t *todoWriteTool) Description() string {
	desc := "Record and update a task list to plan multi-step work and show progress; skip it for trivial single-step tasks. Add one todo per concrete step before you start. "
	if t.allowParallel {
		desc += "While work remains, keep the todos being worked on `in_progress`, several only when work runs in parallel. "
	} else {
		desc += "While work remains, keep exactly one todo `in_progress`. "
	}
	return desc + "Mark each todo `completed` as soon as it is done. Pass `todos: []` to clear."
}

func (t *todoWriteTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"todos": map[string]any{
				"type":        "array",
				"description": "The COMPLETE task list, replacing any previous list.",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"content": map[string]any{"type": "string", "description": "Short imperative description of the step."},
						"status": map[string]any{
							"type":        "string",
							"enum":        []string{"pending", "in_progress", "completed"},
							"description": "pending | in_progress | completed",
						},
					},
					"required": []string{"content", "status"},
				},
			},
		},
		"required": []string{"todos"},
	}
}

func (t *todoWriteTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var args struct {
		Todos []TodoItem `json:"todos"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("argumentos inválidos para todo_write: %w", err)
	}
	seen := make(map[string]bool, len(args.Todos))
	clean := make([]TodoItem, 0, len(args.Todos))
	var pending, inProgress, completed int

	for idx, item := range args.Todos {
		content := strings.TrimSpace(item.Content)
		if content == "" {
			return "", fmt.Errorf("todos[%d].content deve ser uma string não vazia", idx)
		}
		if seen[content] {
			return "", fmt.Errorf("todos[%d].content duplica %q", idx, content)
		}
		seen[content] = true

		switch item.Status {
		case "pending":
			pending++
		case "in_progress":
			inProgress++
		case "completed":
			completed++
		default:
			return "", fmt.Errorf("todos[%d].status inválido (%q): use pending, in_progress ou completed", idx, item.Status)
		}
		clean = append(clean, TodoItem{Content: content, Status: item.Status})
	}
	if !t.allowParallel && inProgress > 1 {
		return "", fmt.Errorf("no máximo uma tarefa pode estar in_progress por vez (recebido %d)", inProgress)
	}

	if t.onUpdate != nil {
		t.onUpdate(clean)
	}
	return fmt.Sprintf("Updated todo list: %d pending, %d in progress, %d completed.", pending, inProgress, completed), nil
}

// ---------------------------------------------------------------- ask_user_question

type askUserQuestionTool struct {
	ask func(ctx context.Context, req QuestionRequest) (AskUserResult, error)
}

func (t *askUserQuestionTool) Name() string       { return "ask_user_question" }
func (t *askUserQuestionTool) Kind() string       { return "question" }
func (t *askUserQuestionTool) ParallelSafe() bool { return false }
func (t *askUserQuestionTool) Description() string {
	return "Ask the user a concise question when you need confirmation, a choice, or missing information before proceeding."
}

func (t *askUserQuestionTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"questions": map[string]any{
				"type":        "array",
				"description": "Questions to ask the user before continuing.",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":       map[string]any{"type": "string", "description": "Stable id echoed in the answer."},
						"question": map[string]any{"type": "string", "description": "Specific question to ask."},
						"header":   map[string]any{"type": "string", "description": "Optional short heading."},
						"options": map[string]any{
							"type":        "array",
							"description": "Optional choices; put recommended first with '(Recommended)'.",
							"items": map[string]any{
								"type": "object",
								"properties": map[string]any{
									"label":       map[string]any{"type": "string"},
									"description": map[string]any{"type": "string"},
								},
								"required": []string{"label"},
							},
						},
						"multi_select": map[string]any{"type": "boolean"},
					},
					"required": []string{"id", "question"},
				},
			},
		},
		"required": []string{"questions"},
	}
}

func (t *askUserQuestionTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var args struct {
		Questions []QuestionItem `json:"questions"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("argumentos inválidos para ask_user_question: %w", err)
	}
	if len(args.Questions) == 0 {
		return "", errors.New("ask_user_question exige ao menos uma pergunta")
	}
	for i := range args.Questions {
		if strings.TrimSpace(args.Questions[i].ID) == "" {
			args.Questions[i].ID = fmt.Sprintf("q%d", i+1)
		}
		if strings.TrimSpace(args.Questions[i].Question) == "" {
			return "", fmt.Errorf("questions[%d].question não pode ser vazia", i)
		}
	}

	res, err := t.ask(ctx, QuestionRequest{
		Kind:      "question",
		Questions: args.Questions,
	})
	if err != nil {
		return "", err
	}
	b, _ := json.Marshal(res)
	return string(b), nil
}

// ---------------------------------------------------------------- exit_plan_mode

type exitPlanModeTool struct {
	hooks *HarnessHooks
}

func (t *exitPlanModeTool) Name() string       { return "exit_plan_mode" }
func (t *exitPlanModeTool) Kind() string       { return "plan" }
func (t *exitPlanModeTool) ParallelSafe() bool { return false }
func (t *exitPlanModeTool) Description() string {
	return "Use only in plan mode. Present your complete markdown plan (starting with a # heading) for the user's review and, on approval, leave plan mode to start execution."
}

func (t *exitPlanModeTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"plan": map[string]any{
				"type":        "string",
				"description": "The complete plan, as markdown, starting with a # heading that names it.",
			},
		},
		"required": []string{"plan"},
	}
}

func (t *exitPlanModeTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if t.hooks == nil || t.hooks.IsPlanActive == nil || !t.hooks.IsPlanActive() {
		return "", errors.New("exit_plan_mode só está disponível quando o modo plano está ativo")
	}
	var args struct {
		Plan string `json:"plan"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("argumentos inválidos para exit_plan_mode: %w", err)
	}
	planText := strings.TrimSpace(args.Plan)
	if !strings.HasPrefix(planText, "#") {
		return "", errors.New("exit_plan_mode exige um plano Markdown não vazio iniciando com cabeçalho `# `")
	}
	if t.hooks.AskUser == nil {
		return "", errors.New("canal interativo indisponível para revisar o plano; peça ao usuário `/plan off`")
	}

	res, err := t.hooks.AskUser(ctx, QuestionRequest{
		Kind:  "plan_review",
		Title: "Revisão do Plano de Execução",
		Questions: []QuestionItem{
			{
				ID:       "plan-review",
				Header:   "Plan review",
				Question: "Aprovar este plano e sair do modo plano para iniciar a execução?",
				Detail:   planText,
				Options: []QuestionOption{
					{Label: "Approve", Description: "Sair do modo plano e executar o plano a partir do próximo passo."},
					{Label: "Keep planning", Description: "Continuar no modo plano e informar ajustes/comentários."},
				},
			},
		},
	})
	if err != nil {
		return "", err
	}
	if res.Skipped {
		return "O usuário dispensou a revisão para responder manualmente; o modo plano continua ativo.", nil
	}

	approved := false
	var feedback string
	for _, ans := range res.Answers {
		if ans.ID == "plan-review" || len(res.Answers) == 1 {
			for _, sel := range ans.Selected {
				if strings.EqualFold(sel, "Approve") || strings.Contains(strings.ToLower(sel), "aprovar") {
					approved = true
				}
			}
			feedback = strings.TrimSpace(ans.Custom)
			break
		}
	}
	if approved && feedback == "" {
		if t.hooks.OnApprovePlan != nil {
			if err := t.hooks.OnApprovePlan(planText); err != nil {
				return "", err
			}
		}
		return "Plan approved — plan mode exited; carry out the plan starting with your next step.", nil
	}

	if feedback != "" {
		return fmt.Sprintf("Keep planning — plan mode remains active. User feedback: %s", feedback), nil
	}
	return "Keep planning — revise the plan and call exit_plan_mode again when ready.", nil
}

// ---------------------------------------------------------------- subagent & list_subagents

type subagentTool struct {
	run func(ctx context.Context, req SubagentRequest) (SubagentSummary, error)
}

func (t *subagentTool) Name() string       { return "subagent" }
func (t *subagentTool) Kind() string       { return "subagent" }
func (t *subagentTool) ParallelSafe() bool { return true }
func (t *subagentTool) Description() string {
	return "Delegate a focused, self-contained task to an isolated subagent (research, analysis, or scoped edits) so it does not consume this conversation's context window. You may call multiple `subagent` tools in parallel in one message."
}

func (t *subagentTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"description": map[string]any{"type": "string", "description": "Short (3-5 word) description for display."},
			"name":        map[string]any{"type": "string", "description": "Optional short lowercase identifier (e.g., researcher, reviewer)."},
			"prompt":      map[string]any{"type": "string", "description": "Complete, self-contained task specification for the subagent."},
			"preset": map[string]any{
				"type":        "string",
				"enum":        []string{"default", "research"},
				"description": "'research' limits the subagent to read-only exploration and web fetch; 'default' allows edits/commands under current approval policy.",
			},
			"model":            map[string]any{"type": "string", "description": "Optional model override (defaults to current conversation model)."},
			"reasoning_effort": map[string]any{"type": "string", "description": "Optional reasoning effort (off/low/medium/high)."},
		},
		"required": []string{"description", "prompt"},
	}
}

func (t *subagentTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var req SubagentRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return "", fmt.Errorf("argumentos inválidos para subagent: %w", err)
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return "", errors.New("prompt do subagente não pode ser vazio")
	}
	if strings.TrimSpace(req.Description) == "" {
		req.Description = "Subtarefa delegada"
	}
	summary, err := t.run(ctx, req)
	if err != nil {
		return "", err
	}
	b, _ := json.Marshal(summary)
	return string(b), nil
}

type listSubagentsTool struct {
	list func() []SubagentSummary
}

func (t *listSubagentsTool) Name() string       { return "list_subagents" }
func (t *listSubagentsTool) Kind() string       { return "read" }
func (t *listSubagentsTool) ParallelSafe() bool { return true }
func (t *listSubagentsTool) Description() string {
	return "List subagents spawned during the current turn/conversation and their latest status."
}
func (t *listSubagentsTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (t *listSubagentsTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	items := t.list()
	if items == nil {
		items = []SubagentSummary{}
	}
	b, _ := json.Marshal(map[string]any{"subagents": items})
	return string(b), nil
}
