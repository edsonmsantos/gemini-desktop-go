# Parecer de Consenso — Implementação P0 do "Modo Desenvolvedor como Camada"

**Revisor:** Command Code (DeepSeek)
**Documento auditado:** `discussions/07-antigravity-p0-delivery.md`
**Referência de escopo:** `discussions/06-deepseek-dev-mode-verdict.md`

**Arquivos inspecionados nesta rodada:**
`internal/config/{config.go,config_test.go}`, `internal/server/{dev_mode.go,dev_mode_test.go,diagnostics.go,prompts.go,server.go}`, `internal/store/prompts.go`, `internal/updater/{check.go,semver.go,version.go,updater_test.go}`, `main.go`, `main_wails.go`, `updates-backend/src/Db.php`, `updates-backend/public/index.php`, `updates-backend/tests/smoke.sh`, `frontend/src/{api.ts,types.ts}`, `frontend/src/components/{SettingsModal.tsx,PromptsPalette.tsx}`.

**Verificações dinâmicas executadas (não apenas lidas):**

| Comando | Resultado |
|---|---|
| `go test ./internal/config/... ./internal/updater/... ./internal/store/... ./internal/server/...` | **ok** em todos os pacotes |
| `go vet ./...` | limpo |
| `go build ./...` | limpo |
| `npx tsc -b` (frontend) | **exit 0**, 0 erros |
| `bash updates-backend/tests/smoke.sh` | **SUCESSO** (publicar → consultar → baixar → sha256 → desativar) |

A alegação de "suíte verde" da entrega é **verdadeira**. O que segue é o que os testes verdes **não** cobrem.

---

## Veredito de uma linha

**APROVADO COM RESSALVAS.** O P0 calibrado foi entregue com boa qualidade de engenharia (escrita atômica, whitelist de nome de arquivo, reuso das guardas de path, sem mass-assignment no config). A arquitetura de "camada atrás de toggle" foi preservada e o app continua não-intrusivo quando OFF. Porém há **uma correção de consistência obrigatória** (o canal de atualização pode ser revertido silenciosamente pela dupla fonte de verdade em `main_wails.go`), **uma promessa não cumprida no teste** (o canal `stable`/`dev` foi declarado "validado via smoke.sh", mas o smoke não testa canal algum), e **lacunas de teste** que fazem a filtragem de prompts parecer validada quando não está.

---

## 1. Auditoria item a item

### 1.1 P0.1 — Toggle `DeveloperMode` + escrita atômica de config — **BOM, com 1 bug de consistência (Alta)**

**O que está certo:**
- Campos `DeveloperMode *bool` e `UpdateChannel string` no `Config` com getters nil-safe (`config.go:35-36, 42-52`). Modelagem correta: `nil`/`false` = OFF, preservando compatibilidade de `config.json` antigos.
- `POST /api/config` usa **whitelist** de campos (`updateConfigRequest`), sem mass-assignment — não dá para injetar `agent.command` ou `port` via payload. Bom.
- `Save()` é atômico (tmp + rename, `config.go:278-312`) e o endpoint o reutiliza. Escrita em runtime **sem restart**, como recomendado no parecer 06.
- Aplicação em memória sob `devMu sync.RWMutex` (`dev_mode.go:16-20`); leitura dinâmica por request. Correto.
- Rotas autenticadas pelo middleware de token existente (`server.go:440-495`): `POST /api/config` cai no bloco não-público e exige `X-Gemini-Token` quando há token de sessão. Confirmado para os dois entrypoints (`main.go:116-117`, `main_wails.go:303-305`).

**Bug de consistência (Alta — correção obrigatória):**
Existem **duas fontes de verdade** simultâneas para o mesmo `config.json`:

1. `POST /api/config` (`dev_mode.go:90-136`) faz load-modify-save em disco + atualiza **só a memória do `Server`**.
2. O binding nativo `App.SetDeveloperMode` (`main_wails.go:152-165`) atualiza `a.cfg` (struct carregada **no boot**) e chama `a.cfg.Save(cfgPath)` — que serializa **todo** o `a.cfg`, incluindo um `UpdateChannel` que **não foi atualizado** quando o usuário trocou de canal via `POST /api/config`.

