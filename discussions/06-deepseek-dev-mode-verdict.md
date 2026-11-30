# Parecer Técnico — "Modo Desenvolvedor como Camada" no Gemini Desktop

**Revisor:** Command Code
**Documento revisado:** `discussions/05-dev-mode-proposal-review.md`
**Arquivos inspecionados nesta rodada:**
`internal/config/config.go`, `internal/acp/{client.go,framer.go,events.go,client_wire_test.go}`, `internal/server/{server.go,diagnostics.go,prompts.go,sources.go,files.go}`, `internal/mcp/agy.go`, `internal/updater/{check.go,version.go,apply.go,download.go}`, `internal/store/{store.go,prompts.go}`, `main.go`, `main_wails.go`, `frontend/src/{App.tsx,api.ts,types.ts}`, `frontend/src/components/{SettingsModal,PromptsPalette,DiffViewer,ToolCallCard,MessageBubble,ChatView,CommandCenterModal,AgentFooter}.tsx`, `go.mod`, e os pareceres anteriores `discussions/{02,04}-*.md`.

**Verificações estáticas executadas:** busca por `developerMode`/`UpdateConfig`/`git`/`usage`/`mcpServers` em todo o repositório; leitura integral do caminho de turno (`handleConversationPrompt → startTurn → PromptSessionWithContent`), do framing JSON-RPC, do caminho de cancelamento, e do fluxo de configuração (load/bind). Não executei a suíte nesta rodada — o parecer é arquitetural, baseado em código lido, não em testes novos.

---

## Veredito de uma linha

A tese central — **"Modo Desenvolvedor como camada atrás de um toggle, não como forka do app"** — é **arquiteturalmente correta e a maioria das superfícies propostas encaixa** nos pontos de extensão que já existem. **Aprovo a direção com ajustes obrigatórios.** Porém, três itens precisam ser reescritos antes de virarem backlog: (a) **Checkpoints/Rewind via Git é a feature de maior risco e menor retorno aparente**, e está subestimada; (b) **"Cancelamento de sessão ACP" já está implementado** e não é trabalho novo; (c) **"contagem de tokens por turno" não tem fonte de dados no backend hoje** — o ACP descarta o `usage` da resposta. O toggle em si exige uma **peça que não existe**: um caminho de escrita de configuração (hoje não há endpoint/binding de escrita de `config.json`).

---

## 1. Viabilidade Técnica — "100% viável sem inflar o app ou criar débito?"

**Não é "100% sem débito". É ~80% encaixe limpo e ~20% que exige trabalho estrutural novo.** A visão de camada é sólida; o que a proposta chama de "extensão de componente existente" esconde, em alguns itens, infraestrutura backend que simplesmente não existe ainda. Abaixo, item a item, com a evidência real do código.

### 1.1 O que encaixa de forma limpa (banho-maria, baixo risco)

| Feature | Ponto de extensão já existente | Observação |
|---|---|---|
| Toggle `DeveloperMode` no config | `Config` struct (`config.go:21-37`) + `SettingsModal` aba Geral (`SettingsModal.tsx:416-532`) | **Falta o caminho de escrita.** Ver §1.3. |
| Prompts dev na `PromptsPalette` | `PromptsPalette` recebe `prompts[]` (`PromptsPalette.tsx:75-92`); o store já tem `saved_prompts` (`store/prompts.go:22`) | Seeds "de sistema" pedem um campo `scope`/`origin` na tabela — migração simples. |
| Editor de `GEMINI.md`/`AGENTS.md` | Leitura de arquivos já validada e segura: `handleFileContent` → `ValidateArtifactPath` (`files.go:67`, `server.go:2204`) | **Reaproveitamento quase direto** — mas escrita de arquivo NÃO existe hoje; só leitura. Ver §1.4. |
| Diagnóstico em 1 clique | `DiagnosticsResponse` + `handleDiagnostics` (`diagnostics.go:12-54`) | Extensão natural e barata. É o item mais bem posicionado da lista. |
| Canal `stable`/`dev` no updater | `CheckUpdate` monta a query com `current` (`check.go:53-59`); `ResolveBaseURL` (`check.go:36`) | Trivial: adicionar `&channel=` à query e um campo no config. |
| Logs em tempo real (console) | `log.Printf` já escreve em stdout/stderr; o processo do agente loga em `~/.geminidesktop/logs/agent-*.log` (`client.go:228-239`) | Viável, mas exige um ring buffer em memória (hoje não há). Ver §2.2. |

