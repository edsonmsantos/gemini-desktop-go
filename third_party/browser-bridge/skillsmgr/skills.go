package skillsmgr

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/edsonmsantos/browser-bridge/relay"
)

type SkillInfo struct {
	Name          string `json:"name"`
	SourcePath    string `json:"sourcePath"`
	Installed     bool   `json:"installed"`
	InstalledPath string `json:"installedPath"`
}

type InstallOptions struct {
	From  string
	Into  string
	Names []string
	All   bool
	Force bool
}

// DefaultSkillsSource determina a pasta de origem padrão (./skill ou ~/.browser-bridge/skills).
func DefaultSkillsSource() string {
	if fi, err := os.Stat("skill"); err == nil && fi.IsDir() {
		return "skill"
	}
	baseSkills := filepath.Join(relay.BaseDir(), "skills")
	if fi, err := os.Stat(baseSkills); err == nil && fi.IsDir() {
		return baseSkills
	}
	return "skill"
}

// DefaultInstallDir retorna ~/.agents/skills/
func DefaultInstallDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ".agents/skills"
	}
	return filepath.Join(home, ".agents", "skills")
}

// ListSkills lista as skills disponíveis na fonte e indica quais já estão instaladas.
func ListSkills(from, into string) ([]SkillInfo, error) {
	if from == "" {
		from = DefaultSkillsSource()
	}
	if into == "" {
		into = DefaultInstallDir()
	}

	fi, err := os.Stat(from)
	if err != nil {
		return nil, fmt.Errorf("fonte de skills %q não encontrada. Use --from <dir|zip> para indicar o diretório ou pacote .zip das skills: %w", from, err)
	}

	var results []SkillInfo

	if !fi.IsDir() && (strings.HasSuffix(strings.ToLower(from), ".zip") || isZip(from)) {
		// Fonte é arquivo ZIP
		zr, err := zip.OpenReader(from)
		if err != nil {
			return nil, fmt.Errorf("falha ao abrir zip de skills: %w", err)
		}
		defer zr.Close()

		skillsMap := make(map[string]bool)
		for _, f := range zr.File {
			parts := strings.Split(strings.Trim(f.Name, "/"), "/")
			if len(parts) >= 2 && parts[len(parts)-1] == "SKILL.md" {
				skillName := parts[0]
				skillsMap[skillName] = true
			}
		}

		for name := range skillsMap {
			installedPath := filepath.Join(into, name)
			installed := false
			if _, err := os.Stat(filepath.Join(installedPath, "SKILL.md")); err == nil {
				installed = true
			}
			results = append(results, SkillInfo{
				Name:          name,
				SourcePath:    from,
				Installed:     installed,
				InstalledPath: installedPath,
			})
		}
	} else {
		// Fonte é diretório
		entries, err := os.ReadDir(from)
		if err != nil {
			return nil, fmt.Errorf("falha ao ler diretório de skills: %w", err)
		}

		for _, e := range entries {
			if e.IsDir() {
				skillDir := filepath.Join(from, e.Name())
				if _, err := os.Stat(filepath.Join(skillDir, "SKILL.md")); err == nil {
					installedPath := filepath.Join(into, e.Name())
					installed := false
					if _, err := os.Stat(filepath.Join(installedPath, "SKILL.md")); err == nil {
						installed = true
					}
					results = append(results, SkillInfo{
						Name:          e.Name(),
						SourcePath:    skillDir,
						Installed:     installed,
						InstalledPath: installedPath,
					})
				}
			}
		}
	}

	return results, nil
}

func isZip(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 4)
	if n, _ := f.Read(buf); n == 4 {
		return buf[0] == 0x50 && buf[1] == 0x4b && buf[2] == 0x03 && buf[3] == 0x04
	}
	return false
}

// InstallSkills copia as pastas das skills para o diretório de destino (~/.agents/skills/ ou --into).
func InstallSkills(opts InstallOptions) ([]string, error) {
	if opts.From == "" {
		opts.From = DefaultSkillsSource()
	}
	if opts.Into == "" {
		opts.Into = DefaultInstallDir()
	}

	available, err := ListSkills(opts.From, opts.Into)
	if err != nil {
		return nil, err
	}

	if len(available) == 0 {
		return nil, fmt.Errorf("nenhuma skill disponível na fonte %q", opts.From)
	}

	targets := make(map[string]bool)
	if opts.All {
		for _, s := range available {
			targets[s.Name] = true
		}
	} else {
		if len(opts.Names) == 0 {
			return nil, fmt.Errorf("especifique --name <skill> ou --all")
		}
		for _, n := range opts.Names {
			targets[n] = true
		}
	}

	fi, err := os.Stat(opts.From)
	if err != nil {
		return nil, err
	}

	var installed []string

	if !fi.IsDir() && (strings.HasSuffix(strings.ToLower(opts.From), ".zip") || isZip(opts.From)) {
		// Instalação a partir de arquivo ZIP
		zr, err := zip.OpenReader(opts.From)
		if err != nil {
			return nil, err
		}
		defer zr.Close()

		for name := range targets {
			targetDir := filepath.Join(opts.Into, name)
			if _, err := os.Stat(filepath.Join(targetDir, "SKILL.md")); err == nil && !opts.Force {
				return nil, fmt.Errorf("skill %q já está instalada em %s. Use --force para sobrescrever", name, targetDir)
			}
		}

		for _, f := range zr.File {
			parts := strings.Split(strings.Trim(f.Name, "/"), "/")
			if len(parts) == 0 {
				continue
			}
			skillName := parts[0]
			if !targets[skillName] {
				continue
			}

			relPath := strings.Join(parts[1:], string(filepath.Separator))
			if relPath == "" && f.FileInfo().IsDir() {
				_ = os.MkdirAll(filepath.Join(opts.Into, skillName), 0755)
				continue
			}

			destPath := filepath.Join(opts.Into, skillName, relPath)
			if f.FileInfo().IsDir() {
				_ = os.MkdirAll(destPath, 0755)
				continue
			}

			_ = os.MkdirAll(filepath.Dir(destPath), 0755)
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			outFile, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
			if err != nil {
				rc.Close()
				return nil, err
			}
			_, copyErr := io.Copy(outFile, rc)
			rc.Close()
			outFile.Close()
			if copyErr != nil {
				return nil, copyErr
			}
		}

		for name := range targets {
			installed = append(installed, name)
		}

	} else {
		// Instalação a partir de diretório
		for name := range targets {
			sourceDir := filepath.Join(opts.From, name)
			if _, err := os.Stat(sourceDir); err != nil {
				return nil, fmt.Errorf("skill %q não encontrada na fonte %s", name, opts.From)
			}
			targetDir := filepath.Join(opts.Into, name)
			if _, err := os.Stat(filepath.Join(targetDir, "SKILL.md")); err == nil && !opts.Force {
				return nil, fmt.Errorf("skill %q já está instalada em %s. Use --force para sobrescrever", name, targetDir)
			}

			if err := copyDir(sourceDir, targetDir); err != nil {
				return nil, fmt.Errorf("falha ao copiar skill %q: %w", name, err)
			}
			installed = append(installed, name)
		}
	}

	return installed, nil
}

func copyDir(src, dst string) error {
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}

	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())

		if entry.IsDir() {
			if err := copyDir(srcPath, dstPath); err != nil {
				return err
			}
		} else {
			if err := copyFile(srcPath, dstPath); err != nil {
				return err
			}
		}
	}

	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, in)
	return err
}
