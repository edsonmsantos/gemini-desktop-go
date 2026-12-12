# Plano de execução — Verificação periódica de atualizações com o app aberto

> Aprovado em 2026-12-10. Execução: subagentes com modelo DeepSeek V4 Flash
> (latest); o operador humano apenas revisa e valida.

## Objetivo

Usuários que nunca fecham o Gemini Desktop devem receber novas versões sem
reiniciar manualmente. O app passa a:

1. Consultar o servidor em background (4h + ao focar/restaurar a janela).
2. Baixar a versão nova em segundo plano (já acontece hoje) e avisar o usuário.
3. Oferecer **"Reiniciar agora"** e **"Instalar ao sair"**, com indicação no tray.
4. Aplicar a atualização no encerramento, caso agendada.

Política escolhida: **pedir para reiniciar** (nunca reinicia sozinho) e
checagem **4h + ao focar o app**.

## Estado atual (referências)

- Checagem única no startup: goroutine com sleep 2s em
  `main_wails.go:537-545` → `App.CheckForUpdate(true)`.
- `App.CheckForUpdate(background bool)` (`main_wails.go:589-656`) já baixa e
  verifica SHA-256: arquivo final em `~/.geminidesktop/updates/*.new`
  (`internal/updater/download.go:72-181`, cache por hash).
- Aplicação: `App.InstallUpdate` (`main_wails.go:108-142`) →
  `updater.SpawnApplyAndQuit` (`internal/updater/apply.go:89-107`) que gera
  helper detached `--update-apply --update-pid <pid> --update-new <bin>` e o
  app chama `wailsRuntime.Quit` após 300ms. Swap com backup/rollback:
  `apply.go:161-331`. No Windows o swap só acontece após o processo antigo
  sair (exe bloqueado) — já tratado.
- Loop periódico de exemplo: revalidação de licença com
  `time.NewTicker(4*time.Hour)` em `main_wails.go:550-585`.
- Tray: `fyne.io/systray` (fork em `third_party/systray`), itens estáticos em
  `main_wails.go:471-525`; `MenuItem.SetTitle/Hide/Show` disponíveis
  (`third_party/systray/systray.go:221-285`).
- Notificação nativa: `Server.NotifyDesktop` → `notify-send` (Linux)
  `server.go:2130-2138`; sem toast no Windows (usar tooltip do tray).
- UI: banner `UpdateBanner.tsx` (botão "Atualizar agora" +
  `installUpdate()` em `api.ts:1240-1245`); status via WS `update_status` /
  `update_available` (`server.go:2856-2873`, `updater_handlers.go:43-61`).
- Config: `AutoUpdateCheck` (default true) usado só no primeiro check
  (`main_wails.go:590`); `GET /api/config` devolve **hardcoded true** em
  `dev_mode.go:117` (bug a corrigir); `UpdateChannel`/`UpdateBaseURL` já são
  lidos por check.

## Mudanças

### 1. Loop periódico + checagem ao focar — `main_wails.go`

- Substituir a goroutine one-shot (537-545) por um loop:
  - primeira checagem ~5s após o startup (mantém comportamento atual);
  - `time.NewTicker(4 * time.Hour)`;
  - `select { case <-ctx.Done(): return; case <-ticker.C: a.CheckForUpdate(true) }`.
- Novo binding Wails `CheckForUpdateOnFocus()` → `a.CheckForUpdate(true)`
  (throttled). Chamado por:
  - `window.addEventListener('focus', ...)` no frontend (`App.tsx`, debounce
    simples no JS de ~1min);
  - clique no item do tray "Abrir Gemini Desktop" (`main_wails.go`, onde já
    chama `WindowShow`).
- **Throttle** em `CheckForUpdate`: campo `lastAutoCheck time.Time` sob
  `updateMu`; quando `background == true` e
  `time.Since(lastAutoCheck) < 10*time.Minute` → retorna sem consultar.
  Checagem manual (`background == false`: botão "Verificar agora") ignora o
  throttle.
- **Config sempre atualizada**: no início de `CheckForUpdate`, recarregar do
  disco com `config.LoadOrInit("")` (em vez do `a.cfg` em memória) para
  respeitar mudanças de `AutoUpdateCheck`/`UpdateChannel`/`UpdateBaseURL`
  feitas nas Configurações sem reiniciar. Manter `a.cfg` como fallback.
- **Guarda de concorrência**: `atomic.Bool` `checkingUpdate` para ticker +
  foco + manual não rodarem simultaneamente (o cache do download já deduplica
  arquivo, mas evita status "checking" sobrepostos).

### 2. Aviso ao usuário quando o download termina — `main_wails.go`

Ao final de `CheckForUpdate` com sucesso (linhas 638-655, onde já faz
`BroadcastUpdateAvailable`):

- **Notificação desktop** (Linux): `a.server.NotifyDesktop("Gemini Desktop",
  "Nova versão X disponível — clique para atualizar no app.")`, deduplicada
  por versão (`map[string]bool notifiedVersions`; 1x por sessão).