### 1.2 O que NÃO é "extensão", é trabalho estrutural novo

- **"Timing e tokens por turno" (B.2):** o backend **não tem esses dados**. `PromptSessionWithContent` parseia a resposta de `session/prompt` **apenas** em `struct{ StopReason string }` (`client.go:1383-1386`). O evento `TurnDone` carrega só `StopReason` (`events.go:61-63`). Se o agente devolver `usage` (tokens), **ele é descartado hoje**. Para "tokens in/out" será preciso (i) confirmar que o agente ACP realmente devolve `usage` no resultado de `session/prompt`, (ii) parsear e propagar no `Event`, (iii) persistir. Para "tempo por tool call", `ToolCall` não tem timestamp (`events.go:24-32`) — será preciso carimbar `emittedAt` no `emitEvent` e no `startTurn`. **Não é "rodapé": é instrumentação do pipeline de eventos.**
- **"MCP por workspace" (E.1):** hoje `session/new` **sempre** envia `"mcpServers": []interface{}{}` (`client.go:1099-1102`). Os MCPs são gerenciados **globalmente** via `agy mcp enable/disable` (`mcp/agy.go:112-142`). Associar MCP a workspace não é "estender a lista": é (i) descobrir se o agente aceita `mcpServers` por sessão, (ii) montar a lista por `cwd`, (iii) reconciliar com o estado global do `agy` — que é **single-tenant**: `agy mcp enable` muda o estado do CLI inteiro. **Isto colide com conversas concorrentes em workspaces diferentes.** É o item mais subestimado depois do Git.
- **"Checkpoints/Rewind via Git" (A.1):** ver §2.1 — é o item mais complexo da proposta inteira.

### 1.3 O buraco que ninguém notou: não existe escrita de configuração

O toggle `DeveloperMode` "persistido em `internal/config/config.json`" exige **escrever** o config em runtime. Hoje:

- `Config.Save()` **existe** (`config.go:263-297`, atômico com tmp+rename) **mas não é chamado por nenhum endpoint nem binding** — confirmei por busca em todo o repo (`UpdateConfig`/`SaveConfig`/`api/config` = zero ocorrências fora da proposta).
- O frontend lê config por `App.GetConfig()` (`main_wails.go:126-137`) → retorna apenas `Port/BaseURL/Agent/Token`. Não há `SetConfig`.
- `LoadOrInit` só roda no boot (`main.go:57`, `main_wails.go:227`).

Consequência: **P0.1 ("Toggle no config e no SettingsModal") não é trivial** — exige um novo endpoint/binding, validação do payload, e definir a semântica de "aplica em runtime ou no próximo boot". Se muita coisa depende do toggle no boot (ex.: registrar handlers dev, ligar ring buffer), o toggle precisa **reiniciar** o servidor ou o toggle precisa ser consultado dinamicamente em cada request. Recomendo: campo `DeveloperMode *bool` no `Config`, um `POST /api/config/developer-mode` (autenticado pelo middleware existente), e **o backend reler o valor de forma atômica** — sem reinício. Deixar claro que o `settings` vivem em `config.json` (fonte da verdade), não em `localStorage`, senão o toggle do usuário comum e o modo do backend divergem.

### 1.4 "Review por arquivo que aceita/descarta" é mais profundo do que "acoplar ao DiffViewer"

`DiffViewer.tsx` é um **diff textual simples por linha** (`computeSimpleDiff`, `DiffViewer.tsx:17-77`) alimentado por `old_string`/`new_string` do `rawInput` de uma tool call `edit` (`ToolCallCard.tsx:91-102`). Ele **não lê o workspace**, não conhece git, e não tem noção de "arquivo no disco". "Aceitar/descartar arquivo por arquivo" exige: (i) saber **quais arquivos mudaram no turno** (git diff — ver §2.1), (ii) ler o arquivo atual (leitura existe; **escrita não**), (iii) aplicar/reverter hunks com confiança. Isso é um **revisor de patch**, não um "DiffViewer estendido". É P2 merecido, mas o esforço está mascarado pela reutilização aparente.

**Conclusão da §1:** a "camada" é viável e correta como princípio. Mas ~4 itens (toggle com escrita de config, tokens/timing, MCP por workspace, review por arquivo) são **backend novo**, não fiação de UI. Planejar como "só UI atrás de um toggle" subestimaria o esforço e criaria débito.

