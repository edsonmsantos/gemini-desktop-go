package server

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"geminidesktop-go/internal/agentauth"
)

// agentAuthResponse é o payload de GET /api/agent/auth.
type agentAuthResponse struct {
	agentauth.Status
	Pending bool   `json:"pending"`
	Error   string `json:"error,omitempty"`
}

// agentAuthStatus devolve o estado atual de autenticação do agente.
// agentAuthFn é injetável em testes; nil usa a detecção real.
func (s *Server) agentAuthStatus() agentauth.Status {
	if s.agentAuthFn != nil {
		return s.agentAuthFn()
	}
	if s.IsNativeEngine() {
		s.engineMu.RLock()
		prov := s.engineProvider
		base := s.engineBaseURL
		s.engineMu.RUnlock()
		hasKey := s.resolvedAPIKey() != "" || strings.Contains(base, "127.0.0.1") || strings.Contains(base, "localhost")
		return agentauth.Status{
			Determined:    true,
			Authenticated: hasKey,
			Account:       prov,
			Source:        "api-key",
			CheckedAt:     time.Now(),
		}
	}
	return agentauth.Detect(s.agentBinary)
}

// GET /api/agent/auth
func (s *Server) handleAgentAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	s.agentAuthMu.Lock()
	pending := s.agentAuthBusy
	loginErr := s.agentAuthErr
	s.agentAuthMu.Unlock()

	_ = json.NewEncoder(w).Encode(agentAuthResponse{
		Status:  s.agentAuthStatus(),
		Pending: pending,
		Error:   loginErr,
	})
}

// POST /api/agent/login
//
// Inicia o fluxo OAuth do agente (abre o navegador) e responde imediatamente.
// O frontend acompanha o resultado consultando /api/agent/auth ou /api/diagnostics.
func (s *Server) handleAgentLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if s.client == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "cliente ACP não inicializado"})
		return
	}

	if st := s.agentAuthStatus(); st.Determined && st.Authenticated {
		_ = json.NewEncoder(w).Encode(map[string]any{"started": false, "authenticated": true})
		return
	}

	s.agentAuthMu.Lock()
	if s.agentAuthBusy {
		s.agentAuthMu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"started": false, "pending": true})
		return
	}
	s.agentAuthBusy = true
	s.agentAuthErr = ""
	s.agentAuthMu.Unlock()

	go s.runAgentLogin()

	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]any{"started": true, "pending": true})
}

// runAgentLogin executa o fluxo OAuth e reinicia o agente para recarregar
// modelos/estado. Roda em background porque o usuário interage no navegador.
func (s *Server) runAgentLogin() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// Garante processo e handshake: sem framer, Authenticate não tem por onde
	// enviar a requisição (e falharia de forma obscura).
	if err := s.client.EnsureProcess(ctx); err != nil {
		s.finishAgentLogin(err)
		return
	}
	if len(s.client.AuthMethods()) == 0 {
		if _, err := s.client.Initialize(ctx); err != nil {
			s.finishAgentLogin(err)
			return
		}
	}

	method := s.preferredAuthMethod()
	err := s.client.Authenticate(ctx, method)

	if err == nil {
		// Reinicia para re-inicializar com as credenciais novas (modelos,
		// tier etc.). Falhas aqui não invalidam o login.
		restartCtx, cancelRestart := context.WithTimeout(context.Background(), 30*time.Second)
		if rerr := s.client.Restart(restartCtx); rerr != nil {
			log.Printf("[auth] aviso ao reiniciar agente após login: %v", rerr)
		}
		cancelRestart()

		// Revalida a licença com a nova identidade autenticada.
		verifyCtx, cancelVerify := context.WithTimeout(context.Background(), 15*time.Second)
		s.refreshLicense(verifyCtx)
		cancelVerify()
	} else {
		log.Printf("[auth] falha no login do agente (%s): %v", method, err)
	}

	s.finishAgentLogin(err)
}

// finishAgentLogin publica o resultado do login e libera novos pedidos.
func (s *Server) finishAgentLogin(err error) {
	s.agentAuthMu.Lock()
	if err != nil {
		s.agentAuthErr = err.Error()
	} else {
		s.agentAuthErr = ""
	}
	s.agentAuthBusy = false
	s.agentAuthMu.Unlock()
}

// preferredAuthMethod prioriza o login OAuth pessoal do Google.
func (s *Server) preferredAuthMethod() string {
	methods := s.client.AuthMethods()
	for _, m := range methods {
		if strings.EqualFold(m.ID, "oauth-personal") {
			return m.ID
		}
	}
	for _, m := range methods {
		if strings.Contains(strings.ToLower(m.ID), "oauth") {
			return m.ID
		}
	}
	if len(methods) > 0 {
		return methods[0].ID
	}
	return "oauth-personal"
}

// agentAuthBlocked informa se o uso deve ser bloqueado por falta de login.
// Estados indeterminados nunca bloqueiam (evita falso negativo).
func (s *Server) agentAuthBlocked() bool {
	st := s.agentAuthStatus()
	return st.Determined && !st.Authenticated
}

// requireAgentAuthenticated escreve 412 e devolve false quando o agente está
// deslogado. Use no início dos handlers que disparam turnos.
//
// O gate só se aplica a motores que realmente usam o agente ACP. O motor nativo
// (chave própria, provedor personalizado) e o modo "Tokens Stivetec" autenticam
// por outros meios — bloquear turnos neles por falta de login do ACP impediria
// o usuário de trabalhar com um motor que não depende disso.
func (s *Server) requireAgentAuthenticated(w http.ResponseWriter) bool {
	if s.IsNativeEngine() {
		return true
	}
	if !s.agentAuthBlocked() {
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusPreconditionFailed)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"code":  "agent_not_authenticated",
		"error": "O agente ACP está deslogado. Faça login com sua conta Google para continuar.",
	})
	return false
}
