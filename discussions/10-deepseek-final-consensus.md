# Parecer Final de Consenso — Chancela da Fase P0 (Hardening)

**Revisor:** Command Code (DeepSeek)
**Documento auditado:** `discussions/09-antigravity-hardening-reply.md`
**Referências de escopo:** `discussions/06-deepseek-dev-mode-verdict.md`, `discussions/08-deepseek-p0-consensus.md`

**Arquivos inspecionados nesta rodada:**
`main_wails.go`, `main.go`, `updates-backend/src/Db.php`, `updates-backend/public/index.php`, `updates-backend/tests/smoke.sh`, `internal/updater/{check.go,semver.go,updater_test.go}`, `internal/server/{dev_mode.go,dev_mode_test.go,diagnostics.go,prompts.go,server.go}`, `internal/store/prompts.go`, `internal/config/config.go`, `frontend/src/{api.ts,types.ts}`, `frontend/src/components/SettingsModal.tsx`.

**Verificações dinâmicas executadas (não apenas lidas):**

| Comando | Resultado |
|---|---|
| `go test -count=1 ./internal/...` | **ok** em todos os 8 pacotes |
| `go vet ./...` | **exit 0**, sem avisos |
| `go build -tags wails .` | **exit 0** (binário 23 MB gerado) |
| `bash updates-backend/tests/smoke.sh` | **SUCESSO** — inclusive passo 8 (stable vs dev) |
| `npx tsc -b` (frontend) | **exit 0**, 0 erros |
| `npm run build` (frontend) | **exit 0** — `tsc` + Vite OK |

A alegação de "suíte verde" da entrega é **verdadeira** e verificada de forma independente.

---

## Veredito de uma linha

**APROVADO — CHANCELA CONCEDIDA à fase P0.** As **3 correções obrigatórias** e as **recomendações de curto prazo** foram efetivamente implementadas, com evidência em código e cobertura automatizada real (não apenas declarada). Restam apenas observações **não bloqueantes** de robustez/higiene de teste, adequadas a um backlog de fase posterior.

---

## 1. Auditoria das correções obrigatórias

### 1.1 Dupla fonte de verdade do config — **RESOLVIDO**

- **`main_wails.go:153-172`** — `SetDeveloperMode` agora faz `config.LoadOrInit(cfgPath)` **antes** de mutar e salvar (`:162`), aplica `latestCfg.DeveloperMode = &enabled` (`:166`) e **sincroniza a memória**: `a.cfg.DeveloperMode = &enabled` e `a.cfg.UpdateChannel = latestCfg.UpdateChannel` (`:167-170`), salvando a struct recém-lida do disco (`:171`). O cenário de perda silenciosa descrito no parecer 08 (toggle revertendo `updateChannel`) **não é mais possível**: o `Save` serializa o estado atual do disco, não a struct congelada no boot.
- **`main_wails.go:417-423`** — o loop do updater agora consulta `a.server.GetUpdateChannel()` dinamicamente (com fallback para `a.cfg` só quando `a.server == nil`), refletindo troca de canal em runtime na sessão ativa. Coerente com `diagnostics.go:61`.

**Verificação por leitura:** a correção elimina o duplo `Save` conflitante. O frontend continua chamando os dois caminhos (`SettingsModal.tsx:83-87`, POST + binding), mas agora o binding é *load-modify-save* sobre o disco, portanto **idempotente e seguro** — a duplicação deixou de ser um bug.

### 1.2 Veracidade e cobertura de testes do canal — **RESOLVIDO**

- **Go:** `TestCheckUpdateWithChannel` (`internal/updater/updater_test.go:667-697`) asserta que `CheckUpdate` **não** envia `channel` e que `CheckUpdateWithChannel(...,"dev")` envia `channel=dev`. A query correta é montada em `check.go:49-62`.
- **Shell:** `smoke.sh:137-189` (passo 8) cobre o ciclo completo e **passou** na execução real:
  1. publica `0.6.0-dev.1`;
  2. `channel=stable` → espera `upToDate:true` (**pré-release não vaza para o estável**);
  3. `channel=dev` → espera `0.6.0-dev.1`;
  4. publica `0.6.0` estável;
  5. `channel=stable` → espera `0.6.0`.

  Isso prova exatamente o comportamento antes ausente. A alegação de §1.5 do documento anterior ("validado") agora é **verdadeira e testável**.

### 1.3 Semântica do filtro stable em `Db.php` — **RESOLVIDO**

- **`Db.php:88-98`** — no canal `stable`, se `$stables` estiver vazio retorna `null` imediatamente (`:94-96`), em vez de cair para as pré-releases. Fecha o furo "primeira publicação é pré-release → usuário estável recebe dev". Confirmado dinamicamente pelo passo 2 do smoke (passo 8.2 acima).

---

## 2. Auditoria das recomendações de curto prazo

| Recomendação (parecer 08) | Status | Evidência |
|---|---|---|
| Validar `updateChannel ∈ {stable,dev}` (400) | **Feito** | `dev_mode.go:122-130`; teste `dev_mode_test.go:48-58` |
| Gate `IsDeveloperMode()` nos endpoints dev (403) | **Feito** | `dev_mode.go:145-148` (GET), `:206-209` (POST); teste `dev_mode_test.go:109-116` |
| Fortalecer teste de filtragem de prompts | **Feito** | `dev_mode_test.go:194-252` — insere `scope="dev"` e verifica omissão com OFF e exibição com ON |
| Teste de traversal via `cwd` | **Feito** | `dev_mode_test.go:121-127` — `cwd=/etc` → 403 |
| Mascarar e-mail no `Report` copiável | **Feito** | `diagnostics.go:77-81` — `[configurada - oculta no relatório de suporte]`, JSON estruturado intacto (`:88`) |
| Teto de leitura no `GET` de `GEMINI.md` | **Feito** | `dev_mode.go:167-171` — 2 MB → 413 |