---

## 2. Riscos e Armadilhas

### 2.1 Checkpoints/Rewind via Git — o item de maior risco

O snapshot "antes de cada turno que toque o workspace" parece simples e é uma **mina terrestre**. O repo-alvo é o **workspace do usuário**, que pode ser qualquer coisa. Riscos concretos:

1. **Workspace não é repositório Git.** O app cria workspaces temporários em `os.TempDir()/geminidesktop/<id>` (`server.go:864-872`) e aceita `cwd` arbitrário absoluto (`server.go:874-884`). Um snapshot automático precisa **detectar ausência de `.git`** e decidir: fazer `git init`? Recusar? Fazer snapshot só de diretório? Qualquer resposta automática é surpreendente. **Não rode `git init` silenciosamente no diretório do usuário.**

2. **Árvore suja pré-existente.** O usuário pode ter mudanças não commitadas no momento em que manda a primeira mensagem. Um snapshot por "commit do estado atual" **embrulha o trabalho em andamento do usuário no seu commit**. Ao "reverter até aqui", você pode destruir mudanças que não eram do agente. **Regra de ouro:** o checkpoint deve registrar o **delta produzido pelo turno**, não "o estado do mundo". Sem isso, Rewind é destrutivo.

3. **Arquivos não rastreados e `.gitignore`.** `git stash`/`git diff` **não capturam untracked** por padrão (a menos de `git add -N`/`git stash -u`). O agente cria arquivos novos o tempo todo (é o caso comum). Se o checkpoint só "commit" trocas rastreadas, os arquivos novos ficam órfãos no disco após um Rewind, e o diff do turno fica incompleto. `.gitignore`-ed files (build, `.env`, `node_modules`) **nunca** entram — o que é o comportamento certo para não versionar segredos, mas significa que "reverter" não devolve o workspace ao estado anterior de verdade.

4. **Submódulos, LFS, submódulos sujos, `core.hooksPath`.** Um commit automático dispara **hooks do usuário** (`pre-commit`, `commit-msg`) — que podem falhar, rodar linters, ou demorar minutos. Pior: podem **falhar** e abortar o checkpoint. Submódulos apontando para commits não disponíveis, arquivos LFS não baixados, e `.git` com permissões estranhas quebram o snapshot. É preciso `--no-verify`, `-c core.hooksPath=/dev/null` e `GIT_OPTIONAL_LOCKS`, e mesmo assim é frágil.

5. **Performance e travamento da UI.** Um `git add -A && git commit` num repo grande (monorepo, `node_modules` rastreado por engano) pode levar **segundos a minutos** e saturar I/O. A proposta diz "sem travar a UI" — sim, tem que ser **assíncrono e cancelável**, mas o turno do agente **não pode esperar** o snapshot terminar (senão cada mensagem tem latência de git). E se o snapshot roda em paralelo ao turno, você fotografa um estado que o agente já está mutando → **snapshot inconsistente**. Para ser correto, o snapshot tem que acontecer **antes** e **bloquear o início do turno** (ou ser feito via worktree/lock). Esse trade-off (consistência × latência) não está resolvido na proposta.

6. **Concorrência.** Várias conversas no **mesmo workspace** (o app permite; `convSessions`/`sessConvs` são por sessão, mas `cwd` pode colidir). Dois turnos simultâneos → dois `git commit` concorrentes no mesmo índice → `index.lock` e corrupção. Precisa de serialização por `cwd`.

7. **Refs internas vs branch/stash.** `refs/geminidesktop/turn-<id>` como **ref** (via `git update-ref` sobre um commit feito com `git commit-tree`/`write-tree`) é **muito mais seguro** que mexer em `HEAD`, `stash` ou branch. Um `stash` é global e single-slot-ish; um branch polui `git branch`. **Recomendação forte:** snapshot **somente-leitura** via `git write-tree`/`commit-tree` + `update-ref` (não toca índice nem worktree do usuário), guardando o tree object. Rewind seria `git read-tree`/`checkout` do tree — e **isso** sim mexe no worktree, exigindo confirmação explícita e um segundo checkpoint do estado atual antes de reverter (para desfazer o undo).

