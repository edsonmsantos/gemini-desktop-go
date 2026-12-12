# Plano — Resiliência de turnos: registrar conforme chega e recuperar em caso de falha

## Objetivo

Quando o app fecha/falha no meio de um turno, hoje se perde o que ainda estava em memória (eventos no `eventCh`, buffers SSE, fila do ACP). O correto é **registrar cada evento em arquivo conforme ele chega** (write-as-you-receive) e, em caso de falha, **recuperar o que foi feito** — o conteúdo parcial do assistente, o raciocínio e as tool calls executadas até o ponto da falha.

Referência estudada: **deepseek-harness** (`deepseek-ai/deepseek-harness`). O harness resolve isso com dois mecanismos que vamos adaptar:

1. **Log de sessão append-only (JSONL)** — todo fato durável é gravado no log no momento em que acontece ("model-visible means logged"), não só no fim do turno. A live UI lê de um stream em memória; o disco é a fonte da verdade.
2. **Fechamento de turno interrompido (`interruptedTurnClosers`)** — na recuperação, detecta o turno aberto sem `turn/end`, sintetiza resultados de erro para tool requests sem resposta (`TOOL_NOT_STARTED` / `TOOL_OUTCOME_UNKNOWN`) e fecha step/turno com motivo `interrupted`, deixando claro para o modelo o que aconteceu.

No nosso app o texto por chunk **já** é persistido no SQLite (`AppendOrUpdateChunk`, concat no banco). O que se perde hoje:

- Eventos emitidos pelo provider e ainda na fila (`eventCh`, `sessionQueue.events`) quando o processo morre — o SQLite só grava depois do consumidor processar.
- No modo síntese, `stepText` (loop.go) só é flushado ao fim do step.
- A marcação de "turno em andamento": sem ela, após um crash a UI trata a mensagem parcial como completa (não há `stopReason`).
- `native_messages` só recebe steps completos (ok — o regenerate já faz rewind).

## Decisões de design (opinadas)

- **V1 não faz auto-resume do stream HTTP** (impossível: o stream morreu). Comportamento: preservar tudo + fechar o turno como interrompido + usuário usa o botão Regenerar existente (que já faz rewind do histórico nativo). Auto-resume/continue fica como evolução futura — igual ao harness, que também fecha o turno e informa o modelo.
- **Journal em arquivo NDJSON por turno** em `~/.geminidesktop/turn-journals/<convID>/turn-<unixms>.jsonl` (fora do workspace da conversa → não polui artefatos). Completo vira `...jsonl.done`.
- **Escrita barata**: append com O_APPEND + buffer writer (flush a cada ~200ms), `Sync()` só no `turn_end`. O page cache do SO sobrevive a crash de processo (que é o caso real do usuário); durabilidade de energia/máquina já é coberta pelo SQLite WAL para o que foi processado.
- **Recuperação idempotente**: roda uma vez no startup; journals sem `turn_end` são recuperados e renomeados para `.done`.

## Como o harness inspira cada peça

| Harness | Nossa adaptação |
|---|---|
| `session.vN.jsonl` append-only | `turn_journal.go` — NDJSON por turno, escrito no ponto de emissão (antes de ir para a fila em memória) |
| `interruptedTurnClosers()` sintetiza tool results e fecha turno | `RecoverInterruptedTurns()` — marca tools pendentes como `interrupted`, seta `stopReason="interrupted"`, anexa nota "Turno interrompido" |
| Modelo é avisado para retry seguro | A nota de recuperação diz o que foi preservado; o regenerate já descarta o turno interrompido do histórico nativo |
| Texto do stream é commitado no settlement | Já somos melhores: texto por chunk no SQLite. O journal cobre a janela de perda (fila em memória) |

## Implementação

### 1. NOVO `internal/server/turn_journal.go` (+ `turn_journal_test.go`)

- Tipo `TurnJournal` com: `Open(convID, meta)` (cria dir + arquivo, grava `turn_start`), `Record(ev acp.Event)` (serializa e enfileira para writer goroutine), `Finish(reason string)` (grava `turn_end`, `Sync()`, fecha, renomeia `.done`), `Abort()` (fecha sem marcar concluído).
- Registros NDJSON: `turn_start` (engine, provider, model, userSeq), `chunk` (role `assistant`|`thought`, texto delta), `tool_call` (id, status, title, kind, name, rawInput, rawOutput), `plan`, `error`, `turn_done` (stopReason).
- Buffer writer por turno: goroutine + chan, flush a 200ms, `bufio.Writer`, append-only.
- `RecoverInterruptedTurns(store)`: lista journals `*.jsonl` (sem `.done` e sem `turn_end` no final) → para cada um:
  1. Replay dos `chunk` no store (só o sufixo que falta: compara o conteúdo atual da última mensagem do turno com o texto acumulado do journal; usa novo método `AppendToMessageID` para não depender de "última mensagem").
  2. Marca interrupção: `MarkTurnInterrupted(convID)` + `MarkPendingToolsInterrupted(convID)` (tools `pending`/`in_progress` → `interrupted`).
  3. Anexa mensagem `role="error"`: "Turno interrompido: o app foi encerrado durante a execução. O texto e as ferramentas executadas até aqui foram preservados."
  4. Grava `turn_end{reason:"interrupted_recovered"}` e renomeia para `.done` (idempotente).
