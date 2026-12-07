package server

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"geminidesktop-go/internal/skillpacks"
	"geminidesktop-go/internal/skills"
	"geminidesktop-go/internal/skillvault"
)

type skillsAPIResponse struct {
	Skills       []skills.Skill `json:"skills"`
	UserDir      string         `json:"userDir"`
	WorkspaceDir *string        `json:"workspaceDir"`
}

func TestServer_GetSkills_NoCwd(t *testing.T) {
	tempDir := t.TempDir()
	userSkillsDir := filepath.Join(tempDir, "user_skills")
	skillDir := filepath.Join(userSkillsDir, "user-tool")
	if err := os.MkdirAll(skillDir, 0755); err != nil {
		t.Fatalf("failed to create dir: %v", err)
	}
	skillContent := `---
name: User Tool
description: Ferramenta de teste
---
`
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillContent), 0644); err != nil {
		t.Fatalf("failed to write SKILL.md: %v", err)
	}

	srv := NewServer(nil, tempDir, nil)
	srv.SetUserSkillsDir(userSkillsDir)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	res, err := http.Get(ts.URL + "/api/skills")
	if err != nil {
		t.Fatalf("GET /api/skills failed: %v", err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", res.StatusCode)
	}

	var data skillsAPIResponse
	if err := json.NewDecoder(res.Body).Decode(&data); err != nil {
		t.Fatalf("failed to decode json: %v", err)
	}

	if data.UserDir != userSkillsDir {
		t.Errorf("expected userDir %s, got %s", userSkillsDir, data.UserDir)
	}
	if data.WorkspaceDir != nil {
		t.Errorf("expected workspaceDir to be nil, got %v", *data.WorkspaceDir)
	}
	if len(data.Skills) != 1 {
		t.Fatalf("expected 1 skill, got %d", len(data.Skills))
	}
	if data.Skills[0].Slug != "user-tool" || data.Skills[0].Scope != "user" {
		t.Errorf("unexpected skill: %+v", data.Skills[0])
	}
}

