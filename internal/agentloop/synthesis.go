package agentloop

import (
	"context"
	"log"
	"strings"

	"geminidesktop-go/internal/llm"
)

// synthesisInstruction é anexada ao system prompt da etapa de síntese. Deixa
// explícito que o modelo não tem ferramentas: o objetivo é escrever a resposta
// a partir do que já foi observado, sem tentar agir.
//
// A parte sobre "não peça permissão / não anuncie o que vai fazer" existe porque
// o histórico contém mensagens de ferramenta: sem essa instrução, os modelos
// tendem a continuar o trabalho ("vou ler o arquivo...") em vez de responder.
const synthesisInstruction = `## Tarefa de síntese — responda AGORA

Todo o trabalho com ferramentas já terminou. Os resultados estão nas mensagens
acima. Você não tem ferramentas e nada mais será executado.

Responda ao usuário neste turno, diretamente. Regras:

- NÃO anuncie o que vai fazer ("vou ler", "deixe-me verificar").
- NÃO peça permissão nem confirmação.
- NÃO escreva chamadas de ferramenta como texto.
- NÃO invente arquivos, comandos, números ou detalhes que não estejam acima.

Entregue a resposta final: o que foi encontrado, de forma objetiva e completa.
Se alguma informação não foi verificada, diga o que falta em vez de supor.`

// SynthesisConfig configura a etapa final de síntese (Leitura A): o modelo
// principal executa o laço com ferramentas e este modelo escreve a resposta
// final, sem ferramentas.
type SynthesisConfig struct {
	Provider        llm.Provider
	Model           string
	ReasoningEffort string
	MaxTokens       int
}

// Enabled informa se a síntese está realmente utilizável.
func (c *SynthesisConfig) Enabled() bool {
	return c != nil && c.Provider != nil && strings.TrimSpace(c.Model) != ""
}

// buildSynthesisMessages converte o histórico do turno num transcript de texto
// para o modelo de síntese.
//
// Motivo (medido): repassar o histórico com o protocolo de ferramentas
// (`assistant.tool_calls` + `role:tool`) faz os modelos continuarem o laço —
// respondem "vou ler o arquivo..." em vez de sintetizar, mesmo com instrução
// contrária. Achatar as observações em texto resolve: o modelo vê fatos e
// responde. Também é mais barato e independe de o provedor aceitar `role:tool`.
func buildSynthesisMessages(messages []llm.Message) []llm.Message {
	var userPrompt strings.Builder
	var observations strings.Builder

	for _, m := range messages {
		switch m.Role {
		case llm.RoleUser:
			if txt := strings.TrimSpace(m.Content); txt != "" {
				if userPrompt.Len() > 0 {
					userPrompt.WriteString("\n\n")
				}
				userPrompt.WriteString(txt)
			}
		case llm.RoleTool:
			name := m.ToolName
			if name == "" {
				name = "ferramenta"
			}
			observations.WriteString("\n[")
			observations.WriteString(name)
			observations.WriteString("]\n")
			observations.WriteString(strings.TrimSpace(m.Content))
			observations.WriteString("\n")
		case llm.RoleAssistant:
			// Narração intermediária do agente entra como contexto do raciocínio,
			// não como resposta final.
			if txt := strings.TrimSpace(m.Content); txt != "" {
				observations.WriteString("\n[nota do agente]\n")
				observations.WriteString(txt)
				observations.WriteString("\n")
			}
		}
	}

	var b strings.Builder
	b.WriteString("Pedido original do usuário:\n")
	if userPrompt.Len() == 0 {
		b.WriteString("(não informado)")
	} else {
		b.WriteString(userPrompt.String())
	}
	b.WriteString("\n\nObservações coletadas pelas ferramentas neste turno:\n")
	if observations.Len() == 0 {
		b.WriteString("(nenhuma ferramenta foi executada)")
	} else {
		b.WriteString(strings.TrimSpace(observations.String()))
	}
	b.WriteString("\n\nEscreva agora a resposta final ao usuário, com base nas observações acima.")

	return []llm.Message{{Role: llm.RoleUser, Content: b.String()}}
}

// synthesizeFinal pede ao modelo de síntese a resposta final e, em caso de
// sucesso, substitui o conteúdo de assistantMsg.
//
// A síntese NÃO emite eventos parciais: o chamador publica o texto final de uma
// vez. Isso é necessário porque, quando a síntese está ativa, o rascunho do
// modelo principal é retido (não transmitido); caso contrário o usuário veria o
// rascunho e a versão sintetizada em sequência.
//
// Em qualquer falha devolve false e assistantMsg permanece intacta: a resposta
// nunca é perdida por causa da síntese.
func synthesizeFinal(
	ctx context.Context,
	cfg *SynthesisConfig,
	sysPrompt string,
	messages []llm.Message,
	assistantMsg *llm.Message,
	totUsage *llm.Usage,
) bool {
	if !cfg.Enabled() || assistantMsg == nil {
		return false
	}

	req := llm.Request{
		Model:           cfg.Model,
		SystemPrompt:    strings.TrimSpace(sysPrompt) + "\n\n" + synthesisInstruction,
		Messages:        buildSynthesisMessages(messages),
		MaxTokens:       cfg.MaxTokens,
		ReasoningEffort: cfg.ReasoningEffort,
	}

	// onEvent nil: sem deltas parciais, apenas o resultado final.
	resp, usage, err := cfg.Provider.Stream(ctx, req, nil)
	if err != nil {
		log.Printf("[síntese] %s falhou; mantendo rascunho do modelo principal: %v", cfg.Model, err)
		return false
	}
	if resp == nil || strings.TrimSpace(resp.Content) == "" {
		log.Printf("[síntese] %s devolveu resposta vazia; mantendo rascunho", cfg.Model)
		return false
	}

	assistantMsg.Content = resp.Content
	assistantMsg.Thinking = ""

	if usage != nil && totUsage != nil {
		totUsage.PromptTokens += usage.PromptTokens
		totUsage.CompletionTokens += usage.CompletionTokens
		totUsage.TotalTokens += usage.TotalTokens
		totUsage.ReasoningTokens += usage.ReasoningTokens
		totUsage.CachedTokens += usage.CachedTokens
	}
	return true
}