- Hook de limpeza no delete de conversa (remover `<convID>` da pasta de journals).

### 2. `internal/server/engine.go` — ponto de emissão nativo

- No callback `onEvent` de `runNativeTurn` (engine.go ~950-985): antes de enviar ao `eventCh`, `journal.Record(ev)`. `turn_done`/`error` passam pelo mesmo ponto → o journal é fechado no terminal (via `startTurnWithObserver`, ver item 4).

### 3. `internal/acp/client.go` — ponto de emissão ACP

- Em `emitEvent` (client.go ~933): se houver journal ativo para a sessão, `Record(ev)` antes de enfileirar em `sessionQueue.events`. Campo `journal *server.TurnJournal` setado no início do turno (evitar ciclo de import: expor `JournalRecorder` interface ou colocar o journal como parâmetro do start do turno ACP).

### 4. `internal/server/server.go` — ciclo de vida do journal + panic safety

- `startTurnWithObserver` (server.go:1836):
  - Abre `TurnJournal` no início (registra `turn_start` com engine/model); `defer` garante fechamento.
  - Goroutine consumidora (1875): envolver o corpo com `recover()` — em caso de pânico: loga, chama a rotina de marcação de interrupção no store + `Finish("panic")`, sem derrubar o processo (hoje um pânico aqui CRASHA o app, comentário na linha 1838).
  - No `turn_done` sintético (safety net 2030-2043) e no `turn_done`/`error` normais: `Finish(stopReason)`.
- `RecoverInterruptedTurns` chamado no startup (após abrir o store — ver item 6).

### 5. `internal/store/store.go` — marcação de turno em andamento

- NOVO `BeginAssistantTurn(convID)`: insere linha assistant vazia com `meta={"streaming":true}` no início do turno (o `AppendOrUpdateChunk` existente já concatena nela, pois lastRole casa e não há `stopReason`).
- `UpdateAssistantTurnDone` (612-633): passa a remover `streaming` do meta ao setar `stopReason`.
- NOVOS: `AppendToMessageID(id, text)` (UPDATE `content = content || ?` por id — usado no replay), `MarkTurnInterrupted(convID)` (última assistant sem `stopReason` → `meta.stopReason="interrupted", meta.interrupted=true`), `MarkPendingToolsInterrupted(convID)` (tool_call com status pending/in_progress → `interrupted`), `FindOpenAssistantTurns()` (query auxiliar).

### 6. `main.go` / `main_wails.go`

- Após `NewStore(...)` e antes de servir: `srv.RecoverInterruptedTurns()` (com log do que foi recuperado). Idempotente; sem journal pendente não faz nada.

### 7. Frontend (mínimo)

- `frontend/src/components/MessageBubble.tsx`: pill discreta "Interrompido" em mensagens assistant com `meta.stopReason === 'interrupted'` (mesmo estilo muted dos metadados existentes).
- A nota de erro de recuperação já renderiza como bubble de erro normal; o botão Regenerar existente cobre o retry.
- `frontend/src/types.ts`: nenhuma mudança obrigatória (stopReason já existe em Meta).

### 8. Testes

- `turn_journal_test.go`: gravação/replay/fechamento; recuperação preenche só o sufixo; idempotência (`.done` é pulado); journal sem `turn_end` é recuperado, com `turn_end` não.
- Store: `BeginAssistantTurn` + concat de chunks + `UpdateAssistantTurnDone` limpa `streaming`; `MarkPendingToolsInterrupted`.
- Servidor (httptest): conversa com journal parcial (`turn_start` + chunks + tool_call pending, DB parcial) → `RecoverInterruptedTurns` → nota presente, tool `interrupted`, `stopReason=interrupted`, journal renomeado.
- Não quebrar: `go test -count=1 ./...` (com o skip já estabelecido do `TestSmoke_RealAgy`), `bash updates-backend/tests/license.sh`, `cd frontend && npm run build`.

## Execução e validação

- **Coding via subagentes DeepSeek V4 Flash (latest)**, um por área: (a) journal + recovery em Go; (b) hooks em engine/client/server; (c) store + main; (d) frontend pill. Eu (assistente principal) reviso diffs, mando rodadas de correção e rodo toda a validação.
- Após aprovação: copiar este plano para `PLANO_RESILIENCIA_TURNOS.md` na raiz do repo (padrão do projeto).
- Validação manual sugerida ao usuário: iniciar um turno com tools, matar o app (`pkill -9`), reabrir → mensagem parcial preservada + nota "Turno interrompido" + Regenerar funcionando.

## Fora de escopo (v1) / evoluções futuras

- Auto-resume/continue do turno interrompido (retomar o stream) — exige reconstrução do step em andamento.
- Persistência de `native_messages` por delta (hoje step-granular; o regenerate cobre o caso).
- Persistir a fila de steering (hoje em memória).
