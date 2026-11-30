package skillsmgr_test

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/edsonmsantos/browser-bridge/skillsmgr"
)

func TestSkillsMgr_ListAndInstallFromDir(t *testing.T) {
	// Cria uma fonte fake de skills
	sourceDir := t.TempDir()
	skill1Dir := filepath.Join(sourceDir, "skill-one")
	_ = os.MkdirAll(skill1Dir, 0755)
	_ = os.WriteFile(filepath.Join(skill1Dir, "SKILL.md"), []byte("# Skill One"), 0644)
	_ = os.WriteFile(filepath.Join(skill1Dir, "asset.txt"), []byte("asset 1"), 0644)

	skill2Dir := filepath.Join(sourceDir, "skill-two")
	_ = os.MkdirAll(skill2Dir, 0755)
	_ = os.WriteFile(filepath.Join(skill2Dir, "SKILL.md"), []byte("# Skill Two"), 0644)

	intoDir := t.TempDir()

	// 1. List antes da instalação
	list, err := skillsmgr.ListSkills(sourceDir, intoDir)
	if err != nil {
		t.Fatalf("falha ao listar skills: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("esperava 2 skills, obteve %d", len(list))
	}
	for _, s := range list {
		if s.Installed {
			t.Errorf("skill %s não deveria constar instalada", s.Name)
		}
	}

	// 2. Instala apenas skill-one
	installed, err := skillsmgr.InstallSkills(skillsmgr.InstallOptions{
		From:  sourceDir,
		Into:  intoDir,
		Names: []string{"skill-one"},
	})
	if err != nil {
		t.Fatalf("falha ao instalar skill-one: %v", err)
	}
	if len(installed) != 1 || installed[0] != "skill-one" {
		t.Fatalf("esperava [skill-one] instalado, obteve %v", installed)
	}

	// Confere se arquivo foi copiado
	content, readErr := os.ReadFile(filepath.Join(intoDir, "skill-one", "SKILL.md"))
	if readErr != nil || string(content) != "# Skill One" {
		t.Fatalf("SKILL.md não confere: %v", readErr)
	}
	asset, readErr := os.ReadFile(filepath.Join(intoDir, "skill-one", "asset.txt"))
	if readErr != nil || string(asset) != "asset 1" {
		t.Fatalf("asset.txt não confere: %v", readErr)
	}

	// 3. List após instalação: skill-one deve constar instalada, skill-two não
	list, err = skillsmgr.ListSkills(sourceDir, intoDir)
	if err != nil {
		t.Fatalf("falha ao listar skills: %v", err)
	}
	for _, s := range list {
		if s.Name == "skill-one" && !s.Installed {
			t.Errorf("skill-one deveria constar instalada")
		}
		if s.Name == "skill-two" && s.Installed {
			t.Errorf("skill-two não deveria constar instalada")
		}
	}

	// 4. Instalar novamente sem --force deve falhar
	_, err = skillsmgr.InstallSkills(skillsmgr.InstallOptions{
		From:  sourceDir,
		Into:  intoDir,
		Names: []string{"skill-one"},
		Force: false,
	})
	if err == nil {
		t.Fatal("esperava erro ao tentar sobrescrever sem --force")
	}

	// 5. Instalar com --force deve sobrescrever com sucesso
	_, err = skillsmgr.InstallSkills(skillsmgr.InstallOptions{
		From:  sourceDir,
		Into:  intoDir,
		Names: []string{"skill-one"},
		Force: true,
	})
	if err != nil {
		t.Fatalf("esperava sucesso com --force: %v", err)
	}
}

func TestSkillsMgr_InstallFromZip(t *testing.T) {
	zipDir := t.TempDir()
	zipPath := filepath.Join(zipDir, "skills.zip")

	// Cria arquivo zip com uma skill
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("falha ao criar zip: %v", err)
	}
	zw := zip.NewWriter(zf)

	w1, _ := zw.Create("my-zip-skill/SKILL.md")
	_, _ = w1.Write([]byte("# My Zip Skill"))
	w2, _ := zw.Create("my-zip-skill/sub/file.txt")
	_, _ = w2.Write([]byte("subfile"))

	_ = zw.Close()
	_ = zf.Close()

	intoDir := t.TempDir()

	list, err := skillsmgr.ListSkills(zipPath, intoDir)
	if err != nil {
		t.Fatalf("falha ao listar do zip: %v", err)
	}
	if len(list) != 1 || list[0].Name != "my-zip-skill" {
		t.Fatalf("esperava my-zip-skill listada do zip, obteve %+v", list)
	}

	installed, err := skillsmgr.InstallSkills(skillsmgr.InstallOptions{
		From: zipPath,
		Into: intoDir,
		All:  true,
	})
	if err != nil {
		t.Fatalf("falha ao instalar do zip: %v", err)
	}
	if len(installed) != 1 || installed[0] != "my-zip-skill" {
		t.Fatalf("esperava my-zip-skill instalado do zip, obteve %+v", installed)
	}

	data, err := os.ReadFile(filepath.Join(intoDir, "my-zip-skill", "sub", "file.txt"))
	if err != nil || string(data) != "subfile" {
		t.Fatalf("arquivo do subdiretório do zip não extraído corretamente: %v", err)
	}
}

func TestSkillsMgr_EmptySourceGivesInstruction(t *testing.T) {
	emptyDir := t.TempDir()
	nonExistent := filepath.Join(emptyDir, "does-not-exist")
	intoDir := t.TempDir()

	list, err := skillsmgr.ListSkills(nonExistent, intoDir)
	if err == nil && len(list) > 0 {
		t.Fatalf("esperava lista vazia ou erro, obteve %d itens", len(list))
	}
	if err != nil && !strings.Contains(err.Error(), "--from") {
		t.Fatalf("erro deve conter instrução sobre --from: %v", err)
	}
}