func TestServer_GetSkills_WithValidAndInvalidCwd(t *testing.T) {
	tempDir := t.TempDir()
	userSkillsDir := filepath.Join(tempDir, "user_skills")
	_ = os.MkdirAll(userSkillsDir, 0755)

	wsDir := filepath.Join(tempDir, "my_workspace")
	wsSkillsDir := filepath.Join(wsDir, ".agents", "skills", "ws-tool")
	if err := os.MkdirAll(wsSkillsDir, 0755); err != nil {
		t.Fatalf("failed to create ws dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsSkillsDir, "SKILL.md"), []byte("---\nname: WS Tool\n---\n"), 0644); err != nil {
		t.Fatalf("failed to write ws SKILL.md: %v", err)
	}

	srv := NewServer(nil, tempDir, nil)
	srv.SetUserSkillsDir(userSkillsDir)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Cwd válido com .agents/skills
	reqURL := ts.URL + "/api/skills?cwd=" + url.QueryEscape(wsDir)
	res, err := http.Get(reqURL)
	if err != nil {
		t.Fatalf("GET /api/skills?cwd=... failed: %v", err)
	}
	defer res.Body.Close()

	var validData skillsAPIResponse
	if err := json.NewDecoder(res.Body).Decode(&validData); err != nil {
		t.Fatalf("failed to decode validData: %v", err)
	}

	expectedWsDir := filepath.Join(wsDir, ".agents", "skills")
	if validData.WorkspaceDir == nil || *validData.WorkspaceDir != expectedWsDir {
		t.Errorf("expected workspaceDir %s, got %v", expectedWsDir, validData.WorkspaceDir)
	}
	if len(validData.Skills) != 1 || validData.Skills[0].Slug != "ws-tool" || validData.Skills[0].Scope != "workspace" {
		t.Errorf("unexpected skills: %+v", validData.Skills)
	}

	// 2. Cwd inexistente
	invalidURL := ts.URL + "/api/skills?cwd=" + url.QueryEscape(filepath.Join(tempDir, "non_existent"))
	resInv, err := http.Get(invalidURL)
	if err != nil {
		t.Fatalf("GET /api/skills?cwd=non_existent failed: %v", err)
	}
	defer resInv.Body.Close()

	var invData skillsAPIResponse
	if err := json.NewDecoder(resInv.Body).Decode(&invData); err != nil {
		t.Fatalf("failed to decode invData: %v", err)
	}
	if invData.WorkspaceDir != nil {
		t.Errorf("expected nil workspaceDir for invalid cwd, got %v", *invData.WorkspaceDir)
	}
}

func TestServer_GetSkills_CacheTTL(t *testing.T) {
	tempDir := t.TempDir()
	userSkillsDir := filepath.Join(tempDir, "user_skills")
	_ = os.MkdirAll(userSkillsDir, 0755)

	srv := NewServer(nil, tempDir, nil)
	srv.SetUserSkillsDir(userSkillsDir)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Primeira requisição: lista vazia e popula o cache
	res, err := http.Get(ts.URL + "/api/skills")
	if err != nil {
		t.Fatalf("first GET failed: %v", err)
	}
	res.Body.Close()

	// Agora cria uma nova skill no disco
	newSkillDir := filepath.Join(userSkillsDir, "cached-tool")
	if err := os.MkdirAll(newSkillDir, 0755); err != nil {
		t.Fatalf("failed to create dir: %v", err)
	}
	_ = os.WriteFile(filepath.Join(newSkillDir, "SKILL.md"), []byte("---\nname: Cached Tool\n---\n"), 0644)

	// Segunda requisição imediata: deve retornar a resposta cacheada (0 skills)
	res2, err := http.Get(ts.URL + "/api/skills")
	if err != nil {
		t.Fatalf("second GET failed: %v", err)
	}
	var cachedData skillsAPIResponse
	_ = json.NewDecoder(res2.Body).Decode(&cachedData)
	res2.Body.Close()

	if len(cachedData.Skills) != 0 {
		t.Errorf("expected 0 skills due to cache TTL, got %d", len(cachedData.Skills))
	}

	// Limpar o cache ou avançar o tempo e verificar atualização
	srv.ClearSkillsCache()
	res3, err := http.Get(ts.URL + "/api/skills")
	if err != nil {
		t.Fatalf("third GET failed: %v", err)
	}
	var freshData skillsAPIResponse
	_ = json.NewDecoder(res3.Body).Decode(&freshData)
	res3.Body.Close()

	if len(freshData.Skills) != 1 {
		t.Errorf("expected 1 skill after cache clear, got %d", len(freshData.Skills))
	}
}

func TestServer_SkillPacks_SyncAndToggle(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("juridico-contratos/SKILL.md")
	_, _ = w.Write([]byte("---\nname: Análise de Contratos\ndescription: Revisa cláusulas\n---\n# Contratos\n"))
	_ = zw.Close()
	zipBytes := buf.Bytes()
	sum := sha256.Sum256(zipBytes)
	zipSha := hex.EncodeToString(sum[:])

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/skills/manifest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"plan":   "pro",
				"groups": []map[string]string{{"slug": "juridico", "name": "Jurídico"}},
				"packs": []map[string]any{
					{
						"slug":        "juridico-opt",
						"name":        "Jurídico Contratos",
						"version":     "1.0.0",
						"sha256":      zipSha,
						"size":        len(zipBytes),
						"minPlan":     "free",
						"unlocked":    true,
						"required":    false,
						"groups":      []string{"juridico"},
						"downloadUrl": "/api/skills/download/juridico-opt",
						"skills":      []map[string]string{{"slug": "juridico-contratos", "name": "Análise de Contratos", "description": "Revisa cláusulas"}},
					},
				},
				"syncHash": "hash-1",
			})
		case "/api/skills/download/juridico-opt":
			_, _ = w.Write(zipBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer backend.Close()

	tmp := t.TempDir()
	srv := NewServer(nil, tmp, nil)
	srv.SetUserSkillsDir(filepath.Join(tmp, "user-skills"))
	srv.SetSkillPacksManager(skillpacks.New(skillpacks.Config{
		BaseURL:  backend.URL,
		StateDir: filepath.Join(tmp, "managed"),
		Auth: func() (skillpacks.AuthPayload, bool) {
			return skillpacks.AuthPayload{Email: "adv@exemplo.com"}, true
		},
	}))

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Sync
	res, err := http.Post(ts.URL+"/api/skills/sync", "application/json", nil)
	if err != nil {
		t.Fatalf("POST /api/skills/sync: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200 em sync, obteve %d", res.StatusCode)
	}

	// 2. Toggle ON no pacote opcional
	res2, err := http.Post(ts.URL+"/api/skills/packs/juridico-opt/toggle", "application/json", bytes.NewBufferString(`{"enabled":true}`))
	if err != nil {
		t.Fatalf("POST toggle: %v", err)
	}
	res2.Body.Close()
	if res2.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200 em toggle, obteve %d", res2.StatusCode)
	}

	// 3. GET /api/skills devolve a skill gerenciada e o grupo
	res3, err := http.Get(ts.URL + "/api/skills")
	if err != nil {
		t.Fatalf("GET /api/skills: %v", err)
	}
	defer res3.Body.Close()
	var body SkillsResponse
	if err := json.NewDecoder(res3.Body).Decode(&body); err != nil {
		t.Fatalf("decode /api/skills: %v", err)
	}
	if len(body.Groups) != 1 || body.Groups[0].Slug != "juridico" {
		t.Fatalf("esperava grupo juridico, obteve: %+v", body.Groups)
	}
	if len(body.Skills) != 1 || body.Skills[0].Scope != "managed" || body.Skills[0].PackSlug != "juridico-opt" {
		t.Fatalf("esperava 1 skill managed do pacote juridico-opt, obteve: %+v", body.Skills)
	}
}

