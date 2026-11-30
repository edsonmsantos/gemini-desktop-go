package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/store"
)

func TestDevMode_ConfigEndpoints(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.json")

	st, err := store.NewStore(filepath.Join(tmpDir, "test.db"))
	if err != nil {
		t.Fatalf("falha ao criar store: %v", err)
	}

	s := NewServerV2(nil, tmpDir, nil, st)
	s.SetConfigPath(cfgPath)

	// 1. GET /api/config inicial: developerMode deve ser false
	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/config falhou com status %d: %s", w.Code, w.Body.String())
	}

	var cfgResp configResponse
	if err := json.Unmarshal(w.Body.Bytes(), &cfgResp); err != nil {
		t.Fatalf("falha ao decodificar configResponse: %v", err)
	}
	if cfgResp.DeveloperMode {
		t.Fatalf("esperava developerMode false inicialmente")
	}
	if cfgResp.UpdateChannel != "stable" {
		t.Fatalf("esperava updateChannel stable inicialmente, obtido %s", cfgResp.UpdateChannel)
	}

	// 2. Teste de canal inválido rejeitado com 400
	invalidChannel := "invalid_channel"
	badChannelBody, _ := json.Marshal(updateConfigRequest{
		UpdateChannel: &invalidChannel,
	})
	badReq := httptest.NewRequest(http.MethodPost, "/api/config", bytes.NewReader(badChannelBody))
	badW := httptest.NewRecorder()
	s.mux.ServeHTTP(badW, badReq)
	if badW.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400 para canal inválido, obteve %d", badW.Code)
	}

	// 3. POST /api/config para ativar DeveloperMode e canal dev
	devTrue := true
	channelDev := "dev"
	updateBody, _ := json.Marshal(updateConfigRequest{
		DeveloperMode: &devTrue,
		UpdateChannel: &channelDev,
	})
	postReq := httptest.NewRequest(http.MethodPost, "/api/config", bytes.NewReader(updateBody))
	postW := httptest.NewRecorder()
	s.mux.ServeHTTP(postW, postReq)

	if postW.Code != http.StatusOK {
		t.Fatalf("POST /api/config falhou com status %d: %s", postW.Code, postW.Body.String())
	}

	var updatedResp configResponse
	if err := json.Unmarshal(postW.Body.Bytes(), &updatedResp); err != nil {
		t.Fatalf("falha ao decodificar updated configResponse: %v", err)
	}
	if !updatedResp.DeveloperMode {
		t.Fatalf("esperava developerMode true após atualização")
	}
	if updatedResp.UpdateChannel != "dev" {
		t.Fatalf("esperava updateChannel dev após atualização")
	}

	// 4. Verifica se foi gravado em disco no config.json
	diskCfg, err := config.LoadOrInit(cfgPath)
	if err != nil {
		t.Fatalf("falha ao ler config.json do disco: %v", err)
	}
	if !diskCfg.IsDeveloperMode() {
		t.Fatalf("config em disco esperava developerMode=true")
	}
	if diskCfg.GetUpdateChannel() != "dev" {
		t.Fatalf("config em disco esperava updateChannel=dev")
	}
}

func TestDevMode_WorkspaceInstructionFiles(t *testing.T) {
	tmpDir := t.TempDir()

	st, err := store.NewStore(filepath.Join(tmpDir, "test.db"))
	if err != nil {
		t.Fatalf("falha ao criar store: %v", err)
	}

	s := NewServerV2(nil, tmpDir, nil, st)

	// 1. Com developerMode=false, endpoints de instrução devem ser bloqueados com 403
	s.SetDeveloperMode(false)
	blockedReq := httptest.NewRequest(http.MethodGet, "/api/workspace/instruction-file?cwd="+tmpDir, nil)
	blockedW := httptest.NewRecorder()
	s.mux.ServeHTTP(blockedW, blockedReq)
	if blockedW.Code != http.StatusForbidden {
		t.Fatalf("esperava 403 com developerMode=false, obteve %d", blockedW.Code)
	}

	// 2. Com developerMode=true, ativa endpoints dev
	s.SetDeveloperMode(true)

	// 2a. Traversal via CWD fora da lista de diretórios permitidos (/etc) deve falhar 403
	cwdEvilReq := httptest.NewRequest(http.MethodGet, "/api/workspace/instruction-file?cwd=/etc", nil)
	cwdEvilW := httptest.NewRecorder()
	s.mux.ServeHTTP(cwdEvilW, cwdEvilReq)
	if cwdEvilW.Code != http.StatusForbidden {
		t.Fatalf("esperava 403 para cwd=/etc, obteve %d", cwdEvilW.Code)
	}

	// 2b. GET /api/workspace/instruction-file quando nenhum arquivo existe
	getReq := httptest.NewRequest(http.MethodGet, "/api/workspace/instruction-file?cwd="+tmpDir, nil)
	getW := httptest.NewRecorder()
	s.mux.ServeHTTP(getW, getReq)

	if getW.Code != http.StatusOK {
		t.Fatalf("GET /api/workspace/instruction-file falhou com %d: %s", getW.Code, getW.Body.String())
	}
	var getResp map[string]interface{}
	_ = json.Unmarshal(getW.Body.Bytes(), &getResp)
	if getResp["exists"] != false {
		t.Fatalf("esperava exists=false para arquivo ausente")
	}

	// 3. POST /api/workspace/instruction-file criando GEMINI.md
	saveBody, _ := json.Marshal(map[string]string{
		"cwd":      tmpDir,
		"filename": "GEMINI.md",
		"content":  "# Workspace Rules\nFollow project standards.",
	})
	saveReq := httptest.NewRequest(http.MethodPost, "/api/workspace/instruction-file", bytes.NewReader(saveBody))
	saveW := httptest.NewRecorder()
	s.mux.ServeHTTP(saveW, saveReq)

	if saveW.Code != http.StatusOK {
		t.Fatalf("POST /api/workspace/instruction-file falhou com %d: %s", saveW.Code, saveW.Body.String())
	}

	// 4. GET /api/workspace/instruction-file agora deve retornar GEMINI.md
	getReq2 := httptest.NewRequest(http.MethodGet, "/api/workspace/instruction-file?cwd="+tmpDir, nil)
	getW2 := httptest.NewRecorder()
	s.mux.ServeHTTP(getW2, getReq2)

	var getResp2 map[string]interface{}
	_ = json.Unmarshal(getW2.Body.Bytes(), &getResp2)
	if getResp2["exists"] != true {
		t.Fatalf("esperava exists=true após salvar")
	}
	if getResp2["content"] != "# Workspace Rules\nFollow project standards." {
		t.Fatalf("conteúdo inesperado: %v", getResp2["content"])
	}

	// 5. Teste de path traversal / filename inválido rejeitado
	badBody, _ := json.Marshal(map[string]string{
		"cwd":      tmpDir,
		"filename": "../evil.sh",
		"content":  "malicious",
	})
	badReq := httptest.NewRequest(http.MethodPost, "/api/workspace/instruction-file", bytes.NewReader(badBody))
	badW := httptest.NewRecorder()
	s.mux.ServeHTTP(badW, badReq)

	if badW.Code != http.StatusBadRequest {
		t.Fatalf("esperava status 400 para nome de arquivo inválido, obteve %d", badW.Code)
	}
}