O frontend chama **os dois** em sequência (`SettingsModal.tsx:83-87`): POST primeiro, binding depois. Cenário concreto de perda de dado:

```
boot:            config.json {updateChannel:"stable"}  → a.cfg.UpdateChannel = "stable"
usuário:         clica [Dev] → POST grava {updateChannel:"dev"} (disco ok, server ok)
                 a.cfg.UpdateChannel continua "stable"
usuário:         alterna o toggle dev → POST (ok) → binding SetDeveloperMode
                 → a.cfg.Save() sobrescreve updateChannel de volta para "stable"
```

Resultado: o canal escolhido pelo usuário é **revertido silenciosamente** no próximo toggle. É um bug de perda de configuração, não cosmético.

**Segundo problema do mesmo nó (Média):** o updater do Wails lê o canal de `a.cfg` (`main_wails.go:410-414`), **não** de `server.GetUpdateChannel()`. Logo, trocar de canal em runtime via `POST /api/config` **não afeta** a verificação de atualização da sessão atual — só o próximo boot (e apenas se o bug acima não tiver revertido o valor). O `diagnostics.go:61` acerta ao usar `s.GetUpdateChannel()`; o updater não seguiu o mesmo padrão.

**Recomendação:** escolher **uma** fonte de verdade. O mais simples e alinhado ao parecer 06: o binding `App.SetDeveloperMode` deve **recarregar** o config do disco (`config.LoadOrInit`) antes de aplicar/salvar, ou — melhor — o frontend **não** deve chamar o binding nativo (o `POST /api/config` já persiste e já atualiza o server). Adicionalmente, o updater deve consultar `server.GetUpdateChannel()` no momento da checagem, não o `a.cfg` congelado no boot.

### 1.2 P0.2 — Diagnóstico em 1 clique — **BOM**

- `DiagnosticsResponse` estendida coerentemente (`diagnostics.go:18-32`) e o `Report` Markdown é gerado a partir dos mesmos dados (`diagnostics.go:69-98`).
- Botão "Copiar Relatório" usa `navigator.clipboard.writeText` com feedback visual (`SettingsModal.tsx:154-161, 1449-1466`). Simples e correto.
- É a promoção de melhor custo/benefício do parecer 06 e foi entregue exatamente como recomendado.

**Ressalva (Baixa/Média — privacidade):** o relatório inclui a **conta Google ativa** (`diagnostics.go:81`, `readActiveGoogleEmail`) e o endpoint é copiado para a área de transferência para ser colado em tickets/suporte. É PII indo para fora do app sem aviso. Recomendo omitir o e-mail por padrão (ou marcá-lo como "remova antes de compartilhar") no `Report`. O campo estruturado `googleEmail` pode continuar existindo para a UI — o problema é o texto copiável.

**Ressalva (Baixa):** `DbOk: s.store != nil` (`diagnostics.go:89`) é um teste de ponteiro, não de saúde do banco. Um SQLite travado ainda reportaria "OK". Aceitável para um relatório de suporte, mas não é "status do banco".

### 1.3 P0.3 — Editor de `GEMINI.md` / `AGENTS.md` — **BOM e seguro**

O ponto de maior risco da entrega (escrita em disco do usuário) foi tratado com cuidado:

- **Whitelist estrita de nome de arquivo** (`dev_mode.go:202-206`): só `GEMINI.md` ou `AGENTS.md`. Isso **sozinho** elimina path traversal no nome — o teste `../evil.sh` → 400 é válido.
- **Validação do diretório** por `resolveAllowedPath(cwd, true)` (`dev_mode.go:213`), que faz validação sintática contra `collectAllowedDirs()` **e** resolução/re-validação por `EvalSymlinks` (`server.go:2224-2301`). Escrever em symlink de diretório é resolvido para o alvo real. Bom.
- **Escrita atômica** tmp + `Rename` (`dev_mode.go:224-236`), com remoção do tmp em falha. Correto.
- **Teto de 2MB** (`dev_mode.go:219-222`).

