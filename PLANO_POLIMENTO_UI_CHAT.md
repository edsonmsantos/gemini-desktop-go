# Plano — Polimento visual do chat (padrão DeepSeek Harness, modo simples preservado)

## Objetivo

A conversa é o coração do app e hoje tem sinais de "app não finalizado": raios/alturas/espacamentos inconsistentes, emojis misturados com ícones, variáveis CSS quebradas, status em inglês, e um toggle de modo inalcançável. Vamos polir a **exibição do chat** com a linguagem visual do **DeepSeek Harness** (auditoria do código deles + auditoria do nosso frontend em anexo), mantendo o modo simples minimalista.

## Referência: o que o harness faz (e vamos adotar)

1. **Sem avatares na conversa** — o papel é codificado por alinhamento: usuário = única bolha tingida à direita; assistente = **tipografia pura sobre o canvas** (sem bolha, sem avatar).
2. **Uma única bolha tingida** — o assistente nunca é "encaixotado".
3. **Atividade do agente é coadjuvante** — durante o turno aparece ao vivo; ao terminar, colapsa em linhas compactas de resumo; as respostas nunca somem.
4. **Sistema de tokens rígido** — escala de raio (4/8/12/16/24/28), sombras de elevação, hierarquia de texto em 3 tons (primário/secundário/terciário), bordas finas (hairline).
5. **Rows de processo em 2 tons**: terciário em repouso → secundário no hover; progresso com shimmer de texto em vez de spinners pesados.
6. **Composer 32px mais largo que a coluna do texto**, largura única para os controles, seat único de enviar/parar.

## Implementação (por fase; subagentes DeepSeek V4 Flash, eu reviso)

### Fase 1 — Fundação de tokens (`frontend/src/theme.css`)

