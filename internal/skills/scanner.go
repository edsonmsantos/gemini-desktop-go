package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"geminidesktop-go/internal/skillvault"
	"gopkg.in/yaml.v3"
)

// SkillSecret descreve um campo do Vault declarado por uma skill (sem o valor).
type SkillSecret struct {
	skillvault.SecretSpec `yaml:",inline"`
	Configured            bool `yaml:"-" json:"configured"`
}

// Skill representa uma skill escaneada do host ou workspace
type Skill struct {
	Slug        string        `json:"slug"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Scope       string        `json:"scope"` // "managed", "user" ou "workspace"
	Path        string        `json:"path"`
	PackSlug    string        `json:"packSlug,omitempty"`
	PackName    string        `json:"packName,omitempty"`
	Secrets     []SkillSecret `json:"secrets,omitempty"`
}

// ManagedDir descreve um diretório de skills provisionado por um pacote.
type ManagedDir struct {
	Dir      string
	PackSlug string
	PackName string
}

// Scanner varre diretórios de skills gerenciados, de usuário e de workspace.
type Scanner struct {
	ManagedDirs  []ManagedDir
	UserDir      string
	WorkspaceDir string
	Warnings     []string
}

type frontmatter struct {
	Name        string                  `yaml:"name"`
	Description string                  `yaml:"description"`
	Secrets     []skillvault.SecretSpec `yaml:"secrets"`
}

// Scan executa a varredura nas pastas configuradas e retorna as skills deduplicadas
func (s *Scanner) Scan() ([]Skill, error) {
	skillsMap := make(map[string]Skill)

	// 1. Escanear pacotes gerenciados (menor precedência: user/workspace sobrescrevem)
	for _, md := range s.ManagedDirs {
		if strings.TrimSpace(md.Dir) != "" {
			s.scanDir(md.Dir, "managed", md.PackSlug, md.PackName, skillsMap)
		}
	}

	// 2. Escanear escopo user (global)
	if s.UserDir != "" {
		s.scanDir(s.UserDir, "user", "", "", skillsMap)
	}

	// 3. Escanear escopo workspace (substitui user/managed em caso de colisão de slug)
	if s.WorkspaceDir != "" {
		s.scanDir(s.WorkspaceDir, "workspace", "", "", skillsMap)
	}

	result := make([]Skill, 0, len(skillsMap))
	for _, sk := range skillsMap {
		result = append(result, sk)
	}

	// Ordenar alfabeticamente por slug
	sort.Slice(result, func(i, j int) bool {
		return strings.ToLower(result[i].Slug) < strings.ToLower(result[j].Slug)
	})

	return result, nil
}

func (s *Scanner) scanDir(dir string, scope string, packSlug string, packName string, targetMap map[string]Skill) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		// Diretório inexistente ou inacessível é ignorado sem erro fatal
		return
	}

	for _, entry := range entries {
		// Arquivos soltos na raiz das skills são ignorados; apenas subdiretórios são processados
		if !entry.IsDir() {
			continue
		}

		slug := entry.Name()
		// Ignorar entradas ocultas ou especiais
		if strings.HasPrefix(slug, ".") {
			continue
		}

		skillFile := filepath.Join(dir, slug, "SKILL.md")
		info, err := os.Stat(skillFile)
		if err != nil || info.IsDir() {
			// Subdiretório sem SKILL.md é ignorado
			continue
		}

		data, err := os.ReadFile(skillFile)
		if err != nil {
			s.Warnings = append(s.Warnings, "falha ao ler "+skillFile+": "+err.Error())
			continue
		}

		name, desc, secrets := parseFrontmatter(slug, data)

		targetMap[slug] = Skill{
			Slug:        slug,
			Name:        name,
			Description: desc,
			Scope:       scope,
			Path:        skillFile,
			PackSlug:    packSlug,
			PackName:    packName,
			Secrets:     secrets,
		}
	}
}

func parseFrontmatter(slug string, data []byte) (name string, desc string, secrets []SkillSecret) {
	// Padrão tolerante
	name = slug
	desc = ""

	content := strings.ReplaceAll(string(data), "\r\n", "\n")
	trimmed := strings.TrimLeft(content, " \t\n")
	if strings.HasPrefix(trimmed, "---") {
		afterFirst := trimmed[3:]
		if len(afterFirst) > 0 && afterFirst[0] == '\n' {
			afterFirst = afterFirst[1:]
		}

		secondIdx := strings.Index(afterFirst, "\n---")
		if secondIdx == -1 && strings.HasPrefix(afterFirst, "---") {
			secondIdx = 0
		}
		if secondIdx != -1 {
			yamlBlock := afterFirst[:secondIdx]
			var fm frontmatter
			if err := yaml.Unmarshal([]byte(yamlBlock), &fm); err == nil {
				if strings.TrimSpace(fm.Name) != "" {
					name = strings.TrimSpace(fm.Name)
				}
				if strings.TrimSpace(fm.Description) != "" {
					desc = strings.TrimSpace(fm.Description)
				}
				seen := make(map[int]bool, len(fm.Secrets))
				for _, sp := range fm.Secrets {
					if sp.ID <= 0 || seen[sp.ID] {
						continue
					}
					seen[sp.ID] = true
					if strings.TrimSpace(sp.Label) == "" {
						sp.Label = "Credencial #" + strings.TrimSpace(strings.ReplaceAll(sp.Type, "_", " "))
						if sp.Label == "Credencial #" {
							sp.Label = "Credencial"
						}
					}
					if sp.Type != "text" && sp.Type != "password" {
						sp.Type = "password"
					}
					secrets = append(secrets, SkillSecret{SecretSpec: sp})
				}
			}
		}
	}

	// Fallback: se o corpo usar {{VAULT:N}} sem declarar no frontmatter, infere o campo.
	known := make(map[int]bool, len(secrets))
	for _, s := range secrets {
		known[s.ID] = true
	}
	for _, ref := range skillvault.ExtractRefs(content) {
		if ref.SkillSlug != "" && ref.SkillSlug != strings.ToLower(slug) {
			continue
		}
		if known[ref.ID] {
			continue
		}
		known[ref.ID] = true
		secrets = append(secrets, SkillSecret{
			SecretSpec: skillvault.SecretSpec{
				ID:       ref.ID,
				Label:    fmt.Sprintf("Credencial #%d", ref.ID),
				Type:     "password",
				Required: true,
			},
		})
	}
	sort.Slice(secrets, func(i, j int) bool { return secrets[i].ID < secrets[j].ID })

	return name, desc, secrets
}

// BuildVaultSpecs extrai o mapa (skillSlug -> id -> SecretSpec) de uma lista
// de skills escaneadas para validar allowed_domains e labels na execução.
func BuildVaultSpecs(list []Skill) map[string]map[int]skillvault.SecretSpec {
	out := make(map[string]map[int]skillvault.SecretSpec)
	for _, sk := range list {
		if len(sk.Secrets) == 0 {
			continue
		}
		slug := strings.ToLower(strings.TrimSpace(sk.Slug))
		if out[slug] == nil {
			out[slug] = make(map[int]skillvault.SecretSpec, len(sk.Secrets))
		}
		for _, sec := range sk.Secrets {
			out[slug][sec.ID] = sec.SecretSpec
		}
	}
	return out
}