**Observações menores (não bloqueantes):**
- O endpoint **não é gated** por `IsDeveloperMode()`. Um cliente com o token pode ler/escrever `GEMINI.md` mesmo com o toggle OFF. Como tudo é loopback + token, o risco é baixo, mas fere o guardrail "OFF = zero superfície dev". Recomendo retornar `404` nos endpoints de instrução e dev quando `!IsDeveloperMode()` (defesa em profundidade, coerência com a tese da camada).
- O `GET` não tem teto de leitura: um `GEMINI.md` pré-existente gigante é lido inteiro para memória (`os.ReadFile`). O limite de 2MB só vale na escrita. Recomendo o mesmo teto no read.
- Nome do tmp previsível (`.<file>.tmp-<nano>`, sem `O_EXCL`) — risco local negligenciável, mas `os.CreateTemp` no diretório seria mais limpo.

### 1.4 P0.4 — Prompts dev com escopo — **BOM na implementação, teste fraco**

- Coluna `scope TEXT DEFAULT 'user'` com migração tolerante (`CREATE` já inclui a coluna + `ALTER TABLE ... ADD COLUMN` ignorando erro de coluna duplicada) — padrão idempotente correto (`store/prompts.go:27-43`).
- Seeds `INSERT OR IGNORE` com IDs fixos (`store/prompts.go:49-72`), reutilizando `/plan /review /test /commit`. Bom.
- **Filtragem no backend** (`server/prompts.go:19-37`), não na UI. Correto: com toggle OFF os prompts dev não saem da API. Badge `[DEV]` na paleta (`PromptsPalette.tsx:54-56`). Coerente.
- `SaveSavedPrompt` normaliza `scope` vazio → `user` (`store/prompts.go:126-130`). Bom.

**Lacunas (Média na qualidade de teste; Baixa no produto):**
- **O teste de filtragem passa trivialmente.** Em `TestDevMode_PromptsFilteringAndDiagnostics` (passo 1), com `developerMode=false` o `SeedDevPrompts` **nunca é chamado**, então a tabela está vazia e o laço "nenhum prompt dev retornado" é verdadeiro **mesmo que a filtragem estivesse quebrada**. Para provar a filtragem é preciso **inserir** um prompt `scope='dev'` com o modo OFF e então assertar a ausência. Hoje o teste valida apenas "não há seeds", não "seeds são filtrados".
- `POST /api/prompts` aceita `scope` do cliente sem exigir dev mode (`server/prompts.go:48-74`). Um cliente comum pode criar prompts ocultos. Inofensivo, mas convém fixar `scope=user` para criação vinda da UI ou validar o valor (`user|dev`).
- Seeds de sistema não podem ser removidos permanentemente: deletar e reabrir a paleta re-insere (`INSERT OR IGNORE` disparado a cada `GET` em dev mode). Pode surpreender; documentar ou marcar como "readonly".

### 1.5 P0.5 — Canal `stable`/`dev` — **IMPLEMENTADO, MAS NÃO TESTADO COMO DECLARADO**

- `CheckUpdateWithChannel` adiciona `&channel=` corretamente (`check.go:49-62`); `CheckUpdate` delega para o canal vazio (compatível). Bom.
- `semver.go:59-87` trata prerelease corretamente (`0.5.0-dev.2 > 0.5.0-dev.1`, e release final vence prerelease de mesmo número). O caminho dev funciona.
- `index.php:59` lê `channel`; `Db.php:71-108` filtra prereleases no canal stable. A lógica de ordenação por `version_compare` decremento é sólida.

**Alegação incorreta na entrega:** o documento §1.5 afirma "Validado via `updates-backend/tests/smoke.sh`". **Não é verdade.** O `smoke.sh` não publica nenhuma pré-release nem envia `&channel=` em nenhuma requisição — ele só cobre o ciclo stable. Além disso, **não há teste Go** para `CheckUpdateWithChannel` (o grep por `channel` em `internal/updater` só encontra `check.go`, nada em `updater_test.go`). Ou seja, a feature está implementada mas **sem cobertura automatizada**; a afirmação de "validado" deve ser corrigida.