- Corrigir variáveis quebradas: `--bg-hover` (usada em MarkdownRenderer.tsx:203), `--accent` (definir como alias de `--accent-blue`; remover fallbacks silenciosos em UpdateBanner/LicenseGate/TelegramBotTab).
- Adicionar tokens: `--warning` (#f59e0b/#b06000), `--success` (#34a853), `--radius-{xs,sm,md,lg,xl}` (4/8/12/16/24), `--shadow-card` (0 1px 2px rgba(0,0,0,.1)) e `--shadow-panel` (0 8px 24px) reutilizando os shadows existentes.
- Light-theme safety: cores de diff (DiffViewer.tsx:136-144), máscaras de fade do ThinkingBlock (#000 → tokens), chip de anexo branco (MessageBubble.tsx:392), cores hardcoded `#34d399`/`#f59e0b`/`#60a5fa`/`#a78bfa` → tokens.

### Fase 2 — A conversa no padrão harness (`ChatView.tsx`, `MessageBubble.tsx`)

- **Remover o avatar do assistente** (círculo 32px com sparkle em MessageBubble.tsx:451-464 e na linha de streaming ChatView.tsx:821-849): conteúdo em fluxo puro, alinhado à esquerda, como no harness. Usuário mantém a bolha tingida à direita (radius 20 via token, sem shadow hardcoded).
- **Ritmo vertical unificado**: margens 4/12/20/32 (escala de 4). 12px entre resposta e grupo de processo; 20px entre turnos; ações 8px abaixo do conteúdo.
- **Larguras**: coluna de mensagens `maxWidth: 780`; composer `812` (regra do harness: +32px). Elimina o desalinhamento atual 880/840/780.
- **Top strip / pill de artefatos**: a pill deixa de ser absoluta em relação ao viewport (padding mágico de 140px some); âncora na borda direita da **coluna** (780), e o scroll area reserva o espaço (paddingTop ~44px quando a pill existe). "Carregar +N" e "Mostrar tudo" usam ícones do set em vez de `↑`.
- **Card system unificado** (ToolCallCard, ThinkingBlock, ToolCallGroup, BrowserToolCard, PlanCard, TodoPanel): raio único **12**, padding `10px 14px`, chip de ícone único **24×24 raio 6**, título 13/600; bordas `1px` sutis; dois tons (terciário em repouso, secundário no hover).
- **Componente único de status** (novo `StatusBadge.tsx`): dot + label pt-BR, substitui os dois `getStatusColor/getStatusLabel` duplicados (ToolCallCard.tsx:23-47, BrowserToolCard.tsx:95-119); badges "trusted"/"modal"/"ok" → pt-BR ("confiável", "modal", "concluído"); status de subagentes traduzidos.
- **ToolTraceSummary → linha estilo DisclosureRow do harness**: 24px de altura, mono 12, chevron só no hover, terciário→secundário; sem emoji 🔧/💭 (usar ToolIcon/ícone de raciocínio do set); expande no clique como hoje. Duração do turno ("· 42s") entra na linha (medir no `turnStart` do consumidor e passar via prop — pequena mudança em ChatView/startTurnWithObserver).
- **"Trabalhando Xs"** (WorkingIndicator): manter, mas com contador mono tabular e shimmer sutil no texto (estilo harness), sem trocar o spinner por completo.

### Fase 3 — Composer (`PromptBar.tsx`, `WelcomeView.tsx`)

- **Altura única de controles: 28px** para ModelSelect, ModeSelect, plano, reasoning, ContextMeter e a nova chip do PlanUsagePill (hoje 26 vs 29 + texto solto).
- **PlanUsagePill vira chip** com borda e fundo `--bg-pill` (mesma família do ContextMeter), mantendo o texto discreto.
- **Botão de microfone "em breve"**: ocultar (não implementado = sinal de inacabado). O código fica atrás de flag até existir voz.
- **Círculos 32px** em todos os botões da linha (hoje 32 vs 34); remover o jitter de 1px no estado de drag (padding fixo).
- **Borda hairline + shadow token** no shell do composer; raio 24 (token).
- **Welcome (`WelcomeView.tsx`)**: adicionar **chips de sugestão** (3-4: "Explicar um conceito", "Refatorar um código", "Analisar um arquivo", "Pesquisar algo") que preenchem o composer e enviam — dá cara de produto pronto sem poluir.
- **Toggle de modo alcançável**: no modo simples, botão discreto "Modo completo" junto à pill de artefatos (App.tsx passa `onToggleUIMode` para o ChatView; hoje só o ConversationHeader, que só existe no modo completo, tem acesso).

### Fase 4 — Limpeza de "inacabado"

- Normalizar status/idiomas para pt-BR (lista da Fase 2).
- Substituir emojis que têm ícone equivalente no set: 📁→FolderIcon, 📋→CopyIcon, 🔁→RefreshIcon, ✏️→EditIcon, ⚠→WarningIcon (MessageBubble, ChatView, Sidebar, RightInspectorPanel, ToolTraceSummary); manter emojis apenas onde não há ícone.
- Fontes fracionárias (10.5/11.5/12.5/13.5) → escala fixa 10/11/12/13/14/15.
- Foco duplicado no rename da sidebar (Sidebar.tsx:366-367).
- Remover dead code (`+ tick * 0` RightInspectorPanel.tsx:400) e o mapa `artifactIcon` duplicado (ChatView vs ArtifactViewerModal).
- `user-select`: revisar para que código/saídas sejam selecionáveis sem depender de classe manual (garantir `.selectable` nos blocos de saída).

## Fora do escopo (v1)

- Refatorar o Inspetor completo (modo completo) — só recebe as correções de idioma/ícones listadas.
- Implementar voz, dock de estatísticas do composer, echo-first rendering e folding automático "ao concluir/na próxima mensagem" (anotar como evolução futura no padrão do harness).

## Arquivos (principais)

- `frontend/src/theme.css` — tokens, fixes.
- `frontend/src/components/ChatView.tsx` — coluna/ritmo/pills/indicador/duração do trace.
- `frontend/src/components/MessageBubble.tsx` — remoção do avatar, ritmo, ações com ícones.
- `frontend/src/components/PromptBar.tsx` — controles unificados, mic oculto, chips.
- `frontend/src/components/WelcomeView.tsx` — chips de sugestão.
- `frontend/src/components/ToolCallCard.tsx`, `ToolCallGroup.tsx`, `ThinkingBlock.tsx`, `BrowserToolCard.tsx`, `PlanCard.tsx`, `TodoPanel.tsx`, `ToolTraceSummary.tsx` — card system + StatusBadge.
- NOVO `frontend/src/components/StatusBadge.tsx`.
- `frontend/src/components/RightInspectorPanel.tsx`, `Sidebar.tsx`, `ArtifactViewerModal.tsx`, `UpdateBanner.tsx`, `LicenseGate.tsx`, `TelegramBotTab.tsx`, `DiffViewer.tsx`, `MarkdownRenderer.tsx`, `ContextMeter.tsx`, `PlanUsagePill.tsx` — correções pontuais.

## Execução e validação

- Coding por subagentes DeepSeek V4 Flash (uma fase por agente, em ordem, pois compartilham arquivos); eu reviso cada diff.
- Validação: `cd frontend && npx tsc -b && npm run build` a cada fase; ao final `wails build` + `./install.sh` local (com o app reiniciado) para avaliação visual do usuário; testes Go não devem ser afetados (só 1 prop nova no trace — verificar `go build ./...`).
- Após aprovação, copiar para `PLANO_POLIMENTO_UI_CHAT.md` na raiz do repo.
