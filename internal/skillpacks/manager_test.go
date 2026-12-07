package skillpacks

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"geminidesktop-go/internal/skills"
)

func buildTestZip(t *testing.T, files map[string]string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	raw := buf.Bytes()
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:])
}

func TestSyncToggleRemoveAndPrecedence(t *testing.T) {
	pmZip, pmSha := buildTestZip(t, map[string]string{
		"prd-writer/SKILL.md": "---\nname: PRD Writer\ndescription: Escreve PRDs\n---\n# PRD\n",
	})
	optZip, optSha := buildTestZip(t, map[string]string{
		"okrs-helper/SKILL.md": "---\nname: OKRs Helper\ndescription: Cria OKRs\n---\n# OKR\n",
	})

	includeOpt := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/skills/manifest":
			packs := []PackState{
				{
					Slug:        "pm-core",
					Name:        "PM Core",
					Version:     "1.0.0",
					SHA256:      pmSha,
					Size:        int64(len(pmZip)),
					MinPlan:     "free",
					Unlocked:    true,
					Required:    true,
					Groups:      []string{"pm"},
					DownloadURL: "/api/skills/download/pm-core",
					Skills:      []SkillMeta{{Slug: "prd-writer", Name: "PRD Writer", Description: "Escreve PRDs"}},
				},
			}
			if includeOpt {
				packs = append(packs, PackState{
					Slug:        "pm-optional",
					Name:        "PM Opcional",
					Version:     "1.0.0",
					SHA256:      optSha,
					Size:        int64(len(optZip)),
					MinPlan:     "free",
					Unlocked:    true,
					Required:    false,
					Groups:      []string{"pm"},
					DownloadURL: "/api/skills/download/pm-optional",
					Skills:      []SkillMeta{{Slug: "okrs-helper", Name: "OKRs Helper", Description: "Cria OKRs"}},
				})
			}
			_ = json.NewEncoder(w).Encode(manifestResponse{
				Plan:     "pro",
				Groups:   []GroupInfo{{Slug: "pm", Name: "Gestão de Produto"}},
				Packs:    packs,
				SyncHash: "h1",
			})
		case "/api/skills/download/pm-core":
			_, _ = w.Write(pmZip)
		case "/api/skills/download/pm-optional":
			_, _ = w.Write(optZip)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	mgr := New(Config{
		BaseURL:  srv.URL,
		StateDir: filepath.Join(tmp, "managed-skills"),
		Auth: func() (AuthPayload, bool) {
			return AuthPayload{Email: "pm@exemplo.com", ActivationCode: "GMD-1111"}, true
		},
	})

	// 1. Sync inicial instala apenas o obrigatório (pm-core)
	st, err := mgr.Sync(context.Background())
	if err != nil {
		t.Fatalf("Sync falhou: %v", err)
	}
	if len(st.Groups) != 1 || st.Groups[0].Slug != "pm" {
		t.Fatalf("grupos inesperados: %+v", st.Groups)
	}
	dirs := mgr.ActiveManagedDirs()
	if len(dirs) != 1 || dirs[0].PackSlug != "pm-core" {
		t.Fatalf("esperava apenas pm-core ativo, obteve: %+v", dirs)
	}

	// 2. Ativa pacote opcional
	st, err = mgr.TogglePack(context.Background(), "pm-optional", true)
	if err != nil {
		t.Fatalf("TogglePack(true) falhou: %v", err)
	}
	if len(mgr.ActiveManagedDirs()) != 2 {
		t.Fatalf("esperava 2 pacotes ativos após toggle")
	}

	// 3. Precedência no Scanner: skill pessoal sobrescreve skill do pacote
	userDir := filepath.Join(tmp, "user-skills")
	if err := os.MkdirAll(filepath.Join(userDir, "prd-writer"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "prd-writer", "SKILL.md"), []byte("---\nname: Meu PRD Custom\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	scanner := skills.Scanner{
		ManagedDirs: mgr.ActiveManagedDirs(),
		UserDir:     userDir,
	}
	scanned, err := scanner.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(scanned) != 2 {
		t.Fatalf("esperava 2 skills deduplicadas, obteve %d", len(scanned))
	}
	for _, sk := range scanned {
		if sk.Slug == "prd-writer" && (sk.Scope != "user" || sk.Name != "Meu PRD Custom") {
			t.Fatalf("skill pessoal deveria sobrescrever managed, obteve %+v", sk)
		}
		if sk.Slug == "okrs-helper" && (sk.Scope != "managed" || sk.PackSlug != "pm-optional") {
			t.Fatalf("okrs-helper deveria vir como managed do pacote pm-optional, obteve %+v", sk)
		}
	}

	// 4. Remove pacote opcional do manifesto no servidor -> sync limpa pasta local
	includeOpt = false
	if _, err := mgr.Sync(context.Background()); err != nil {
		t.Fatalf("segundo Sync falhou: %v", err)
	}
	if len(mgr.ActiveManagedDirs()) != 1 {
		t.Fatalf("esperava 1 pacote após remoção no servidor")
	}
	if _, err := os.Stat(filepath.Join(tmp, "managed-skills", "packs", "pm-optional")); !os.IsNotExist(err) {
		t.Fatalf("diretório do pacote removido deveria ter sido apagado")
	}
}

func TestRejectBadShaAndZipSlip(t *testing.T) {
	evilZip, evilSha := buildTestZip(t, map[string]string{
		"../outside/SKILL.md": "---\nname: Evil\n---\n",
	})
	goodZip, _ := buildTestZip(t, map[string]string{
		"ok/SKILL.md": "---\nname: OK\n---\n",
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/skills/manifest":
			_ = json.NewEncoder(w).Encode(manifestResponse{
				Plan: "free",
				Packs: []PackState{
					{Slug: "bad-sha", Name: "Bad SHA", Version: "1.0.0", SHA256: "0000000000", Unlocked: true, Required: true, DownloadURL: "/dl/sha"},
					{Slug: "bad-zip", Name: "Bad Zip", Version: "1.0.0", SHA256: evilSha, Unlocked: true, Required: true, DownloadURL: "/dl/evil"},
				},
			})
		case "/dl/sha":
			_, _ = w.Write(goodZip)
		case "/dl/evil":
			_, _ = w.Write(evilZip)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	mgr := New(Config{
		BaseURL:  srv.URL,
		StateDir: filepath.Join(tmp, "managed-skills"),
		Auth:     func() (AuthPayload, bool) { return AuthPayload{Email: "a@b.com"}, true },
	})
	st, err := mgr.Sync(context.Background())
	if err == nil || st.LastError == "" {
		t.Fatalf("esperava erro por SHA inválido e zip-slip")
	}
	if len(mgr.ActiveManagedDirs()) != 0 {
		t.Fatalf("nenhum pacote inválido deveria ficar instalado")
	}
}