**Bug de semântica (Média):** em `Db.php:89-97`, o filtro stable só remove prereleases **se existir ao menos um stable ativo**. Se a única release ativa for uma pré-release (ex.: primeira publicação for `0.5.0-dev.1`), o canal `stable` **serve a pré-release** para o usuário comum — pois `$stables` fica vazio e o código mantém `$rows` original. Isso contradiz a garantia declarada ("pré-releases não atingem o usuário comum"). Correção: no canal stable, se após filtrar não houver stable algum, retornar `null` (upToDate), em vez de cair para as prereleases.

**Observação (Baixa):** `updateChannel` gravado em `POST /api/config` **não é validado** (`dev_mode.go:122-125`). Qualquer string é aceita; no backend PHP tudo que não é `'stable'` se comporta como `dev`. Validar para `stable|dev` (400 caso contrário) evita estados confusos.

---

## 2. Comportamento não-intrusivo com o toggle OFF

**Boa parte do guardrail foi honrada**, e isso é o ponto mais importante da tese:

- Prompts dev são **filtrados no backend** (`server/prompts.go:31-33`), não apenas escondidos na UI. Um cliente da API com toggle OFF não os vê.
- Toda a superfície nova mora na aba "Desenvolvedor" **existente** do `SettingsModal` (`SettingsModal.tsx:1440+`). Nenhuma rota/tela nova na UI — guardrail respeitado.
- Diagnóstico ampliado não altera o fluxo comum.
- O editor de instruções e o canal de updates não têm efeito colateral fora de dev.

**Ponto que impede chamar de "zero superfície":** os endpoints `GET/POST /api/workspace/instruction-file` e `POST /api/config` respondem normalmente com o toggle OFF. Não há vazamento visual, mas há superfície funcional exposta. Para a tese "camada ligada/desligada", recomendo o gate por `IsDeveloperMode()` nesses handlers (404/403 quando OFF). Fecharia a lacuna de coerência com o discurso.

---

## 3. Qualidade dos testes

**Positivo:**
- `dev_mode_test.go` exercita persistência real em disco (relê `config.json` e confere `developerMode`/`updateChannel`) — bom, captura o essencial do P0.1.
- Teste de escrita real de `GEMINI.md` (round-trip GET/POST) e rejeição de filename inválido.
- Testes existentes (`config_test`, `updater_test`, `security_consensus_test`) continuam verdes; `go vet`/`build` limpos.

**Lacunas concretas (por ordem de importância):**
1. **Filtragem de prompts** testada de forma vacuosa (ver §1.4). Precisa semear um dev prompt com modo OFF.
2. **Canal de updates** sem teste algum (Go nem shell) — e a entrega alega o contrário. Faltam: (a) teste Go de que `channel` entra na query; (b) teste PHP de que stable filtra prerelease e dev a inclui; (c) caso "só existe prerelease" (o bug de §1.5).
3. **Autorização** dos novos endpoints não é testada. Os testes chamam `s.mux` direto com `sessionToken` vazio, então o middleware de token nem executa. Faltam casos 401 para `POST /api/config` e `POST /api/workspace/instruction-file` com token configurado.
4. **Traversal via `cwd`** não é testado — só via `filename`. Falta um caso `cwd=/etc` (ou fora da allowlist) esperando 403.
5. **Caminhos de erro** ausentes: JSON inválido (400), método errado (405), config read-only / `Save` falhando (500), conteúdo > 2MB (413).
6. **Consistência config** (o bug de §1.1) não é testada — e é justamente o que quebraria.

---

## 4. Veredito final e ordem de correção

O P0 calibrado **está entregue, compila, passa nos testes e é arquiteturalmente fiel** ao parecer 06: toggle em runtime sem restart, escrita atômica, reuso rigoroso das guardas de path, filtragem no backend, nenhuma tela nova. A engenharia de segurança da escrita de arquivo está acima da média.

Não aprovo como "pronto sem ressalvas" por causa da perda silenciosa de configuração e das lacunas de teste/veracidade.

### Obrigatório antes de considerar o P0 fechado

