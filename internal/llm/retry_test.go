package llm

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestFriendlyError_DailyQuotaUsesWindowAndReset(t *testing.T) {
	err := &APIError{
		StatusCode: 429,
		Body: `{"error":{"message":"This API key reached its daily usage quota (104%). Resets in 1h 41m. Choose another allowed model after reset.",` +
			`"type":"rate_limit_error","code":"usage_limit_exceeded","retry_after":6017,"reset_at":"2026-12-07T03:00:00.000Z"}}`,
	}
	got := FriendlyError(err)
	if !strings.Contains(got, "limite diário de uso do seu plano") {
		t.Fatalf("mensagem sem a janela diária: %q", got)
	}
	if !strings.Contains(got, "renova em 1h41") {
		t.Fatalf("mensagem sem o tempo de renovação: %q", got)
	}
	for _, leak := range []string{"HTTP 429", "usage_limit_exceeded", "Choose another allowed model", "{", "}"} {
		if strings.Contains(got, leak) {
			t.Fatalf("mensagem vazou texto técnico %q: %q", leak, got)
		}
	}
}

func TestFriendlyError_WeeklyQuota(t *testing.T) {
	err := &APIError{
		StatusCode: 429,
		Body:       `{"error":{"code":"usage_limit_exceeded","message":"This API key reached its weekly usage quota (120%)."}}`,
	}
	got := FriendlyError(err)
	if !strings.Contains(got, "limite semanal de uso") {
		t.Fatalf("mensagem sem a janela semanal: %q", got)
	}
	if strings.Contains(got, "renova em") {
		t.Fatalf("não deveria prometer renovação sem reset conhecido: %q", got)
	}
}

func TestFriendlyError_ResetAtFallback(t *testing.T) {
	err := &APIError{
		StatusCode: 429,
		Body: fmt.Sprintf(`{"error":{"code":"usage_limit_exceeded","message":"This API key reached its daily usage quota.",`+
			`"reset_at":%q}}`, time.Now().Add(90*time.Minute).UTC().Format(time.RFC3339)),
	}
	got := FriendlyError(err)
	if !strings.Contains(got, "renova em") {
		t.Fatalf("esperava renovação calculada pelo reset_at: %q", got)
	}
}

func TestFriendlyError_PassthroughOtherErrors(t *testing.T) {
	err := &APIError{StatusCode: 500, Body: `{"error":{"message":"upstream exploded","code":"server_error"}}`}
	if got := FriendlyError(err); !strings.Contains(got, "erro HTTP 500") {
		t.Fatalf("erro comum deve manter o texto técnico: %q", got)
	}
	if got := FriendlyError(fmt.Errorf("wrapped: %w", &APIError{
		StatusCode: 429,
		Body:       `{"error":{"code":"usage_limit_exceeded","message":"daily usage quota","retry_after":60}}`,
	})); !strings.Contains(got, "limite diário") {
		t.Fatalf("erro embrulhado não foi reconhecido: %q", got)
	}
}
