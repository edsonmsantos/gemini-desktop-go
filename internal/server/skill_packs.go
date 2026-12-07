package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/license"
	"geminidesktop-go/internal/skillpacks"
	"geminidesktop-go/internal/skills"
	"geminidesktop-go/internal/skillvault"
)

// SetSkillVault injeta uma instância de Vault (usado em testes).
func (s *Server) SetSkillVault(v *skillvault.Vault) {
	s.skillsMu.Lock()
	s.skillVault = v
	s.skillsCache = make(map[string]skillsCacheEntry)
	s.skillsMu.Unlock()
}

func (s *Server) skillVaultInstance() *skillvault.Vault {
	s.skillsMu.Lock()
	existing := s.skillVault
	s.skillsMu.Unlock()
	if existing != nil {
		return existing
	}

	s.skillVaultOnce.Do(func() {
		v := skillvault.New("")
		s.skillsMu.Lock()
		if s.skillVault == nil {
			s.skillVault = v
		}
		s.skillsMu.Unlock()
	})

	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	return s.skillVault
}

func (s *Server) annotateSkillSecrets(list []skills.Skill) {
	if len(list) == 0 {
		return
	}
	status := s.skillVaultInstance().StatusMap()
	for i := range list {
		if len(list[i].Secrets) == 0 {
			continue
		}
		slug := strings.ToLower(strings.TrimSpace(list[i].Slug))
		m := status[slug]
		for j := range list[i].Secrets {
			list[i].Secrets[j].Configured = m[list[i].Secrets[j].ID].Configured
		}
	}
}

func (s *Server) buildVaultResolver(cwd string) func(ctx context.Context, toolName string, rawArgs json.RawMessage) (json.RawMessage, func(string) string, error) {
	return func(_ context.Context, toolName string, rawArgs json.RawMessage) (json.RawMessage, func(string) string, error) {
		rawStr := string(rawArgs)
		if !skillvault.ContainsPlaceholder(rawStr) {
			return rawArgs, nil, nil
		}
		// Ferramentas do browser-bridge resolvem no próprio mcp-bridge usando a URL
		// viva da aba ativa (para validar allowed_domains com precisão).
		if strings.HasPrefix(toolName, "mcp__browser-bridge__") {
			return rawArgs, nil, nil
		}

		s.skillsMu.Lock()
		userDir := s.userSkillsDir
		s.skillsMu.Unlock()
		if userDir == "" {
			if home, err := os.UserHomeDir(); err == nil {
				userDir = filepath.Join(home, ".agents", "skills")
			}
		}
		var wsDir string
		if strings.TrimSpace(cwd) != "" {
			wsDir = filepath.Join(cwd, ".agents", "skills")
		}
		sc := skills.Scanner{
			ManagedDirs:  s.activeManagedSkillDirs(),
			UserDir:      userDir,
			WorkspaceDir: wsDir,
		}
		list, _ := sc.Scan()
		specs := skills.BuildVaultSpecs(list)

		var targetURL string
		var argsMap map[string]any
		if json.Unmarshal(rawArgs, &argsMap) == nil {
			if u, ok := argsMap["url"].(string); ok {
				targetURL = strings.TrimSpace(u)
			}
		}

		resolved, used, err := s.skillVaultInstance().ResolveString(rawStr, specs, targetURL, true)
		if err != nil {
			return nil, nil, err
		}
		return json.RawMessage(resolved), func(out string) string {
			return skillvault.Redact(out, used)
		}, nil
	}
}

// SetSkillPacksManager injeta um gerenciador de pacotes de skills (usado em testes).
func (s *Server) SetSkillPacksManager(m *skillpacks.Manager) {
	s.skillsMu.Lock()
	s.skillPacksMgr = m
	s.skillsCache = make(map[string]skillsCacheEntry)
	s.skillsMu.Unlock()
}