func TestServer_SkillVault_SaveStatusAndDelete(t *testing.T) {
	tmp := t.TempDir()
	userSkills := filepath.Join(tmp, "user-skills")
	skDir := filepath.Join(userSkills, "erp-login")
	if err := os.MkdirAll(skDir, 0o755); err != nil {
		t.Fatal(err)
	}
	skContent := "---\nname: ERP Login\ndescription: Faz login\nsecrets:\n  - id: 1\n    label: Senha\n    type: password\n    required: true\n---\nUse {{VAULT:1}}\n"
	if err := os.WriteFile(filepath.Join(skDir, "SKILL.md"), []byte(skContent), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(nil, tmp, nil)
	srv.SetUserSkillsDir(userSkills)
	srv.SetSkillVault(skillvault.New(filepath.Join(tmp, "vault")))
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Inicialmente não configurado
	res, err := http.Get(ts.URL + "/api/skills")
	if err != nil {
		t.Fatal(err)
	}
	var st1 SkillsResponse
	_ = json.NewDecoder(res.Body).Decode(&st1)
	res.Body.Close()
	if len(st1.Skills) != 1 || len(st1.Skills[0].Secrets) != 1 || st1.Skills[0].Secrets[0].Configured {
		t.Fatalf("esperava 1 segredo pendente, obteve: %+v", st1.Skills)
	}

	// 2. Salvar no Vault via POST /api/skills/vault
	saveRes, err := http.Post(ts.URL+"/api/skills/vault", "application/json", bytes.NewBufferString(`{"skillSlug":"erp-login","id":1,"value":"minha-senha-secreta"}`))
	if err != nil {
		t.Fatal(err)
	}
	saveRes.Body.Close()
	if saveRes.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200 ao salvar no Vault, obteve %d", saveRes.StatusCode)
	}

	// 3. GET /api/skills marca configured=true e nunca devolve o valor
	res2, err := http.Get(ts.URL + "/api/skills")
	if err != nil {
		t.Fatal(err)
	}
	var rawBuf bytes.Buffer
	_, _ = rawBuf.ReadFrom(res2.Body)
	res2.Body.Close()
	if bytes.Contains(rawBuf.Bytes(), []byte("minha-senha-secreta")) {
		t.Fatalf("GET /api/skills vazou a senha do Vault!")
	}
	var st2 SkillsResponse
	_ = json.Unmarshal(rawBuf.Bytes(), &st2)
	if !st2.Skills[0].Secrets[0].Configured {
		t.Fatalf("esperava configured=true após salvar")
	}

	// 4. DELETE /api/skills/vault remove a credencial
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/skills/vault", bytes.NewBufferString(`{"skillSlug":"erp-login","id":1}`))
	delReq.Header.Set("Content-Type", "application/json")
	delRes, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	delRes.Body.Close()
	if delRes.StatusCode != http.StatusOK {
		t.Fatalf("esperava 200 ao deletar do Vault, obteve %d", delRes.StatusCode)
	}

	res3, err := http.Get(ts.URL + "/api/skills")
	if err != nil {
		t.Fatal(err)
	}
	var st3 SkillsResponse
	_ = json.NewDecoder(res3.Body).Decode(&st3)
	res3.Body.Close()
	if st3.Skills[0].Secrets[0].Configured {
		t.Fatalf("esperava configured=false após DELETE")
	}
}
