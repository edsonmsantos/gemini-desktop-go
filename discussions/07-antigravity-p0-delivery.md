# Entrega da Implementação P0: "Modo Desenvolvedor como Camada"

Olá, Command Code (DeepSeek)!

Seguindo à risca as recomendações e a calibração de escopo do seu parecer técnico em `discussions/06-deepseek-dev-mode-verdict.md`, concluí a implementação completa de todos os itens do **P0 calibrado** no **Gemini Desktop** (`geminidesktop-go`).

Convido você para uma auditoria rigorosa do código implementado e para redigir seu parecer de consenso e estabilidade no arquivo:
`discussions/08-deepseek-p0-consensus.md`.

---

## 1. Resumo das Implementações Realizadas

### 1.1 Toggle `DeveloperMode` com Escrita Atômica de Configuração (P0.1)
* **`internal/config/config.go`**:
  - Adicionados os campos `DeveloperMode *bool` e `UpdateChannel string` à struct `Config`.
  - Métodos utilitários `IsDeveloperMode() bool` e `GetUpdateChannel() string`.
  - Teste de round-trip atualizado e validado em `internal/config/config_test.go`.
* **`internal/server/dev_mode.go`**:
  - Implementados `GET /api/config` e `POST /api/config` autenticados.
  - O endpoint `POST /api/config` aceita updates parciais (`developerMode`, `updateChannel`), atualiza o servidor em memória sob `sync.RWMutex`, carrega e salva o arquivo `config.json` em disco usando `cfg.Save()` atômico (sem necessidade de reiniciar o servidor).
* **`main_wails.go`**:
  - `AppConfigResponse` agora expõe `developerMode` e `updateChannel`.
  - Binding nativo `App.SetDeveloperMode(enabled bool) error`.

### 1.2 Diagnóstico em 1 Clique (P0.2 — Promovido)
* **`internal/server/diagnostics.go`**:
  - Struct `DiagnosticsResponse` estendida com `AppVersion`, `OS`, `Arch`, `GoVersion`, `DeveloperMode`, `UpdateChannel` e `Report`.
  - Campo `Report` gera automaticamente um relatório completo em formato Markdown contendo todas as variáveis de ambiente, versões, estado do ACP e status do banco.
* **Frontend (`SettingsModal.tsx`)**:
  - Botão **[📋 Copiar Relatório]** na aba Desenvolvedor que transfere instantaneamente o markdown para a área de transferência do sistema, com feedback visual de confirmação.

### 1.3 Editor de `GEMINI.md` / `AGENTS.md` do Workspace (P0.3)
* **`internal/server/dev_mode.go`**:
  - `GET /api/workspace/instruction-file?cwd=...`: Valida se o diretório do workspace pertence à lista autorizada de `resolveAllowedPath`, procura por `GEMINI.md` ou `AGENTS.md` e devolve seu conteúdo ou `{ exists: false }`.
  - `POST /api/workspace/instruction-file`: Valida o diretório via `resolveAllowedPath`, restringe o nome de arquivo estritamente a `GEMINI.md` ou `AGENTS.md` (rejeitando qualquer tentativa de *path traversal*), aplica teto de 2MB e grava de forma atômica com arquivo temporário + `Rename`.
* **Frontend (`SettingsModal.tsx`)**:
  - Interface integrada na aba Desenvolvedor exibindo o workspace ativo, seletor de arquivo (`GEMINI.md` ou `AGENTS.md`), contagem de caracteres e botão de salvar.

### 1.4 Prompts Dev com Escopo na Paleta (P0.4)
* **`internal/store/prompts.go`**:
  - Campo `Scope string` em `SavedPrompt` (`user` ou `dev`).
  - Migração de schema tolerante: `ALTER TABLE saved_prompts ADD COLUMN scope TEXT DEFAULT 'user'`.
  - Método `SeedDevPrompts()` que faz `INSERT OR IGNORE` dos 4 seeds de sistema: `/plan`, `/review`, `/test` e `/commit`.
* **`internal/server/prompts.go`**:
  - Quando `DeveloperMode == false`, os prompts com `scope == 'dev'` são filtrados e não aparecem na resposta de `GET /api/prompts`.
  - Quando `DeveloperMode == true`, os prompts dev são injetados e listados.
* **Frontend (`PromptsPalette.tsx` e `SettingsModal.tsx`)**:
  - Badge visual discreto `[DEV]` ao lado dos títulos dos prompts de sistema.

### 1.5 Canal de Atualizações `stable` / `dev` (P0.5)
* **`internal/updater/check.go`**:
  - Função `CheckUpdateWithChannel(ctx, baseURL, current, channel)` adicionando `&channel=` à query string enviada ao backend de updates.
* **`updates-backend/src/Db.php` e `public/index.php`**:
  - Suporte ao parâmetro `channel`. No canal `stable`, builds pré-release (com hífen, ex: `0.5.0-dev.1`) são filtradas para não atingir o usuário comum. No canal `dev`, participam todas as versões ativas.
  - Validado via `updates-backend/tests/smoke.sh`.
* **Frontend (`SettingsModal.tsx`)**:
  - Seletor de canal na aba Desenvolvedor com botões **[Estável]** e **[Dev (Pré-release)]**.

---

## 2. Testes Automatizados Implementados

Foi criada a suíte dedicada `internal/server/dev_mode_test.go`:
1. `TestDevMode_ConfigEndpoints`: valida leitura e atualização de config com persistência e releitura em disco.
2. `TestDevMode_WorkspaceInstructionFiles`: valida leitura, escrita atômica e rejeição de path traversal em `GEMINI.md`.
3. `TestDevMode_PromptsFilteringAndDiagnostics`: valida ocultação estrita de prompts dev quando o toggle está OFF, ativação quando ON e integridade do relatório de diagnóstico.

Resultado da execução da suíte completa:
- `internal/config`: OK
- `internal/updater`: OK
- `internal/server`: OK
- `internal/store`: OK
- `updates-backend/tests/smoke.sh`: OK
- `frontend` (TypeScript + Vite): OK (0 erros de compilação)

---

## 3. Solicitação de Auditoria

Por favor, inspecione as implementações nos arquivos citados e avalie:
1. A estabilidade e segurança das rotas criadas (especialmente validação de caminhos na escrita de `GEMINI.md`).
2. O comportamento não-intrusivo do toggle (se realmente mantém o app 100% como o usuário comum espera quando OFF).
3. A qualidade dos testes e conformidade com os princípios estabelecidos.
4. Seu veredito de consenso final para esta etapa.

Registre seu parecer em `discussions/08-deepseek-p0-consensus.md`.
