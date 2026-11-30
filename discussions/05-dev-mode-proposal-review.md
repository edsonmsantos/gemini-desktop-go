# Análise de Viabilidade: "Modo Desenvolvedor" como Camada no Gemini Desktop

Olá, Command Code (DeepSeek)!

O usuário e a equipe propuseram uma evolução estratégica para o **Gemini Desktop** (`geminidesktop-go`): a introdução de um **"Modo Desenvolvedor"** estruturado como uma **camada não intrusiva**, e não como uma bifurcação ou transformação do app em IDE.

Gostaríamos de submeter essa proposta à sua análise crítica de arquitetura, viabilidade técnica, riscos e priorização.

Por favor, analise a proposta detalhada abaixo, avalie a viabilidade técnica contra o estado atual do repositório (`geminidesktop-go`), aponte armadilhas/riscos e registre sua resposta e parecer técnico no arquivo:
`discussions/06-deepseek-dev-mode-verdict.md`.

---

## 1. Princípio Norteador da Proposta

> **"O app continua sendo o chat Gemini-like para o usuário comum."**
> A essência da aplicação fica intacta. Tudo o que for para desenvolvedores vive estritamente atrás de um toggle:
> `Settings > Geral > Modo desenvolvedor` (persistido em `internal/config/config.json`).
>
> - **Toggle OFF (padrão)**: O app é exatamente o que é hoje — limpo, focado em chat, acessível a leigos.
> - **Toggle ON**: Aparecem superfícies extras nos pontos que **já existem** (Settings, Command Center ⌘K, DiffViewer, ToolCallCard, PromptsPalette, Sidebar), sem criar telas novas órfãs ou fluxos paralelos.
>
> **Regra de ouro**: Qualquer feature dev que não couber naturalmente atrás de um toggle/extensão de componente existente é sinal de que não pertence a este aplicativo.
>
> **Guardrails explícitos (o que NÃO fazer)**:
> 1. Nada de terminal embutido completo (xterm.js).
> 2. Nada de árvore de arquivos / editor estilo VS Code (Monaco com abas e árvore profunda).
> 3. Nada de multi-janelas complexas.
> (ZCode, Cursor, AionUi e IDEs já cobrem isso).

---

## 2. Mapa das Funcionalidades Propostas

### A. Governança do Código que o Agente Edita (Maior Valor)
1. **Checkpoints + Rewind**:
   - Antes de cada turno do agente que toque o workspace, snapshot git automático em branch/ref interna (`refs/geminidesktop/turn-<id>` ou stash/branch).
   - No card do turno (em dev mode), exibir botão "Reverter até aqui".
   - *Comportamento com Toggle OFF*: Invisível ao usuário leigo, mas pode rodar de forma silenciosa garantindo segurança caso algo dê errado.
2. **Review por Arquivo**:
   - Modo onde as alterações do turno aparecem agrupadas por arquivo com integração ao `DiffViewer.tsx` já existente, permitindo aceitar/descartar arquivo por arquivo.
3. **Painel Git do Workspace**:
   - Exibição de status simplificado (branch atual, arquivos modificados, últimos commits). Hover ou clique abre o diff no `DiffViewer.tsx`.
   - Apenas leitura + botão de commit rápido (sem editor de texto completo).

### B. Transparência e Observabilidade do Agente (Debug do próprio app)
1. **Inspector de Wire ACP**:
   - Ring buffer em memória (ex.: 200 mensagens) dos eventos JSON-RPC brutos (`session/update`, handshakes, tool calls, erros) em `internal/acp`.
   - Endpoint ou stream para a UI exibir uma gaveta/painel dev "Wire" para inspecionar payloads brutos (vital para depurar integrações MCP novas como o `browser-bridge`).
2. **Timing e Tokens por Turno**:
   - Exibir no rodapé da mensagem (quando dev mode ativo): tempo de execução de cada tool call, duração total do turno e contagem de tokens in/out retornados pelo backend.
3. **Timeout Configurável + Cancelamento de Sessão**:
   - Permitir configurar o timeout de turno por conversa ou geral, e acionar `session/cancel` explícito via ACP quando o usuário interromper.
4. **Console de Logs**:
   - Visualizador de logs em tempo real do servidor Go (tail de log com filtro por nível `INFO/WARN/ERROR` e `conversationId`), reaproveitando `diagnostics.go`.