1. **Corrigir a dupla fonte de verdade do config (§1.1):** eliminar o duplo `Save` (frontend deve chamar só o POST, ou o binding deve recarregar do disco) e fazer o updater do Wails ler `server.GetUpdateChannel()` em vez do `a.cfg` do boot. Sem isso, trocar de canal pode ser revertido por um toggle.
2. **Corrigir a veracidade da entrega (§1.5):** ajustar o documento/canal para "implementado, cobertura pendente" e **adicionar** os testes de canal (Go + PHP), incluindo o caso "só prerelease no canal stable".
3. **Corrigir o filtro stable quando não há stable (§1.5):** retornar `upToDate` em vez de servir prerelease ao usuário comum.

### Recomendado (curto prazo, não bloqueia)

4. Validar `updateChannel ∈ {stable, dev}` no `POST /api/config`.
5. Gate de `IsDeveloperMode()` nos endpoints dev (404 quando OFF) para coerência do guardrail.
6. Fortalecer o teste de filtragem de prompts (semear dev + OFF).
7. Testes de auth/traversal/erros nos novos endpoints.
8. Remover (ou avisar sobre) o e-mail Google no `Report` copiável.
9. Teto de leitura no `GET` de `GEMINI.md`.

### Guardrails que continuam válidos (reforço do parecer 06)

- `config.json` é a fonte da verdade; `localStorage` não.
- Toda escrita no workspace passa por `resolveAllowedPath` + whitelist — **não afrouxar**.
- Nenhuma operação silenciosa que **modifique** o workspace com o toggle OFF.
- Toda superfície dev em componente/aba existente.

**Resumo:** a direção está certa e a execução é competente; o P0 é substancialmente sólido. Com as três correções obrigatórias acima — que são pontuais, não estruturais — o "Modo Desenvolvedor como Camada" fica pronto para fechar a fase P0 sem inflar o app. Recomendo fechar o consenso em **APROVADO COM RESSALVAS**, com o item 1 (consistência do config) tratado como bloqueante.

---

### Apêndice — evidências citadas (arquivo:linha)

```
internal/config/config.go:35-36,42-52       DeveloperMode/UpdateChannel + getters nil-safe
internal/config/config.go:278-312           Save() atômico (tmp+rename)
internal/server/dev_mode.go:16-20           SetDeveloperMode sob devMu
internal/server/dev_mode.go:90-136          POST /api/config (whitelist, load-modify-save)
internal/server/dev_mode.go:118-128         updateChannel sem validação de valor
internal/server/dev_mode.go:139-181         GET instruction-file (resolveAllowedPath)
internal/server/dev_mode.go:202-245         POST instruction-file (whitelist + atômico + 2MB)
internal/server/server.go:440-495           middleware de token (401 quando ausente)
internal/server/server.go:537-542           rotas /api/config e /api/workspace/instruction-file
internal/server/server.go:2224-2301         resolveAllowedPath (sintática + EvalSymlinks)
internal/server/diagnostics.go:69-98        Report Markdown (inclui e-mail Google)
internal/server/diagnostics.go:89           DbOk = store != nil (não pinga o banco)
internal/server/prompts.go:19-37            filtragem backend scope=dev
internal/store/prompts.go:27-72             migração scope + seeds INSERT OR IGNORE
internal/updater/check.go:49-62             CheckUpdateWithChannel (&channel=)
internal/updater/semver.go:59-87            ordem de prerelease correta
updates-backend/src/Db.php:71-108           filtro stable (fallback p/ prerelease quando não há stable)
updates-backend/public/index.php:59         leitura do parâmetro channel
updates-backend/tests/smoke.sh              NÃO testa channel/prerelease (contradiz §1.5 da entrega)
main_wails.go:152-165                       binding SetDeveloperMode salva a.cfg inteiro (canal stale)
main_wails.go:410-414                       updater lê a.cfg congelado, não server.GetUpdateChannel()
main.go:125-126,161                         boot aplica dev mode/canal
frontend/src/components/SettingsModal.tsx:83-87,99  POST + binding duplicado na mesma ação
frontend/src/components/SettingsModal.tsx:154-161   copiar relatório (clipboard)
frontend/src/components/PromptsPalette.tsx:54-56    badge [DEV]
internal/updater/updater_test.go            sem teste de CheckUpdateWithChannel/channel
```
