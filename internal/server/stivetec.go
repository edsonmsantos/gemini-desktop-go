package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/license"
	"geminidesktop-go/internal/llmcred"
)

// engineProviderStivetec identifica o modo "Tokens Stivetec": o cliente usa uma
// chave provisionada pelo nosso backend, em vez de uma chave local do usuário.
// É uma opção ADICIONAL — não substitui ACP nem o motor nativo com chave própria.
const engineProviderStivetec = "stivetec"

// stivetecCredential devolve a credencial do modo Stivetec, criando o cliente na
// primeira chamada. force=true ignora o cache local (usado pelo botão
// "Sincronizar" e depois de um 401 do gateway).
func (s *Server) stivetecCredential(ctx context.Context, force bool) (*llmcred.Credential, error) {
	s.stivetecOnce.Do(func() {
		base := ""
		if cfg, err := config.LoadOrInit(s.resolvedConfigPath()); err == nil && cfg != nil {
			base = cfg.GetLicenseBaseURL()
		}
		if strings.TrimSpace(base) == "" {
			base = config.DefaultBackendURL
		}

		// A identidade é a mesma usada na licença: e-mail + id_token da conta
		// Google logada no agente. Assim o backend reconhece a licença sem
		// exigir um segundo login.
		identity := license.DefaultIdentityWithToken

		s.stivetecClient = llmcred.New(llmcred.Config{
			BaseURL:  base,
			Identity: identity,
		})
		log.Printf("[llm] modo Tokens Stivetec disponível via %s", base)
	})

	if s.stivetecClient == nil {
		return nil, errors.New("cliente de tokens não inicializado")
	}
	if force {
		s.stivetecClient.Invalidate()
	}
	return s.stivetecClient.Fetch(ctx, force)
}

// StivetecUsage devolve o consumo do mês para a UI (tokens + % do plano).
func (s *Server) StivetecUsage(ctx context.Context) (*llmcred.Usage, error) {
	if _, err := s.stivetecCredential(ctx, false); err != nil {
		return nil, err
	}
	return s.stivetecClient.RefreshUsage(ctx)
}

// IsStivetecEngine informa se o motor ativo é o modo de tokens próprios.
func (s *Server) IsStivetecEngine() bool {
	if s == nil {
		return false
	}
	s.engineMu.RLock()
	prov := s.engineProvider
	s.engineMu.RUnlock()
	return prov == engineProviderStivetec
}

// GET /api/stivetec/status — plano, consumo e disponibilidade para a UI.
func (s *Server) handleStivetecStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()

	cred, err := s.stivetecCredential(ctx, false)
	if err != nil {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"active":    s.IsStivetecEngine(),
			"available": false,
			"error":     err.Error(),
			"code":      llmcredCode(err),
		})
		return
	}

	usage, uerr := s.stivetecClient.RefreshUsage(ctx)
	if uerr != nil {
		// Credencial ok, consumo indisponível: não invalida o modo.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"active":    s.IsStivetecEngine(),
			"available": true,
			"plan":      cred.Plan,
			"usage":     cred.Usage,
			"error":     "consumo indisponível: " + uerr.Error(),
		})
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]any{
		"active":    s.IsStivetecEngine(),
		"available": true,
		"plan":      cred.Plan,
		"usage":     usage,
	})
}

// POST /api/stivetec/sync — força nova credencial (após mudança de plano).
func (s *Server) handleStivetecSync(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	cred, err := s.stivetecCredential(ctx, true)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": err.Error(),
			"code":  llmcredCode(err),
		})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":    true,
		"plan":  cred.Plan,
		"combo": cred.Combo,
	})
}

// llmcredCode expõe o motivo tipado para a UI decidir a mensagem.
func llmcredCode(err error) string {
	switch {
	case errors.Is(err, llmcred.ErrNotAuthenticated):
		return "not_authenticated"
	case errors.Is(err, llmcred.ErrNotLicensed):
		return "not_licensed"
	case errors.Is(err, llmcred.ErrDisabled):
		return "disabled"
	case errors.Is(err, llmcred.ErrSuspended):
		return "suspended"
	case errors.Is(err, llmcred.ErrLimitReached):
		return "limit_reached"
	default:
		return "unavailable"
	}
}
