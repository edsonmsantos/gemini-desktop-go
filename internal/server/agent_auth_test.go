package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"geminidesktop-go/internal/agentauth"
)

func newAuthTestServer(t *testing.T, status agentauth.Status) *Server {
	srv := NewServerV2(nil, t.TempDir(), nil, nil)
	srv.SetAgentBinary("agy")
	srv.agentAuthFn = func() agentauth.Status { return status }
	return srv
}

func TestAgentAuth_ReportsLoggedOut(t *testing.T) {
	srv := newAuthTestServer(t, agentauth.Status{
		Determined:    true,
		Authenticated: false,
		Source:        "credential-manager",
	})

	req := httptest.NewRequest(http.MethodGet, "/api/agent/auth", nil)
	rec := httptest.NewRecorder()
	srv.handleAgentAuth(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, obteve %d", rec.Code)
	}

	var resp agentAuthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
	if !resp.Determined || resp.Authenticated {
		t.Fatalf("estado inesperado: %+v", resp)
	}
}

func TestAgentAuth_ReportsLoggedInWithAccount(t *testing.T) {
	srv := newAuthTestServer(t, agentauth.Status{
		Determined:    true,
		Authenticated: true,
		Account:       "dev@example.com",
		Source:        "credential-manager",
	})

	req := httptest.NewRequest(http.MethodGet, "/api/agent/auth", nil)
	rec := httptest.NewRecorder()
	srv.handleAgentAuth(rec, req)

	var resp agentAuthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
	if !resp.Authenticated || resp.Account != "dev@example.com" {
		t.Fatalf("estado inesperado: %+v", resp)
	}
}

func TestRequireAgentAuthenticated_BlocksWhenLoggedOut(t *testing.T) {
	srv := newAuthTestServer(t, agentauth.Status{Determined: true, Authenticated: false})

	rec := httptest.NewRecorder()
	if srv.requireAgentAuthenticated(rec) {
		t.Fatal("esperava bloqueio com agente deslogado")
	}
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("esperava 412, obteve %d", rec.Code)
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
	if body.Code != "agent_not_authenticated" {
		t.Fatalf("código inesperado: %q", body.Code)
	}
}

func TestRequireAgentAuthenticated_AllowsWhenUndetermined(t *testing.T) {
	// Plataformas sem verificação não devem bloquear (evita falso negativo).
	srv := newAuthTestServer(t, agentauth.Status{Determined: false})

	rec := httptest.NewRecorder()
	if !srv.requireAgentAuthenticated(rec) {
		t.Fatal("estado indeterminado não deveria bloquear")
	}
}

func TestConversationPrompt_BlockedWhenLoggedOut(t *testing.T) {
	srv := newAuthTestServer(t, agentauth.Status{Determined: true, Authenticated: false})

	req := httptest.NewRequest(http.MethodPost, "/api/conversations/abc/prompt", strings.NewReader(`{"text":"oi"}`))
	rec := httptest.NewRecorder()
	srv.handleConversationPrompt(rec, req)

	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("esperava 412 antes de tocar no store, obteve %d: %s", rec.Code, rec.Body.String())
	}
}

// Garante que o e-mail do usuário logado aparece em /api/agent-info mesmo sem
// ~/.gemini/google_accounts.json (o agy usa o Credential Manager).
func TestAgentInfo_FallsBackToCredentialAccount(t *testing.T) {
	srv := NewServerV2(nil, t.TempDir(), nil, nil)
	srv.SetAgentBinary("agy")
	// Caminho de accounts inexistente para forçar o fallback.
	srv.googleAccountsPath = t.TempDir() + "/nao_existe.json"
	srv.agentAuthFn = func() agentauth.Status {
		return agentauth.Status{Determined: true, Authenticated: true, Account: "dev@example.com", Source: "credential-manager"}
	}

	req := httptest.NewRequest(http.MethodGet, "/api/agent-info", nil)
	rec := httptest.NewRecorder()
	srv.handleAgentInfo(rec, req)

	var resp struct {
		Email *string `json:"email"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
	if resp.Email == nil || *resp.Email != "dev@example.com" {
		t.Fatalf("esperava fallback dev@example.com, obteve %v", resp.Email)
	}
}
