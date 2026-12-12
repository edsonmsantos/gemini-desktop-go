package server

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"time"

	"geminidesktop-go/internal/license"
)

// SetLicenseVerifier injeta o verificador de licenças (nil mantém a
// verificação desligada).
func (s *Server) SetLicenseVerifier(v *license.Verifier) {
	s.licenseMu.Lock()
	s.licenseVerifier = v
	s.licenseMu.Unlock()
}

// SetLicenseFunc injeta uma função de estado para testes.
func (s *Server) SetLicenseFunc(fn func() license.State) {
	s.licenseMu.Lock()
	s.licenseFn = fn
	s.licenseMu.Unlock()
}

// licenseStatus devolve o estado de licença atual.
func (s *Server) licenseStatus() license.State {
	s.licenseMu.RLock()
	fn := s.licenseFn
	verifier := s.licenseVerifier
	s.licenseMu.RUnlock()

	if fn != nil {
		return fn()
	}
	if verifier == nil {
		return license.State{Determined: false}
	}
	return verifier.Last()
}

// verifyLicense executa a verificação (online, com fallback de cache) e
// publica o resultado via WebSocket.
func (s *Server) verifyLicense(ctx context.Context) license.State {
	s.licenseMu.RLock()
	verifier := s.licenseVerifier
	s.licenseMu.RUnlock()

	if verifier == nil {
		return license.State{Determined: false}
	}

	state := verifier.Verify(ctx)
	s.BroadcastLicenseStatus(state)
	return state
}

// refreshLicense força a revalidação online ignorando o cache.
func (s *Server) refreshLicense(ctx context.Context) license.State {
	s.licenseMu.RLock()
	verifier := s.licenseVerifier
	s.licenseMu.RUnlock()

	if verifier == nil {
		return license.State{Determined: false}
	}

	state := verifier.Refresh(ctx)
	s.BroadcastLicenseStatus(state)
	return state
}

// BroadcastLicenseStatus envia o estado de licença para os clientes WS.
func (s *Server) BroadcastLicenseStatus(state license.State) {
	s.broadcastJSON(map[string]any{
		"type":    "license_status",
		"license": state,
	})
}

// licenseBlocked informa se o uso deve ser impedido por falta de licença.
func (s *Server) licenseBlocked() bool {
	return s.licenseStatus().Blocked()
}

// GET /api/license
func (s *Server) handleLicense(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	state := s.licenseStatus()
	if !state.Determined {
		s.licenseMu.RLock()
		hasVerifier := s.licenseVerifier != nil && s.licenseFn == nil
		s.licenseMu.RUnlock()
		if hasVerifier {
			ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
			state = s.verifyLicense(ctx)
			cancel()
		}
	}
	_ = json.NewEncoder(w).Encode(state)
}

// POST /api/license/refresh
func (s *Server) handleLicenseRefresh(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	state := s.refreshLicense(ctx)
	if state.Error != "" {
		log.Printf("[license] falha na revalidação: %s", state.Error)
	}
	_ = json.NewEncoder(w).Encode(state)
}

// POST /api/license/activate {email, activationCode?}
func (s *Server) handleLicenseActivate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	var req struct {
		Email          string `json:"email"`
		ActivationCode string `json:"activationCode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "JSON inválido"})
		return
	}

	s.licenseMu.RLock()
	verifier := s.licenseVerifier
	s.licenseMu.RUnlock()
	if verifier == nil {
		_ = json.NewEncoder(w).Encode(license.State{Determined: false})
		return
	}

	if err := verifier.SetCredentials(req.Email, req.ActivationCode); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Falha ao salvar credenciais de licença"})
		return
	}
	s.invalidateStivetec()

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	state := s.refreshLicense(ctx)
	// Licença ativa com Tokens Stivetec e motor ainda não escolhido: adota
	// native:stivetec como padrão antes de responder (idempotente).
	if state.Licensed {
		s.EnsureDefaultEngineForLicense(ctx)
	}
	_ = json.NewEncoder(w).Encode(state)
}

// requireLicensed escreve 412 e devolve false quando não há licença válida.
// Uso: no início dos handlers que disparam turnos, junto de
// requireAgentAuthenticated.
func (s *Server) requireLicensed(w http.ResponseWriter) bool {
	if !s.licenseBlocked() {
		return true
	}
	state := s.licenseStatus()
	msg := "Sua conta Google não tem uma licença ativa para usar o Gemini Desktop."
	switch state.Reason {
	case license.ReasonDeviceLimitReached:
		msg = "Esta conta atingiu o limite máximo de dispositivos autorizados."
	case license.ReasonInvalidToken, license.ReasonExpiredToken:
		msg = "Sua sessão Google expirou ou precisa ser revalidada. Faça login novamente."
	case license.ReasonInvalidActivationCode:
		msg = "O e-mail ou código de ativação informado é inválido."
	case license.ReasonAccountMismatch:
		msg = "O e-mail da licença não corresponde à conta Google conectada no Gemini."
	case license.ReasonNotConfigured:
		msg = "A verificação de licença não está configurada corretamente nesta build."
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusPreconditionFailed)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"code":   "license_not_licensed",
		"reason": state.Reason,
		"email":  state.Email,
		"error":  msg,
	})
	return false
}