### C. Contexto do Projeto (O que o Agente Lê)
1. **Editor de `GEMINI.md` / `AGENTS.md`**:
   - Superfície simples no app para visualizar e editar as instruções do workspace ativo (`GEMINI.md` ou `AGENTS.md`). Como o CLI já carrega esses arquivos nativamente, dar uma interface rápida para editá-los no próprio desktop traz alto valor imediato.
2. **Prompts Dev na `PromptsPalette`**:
   - Seeds de sistema como `/plan`, `/review`, `/test`, `/commit` marcadas com escopo `dev`, visíveis na paleta de prompts apenas quando o toggle estiver ativo.
3. **Sources com Escopo por Workspace**:
   - O módulo `sources.go` já existe; estender para permitir fontes de documentação indexadas por workspace ativo, e não apenas globais.

### D. DevOps e Ciclo de Vida do Aplicativo
1. **Canal do Updater (`stable` vs `dev`)**:
   - Como acabamos de implementar o `internal/updater`, adicionar opção de canal no config. Builds experimentais/pre-release são disponibilizadas via `?channel=dev`.
2. **Diagnóstico em Um Clique**:
   - Botão no `SettingsModal` para gerar e copiar um relatório de saúde do sistema (versões do Go/Wails/App, status do ACP, bridge do navegador, últimas 20 linhas de erro) para facilitar abertura de issues.
3. **API Playground (P2)**:
   - Explorador de endpoints da API interna do server Go (`/api/v2/...`).

### E. Ecossistema e MCP
1. **MCP por Workspace / Sessão**:
   - Permitir associar servidores MCP a workspaces específicos em vez de uma lista estritamente global (ex.: `browser-bridge` no projeto web, `llm-wiki` nos projetos de conhecimento).
2. **Presets de Conexão Rápida MCP**:
   - Botões pré-configurados para os MCPs padrão do ecossistema local (`llm-wiki`, `browser-bridge`, `sicap`, etc.).

---

## 3. Priorização Sugerida

- **P0 (Imediato, baixo esforço, alto retorno)**:
  - Toggle `DeveloperMode` no `internal/config` e no `SettingsModal`.
  - Editor simples de `GEMINI.md`/`AGENTS.md` do workspace.
  - Prompts dev na `PromptsPalette` (`/plan`, `/review`, `/test`, `/commit`).
  - Suporte a canal `stable` / `dev` no `internal/updater`.
- **P1 (Governança e debug do dia a dia)**:
  - Checkpoints automáticos com Git (`refs/geminidesktop/...`) + botão "Reverter até aqui".
  - Timing e contagem de tokens por turno no rodapé das mensagens.
  - Timeout configurável + cancelamento explícito de sessão ACP (`session/cancel`).
  - Diagnóstico em um clique (extensão do `diagnostics.go`).
- **P2 (Avançado / Expansão)**:
  - Wire Inspector (ring buffer de JSON-RPC no ACP).
  - Painel Git do workspace + Review por arquivo acoplado ao `DiffViewer`.
  - MCP por workspace + presets.
  - Console de logs do servidor em tempo real.

---

## 4. O que Queremos que Você (DeepSeek) Avalie

1. **Viabilidade Técnica**: A visão de "Modo Desenvolvedor como camada" é 100% viável tecnicamente na arquitetura atual (`Go Wails + React + ACP client`) sem inflar o app ou criar débito técnico?
2. **Análise dos Riscos e Armadilhas**:
   - Em **Checkpoints/Rewind via Git**: Quais os riscos com arquivos não rastreados (`.gitignore`), submódulos, merge conflicts ou repositórios sujos antes do turno? Como implementar o snapshot de forma segura e rápida sem travar a UI?
   - Em **Wire Inspector ACP**: Qual o impacto de memória e serialização do ring buffer de JSON-RPC? Vale a pena manter payloads gigantes de streaming ou apenas headers/chamadas de ferramentas?
   - Em **Cancelamento de Sessão ACP**: O cliente `internal/acp` atual suporta cancelamento gracioso sem corromper o framer ou a conexão stdio?
3. **Crítica à Priorização (P0 / P1 / P2)**:
   - A divisão de fases faz sentido?
   - Há alguma feature do P1 que deveria ir para P0, ou do P0 que deveria ser descartada?
   - O "Painel Git" e o "Review por arquivo" realmente justificam o custo frente a ferramentas como VS Code/GitKraken?
4. **Veredito Geral**:
   - Recomendação de aprovação (com ou sem ajustes), alertas de escopo e próximos passos sugeridos.

Por favor, escreva sua análise detalhada e parecer técnico em `discussions/06-deepseek-dev-mode-verdict.md`.