- **Tray**:
  - novo item dinâmico criado junto dos outros itens:
    `mUpdate := systray.AddMenuItem("", ...)` com `mUpdate.Hide()` inicial;
  - canal `a.trayUpdateCh chan string` (buffer 1) consumido no mesmo select
    do loop do tray (508-519); ao receber a versão: `mUpdate.SetTitle("Nova
    versão X — reiniciar para aplicar")`, `mUpdate.Show()`,
    `systray.SetTooltip("Gemini Desktop — atualização disponível")`;
  - `mUpdate.ClickedCh` → `a.InstallUpdate()`.
- Windows (sem notify-send): basta o item + tooltip do tray.

### 3. "Instalar ao sair" — `main_wails.go`, `App.tsx`, `UpdateBanner.tsx`, `api.ts`

- Novo campo `applyOnQuit bool` em `App` (sob `updateMu`).
- Novo binding `ScheduleInstallOnQuit()`: marca `applyOnQuit = true` e emite
  status via `server.BroadcastUpdateStatus("scheduled", info, "")`
  (string genérica já aceita; frontend trata).
- `shutdown()` (`main_wails.go:670-692`): se `downloadedUpdatePath != ""` e
  `applyOnQuit` → chamar `updater.SpawnApplyAndQuit(self, newBin)` antes de
  encerrar. O helper espera o PID sair e faz o swap (comportamento atual).
  Sem agendamento, o download permanece como hoje (banner reaparece na
  próxima sessão).
- `UpdateBanner.tsx`:
  - botão secundário **"Instalar ao sair"** → `scheduleInstallOnQuit()`;
  - estado `scheduled`: texto "Será instalada ao fechar o app" e botões
    desabilitados;
  - "Atualizar agora" desabilitado enquanto `isStreaming` (passar prop do
    `App.tsx`) com tooltip "Aguarde o turno terminar" (evita matar turno em
    andamento).
- `api.ts`: função `scheduleInstallOnQuit()` invocando o binding Wails.

### 4. Correção do toggle de auto-atualização — `dev_mode.go`, `SettingsModal.tsx`

- `dev_mode.go:117`: responder `autoUpdateCheck` real
  (`cfg.AutoUpdateEnabled()`) em vez de `true`.
- `SettingsModal.tsx` (seção Atualizações, 2835-2957): checkbox
  "Verificar atualizações automaticamente" usando
  `updateRuntimeConfig({ autoUpdateCheck })` (API já existe,
  `api.ts:1306-1314`).

### 5. Modo headless (`main.go`) — paridade básica

- Trocar a checagem única (216-234) por ticker de 4h + download quando houver
  versão nova.
- No sinal de shutdown (SIGINT/SIGTERM): se houve download, chamar
  `updater.SpawnApplyAndQuit` antes de sair (sem reiniciar sozinho — aplica na
  próxima saída do processo).

## Arquivos

| Arquivo | Mudança |
|---|---|
| `main_wails.go` | ticker 4h, throttle, guarda de concorrência, config reload, notificação, item dinâmico do tray, bindings `CheckForUpdateOnFocus`/`ScheduleInstallOnQuit`, apply-on-quit no `shutdown()` |
| `main.go` | ticker + download + apply no sinal de saída |
| `internal/server/dev_mode.go` | `autoUpdateCheck` real no GET `/api/config` |
| `internal/server/updater_handlers.go` | (revisão) garantir que `BroadcastUpdateStatus` aceita `"scheduled"` sem mudança de contrato |
| `frontend/src/api.ts` | `scheduleInstallOnQuit()` |
| `frontend/src/App.tsx` | listener de `focus` (debounced) → check; prop `isStreaming` para o banner; estado `scheduled` no WS |
| `frontend/src/components/UpdateBanner.tsx` | botão "Instalar ao sair", estado agendado, bloqueio durante streaming |
| `frontend/src/components/SettingsModal.tsx` | checkbox de atualização automática |

## Verificação

1. `cd frontend && npx tsc -b && npm run build`.
2. `go build ./...` e `go test -count=1 ./...` (falha conhecida apenas em
   `TestSmoke_RealAgy`, dependente do agy local).
3. Teste manual com servidor fake:
   - rodar `httptest` local servindo `/api/latest` com versão `9.9.9`
     (`GEMINI_DESKTOP_UPDATE_URL` apontando para ele, ou `UpdateBaseURL` no
     config):
   - confirmar download em `~/.geminidesktop/updates/*.new`, banner
     `update_available`, `notify-send` (Linux), item no tray, tooltip;
   - "Instalar ao sair" → `shutdown()` dispara o helper e a troca ocorre
     (verificar versão no log pós-relançamento e ausência de `.old`);
   - "Atualizar agora" com turno ativo → botão desabilitado.
4. Focar/restaurar a janela < 10 min após um check → sem nova consulta
   (throttle); > 10 min → consulta.
5. Publicação (checklist AGENTS.md): bump `wails.json` + `version.go`, card no
   `updates-backend/public/app.html`, `release-to-vps.sh`, validação dos
   endpoints — quando for a hora de distribuir.