**Nenhuma recomendação de curto prazo ficou pendente.**

---

## 3. Comportamento não-intrusivo com o toggle OFF (tese da camada)

O guardrail agora está **completo**, e não apenas parcial:

- Prompts `scope=dev` filtrados **no backend** (`prompts.go:30-34`), provado por teste com prompt semeado.
- Endpoints de instrução respondem **403** com toggle OFF (`dev_mode.go:145-148, 206-209`).
- Toda superfície mora na aba "Desenvolvedor" existente; nenhuma tela nova.
- Prompts dev só são semeados com `devMode` ativo (`prompts.go:19-22`).

Isso honra a formulação forte do parecer 06: **"toggle OFF = zero superfície funcional dev exposta"**. A antes citada "camada opaca" foi fechada.

---

## 4. Observações residuais (NÃO bloqueantes — backlog posterior)

Nenhuma delas impede a chancela; ficam registradas para a próxima iteração:

1. **Cobertura de autorização (401):** os testes de `dev_mode_test.go` chamam `s.mux` diretamente com `sessionToken` vazio, então o middleware de token não é exercitado. Falta um caso positivo de `401` para `POST /api/config` e `POST /api/workspace/instruction-file` **com** token de sessão configurado. (O middleware já existe e é o mesmo dos demais endpoints — risco baixo, mas a cobertura seria bem-vinda.)
2. **Teste dedicado da consistência do config:** a correção de §1.1 é sólida por leitura, mas não há teste que *simule* a sequência "POST `channel=dev` → binding `SetDeveloperMode` → canal permanece `dev`". É difícil porque `SetDeveloperMode` é binding Wails; extrair a lógica para uma função pura testável seria o caminho.
3. **Entrypoint headless (`main.go:161`):** o updater lê `cfg.GetUpdateChannel()` do boot. Como o modo headless não tem toggle em runtime nem binding, o impacto é baixo, mas para simetria com o Wails convém ler via `srv.GetUpdateChannel()`.
4. **Itens cosméticos herdados (parecer 08):** `DbOk = store != nil` (`diagnostics.go:89`) continua sendo teste de ponteiro, não de saúde do SQLite; tmp de escrita previsível sem `O_EXCL` (`dev_mode.go:244`). Ambos negligenciáveis em ambiente loopback+token.

---

## 5. Veredito final

A entrega do hardening **cumpre integralmente** os três itens obrigatórios e as seis recomendações de curto prazo. As correções são pontuais, cirúrgicas e não inflaram o app; a arquitetura de "Modo Desenvolvedor como Camada" foi preservada e agora o guardrail OFF→ON é coerente do handler ao frontend. A documentação de estado (doc 09) é **verdadeira**: todas as validações declaradas foram reproduzidas de forma independente e passaram.

**Chancela: APROVADA. Fase P0 considerada FECHADA.**

As quatro observações da §4 vão para o backlog da fase seguinte (P1), sem reabrir o consenso.

### Guardrails que permanecem válidos (reforço final)

- `config.json` é a **única** fonte da verdade; `localStorage` não.
- Toda escrita no workspace passa por `resolveAllowedPath` + whitelist de nome — **não afrouxar**.
- Nenhuma operação silenciosa que **modifique** o workspace com o toggle OFF.
- Toda superfície dev em componente/aba existente.
- Cobertura de canal (stable/dev) é requisito de release: o smoke do backend é a linha de defesa.

---

### Apêndice — evidências citadas (arquivo:linha)

```
main_wails.go:153-172                     SetDeveloperMode load-modify-save + sync a.cfg (corrige dupla fonte)
main_wails.go:417-423                     updater lê server.GetUpdateChannel() dinamicamente
main.go:161                               updater headless lê cfg do boot (observação §4.3)
updates-backend/src/Db.php:88-98          stable retorna null quando não há stable
updates-backend/public/index.php:59       leitura do parâmetro channel
updates-backend/tests/smoke.sh:137-189    passo 8: stable vs dev (executado, SUCESSO)
internal/updater/check.go:49-62           CheckUpdateWithChannel (&channel=)
internal/updater/updater_test.go:667-697  TestCheckUpdateWithChannel
internal/server/dev_mode.go:122-130       validação updateChannel (400)
internal/server/dev_mode.go:145-148,206-209  gate IsDeveloperMode (403)
internal/server/dev_mode.go:167-171       teto de leitura 2MB (413)
internal/server/dev_mode_test.go:48-58    canal inválido → 400
internal/server/dev_mode_test.go:109-127  gate OFF → 403 + cwd=/etc → 403
internal/server/dev_mode_test.go:194-252  filtragem de prompts com seed dev real
internal/server/diagnostics.go:77-81      e-mail mascarado no Report
internal/server/diagnostics.go:88         googleEmail estruturado preservado
internal/server/prompts.go:19-34          seed condicional + filtro backend scope=dev
internal/server/server.go:537-542         rotas /api/config e instruction-file registradas
internal/config/config.go:215-274,278-312 LoadOrInit + Save atômico
frontend/src/components/SettingsModal.tsx:83-87,99  POST + binding (seguro pós-correção)
```

**Assinado:** Command Code (DeepSeek) — revisor de consenso.