func (s *Server) skillPacksManager() *skillpacks.Manager {
	s.skillsMu.Lock()
	existing := s.skillPacksMgr
	customDir := s.skillPacksDir
	s.skillsMu.Unlock()
	if existing != nil {
		return existing
	}

	s.skillPacksOnce.Do(func() {
		base := ""
		if cfg, err := config.LoadOrInit(s.resolvedConfigPath()); err == nil && cfg != nil {
			base = cfg.GetLicenseBaseURL()
		}
		if strings.TrimSpace(base) == "" {
			base = config.DefaultBackendURL
		}

		mgr := skillpacks.New(skillpacks.Config{
			BaseURL:  base,
			StateDir: customDir,
			Auth: func() (skillpacks.AuthPayload, bool) {
				s.licenseMu.RLock()
				v := s.licenseVerifier
				s.licenseMu.RUnlock()
				if v != nil {
					email, tok, code, dev, ok := v.AuthPayload()
					if ok {
						return skillpacks.AuthPayload{
							Email:          email,
							IDToken:        tok,
							ActivationCode: code,
							DeviceID:       dev,
						}, true
					}
				}
				email, tok, ok := license.DefaultIdentityWithToken()
				if !ok {
					return skillpacks.AuthPayload{}, false
				}
				return skillpacks.AuthPayload{Email: email, IDToken: tok}, true
			},
		})

		s.skillsMu.Lock()
		if s.skillPacksMgr == nil {
			s.skillPacksMgr = mgr
		}
		s.skillsMu.Unlock()
	})

	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	return s.skillPacksMgr
}

func (s *Server) invalidateSkillsCache() {
	s.skillsMu.Lock()
	s.skillsCache = make(map[string]skillsCacheEntry)
	s.skillsMu.Unlock()
}

func (s *Server) activeManagedSkillDirs() []skills.ManagedDir {
	mgr := s.skillPacksManager()
	if mgr == nil {
		return nil
	}
	return mgr.ActiveManagedDirs()
}

// SyncSkillPacks sincroniza os pacotes de skills da conta com o backend.
func (s *Server) SyncSkillPacks(ctx context.Context) (*skillpacks.State, error) {
	mgr := s.skillPacksManager()
	if mgr == nil {
		return nil, errors.New("gerenciador de pacotes não inicializado")
	}
	st, err := mgr.Sync(ctx)
	s.invalidateSkillsCache()
	if err != nil {
		if !errors.Is(err, skillpacks.ErrNotAuthenticated) {
			log.Printf("[skills] sync falhou: %v", err)
		}
	} else if st != nil {
		log.Printf("[skills] sincronizados %d grupo(s), %d pacote(s)", len(st.Groups), len(st.Packs))
	}
	return st, err
}

// POST /api/skills/sync — força sincronização de pacotes de skills do usuário.
func (s *Server) handleSyncSkillPacks(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	st, err := s.SyncSkillPacks(ctx)
	resp := map[string]any{
		"ok":    err == nil,
		"state": st,
	}
	if err != nil {
		resp["error"] = err.Error()
		if errors.Is(err, skillpacks.ErrNotAuthenticated) {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// POST /api/skills/packs/{slug}/toggle — ativa/desativa um pacote opcional.
func (s *Server) handleToggleSkillPack(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	slug := strings.TrimSpace(r.PathValue("slug"))
	if slug == "" {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "slug do pacote obrigatório"})
		return
	}

	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "JSON inválido"})
		return
	}

	mgr := s.skillPacksManager()
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	st, err := mgr.TogglePack(ctx, slug, body.Enabled)
	s.invalidateSkillsCache()
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":    false,
			"error": err.Error(),
			"state": st,
		})
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":    true,
		"state": st,
	})
}

// POST /api/skills/vault — salva ou atualiza uma credencial cifrada no Vault local.
func (s *Server) handleSaveSkillVaultSecret(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	var req struct {
		SkillSlug string `json:"skillSlug"`
		ID        int    `json:"id"`
		Value     string `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "JSON inválido"})
		return
	}
	if strings.TrimSpace(req.SkillSlug) == "" || req.ID <= 0 {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "skillSlug e id são obrigatórios"})
		return
	}
	if err := s.skillVaultInstance().Set(req.SkillSlug, req.ID, req.Value); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	s.invalidateSkillsCache()
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

// DELETE /api/skills/vault — remove uma credencial do Vault local.
func (s *Server) handleDeleteSkillVaultSecret(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	var req struct {
		SkillSlug string `json:"skillSlug"`
		ID        int    `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "JSON inválido"})
		return
	}
	if err := s.skillVaultInstance().Delete(req.SkillSlug, req.ID); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	s.invalidateSkillsCache()
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}