8. **"Rodar silenciosamente com toggle OFF" é um risco de confiança/privacidade.** Fazer commits/`git` no workspace do usuário **sem ele saber** é invasivo. Um usuário que detecta `.git` mexido por um app de chat perde a confiança. **Se rodar silenciosamente, tem que ser opt-in e visível em Settings**, e nunca em repos com árvore suja sem aviso. Prefiro: **toggle OFF = zero git**.

9. **Plataforma.** Concentrar `git` via `exec.Command` é consistente com o estilo do projeto (`notify-send`, `xclip`, `agy` já são executados — `server.go:1520`, `server.go:1612`, `mcp/agy.go:96`). Mas Git pode **não estar instalado**; e o app suporta Windows (`process_windows.go`). Tratar "git ausente" como caminho de primeira classe (desabilitar checkpoints com mensagem clara), não como erro.

**Veredito §2.1:** Checkpoints é a feature de **maior complexidade real** e a de **maior chance de causar dano** (perda de trabalho do usuário). "Reverter até aqui" só é seguro com: (i) snapshot via objetos/refs sem tocar worktree, (ii) capturar untracked de forma explícita, (iii) confirmar antes de reverter e fazer checkpoint do estado pré-rewind, (iv) serialização por workspace, (v) ausência de git tratada como caso normal. **Não é P1 "de dia a dia" — é P2 com design cuidadoso**, ou P1 apenas na forma **conservadora** (registrar delta do turno em refs internas + "ver o que mudou", sem Rewind destrutivo).

### 2.2 Wire Inspector ACP — ring buffer

O `Framer` é **newline-delimited JSON-RPC** com `bufio.Scanner` de 64KB–4MB (`framer.go:72-75`), `pending map[int64]chan` para correlação (`framer.go:41-42`), e `readLoop` que **descarta silenciosamente linhas inválidas** (`framer.go:84-87`). Um ring buffer de wire precisa hookar `readLoop` (inbound) e `Call`/`Notify`/`Respond` (outbound).

Riscos e decisões:

1. **Memória.** 200 mensagens **cruas** é uma armadilha: um único `agent_message_chunk` não é grande, mas `tool_call` com `rawOutput` pode chegar a **4MB** (teto do scanner). 200 × 4MB = **800MB**. A proposta acerta ao perguntar "vale manter payloads gigantes?", e a resposta é **não**. **Recomendação:** ring buffer com **teto em bytes** (ex.: 8MB total), não em contagem; truncar cada payload por **header + primeiros N KB** e guardar um marcador `[truncado: X bytes]`. O código já tem o padrão de saneamento para isso (`normalizeToolOutput` com `sanitizeBase64` e corte em 16KB — `client.go:484-575`); reaproveitar a filosofia.

2. **Inundação de streaming.** `agent_message_chunk`/`agent_thought_chunk` chegam **centenas por turno**. Guardar todos afoga o buffer e o sinal útil (tool calls, handshakes, erros). **Não guarde chunks de texto/thinking no ring buffer** (ou agrupe em "N chunks, M bytes"). Guarde: `initialize`, `session/*`, `tool_call*`, `request_permission`, erros, e respostas com erro. A própria proposta sugere isso ("ou apenas headers/chamadas de ferramentas?") — confirmo: **só headers + tool calls + erros**, com amostragem de chunks.

