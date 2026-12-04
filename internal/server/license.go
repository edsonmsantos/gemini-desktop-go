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
// O modo desenvolvedor libera o uso sem licença.
func (s *Server) licenseBlocked() bool {
	if s.IsDeveloperMode() {
		return false
	}
	return s.licenseStatus().Blocked()
}

// GET /api/license
func (s *Server) handleLicense(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.licenseStatus())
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

// requireLicensed escreve 412 e devolve false quando não há licença válida.
// Uso: no início dos handlers que disparam turnos, junto de
// requireAgentAuthenticated.
func (s *Server) requireLicensed(w http.ResponseWriter) bool {
	if !s.licenseBlocked() {
		return true
	}
	state := s.licenseStatus()
	msg := "Sua conta Google não tem uma licença ativa para usar o Gemini Desktop."
	if state.Reason == license.ReasonDeviceLimitReached {
		msg = "Esta conta atingiu o limite máximo de dispositivos autorizados."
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
