package approval_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/edsonmsantos/browser-bridge/approval"
)

func TestApproval_AllowModeAndDeniedDomains(t *testing.T) {
	cfg := approval.Config{
		Mode:          "allow",
		DeniedDomains: []string{"blocked.com", "malicious.org"},
	}
	mgr := approval.NewManagerWithConfig(cfg)

	// 1. Read tool passa livre
	err := mgr.CheckApproval(context.Background(), "browser_status", nil, "")
	if err != nil {
		t.Fatalf("browser_status deveria passar livre: %v", err)
	}

	// 2. Action tool em domínio permitido passa livre
	err = mgr.CheckApproval(context.Background(), "browser_navigate", map[string]any{"url": "https://good.com"}, "https://good.com")
	if err != nil {
		t.Fatalf("navegação em good.com deveria passar livre em mode allow: %v", err)
	}

	// 3. Action tool em domínio bloqueado deve ser rejeitada mesmo em allow
	err = mgr.CheckApproval(context.Background(), "browser_navigate", map[string]any{"url": "https://blocked.com/login"}, "https://blocked.com/login")
	if err == nil {
		t.Fatal("esperava erro ao acessar domínio bloqueado, obteve nil")
	}
	if !strings.Contains(err.Error(), "bloqueado") && !strings.Contains(err.Error(), "denied") {
		t.Fatalf("mensagem de erro inesperada: %v", err)
	}
}

func TestApproval_AskMode_ApproveAndReject(t *testing.T) {
	cfg := approval.Config{
		Mode: "ask",
	}
	mgr := approval.NewManagerWithConfig(cfg)
	mgr.Timeout = 500 * time.Millisecond // timeout curto para testes

	// 1. Leitura passa direto sem aprovação
	err := mgr.CheckApproval(context.Background(), "browser_get_content", nil, "")
	if err != nil {
		t.Fatalf("leitura deveria passar direto no modo ask: %v", err)
	}

	// 2. Ação segura e é aprovada
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- mgr.CheckApproval(context.Background(), "browser_click", map[string]any{"targetId": 1}, "")
	}()

	time.Sleep(50 * time.Millisecond)
	pending := mgr.ListPending()
	if len(pending) != 1 {
		t.Fatalf("esperava 1 aprovação pendente, obteve %d", len(pending))
	}
	reqID := pending[0].ID

	// Aprova
	ok := mgr.Resolve(reqID, true)
	if !ok {
		t.Fatal("esperava Resolve retornar true")
	}

	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("esperava ação aprovada com sucesso, obteve: %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timeout aguardando liberação de aprovação")
	}

	// 3. Ação segura e é rejeitada
	go func() {
		doneCh <- mgr.CheckApproval(context.Background(), "browser_type", map[string]any{"targetId": 2, "textValue": "secret"}, "")
	}()

	time.Sleep(50 * time.Millisecond)
	pending = mgr.ListPending()
	if len(pending) != 1 {
		t.Fatalf("esperava 1 aprovação pendente, obteve %d", len(pending))
	}
	reqID = pending[0].ID

	// Rejeita
	mgr.Resolve(reqID, false)

	select {
	case err := <-doneCh:
		if err == nil {
			t.Fatal("esperava erro para ação rejeitada")
		}
		if !strings.Contains(err.Error(), "modo ask") {
			t.Fatalf("esperava mensagem de modo ask, obteve: %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timeout aguardando resposta de rejeição")
	}

	// 4. Ação segura e expira por timeout
	go func() {
		doneCh <- mgr.CheckApproval(context.Background(), "browser_eval", map[string]any{"expression": "alert(1)"}, "")
	}()

	select {
	case err := <-doneCh:
		if err == nil {
			t.Fatal("esperava erro de timeout para ação que expirou")
		}
		if !strings.Contains(err.Error(), "modo ask") {
			t.Fatalf("esperava mensagem de modo ask, obteve: %v", err)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timeout aguardando expiração")
	}
}