3. **Custo de serialização.** `IncomingMessage.Params` e `.Result` já são `json.RawMessage` (`framer.go:18-19) — **não precisa re-serializar** para o buffer; basta **copiar os bytes** (cuidado: `json.RawMessage` referencia o `line` do scanner, que é reutilizado pelo `bufio.Scanner` em `Bytes()`? Não — `bufio.Scanner.Bytes()` retorna um slice que pode ser sobrescrito na próxima `Scan`. É preciso **copiar** (`append([]byte(nil), ...)`) antes de guardar, senão o buffer de wire mostra lixo mutante. **Esse é um bug fácil de introduzir.**

4. **Segredos.** Wire cru contém **conteúdo do usuário, caminhos, possivelmente tokens** (o token de sessão vai em header HTTP, não no stdio ACP — mas payloads de tool podem conter segredos). Um painel "Wire" que copia tudo para a UI é um vetor de vazamento em screenshot/suporte. **Redigir** campos sensíveis e deixar o painel explicitamente "dev, pode conter dados sensíveis".

5. **Fonte de dados para a UI.** O stream WS (`handleStream`, `server.go:2042-2097`) é **somente leitura para o servidor** e tem `SetReadLimit(4096)`; a UI **não pode puxar** o buffer por WS. O painel Wire precisa de um **endpoint REST** (ex.: `GET /api/dev/wire`) que devolva o snapshot do ring buffer — o que é **natural** e passa pelo token middleware. Não invente um canal bidirecional no WS.

**Veredito §2.2:** viável, mas **não do jeito ingenuamente especificado** (200 mensagens cruas). Teto em bytes + cópia de `RawMessage` + redaction + endpoint REST + exclusão/agrupamento de chunks. É P2 correto.

### 2.3 Cancelamento de Sessão ACP — **já está implementado e funciona**

Aqui a proposta pede algo que o repo **já faz**:

- `Client.Cancel(sessionID)` envia **notificação** `session/cancel` graciosa e, se o `Notify` falhar, cai para `SIGTERM` (`client.go:1490-1507`).
- Já há cancelamento **automático por timeout**: em `PromptSessionWithContent`, ao receber `context.DeadlineExceeded`/`Canceled`, o cliente **já envia `session/cancel`** antes de emitir o evento de erro (`client.go:1346-1364`).
- O servidor expõe `POST /api/cancel` → `handleCancel` → `client.Cancel` (`server.go:2017-2040`), e o frontend chama `cancelTurn(sessionId)` no botão "Parar" (`App.tsx:725-740`).
- Há **teste de wire** provando que `session/cancel` é escrito no pipe e que o cliente **não marca `dead`** em timeout (`client_wire_test.go:343-428`).

Sobre "corromper o framer ou a conexão stdio": **não corrompe.** O `Notify` adquire `writeMu` (`framer.go:210-213`), serializando com `Call`/`Respond` — não há escrita intercalada. É uma notificação sem `id`, então não há correlação pendente para vazar. O único ponto de atenção real: **`Cancel` não espera o `turn_done`**; a UI assume `isStreaming=false` imediatamente (`App.tsx:728`), mas o agente pode emitir chunks finais antes de parar. Isso é cosmético, não corrupção.

**O que É novo em B.3:** apenas "timeout configurável **por conversa**" — hoje `TurnTimeoutSec` é **global** (`config.go:28,93-107`) e aplicado no `SetTurnTimeout` (`server.go:227-231`) e lido no `startTurn` (`server.go:1481-1494`). Timeout por conversa exigiria coluna no `conversations` e leitura no `startTurn`. **Reescrever B.3 como "timeout por conversa"**, removendo "cancelamento explícito" (já feito). Isso muda a priorização.

---

## 3. Crítica à Priorização (P0 / P1 / P2)

**A divisão por fases faz sentido no espírito (barato→caro), mas há erros de classificação concretos.** Tabela corrigida:

| Item proposto | Fase proposta | Fase correta | Motivo (evidência) |
|---|---|---|---|
| Toggle `DeveloperMode` + SettingsModal | P0 | **P0, mas com escopo maior** | Falta escrita de config (§1.3). Incluir endpoint + `SetConfig`/`Save` + reler em runtime. |
| Editor `GEMINI.md`/`AGENTS.md` | P0 | **P0 (ok)** | Leitura pronta (`files.go`); **escrita é nova** — precisa endpoint de escrita com as mesmas guardas de `ValidateArtifactPath`. |
| Prompts dev na paleta | P0 | **P0 (ok)** | Só precisa de `scope` na tabela `saved_prompts` + filtro na UI. |
| Canal `stable`/`dev` no updater | P0 | **P0 (ok)** | Trivial em `check.go:53-59`. |
| Checkpoints + Rewind Git | P1 | **P2 (ou P1 conservador)** | Maior risco/dano (§2.1). Rewind destrutivo não é "dia a dia". |
| Timing + tokens por turno | P1 | **P1, mas depende de investigação** | Backend **descarta** `usage` (`client.go:1383-1386`); sem timestamp em ToolCall. Confirmar se o agente devolve `usage` antes de prometer. |
| Timeout configurável + cancel ACP | P1 | **P1 só para "timeout por conversa"** | Cancel explícito **já existe** (§2.3). |
| Diagnóstico em 1 clique | P1 | **P0 (promover)** | Barato e alto retorno; `diagnostics.go` já pronto. Subiu de valor. |
| Wire Inspector | P2 | **P2 (ok)** | Correto, com as ressalvas de §2.2. |
| Painel Git + Review por arquivo | P2 | **P2 (ok, talvez nem isso)** | Ver abaixo. |
| MCP por workspace + presets | P2 | **P2 (ok)** | `agy` é single-tenant global (`session/new` manda `mcpServers: []`, `client.go:1099-1102`) — risco de colisão em §1.2. |
| Console de logs | P2 | **P2 (ok)** | Precisa ring buffer de log; hoje só arquivo. |
| API Playground (P2) | P2 | **P3 / descartar** | Baixíssimo retorno; a API é sua, não de terceiros. Se quer testar, use `curl`. |

**Respostas diretas às perguntas da §3 da proposta:**

- **"Alguma feature do P1 deveria ir para P0?"** Sim: **Diagnóstico em 1 clique** (é o de melhor custo/benefício e o mais alinhado com o shape atual). E o **editor de GEMINI.md** deveria ser reforçado como P0 com **escrita**, não só visualização.
- **"Alguma do P0 deveria ser descartada?"** Não descartar, mas **rebaixar o "toggle"** de "trivial" para "P0 com backend novo" — ou ele vira fonte de retrabalho.
- **"Painel Git e Review por arquivo justificam o custo frente a VS Code/GitKraken?"** **Parcialmente.** O **Review por arquivo** tem valor próprio porque **fecha o loop agente→diff→aceite dentro do app** (VS Code não sabe "o que o agente mudou neste turno"). Já o **Painel Git genérico** (status/branch/commits) **não se justifica** — GitKraken/VS Code fazem melhor e o usuário dev já tem um deles aberto. **Corte o Painel Git de leitura**; mantenha só a **lista de arquivos tocados no turno** (que é a parte útil e alimenta o Review). Isso reduz escopo e risco.

---

## 4. Veredito Geral

**Recomendação: APROVAÇÃO COM AJUSTES (condicional).**

A tese "camada não intrusiva atrás de toggle" é a decisão de arquitetura certa para este app e deve ser mantida como guardrail. A proposta acerta em **princípio** (não fork, sem terminal/IDE/multi-janela, superfícies que já existem). Erra na **calibragem de esforço** de alguns itens e **classifica como "já existente" uma coisa (cancelamento) e como "trivial" outra que exige backend novo (toggle/config, tokens, MCP por workspace)**.

### Alertas de escopo (o que NÃO fazer agora)

1. **Não prometa "tokens in/out por turno" antes de verificar que o agente ACP devolve `usage`.** Se não devolver, a feature não existe sem mudar o agente. Faça um spike de 1 dia: capturar um `session/prompt` real e inspecionar o JSON de resposta. Enquanto isso, entregue **só o tempo de turno** (mensurável no `startTurn`/`turn_done` sem depender do agente).
2. **Não trate "Rewind via Git" como P1 de conforto.** Ou P2 com design conservador, ou um "ver o que o turno mudou" (read-only, refs internas) que **não reverte** nada — esse sim é P1 seguro e útil.
3. **Não transforme MCP-por-workspace em "lista filtrada".** O `agy` é global; associação por workspace é reconciliação de estado, com risco de colisão entre conversas. Se for fazer, faça **depois** de resolver a concorrência.
4. **Não adicione telas novas** para nada disso — o guardrail da proposta está correto. Settings (nova aba "Desenvolvedor"), Command Center (comandos `dev.*`), rodapé do `MessageBubble` (timing), `DiffViewer` (review), `ToolCallCard` (wire de uma tool), `PromptsPalette` (seeds). Todos existem.
5. **Não guarde estado do toggle em `localStorage`.** `config.json` é a fonte da verdade (o backend precisa saber o modo para redigir/registrar). Use `localStorage` só para preferências puramente visuais.

### Próximos passos sugeridos (ordem de execução)

1. **Spike (1–2 dias):** (a) inspecionar o JSON real de `session/prompt` para confirmar `usage`; (b) confirmar versão mínima de `git` e comportamento em repo sujo/untracked via `write-tree`/`update-ref` num sandbox.
2. **P0 real (todos coesos):** `DeveloperMode` no config + `POST /api/config/developer-mode` (releitura atômica, sem restart) + nova aba "Desenvolvedor" no `SettingsModal`; diagnóstico em 1 clique (extensão de `diagnostics.go`); editor de `GEMINI.md`/`AGENTS.md` **com escrita** reaproveitando as guardas de path; seeds dev na paleta (campo `scope` em `saved_prompts`); canal `dev` no updater.
3. **P1 conservador:** timing de turno (sem tokens, se o spike falhar); timeout **por conversa**; "arquivos tocados no turno" **read-only** via refs internas (sem reverter).
4. **P2:** Wire Inspector com teto em bytes/redaction/endpoint REST; Review por arquivo (aceitar/descartar hunks — depende de escrita segura); MCP por workspace (só após resolver concorrência); console de logs.
5. **Descartar/rebaixar:** Painel Git genérico; API Playground.

### Guardrails que eu reforçaria

- Toda superfície dev mora em **componente/aba existente** — sem rotas novas na UI.
- Toda escrita em disco do usuário (editor de `AGENTS.md`, apply/revert de patch) passa por `ValidateArtifactPath` **e por confirmação explícita** — o app já é conservador aqui (`resolveAllowedPath`, `server.go:2210-2287`); não afrouxe.
- Nenhuma operação silenciosa que **modifique** o workspace do usuário (git commits, revert) com toggle OFF. Silencioso só se for **read-only**.
- O toggle é **estado do backend**, persistido em `config.json`, consultado dinamicamente — não uma flag de frontend.

**Resumo final:** a proposta é **boa e aprovável como direção**, desde que (i) o escopo de "toggle" seja reconhecido como P0 com backend novo, (ii) Checkpoints/Rewind desça para P2 (ou vire "ver mudanças" read-only em P1), (iii) "cancelamento ACP" saia da lista (já existe), (iv) "tokens" seja condicionado ao spike, e (v) o Painel Git genérico seja cortado em favor do Review por arquivo. Feito isso, a camada dev **agrega valor real sem inflar o app** e mantém o chat limpo para o usuário comum — que é, corretamente, o princípio norteador.

---

### Apêndice — evidências citadas (arquivo:linha)

```
internal/config/config.go:21-37       Config sem DeveloperMode; Save() existe (263-297) mas SEM chamador
internal/config/config.go:93-107      TurnTimeout global (não por conversa)
main_wails.go:126-137                 GetConfig só expõe Port/BaseURL/Agent/Token (leitura)
main.go:57 / main_wails.go:227        LoadOrInit só no boot
internal/acp/client.go:1099-1102      session/new envia mcpServers: [] (MCP não é por sessão)
internal/acp/client.go:1346-1364      timeout JÁ envia session/cancel
internal/acp/client.go:1383-1386      resposta de session/prompt parseada só em StopReason (usage descartado)
internal/acp/client.go:1490-1507      Cancel() já implementado (notify + fallback SIGTERM)
internal/acp/events.go:24-32,61-63    ToolCall sem timestamp; TurnDone só StopReason
internal/acp/framer.go:18-19          Params/Result são json.RawMessage (cópia obrigatória p/ ring buffer)
internal/acp/framer.go:72-75          scanner 64KB–4MB (payloads até 4MB)
internal/acp/framer.go:84-87          linhas inválidas descartadas silenciosamente
internal/acp/framer.go:210-213        Notify sob writeMu (sem corrupção de framing)
internal/acp/client_wire_test.go:343  teste prova session/cancel no pipe + cliente vivo
internal/server/server.go:864-884     workspaces temp e cwd arbitrário (Git pode não existir)
internal/server/server.go:2017-2040   POST /api/cancel → client.Cancel
internal/server/server.go:2204-2287   ValidateArtifactPath/resolveAllowedPath (guardas de path p/ escrita)
internal/server/server.go:2042-2097   WS stream: read-only p/ servidor, SetReadLimit(4096)
internal/server/diagnostics.go:12-54  DiagnosticsResponse pronto p/ o relatório de 1 clique
internal/server/files.go:67           leitura de arquivo (escrita não existe)
internal/mcp/agy.go:112-142           enable/disable global via agy (single-tenant)
internal/updater/check.go:36-59       base URL + query (ponto de extensão do canal)
internal/store/prompts.go:22          tabela saved_prompts (precisa de scope/origin p/ seeds dev)
frontend/src/components/DiffViewer.tsx:17-77   diff textual por linha, não lê workspace/git
frontend/src/components/ToolCallCard.tsx:91-102  edit → DiffViewer via old/new_string
frontend/src/components/ChatView.tsx:44-58     WorkingIndicator: tempo só no cliente
frontend/src/App.tsx:725-740          botão Parar → cancelTurn (cancel já ligado na UI)
```
