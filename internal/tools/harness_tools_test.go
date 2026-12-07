package tools

import (
	"context"
	"strings"
	"testing"
)

func TestTodoWriteAskUserExitPlanAndSubagentTools(t *testing.T) {
	reg := NewRegistry()
	var savedTodos []TodoItem
	planActive := true

	hooks := &HarnessHooks{
		OnTodoUpdate: func(items []TodoItem) {
			savedTodos = items
		},
		AllowParallelInProgress: false,
		AskUser: func(ctx context.Context, req QuestionRequest) (AskUserResult, error) {
			if req.Kind == "plan_review" {
				return AskUserResult{Answers: []QuestionAnswer{{ID: "plan-review", Selected: []string{"Approve"}}}}, nil
			}
			return AskUserResult{Answers: []QuestionAnswer{{ID: "q1", Selected: []string{"Sim"}}}}, nil
		},
		IsPlanActive: func() bool { return planActive },
		OnApprovePlan: func(planMarkdown string) error {
			planActive = false
			return nil
		},
		RunSubagent: func(ctx context.Context, req SubagentRequest) (SubagentSummary, error) {
			return SubagentSummary{ID: "sub-1", Name: "researcher", Description: req.Description, Status: "completed", Output: "Achado X"}, nil
		},
		ListSubagents: func() []SubagentSummary {
			return []SubagentSummary{{ID: "sub-1", Name: "researcher", Status: "completed"}}
		},
		CurrentDepth: 0,
		MaxDepth:     1,
	}

	RegisterHarnessTools(reg, hooks)
	pipe := &Pipeline{Registry: reg, Policy: PolicyAsk}

	// Em PolicyAsk, todo/question/plan/subagent não disparam pedido de aprovação duplicado
	if _, err := pipe.Run(context.Background(), "c1", "todo_write", `{"todos":[{"content":"Ler arquivos","status":"in_progress"},{"content":"Editar","status":"pending"}]}`); err != nil {
		t.Fatalf("todo_write falhou: %v", err)
	}
	if len(savedTodos) != 2 {
		t.Fatalf("esperava 2 todos salvos, obteve %d", len(savedTodos))
	}

	// Rejeita 2 in_progress quando AllowParallelInProgress=false
	if _, err := pipe.Run(context.Background(), "c2", "todo_write", `{"todos":[{"content":"A","status":"in_progress"},{"content":"B","status":"in_progress"}]}`); err == nil {
		t.Fatal("esperava erro ao marcar 2 in_progress com allowParallel=false")
	}

	// ask_user_question
	ansOut, err := pipe.Run(context.Background(), "c3", "ask_user_question", `{"questions":[{"id":"q1","question":"Continuar?"}]}`)
	if err != nil || !strings.Contains(ansOut, "Sim") {
		t.Fatalf("ask_user_question inesperado: out=%s err=%v", ansOut, err)
	}

	// exit_plan_mode aprova e desativa planActive
	planOut, err := pipe.Run(context.Background(), "c4", "exit_plan_mode", `{"plan":"# Meu Plano\n- Passo 1"}`)
	if err != nil || !strings.Contains(planOut, "Plan approved") || planActive {
		t.Fatalf("exit_plan_mode inesperado: out=%s err=%v planActive=%v", planOut, err, planActive)
	}

	// subagent e list_subagents
	subOut, err := pipe.Run(context.Background(), "c5", "subagent", `{"description":"Analisar API","prompt":"Investigue X"}`)
	if err != nil || !strings.Contains(subOut, "Achado X") {
		t.Fatalf("subagent falhou: out=%s err=%v", subOut, err)
	}
	listOut, err := pipe.Run(context.Background(), "c6", "list_subagents", `{}`)
	if err != nil || !strings.Contains(listOut, "researcher") {
		t.Fatalf("list_subagents falhou: out=%s err=%v", listOut, err)
	}
}
