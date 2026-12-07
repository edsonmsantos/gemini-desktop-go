package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"geminidesktop-go/internal/config"
)

// GET /api/providers/custom — lista os provedores personalizados (sem chave).
func (s *Server) handleListCustomProviders(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"providers": s.customProvidersPublic(),
	})
}

// POST /api/providers/custom — cria ou atualiza um provedor personalizado.
// Sem "id" cria; com "id" atualiza. Chave vazia em update preserva a atual.
func (s *Server) handleUpsertCustomProvider(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID              string `json:"id"`
		Name            string `json:"name"`
		BaseURL         string `json:"baseURL"`
		APIKey          string `json:"apiKey"`
		DefaultModel    string `json:"defaultModel"`
		ReasoningEffort string `json:"reasoningEffort"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "JSON inválido: "+err.Error(), http.StatusBadRequest)
		return
	}

	cfgPath := s.resolvedConfigPath()
	cfg, err := config.LoadOrInit(cfgPath)
	if err != nil {
		http.Error(w, "falha ao carregar config: "+err.Error(), http.StatusInternalServerError)
		return
	}

	saved, err := cfg.UpsertCustomProvider(config.CustomProvider{
		ID:              strings.TrimSpace(req.ID),
		Name:            req.Name,
		BaseURL:         req.BaseURL,
		APIKey:          strings.TrimSpace(req.APIKey),
		DefaultModel:    req.DefaultModel,
		ReasoningEffort: req.ReasoningEffort,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if err := cfg.Save(cfgPath); err != nil {
		http.Error(w, "falha ao salvar config: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Se o provedor salvo é o ativo, reaplica no servidor (nova chave/URL).
	if cfg.Engine.Provider == "custom:"+saved.ID {
		s.ConfigureEngine(cfg)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":        true,
		"id":        saved.ID,
		"providers": s.customProvidersPublic(),
	})
}

// DELETE /api/providers/custom/{id} — remove um provedor personalizado.
func (s *Server) handleDeleteCustomProvider(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		http.Error(w, "id obrigatório", http.StatusBadRequest)
		return
	}

	cfgPath := s.resolvedConfigPath()
	cfg, err := config.LoadOrInit(cfgPath)
	if err != nil {
		http.Error(w, "falha ao carregar config: "+err.Error(), http.StatusInternalServerError)
		return
	}

	wasActive := cfg.Engine.Provider == "custom:"+id
	if !cfg.DeleteCustomProvider(id) {
		http.Error(w, "provedor não encontrado", http.StatusNotFound)
		return
	}

	// Remover o provedor ativo deixaria o motor apontando para algo inexistente:
	// volta para o DeepSeek direto, que não depende de registro.
	if wasActive {
		cfg.Engine.Provider = "deepseek"
		cfg.Engine.BaseURL = ""
		cfg.Engine.APIKey = ""
	}

	if err := cfg.Save(cfgPath); err != nil {
		http.Error(w, "falha ao salvar config: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if wasActive {
		s.ConfigureEngine(cfg)
		s.BroadcastModelsUpdated(s.ActiveModels(r.Context()))
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":        true,
		"providers": s.customProvidersPublic(),
	})
}
