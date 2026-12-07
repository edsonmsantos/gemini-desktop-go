package systemprompt

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"geminidesktop-go/internal/skills"
)

// Section representa uma seção nomeada e ordenada do system prompt.
type Section struct {
	Name  string
	Order int
	Text  string
}

// GoalSection retorna a seção com o objetivo durável da conversa, quando definido.
// O objetivo orienta o trabalho ao longo de múltiplos turnos.
func GoalSection(goal string) []Section {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return nil
	}
	return []Section{
		{
			Name:  "goal:objective",
			Order: 440,
			Text: "## Objetivo da conversa\n" +
				"O usuário definiu este objetivo para o trabalho atual. Mantenha-o em mente em cada turno e " +
				"oriente suas ações para concluí-lo, sem pedir que o usuário o repita:\n\n" +
				goal,
		},
	}
}

// PlanModeSections retorna as seções `plan:policy` e `plan:status` quando o Modo Plano
// está ativo (ou já foi usado nesta conversa), seguindo o padrão do deepseek-harness.
func PlanModeSections(active bool) []Section {
	if !active {
		return nil
	}
	return []Section{
		{
			Name:  "plan:policy",
			Order: 450,
			Text: "## Modo Plano (Ativo)\n" +
				"Você está em **Modo Plano**. Antes de executar alterações destrutivas ou implementar código definitivo:\n" +
				"1. Explore o repositório/contexto apenas com ferramentas de leitura e pesquisa.\n" +
				"2. Clarifique dúvidas críticas com `ask_user_question` se houver ambiguidades reais.\n" +
				"3. Estruture um plano técnico concreto e completo em Markdown iniciando com `# <Título>`.\n" +
				"4. Quando o plano estiver pronto para aprovação do usuário, chame `exit_plan_mode` passando o plano completo em `plan`.",
		},
		{
			Name:  "plan:status",
			Order: 451,
			Text:  "Plan mode is active. Follow the plan-mode instructions until the user approves the plan via `exit_plan_mode` or sends `/plan off`.",
		},
	}
}

// Options configura a montagem do prompt de sistema compartilhado.
type Options struct {
	CWD              string
	UserSkillsDir    string
	ManagedSkillDirs []skills.ManagedDir
	ExtraSections    []Section
	MCPInstructions  []string
}

// Build monta o system prompt ordenado a partir do ambiente, instruções
// compartilhadas (~/.geminidesktop/AGENTS.md, ~/.gemini/AGENTS.md, workspace)
// e catálogo de skills (~/.agents/skills).
func Build(opts Options) string {
	sections := []Section{
		{
			Name:  "harness-identity",
			Order: -1000,
			Text: "Você é o assistente de IA do Gemini Desktop (motor nativo). " +
				"Responda com precisão, baseando-se exclusivamente em arquivos e saídas de ferramentas realmente observadas neste ambiente. " +
				"Sempre inspecione arquivos ou execute verificações antes de afirmar detalhes técnicos.",
		},
		{
			Name:  "runtime-context",
			Order: 100,
			Text:  buildRuntimeContext(opts.CWD),
		},
	}

	if globalInstr := loadGlobalInstructions(); globalInstr != "" {
		sections = append(sections, Section{
			Name:  "global-instructions",
			Order: 200,
			Text:  globalInstr,
		})
	}

	if wsInstr := loadWorkspaceInstructions(opts.CWD); wsInstr != "" {
		sections = append(sections, Section{
			Name:  "workspace-instructions",
			Order: 300,
			Text:  wsInstr,
		})
	}

	if skillsText := loadSkillsCatalog(opts.CWD, opts.UserSkillsDir, opts.ManagedSkillDirs); skillsText != "" {
		sections = append(sections, Section{
			Name:  "skills-catalog",
			Order: 400,
			Text:  skillsText,
		})
	}

	if len(opts.MCPInstructions) > 0 {
		var clean []string
		for _, item := range opts.MCPInstructions {
			if s := strings.TrimSpace(item); s != "" {
				clean = append(clean, s)
			}
		}
		if len(clean) > 0 {
			sections = append(sections, Section{
				Name:  "mcp-instructions",
				Order: 500,
				Text:  "## Servidores MCP Conectados\n\n" + strings.Join(clean, "\n\n"),
			})
		}
	}

	sections = append(sections, opts.ExtraSections...)

	sort.SliceStable(sections, func(i, j int) bool {
		if sections[i].Order != sections[j].Order {
			return sections[i].Order < sections[j].Order
		}
		return sections[i].Name < sections[j].Name
	})

	var parts []string
	for _, s := range sections {
		if txt := strings.TrimSpace(s.Text); txt != "" {
			parts = append(parts, txt)
		}
	}
	return strings.Join(parts, "\n\n")
}

func buildRuntimeContext(cwd string) string {
	var b strings.Builder
	b.WriteString("## Contexto de Execução\n")
	fmt.Fprintf(&b, "- Sistema Operacional: %s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(&b, "- Data/Hora local: %s\n", time.Now().Format("2006-01-02 15:04"))
	if strings.TrimSpace(cwd) != "" {
		fmt.Fprintf(&b, "- Diretório de trabalho (CWD): %s\n", cwd)
	}
	return b.String()
}

func loadGlobalInstructions() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	candidates := []string{
		filepath.Join(home, ".geminidesktop", "AGENTS.md"),
		filepath.Join(home, ".gemini", "AGENTS.md"),
	}
	seen := make(map[string]bool)
	var blocks []string
	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		txt := strings.TrimSpace(string(data))
		if txt == "" || seen[txt] {
			continue
		}
		seen[txt] = true
		blocks = append(blocks, txt)
	}
	return strings.Join(blocks, "\n\n")
}

func loadWorkspaceInstructions(cwd string) string {
	if strings.TrimSpace(cwd) == "" {
		return ""
	}
	var blocks []string
	seen := make(map[string]bool)
	for _, name := range []string{"AGENTS.md", "GEMINI.md", "CLAUDE.md"} {
		full := filepath.Join(cwd, name)
		fi, err := os.Stat(full)
		if err != nil || fi.IsDir() || fi.Size() > 512*1024 {
			continue
		}
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		txt := strings.TrimSpace(string(data))
		if txt == "" || seen[txt] {
			continue
		}
		seen[txt] = true
		blocks = append(blocks, fmt.Sprintf("### %s\n%s", name, txt))
	}
	return strings.Join(blocks, "\n\n")
}

func loadSkillsCatalog(cwd, userSkillsDir string, managedDirs []skills.ManagedDir) string {
	if userSkillsDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			userSkillsDir = filepath.Join(home, ".agents", "skills")
		}
	}
	var wsSkills string
	if strings.TrimSpace(cwd) != "" {
		wsSkills = filepath.Join(cwd, ".agents", "skills")
	}
	scanner := &skills.Scanner{
		ManagedDirs:  managedDirs,
		UserDir:      userSkillsDir,
		WorkspaceDir: wsSkills,
	}
	list, err := scanner.Scan()
	if err != nil || len(list) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Skills Disponíveis\nQuando uma tarefa corresponder a uma skill abaixo, leia o `SKILL.md` correspondente com `read_file` antes de prosseguir:\n")
	for _, sk := range list {
		fmt.Fprintf(&b, "- **%s** (`%s`): %s\n", sk.Name, sk.Path, sk.Description)
	}
	return b.String()
}
