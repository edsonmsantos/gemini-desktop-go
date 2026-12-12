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

func (s *Server) ensureStivetecClient() *llmcred.Client {
	s.stivetecMu.Lock()
	defer s.stivetecMu.Unlock()
	if s.stivetecClient != nil {
		return s.stivetecClient
	}

	base := ""
	if cfg, err := config.LoadOrInit(s.resolvedConfigPath()); err == nil && cfg != nil {
		base = cfg.GetLicenseBaseURL()
	}
	if strings.TrimSpace(base) == "" {
		base = config.DefaultBackendURL
	}

	// A identidade é a mesma da licença (conta Google ou e-mail + código de
	// ativação via licenseVerifier), evitando divergências e suportando
	// máquinas ativadas sem login Google no agente.
	s.stivetecClient = llmcred.New(llmcred.Config{
		BaseURL: base,
		Auth:    s.stivetecAuthProvider(),
	})
	log.Printf("[llm] modo Tokens Stivetec disponível via %s", base)
	return s.stivetecClient
}

func (s *Server) currentStivetecClient() *llmcred.Client {
	s.stivetecMu.Lock()
	cli := s.stivetecClient
	s.stivetecMu.Unlock()
	return cli
}

func (s *Server) invalidateStivetec() {
	if cli := s.currentStivetecClient(); cli != nil {
		cli.Invalidate()
	}
}

func (s *Server) stivetecAuthProvider() llmcred.AuthProvider {
	return func() (llmcred.AuthPayload, bool) {
		s.licenseMu.RLock()
		v := s.licenseVerifier
		s.licenseMu.RUnlock()
		if v != nil {
			email, tok, code, _, ok := v.AuthPayload()
			if !ok {
				return llmcred.AuthPayload{}, false
			}
			return llmcred.AuthPayload{
				Email:          email,
				IDToken:        tok,
				ActivationCode: code,
			}, true
		}

		email, tok, ok := license.DefaultIdentityWithToken()
		if !ok {
			return llmcred.AuthPayload{}, false
		}
		return llmcred.AuthPayload{Email: email, IDToken: tok}, true
	}
}

// stivetecCredential devolve a credencial do modo Stivetec, criando o cliente na
// primeira chamada. force=true ignora o cache local (usado pelo botão
// "Sincronizar" e depois de um 401 do gateway).
func (s *Server) stivetecCredential(ctx context.Context, force bool) (*llmcred.Credential, error) {
	cli := s.ensureStivetecClient()
	if cli == nil {
		return nil, errors.New("cliente de tokens não inicializado")
	}
	if force {
		cli.Invalidate()
	}
	return cli.Fetch(ctx, force)
}

// StivetecUsage devolve o consumo do mês para a UI (tokens + % do plano).
func (s *Server) StivetecUsage(ctx context.Context) (*llmcred.Usage, error) {
	if _, err := s.stivetecCredential(ctx, false); err != nil {
		return nil, err
	}
	cli := s.currentStivetecClient()
	if cli == nil {
		return nil, errors.New("cliente de tokens não inicializado")
	}
	return cli.RefreshUsage(ctx)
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

// EnsureDefaultEngineForLicense define native:stivetec como motor padrão quando
// a licença tem Tokens Stivetec e o usuário ainda não escolheu nenhum motor
// (Engine.Type vazio, típico de instalação nova). É idempotente e silenciosa:
// qualquer falha (sem licença, backend fora, config ilegível) apenas mantém o
// comportamento atual, e a escolha explícita do usuário nunca é sobrescrita.
func (s *Server) EnsureDefaultEngineForLicense(ctx context.Context) {
	if s == nil {
		return
	}
	s.defaultEngineMu.Lock()
	defer s.defaultEngineMu.Unlock()

	cfgPath := s.resolvedConfigPath()
	cfg, err := config.LoadOrInit(cfgPath)
	if err != nil || cfg == nil {
		return
	}
	if strings.TrimSpace(cfg.Engine.Type) != "" {
		// O usuário já escolheu um motor: não mexemos.
		return
	}

	cred, err := s.stivetecCredential(ctx, false)
	if err != nil {
		log.Printf("[engine] licença sem Tokens Stivetec disponíveis: %v", err)
		return
	}
	if cred == nil {
		return
	}

	cfg.Engine.Type = "native"
	cfg.Engine.Provider = engineProviderStivetec
	model := strings.TrimSpace(cred.DefaultModel)
	if model != "" {
		cfg.Engine.DefaultModel = model
	}

	if err := cfg.Save(cfgPath); err != nil {
		log.Printf("[engine] falha ao salvar motor padrão: %v", err)
		return
	}
	s.ConfigureEngine(cfg)

	log.Printf("[engine] licença com Tokens Stivetec detectada: motor padrão definido para native:%s (modelo %s)", engineProviderStivetec, model)

	s.BroadcastModelsUpdated(s.ActiveModels(ctx))
	s.broadcastJSON(map[string]any{"type": "engines_updated"})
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

	usage, uerr := s.currentStivetecClient().RefreshUsage(ctx)
	if uerr != nil {
		// Credencial ok, consumo indisponível: não invalida o modo.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"active":       s.IsStivetecEngine(),
			"available":    true,
			"plan":         cred.Plan,
			"defaultModel": cred.DefaultModel,
			"usage":        cred.Usage,
			"error":        "consumo indisponível: " + uerr.Error(),
		})
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]any{
		"active":       s.IsStivetecEngine(),
		"available":    true,
		"plan":         cred.Plan,
		"defaultModel": cred.DefaultModel,
		"usage":        usage,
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
		"ok":           true,
		"plan":         cred.Plan,
		"combo":        cred.Combo,
		"defaultModel": cred.DefaultModel,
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