func TestDevMode_PromptsFilteringAndDiagnostics(t *testing.T) {
	tmpDir := t.TempDir()

	st, err := store.NewStore(filepath.Join(tmpDir, "test.db"))
	if err != nil {
		t.Fatalf("falha ao criar store: %v", err)
	}

	// Insere um prompt normal do usuário e um prompt explicitamente marcado como scope="dev"
	_ = st.SaveSavedPrompt(&store.SavedPrompt{
		Title:   "Prompt Normal",
		Content: "Conteúdo normal",
		Scope:   "user",
	})
	_ = st.SaveSavedPrompt(&store.SavedPrompt{
		Title:   "Prompt Custom Dev",
		Content: "Conteúdo dev",
		Scope:   "dev",
	})

	s := NewServerV2(nil, tmpDir, nil, st)

	// 1. Com developerMode=false, prompts com scope=dev NUNCA devem ser retornados
	s.SetDeveloperMode(false)
	promptsReq := httptest.NewRequest(http.MethodGet, "/api/prompts", nil)
	promptsW := httptest.NewRecorder()
	s.mux.ServeHTTP(promptsW, promptsReq)

	var listFalse []*store.SavedPrompt
	_ = json.Unmarshal(promptsW.Body.Bytes(), &listFalse)
	foundNormal := false
	for _, p := range listFalse {
		if p.Title == "Prompt Normal" {
			foundNormal = true
		}
		if p.Scope == "dev" || p.Title == "Prompt Custom Dev" {
			t.Fatalf("prompt dev %s vazou na resposta com developerMode=false", p.Title)
		}
	}
	if !foundNormal {
		t.Fatalf("esperava encontrar Prompt Normal")
	}

	// 2. Com developerMode=true, tanto prompts dev customizados quanto seeds de sistema devem aparecer
	s.SetDeveloperMode(true)
	promptsReq2 := httptest.NewRequest(http.MethodGet, "/api/prompts", nil)
	promptsW2 := httptest.NewRecorder()
	s.mux.ServeHTTP(promptsW2, promptsReq2)

	var listTrue []*store.SavedPrompt
	_ = json.Unmarshal(promptsW2.Body.Bytes(), &listTrue)
	hasCustomDev := false
	hasSeedPlan := false
	for _, p := range listTrue {
		if p.Title == "Prompt Custom Dev" && p.Scope == "dev" {
			hasCustomDev = true
		}
		if p.Title == "/plan" && p.Scope == "dev" {
			hasSeedPlan = true
		}
	}
	if !hasCustomDev {
		t.Fatalf("esperava encontrar Prompt Custom Dev com developerMode=true")
	}
	if !hasSeedPlan {
		t.Fatalf("esperava encontrar seed /plan com developerMode=true")
	}

	// 3. Diagnóstico 1-clique deve conter o relatório formatado com dados seguros
	diagReq := httptest.NewRequest(http.MethodGet, "/api/diagnostics", nil)
	diagW := httptest.NewRecorder()
	s.mux.ServeHTTP(diagW, diagReq)

	if diagW.Code != http.StatusOK {
		t.Fatalf("GET /api/diagnostics falhou com status %d", diagW.Code)
	}
	var diagResp DiagnosticsResponse
	_ = json.Unmarshal(diagW.Body.Bytes(), &diagResp)
	if !diagResp.DeveloperMode {
		t.Fatalf("diagnostics esperava developerMode=true")
	}
	if !strings.Contains(diagResp.Report, "Relatório de Diagnóstico") {
		t.Fatalf("report de diagnóstico não gerado corretamente: %s", diagResp.Report)
	}
}
