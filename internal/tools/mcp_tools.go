package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// mcpToolsTool expõe os servidores MCP "deferred" (indexados mas não anunciados)
// e promove ferramentas sob demanda. Mantém o prompt pequeno em cada passo:
// o modelo vê só o índice e ativa o que precisar, quando precisar.
type mcpToolsTool struct {
	registry *Registry
}

func (t *mcpToolsTool) Name() string { return "mcp_tools" }
func (t *mcpToolsTool) Kind() string { return "read" }
func (t *mcpToolsTool) ParallelSafe() bool { return false }

func (t *mcpToolsTool) Description() string {
	return "Lista servidores MCP cujas ferramentas ficam fora do prompt até serem ativadas, " +
		"e ativa um servidor inteiro ou ferramentas específicas por busca. " +
		"Use action=\"list\" para ver o índice (nome do servidor e quantidade de ferramentas), " +
		"action=\"activate\" com server para liberar todas as ferramentas de um servidor, " +
		"ou action=\"search\" com query (e opcionalmente activate=true) para encontrar e liberar " +
		"ferramentas por nome/descrição. Após ativar, as ferramentas aparecem no próximo passo " +
		"e podem ser chamadas normalmente neste turno."
}

func (t *mcpToolsTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{
				"type":        "string",
				"enum":        []string{"list", "activate", "search"},
				"description": "list (padrão), activate (por servidor) ou search (por termo)",
			},
			"server": map[string]any{
				"type":        "string",
				"description": "Nome do servidor MCP para action=activate",
			},
			"query": map[string]any{
				"type":        "string",
				"description": "Termo de busca por nome/descrição para action=search",
			},
			"activate": map[string]any{
				"type":        "boolean",
				"description": "Com action=search, ativa também os resultados encontrados",
			},
		},
	}
}

type mcpToolsArgs struct {
	Action   string `json:"action"`
	Server   string `json:"server"`
	Query    string `json:"query"`
	Activate bool   `json:"activate"`
}

func (t *mcpToolsTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if t.registry == nil {
		return "", fmt.Errorf("registry indisponível")
	}
	var a mcpToolsArgs
	if len(strings.TrimSpace(string(args))) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return "", fmt.Errorf("argumentos inválidos: %w", err)
		}
	}
	action := strings.ToLower(strings.TrimSpace(a.Action))
	if action == "" {
		action = "list"
	}

	switch action {
	case "list":
		servers := t.registry.DeferredServers()
		if len(servers) == 0 {
			return "Nenhum servidor MCP pendente de ativação — todas as ferramentas já estão disponíveis.", nil
		}
		var b strings.Builder
		b.WriteString("Servidores MCP com ferramentas fora do prompt (ative com action=\"activate\"):\n")
		names := make([]string, 0, len(servers))
		for s := range servers {
			names = append(names, s)
		}
		sortStrings(names)
		for _, s := range names {
			fmt.Fprintf(&b, "- %s (%d ferramentas)\n", s, len(servers[s]))
		}
		return b.String(), nil

	case "activate":
		srv := strings.TrimSpace(a.Server)
		if srv == "" {
			return "", fmt.Errorf("server é obrigatório para action=activate")
		}
		activated := t.registry.ActivateByServer(srv)
		if len(activated) == 0 {
			return fmt.Sprintf("Nenhuma ferramenta pendente para o servidor %q. Use action=\"list\" para ver os disponíveis.", srv), nil
		}
		return fmt.Sprintf("Ativadas %d ferramentas de %s. Disponíveis a partir do próximo passo: %s",
			len(activated), srv, strings.Join(activated, ", ")), nil

	case "search":
		hits := t.registry.SearchDeferred(a.Query, 20)
		if len(hits) == 0 {
			return fmt.Sprintf("Nenhuma ferramenta pendente corresponde a %q. Use action=\"list\" para ver os servidores.", a.Query), nil
		}
		if a.Activate {
			for _, h := range hits {
				t.registry.Activate(h)
			}
			return fmt.Sprintf("Ativadas %d ferramentas: %s", len(hits), strings.Join(hits, ", ")), nil
		}
		return fmt.Sprintf("Correspondências (use action=\"search\" com activate=true ou action=\"activate\"): %s",
			strings.Join(hits, ", ")), nil

	default:
		return "", fmt.Errorf("action inválida: %q (use list, activate ou search)", a.Action)
	}
}

// sortStrings ordena sem importar sort no topo do arquivo (evita conflito de nome).
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// RegisterDeferredMCPTools registra a ferramenta de descoberta quando houver
// servidores MCP pendentes de ativação.
func RegisterDeferredMCPTools(reg *Registry) {
	if reg == nil {
		return
	}
	if len(reg.DeferredServers()) == 0 {
		return
	}
	reg.Register(&mcpToolsTool{registry: reg})
}

// DeferredMCPIndexInstructions monta a seção do system prompt com o índice
// compacto dos servidores MCP fora do prompt. Custo ~1 token por ferramenta,
// contra dezenas por schema completo.
func DeferredMCPIndexInstructions(reg *Registry) string {
	if reg == nil {
		return ""
	}
	servers := reg.DeferredServers()
	if len(servers) == 0 {
		return ""
	}
	names := make([]string, 0, len(servers))
	for s := range servers {
		names = append(names, s)
	}
	sortStrings(names)
	var b strings.Builder
	b.WriteString("## Ferramentas MCP sob demanda\n")
	b.WriteString("Estes servidores MCP estão ativos, mas suas ferramentas NÃO aparecem na lista de tools ")
	b.WriteString("para não inflar o contexto. Quando a tarefa envolver um deles, chame `mcp_tools` ")
	b.WriteString("(action=\"activate\" com o nome do servidor, ou action=\"search\" com um termo e ")
	b.WriteString("activate=true) ANTES de tentar usar a ferramenta — ela fica disponível no passo seguinte.\n\n")
	for _, s := range names {
		fmt.Fprintf(&b, "- **%s** — %d ferramentas\n", s, len(servers[s]))
	}
	return b.String()
}
