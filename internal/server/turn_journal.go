package server

// Journal de turnos (write-ahead log em NDJSON).
//
// Motivação: os eventos do provider (acp.Event) passam por filas em memória
// (eventCh, sessionQueue.events) antes de serem persistidos no SQLite. Se o
// processo morrer no meio de um turno, tudo o que estava nessas filas é
// perdido. O journal resolve isso gravando cada evento no disco no MOMENTO DA
// EMISSÃO (antes de entrar em qualquer fila em memória); na próxima inicialização
// RecoverInterruptedTurns reaplica o que falta no store e fecha o turno como
// interrompido.
//
// Formato: um arquivo NDJSON por turno em
// <turnJournalsDir>/<convID>/turn-<unixMillis>-<nano>.jsonl. Turnos concluídos
// (ou recuperados) são renomeados para o mesmo caminho + ".done".
//
// Durabilidade: escrita append-only com bufio.Writer e flush a cada 200ms, sem
// Sync() nos flushes (o page cache do SO sobrevive a crash de processo, que é o
// caso real do usuário); o Sync() acontece apenas no fechamento do turno. O
// SQLite (WAL) cobre durabilidade de energia/máquina para o que já foi
// processado.

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/store"
)

// Constantes de configuração do journal.
const (
	// turnJournalChannelCap é a capacidade do canal do writer. Cheio, o
	// Record bloqueia (correto: descartar perderia dados).
	turnJournalChannelCap = 1024
	// turnJournalFlushInterval é o intervalo de flush do bufio.Writer.
	turnJournalFlushInterval = 200 * time.Millisecond
	// turnJournalWriteBufferSize é o tamanho do buffer do bufio.Writer.
	turnJournalWriteBufferSize = 32 * 1024
	turnJournalDirPerm         = 0o700
	turnJournalFilePerm        = 0o644
	turnJournalExt             = ".jsonl"
	// turnJournalDoneExt é o sufixo acrescentado ao nome do arquivo quando o
	// turno é concluído/recuperado: turn-<...>.jsonl → turn-<...>.jsonl.done.
	turnJournalDoneExt    = ".done"
	turnJournalDoneSuffix = turnJournalExt + turnJournalDoneExt
	// turnJournalVersion é a versão do formato, gravada no turn_start.
	turnJournalVersion = 1
	// turnInterruptedNote é a mensagem anexada ao histórico após a recuperação.
	turnInterruptedNote = "Turno interrompido: o app foi encerrado durante a execução. O texto e as ferramentas executadas até aqui foram preservados."
	// turnJournalRecoveredStopReason marca no journal o motivo do fechamento
	// sintetizado pela recuperação.
	turnJournalRecoveredStopReason = "interrupted_recovered"
)

// turnJournalsDir é o diretório raiz dos journals. Fica fora do workspace da
// conversa para não poluir artefatos do usuário. Mutável apenas via
// SetTurnJournalsDir (testes).
var turnJournalsDir = defaultTurnJournalsDir()

var turnJournalsDirMu sync.RWMutex

// defaultTurnJournalsDir devolve o caminho padrão: ~/.geminidesktop/turn-journals.
func defaultTurnJournalsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		// Fallback: sem HOME resolvível, usa o temp do sistema (nunca falha).
		return filepath.Join(os.TempDir(), ".geminidesktop", "turn-journals")
	}
	return filepath.Join(home, ".geminidesktop", "turn-journals")
}

// SetTurnJournalsDir sobrescreve o diretório raiz dos journals. Existe para os
// testes poderem isolar a escrita em t.TempDir().
func SetTurnJournalsDir(dir string) {
	turnJournalsDirMu.Lock()
	turnJournalsDir = dir
	turnJournalsDirMu.Unlock()
}

// currentTurnJournalsDir lê o diretório raiz atual de forma segura.
func currentTurnJournalsDir() string {
	turnJournalsDirMu.RLock()
	defer turnJournalsDirMu.RUnlock()
	return turnJournalsDir
}

// convIDPattern valida o ID da conversa antes de usá-lo em caminhos de arquivo
// (defesa contra path traversal: "..", "/" e "\" nunca passam).
var convIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// validateConvID garante que o ID é seguro para compor caminhos.
func validateConvID(convID string) error {
	if convID == "" {
		return errors.New("convID vazio")
	}
	if !convIDPattern.MatchString(convID) {
		return fmt.Errorf("convID inválido para o journal: %q", convID)
	}
	return nil
}

// journalRecord é uma linha do NDJSON. Um único struct plano (com omitempty)
// cobre todos os tipos de registro do v1.
type journalRecord struct {
	// V é a versão do formato (apenas no turn_start).
	V int `json:"v,omitempty"`
	// Type é o tipo do registro: turn_start, chunk, tool_call, plan, error, turn_done.
	Type string `json:"type"`
	// Ts é o timestamp Unix em milissegundos.
	Ts int64 `json:"ts,omitempty"`

	// ConvID e Engine aparecem no turn_start.
	ConvID string `json:"convId,omitempty"`
	Engine string `json:"engine,omitempty"`

	// Chunks: role = "assistant" | "thought".
	Role string `json:"role,omitempty"`
	Text string `json:"text,omitempty"`

	// Tool calls.
	ID        string          `json:"id,omitempty"`
	Status    string          `json:"status,omitempty"`
	Title     string          `json:"title,omitempty"`
	Kind      string          `json:"kind,omitempty"`
	Name      string          `json:"name,omitempty"`
	RawInput  json.RawMessage `json:"rawInput,omitempty"`
	RawOutput json.RawMessage `json:"rawOutput,omitempty"`

	// Plano (JSON do acp.Plan).
	Content json.RawMessage `json:"content,omitempty"`

	// Erros.
	Msg string `json:"msg,omitempty"`

	// Fim de turno.
	StopReason string `json:"stopReason,omitempty"`
}

// nowUnixMillis é isolado para os testes poderem raciocinar sobre timestamps.
func nowUnixMillis() int64 { return time.Now().UnixMilli() }

// marshalJournalRecord serializa um registro como uma única linha JSON
// (sem indentação, terminada em "\n").
func marshalJournalRecord(rec journalRecord) ([]byte, error) {
	if rec.Ts == 0 {
		rec.Ts = nowUnixMillis()
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// TurnJournal grava os eventos de um turno em disco conforme chegam.
//
// Ciclo de vida: NewTurnJournal → N × Record → Finish (turno completo) ou
// Abort (interrompido, deixa o .jsonl para a recuperação). Finish e Abort são
// idempotentes e Record após o fechamento é no-op.
type TurnJournal struct {
	mu     sync.Mutex
	convID string
	// path é o caminho do arquivo .jsonl (sem o sufixo .done).
	path string
	file *os.File
	// ch transporta linhas já serializadas até a goroutine escritora.
	ch chan []byte
	// doneCh é fechado pela goroutine escritora depois de drenar, dar flush,
	// Sync() e Close() no arquivo.
	doneCh chan struct{}
	// closed indica que Finish/Abort já rodou: novos Records são ignorados.
	closed bool
	// closeOnce garante a idempotência de Finish/Abort.
	closeOnce sync.Once
}

// NewTurnJournal cria (ou reabre) o journal de um turno da conversa convID.
// O arquivo nasce com a linha turn_start já gravada no disco, para que a
// recuperação o enxergue mesmo se o processo morrer imediatamente depois.
func NewTurnJournal(convID, engine string) (*TurnJournal, error) {
	if err := validateConvID(convID); err != nil {
		return nil, err
	}

	dir := filepath.Join(currentTurnJournalsDir(), convID)
	if err := os.MkdirAll(dir, turnJournalDirPerm); err != nil {
		return nil, fmt.Errorf("falha ao criar pasta do journal: %w", err)
	}

	now := time.Now()
	name := fmt.Sprintf("turn-%d-%d%s", now.UnixMilli(), now.UnixNano(), turnJournalExt)
	path := filepath.Join(dir, name)

	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, turnJournalFilePerm)
	if err != nil {
		return nil, fmt.Errorf("falha ao abrir journal %s: %w", path, err)
	}

	// Primeira linha gravada direto no arquivo (sem buffer): visível para outro
	// processo/leitor assim que NewTurnJournal retorna.
	startLine, err := marshalJournalRecord(journalRecord{
		V:      turnJournalVersion,
		Type:   "turn_start",
		Ts:     now.UnixMilli(),
		ConvID: convID,
		Engine: engine,
	})
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("falha ao serializar turn_start: %w", err)
	}
	if _, err := f.Write(startLine); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("falha ao gravar turn_start em %s: %w", path, err)
	}

	j := &TurnJournal{
		convID: convID,
		path:   path,
		file:   f,
		ch:     make(chan []byte, turnJournalChannelCap),
		doneCh: make(chan struct{}),
	}
	go j.writeLoop()
	return j, nil
}

// Path devolve o caminho do arquivo do journal (sem o sufixo .done).
func (j *TurnJournal) Path() string {
	if j == nil {
		return ""
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.path
}

// Record mapeia um evento do provider para uma linha do journal e a enfileira
// para a goroutine escritora. É seguro em journal nil e após o fechamento
// (vira no-op). O envio é BLOQUEANTE de propósito: o writer drena rápido e um
// drop aqui perderia justamente o dado que o journal existe para salvar.
func (j *TurnJournal) Record(ev acp.Event) {
	if j == nil {
		return
	}

	line, ok := encodeJournalEvent(ev)
	if !ok {
		return
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return
	}
	j.ch <- line
}

// encodeJournalEvent converte um acp.Event em uma linha NDJSON. O segundo
// retorno é false para eventos que não fazem parte do journal (o v1 registra
// apenas texto, pensamento, tool calls, plano, erro e fim de turno).
func encodeJournalEvent(ev acp.Event) ([]byte, bool) {
	var rec journalRecord

	switch ev.Type {
	case "message_chunk":
		if ev.MessageChunk == nil {
			return nil, false
		}
		rec = journalRecord{Type: "chunk", Role: "assistant", Text: ev.MessageChunk.Text}
	case "thought_chunk":
		if ev.ThoughtChunk == nil {
			return nil, false
		}
		rec = journalRecord{Type: "chunk", Role: "thought", Text: ev.ThoughtChunk.Text}
	case "tool_call":
		tc := ev.ToolCall
		if tc == nil {
			return nil, false
		}
		rec = journalRecord{
			Type: "tool_call",
			ID:   tc.ID,
			// acp.ToolCallStatus é um alias de string: converte explicitamente.
			Status:    string(tc.Status),
			Title:     tc.Title,
			Kind:      tc.Kind,
			Name:      tc.Name,
			RawInput:  marshalRawValue(tc.RawInput),
			RawOutput: marshalRawValue(tc.RawOutput),
		}
	case "plan":
		if ev.Plan == nil {
			return nil, false
		}
		rec = journalRecord{Type: "plan", Content: marshalRawValue(ev.Plan)}
	case "error":
		if ev.Error == nil {
			return nil, false
		}
		rec = journalRecord{Type: "error", Msg: ev.Error.Msg}
	case "turn_done":
		reason := ""
		if ev.TurnDone != nil {
			reason = ev.TurnDone.StopReason
		}
		rec = journalRecord{Type: "turn_done", StopReason: reason}
	default:
		// permission_request, context_usage, user_question, plan_mode,
		// subagent_update, etc. não são registrados no v1.
		return nil, false
	}

	line, err := marshalJournalRecord(rec)
	if err != nil {
		log.Printf("[turn-journal] falha ao serializar evento %q: %v", ev.Type, err)
		return nil, false
	}
	return line, true
}

// marshalRawValue devolve o JSON de v, ou nil quando não há conteúdo (o campo
// então é omitido da linha).
func marshalRawValue(v interface{}) json.RawMessage {
	if v == nil {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		log.Printf("[turn-journal] falha ao serializar valor do journal: %v", err)
		return nil
	}
	if len(raw) == 0 || string(raw) == "null" || string(raw) == `""` {
		return nil
	}
	return json.RawMessage(raw)
}

// writeLoop é a goroutine escritora: consome o canal, acumula no bufio.Writer e
// faz flush a cada turnJournalFlushInterval. Ao receber o canal fechado, drena o
// restante, dá flush, Sync() (durabilidade no fechamento) e Close().
//
// Pânico interno nunca derruba o processo: é logado, o canal é drenado em
// segundo plano (para nenhum Record ficar bloqueado) e doneCh é sempre liberado.
func (j *TurnJournal) writeLoop() {
	var (
		w      *bufio.Writer
		closed bool
	)
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[turn-journal] pânico no writer de %s: %v", j.path, r)
			if w != nil {
				_ = w.Flush()
			}
			if !closed {
				_ = j.file.Sync()
				_ = j.file.Close()
				closed = true
			}
			// Libera escritores bloqueados: drena até o canal ser fechado.
			go func() {
				for range j.ch {
				}
			}()
		}
		close(j.doneCh)
	}()

	w = bufio.NewWriterSize(j.file, turnJournalWriteBufferSize)
	ticker := time.NewTicker(turnJournalFlushInterval)
	defer ticker.Stop()

	for {
		select {
		case line, ok := <-j.ch:
			if !ok {
				// Canal fechado: drena o buffer, sincroniza e fecha o arquivo.
				if err := w.Flush(); err != nil {
					log.Printf("[turn-journal] falha no flush final de %s: %v", j.path, err)
				}
				if err := j.file.Sync(); err != nil {
					log.Printf("[turn-journal] falha no sync final de %s: %v", j.path, err)
				}
				if err := j.file.Close(); err != nil {
					log.Printf("[turn-journal] falha ao fechar %s: %v", j.path, err)
				}
				closed = true
				return
			}
			if _, err := w.Write(line); err != nil {
				log.Printf("[turn-journal] falha ao escrever em %s: %v", j.path, err)
			}
		case <-ticker.C:
			// Flush periódico: sem Sync (page cache sobrevive a crash de processo).
			if err := w.Flush(); err != nil {
				log.Printf("[turn-journal] falha no flush periódico de %s: %v", j.path, err)
			}
		}
	}
}

// Finish encerra o turno como concluído: enfileira uma última linha turn_done
// com reason, fecha o canal, espera o writer drenar/Flush/Sync/Close e só então
// renomeia o arquivo para ".done". Idempotente.
//
// Observação: se um turn_done já tiver sido registrado via Record, o arquivo
// fica com duas linhas turn_done consecutivas — inofensivo, a recuperação só
// olha a última linha.
func (j *TurnJournal) Finish(reason string) {
	if j == nil {
		return
	}
	if reason == "" {
		reason = "end_turn"
	}
	j.closeOnce.Do(func() { j.finalize(reason, true) })
	<-j.doneCh
}

// Abort encerra o journal SEM marcar o turno como concluído: o writer drena,
// faz flush, Sync e Close, mas o arquivo permanece ".jsonl" para que a
// recuperação na próxima inicialização o encontre. Idempotente.
func (j *TurnJournal) Abort() {
	if j == nil {
		return
	}
	j.closeOnce.Do(func() { j.finalize("", false) })
	<-j.doneCh
}

// finalize executa o fechamento uma única vez (protegido por closeOnce).
func (j *TurnJournal) finalize(reason string, completed bool) {
	j.mu.Lock()
	j.closed = true
	if reason != "" {
		if line, err := marshalJournalRecord(journalRecord{Type: "turn_done", StopReason: reason}); err == nil {
			// Envio bloqueante (sem drop): o writer ainda está drenando.
			j.ch <- line
		} else {
			log.Printf("[turn-journal] falha ao serializar turn_done: %v", err)
		}
	}
	close(j.ch)
	j.mu.Unlock()

	// Espera flush + Sync + Close do arquivo antes de renomear.
	<-j.doneCh

	if !completed {
		return
	}
	if err := os.Rename(j.path, j.path+turnJournalDoneExt); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("[turn-journal] falha ao renomear %s para .done: %v", j.path, err)
	}
}

// readJournalRecords lê as linhas de um journal. Uma última linha truncada
// (crash no meio da escrita) é descartada; linhas inválidas no meio do arquivo
// são ignoradas com log, sem abortar a recuperação.
func readJournalRecords(path string) ([]journalRecord, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	r := bufio.NewReaderSize(f, 64*1024)
	records := make([]journalRecord, 0, 64)
	for {
		line, readErr := r.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := strings.TrimSpace(string(line))
			// readErr != nil ⇒ linha sem "\n" terminal: truncada, descarta.
			if trimmed != "" && readErr == nil {
				var rec journalRecord
				if err := json.Unmarshal([]byte(trimmed), &rec); err != nil {
					log.Printf("[turn-journal] linha inválida em %s (ignorada): %v", path, err)
				} else if rec.Type != "" {
					records = append(records, rec)
				}
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				return records, readErr
			}
			return records, nil
		}
	}
}

// RecoverInterruptedTurns percorre os journals pendentes e fecha os turnos que
// ficaram abertos (processo morto no meio do turno):
//
//  1. reaplica no store o sufixo de texto/pensamento que só existia no journal;
//  2. marca a última mensagem assistant aberta como interrompida;
//  3. marca as tool calls pendentes como interrompidas;
//  4. anexa a nota "Turno interrompido" ao histórico;
//  5. grava turn_done{interrupted_recovered} no journal e o renomeia para .done.
//
// É idempotente: journals já fechados (última linha turn_done ou arquivo .done)
// são apenas renomeados/ignorados. Erros por arquivo são logados e não
// interrompem os demais. Retorna quantos turnos foram efetivamente recuperados.
func RecoverInterruptedTurns(st *store.Store) (recovered int, err error) {
	base := currentTurnJournalsDir()
	if base == "" {
		return 0, nil
	}
	// Sem store não há onde reaplicar o journal (ex.: falha ao abrir o SQLite).
	if st == nil {
		return 0, nil
	}

	entries, readErr := os.ReadDir(base)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("falha ao listar journals em %s: %w", base, readErr)
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		convID := entry.Name()
		if err := validateConvID(convID); err != nil {
			log.Printf("[turn-journal] pasta de journal ignorada (%v)", err)
			continue
		}

		convDir := filepath.Join(base, convID)
		files, dirErr := os.ReadDir(convDir)
		if dirErr != nil {
			log.Printf("[turn-journal] falha ao listar %s: %v", convDir, dirErr)
			continue
		}

		for _, f := range files {
			if f.IsDir() {
				continue
			}
			name := f.Name()
			// Arquivos .jsonl.done já foram processados.
			if !strings.HasSuffix(name, turnJournalExt) || strings.HasSuffix(name, turnJournalDoneSuffix) {
				continue
			}
			path := filepath.Join(convDir, name)
			ok, recErr := recoverJournalFile(st, convID, path)
			if recErr != nil {
				log.Printf("[turn-journal] falha ao recuperar %s: %v", path, recErr)
				continue
			}
			if ok {
				recovered++
			}
		}
	}

	return recovered, nil
}

// recoverJournalFile processa um único journal. Retorna true apenas quando um
// turno aberto foi efetivamente recuperado (journals já fechados são apenas
// renomeados para .done e contam como 0).
func recoverJournalFile(st *store.Store, convID, path string) (bool, error) {
	records, err := readJournalRecords(path)
	if err != nil {
		return false, err
	}

	if len(records) == 0 {
		// Arquivo vazio/corrompido: nada a recuperar, apenas fecha.
		if renameErr := os.Rename(path, path+turnJournalDoneExt); renameErr != nil && !errors.Is(renameErr, os.ErrNotExist) {
			return false, renameErr
		}
		return false, nil
	}

	last := records[len(records)-1]
	if last.Type == "turn_done" {
		// Turno já terminou (turn_end/turn_done registrado antes do crash).
		if renameErr := os.Rename(path, path+turnJournalDoneExt); renameErr != nil && !errors.Is(renameErr, os.ErrNotExist) {
			return false, renameErr
		}
		return false, nil
	}

	// a. Acumula o texto por papel, na ordem do arquivo.
	var accumAssistant, accumThought strings.Builder
	for _, rec := range records {
		if rec.Type != "chunk" {
			continue
		}
		switch rec.Role {
		case "assistant":
			accumAssistant.WriteString(rec.Text)
		case "thought":
			accumThought.WriteString(rec.Text)
		}
	}

	// b. Replay do assistant: só o sufixo que o store ainda não tem.
	assistantRow, rowErr := st.LastOpenAssistant(convID)
	if rowErr != nil {
		log.Printf("[turn-journal] falha ao buscar assistant aberto de %s: %v", convID, rowErr)
		assistantRow = nil
	}
	if assistantRow != nil {
		if suffix, ok := missingSuffix(accumAssistant.String(), assistantRow.Content); ok && suffix != "" {
			if err := st.AppendToMessageID(assistantRow.ID, suffix); err != nil {
				log.Printf("[turn-journal] falha ao reaplicar texto em %s (msg %d): %v", convID, assistantRow.ID, err)
			}
		}
	} else if accumAssistant.Len() > 0 {
		// Nenhuma linha assistant aberta: o crash aconteceu antes de o primeiro
		// chunk chegar ao store. Recria a linha com o texto que só existia no
		// journal; ela nasce com meta.streaming, então a marcação de interrupção
		// abaixo a encontra pelo ID.
		if _, err := st.AppendOrUpdateChunk(convID, "assistant", accumAssistant.String()); err != nil {
			log.Printf("[turn-journal] falha ao recriar assistant de %s a partir do journal: %v", convID, err)
		} else if row, err := st.LastOpenAssistant(convID); err != nil {
			log.Printf("[turn-journal] falha ao reler assistant criado de %s: %v", convID, err)
		} else {
			assistantRow = row
		}
	}

	// c. Replay do thought (mesma regra de sufixo).
	thoughtRow, thoughtErr := st.LastMessageByRole(convID, "thought")
	if thoughtErr != nil {
		log.Printf("[turn-journal] falha ao buscar thought de %s: %v", convID, thoughtErr)
		thoughtRow = nil
	}
	if thoughtRow != nil {
		if suffix, ok := missingSuffix(accumThought.String(), thoughtRow.Content); ok && suffix != "" {
			if err := st.AppendToMessageID(thoughtRow.ID, suffix); err != nil {
				log.Printf("[turn-journal] falha ao reaplicar pensamento em %s (msg %d): %v", convID, thoughtRow.ID, err)
			}
		}
	}

	// d. Marca a mensagem assistant aberta como interrompida.
	if assistantRow != nil {
		if err := st.MarkTurnInterruptedByID(assistantRow.ID); err != nil {
			log.Printf("[turn-journal] falha ao marcar interrupção em %s (msg %d): %v", convID, assistantRow.ID, err)
		}
	}

	// e. Tool calls pendentes/em execução nunca vão terminar: interrompidas.
	if n, err := st.MarkPendingToolsInterrupted(convID); err != nil {
		log.Printf("[turn-journal] falha ao marcar tools interrompidas em %s: %v", convID, err)
	} else if n > 0 {
		log.Printf("[turn-journal] %d tool call(s) marcadas como interrompidas em %s", n, convID)
	}

	// f. Nota visível no histórico explicando o que aconteceu.
	//
	// A chamada abaixo é feita como instrução (sem atribuir os retornos) para
	// compilar tanto com AppendMessage(*Message) error quanto com
	// AppendMessage(*Message) (*Message, error) — a assinatura vive no store.
	note := &store.Message{
		ConversationID: convID,
		Role:           "error",
		Content:        turnInterruptedNote,
	}
	st.AppendMessage(note)

	// g. Fecha o journal em disco e o renomeia: idempotente nas próximas execuções.
	if err := appendJournalLine(path, journalRecord{Type: "turn_done", StopReason: turnJournalRecoveredStopReason}); err != nil {
		return false, err
	}
	if err := os.Rename(path, path+turnJournalDoneExt); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("falha ao renomear journal recuperado: %w", err)
	}

	return true, nil
}

// missingSuffix devolve o trecho de full que ainda falta em current.
// Se current não for prefixo de full (journal atrás do banco — não esperado),
// devolve ok=false para não corromper o conteúdo já persistido.
func missingSuffix(full, current string) (string, bool) {
	if !strings.HasPrefix(full, current) {
		return "", false
	}
	return full[len(current):], true
}

// appendJournalLine grava uma linha no fim do journal e força durabilidade.
func appendJournalLine(path string, rec journalRecord) error {
	line, err := marshalJournalRecord(rec)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_RDWR, turnJournalFilePerm)
	if err != nil {
		return err
	}

	// Se a última escrita morreu no meio (arquivo truncado, sem "\n"), a nova
	// linha ficaria colada no resto da linha anterior e as duas seriam
	// perdidas. Separa com "\n" antes de anexar.
	if info, statErr := f.Stat(); statErr == nil && info.Size() > 0 {
		var last [1]byte
		if _, readErr := f.ReadAt(last[:], info.Size()-1); readErr == nil && last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}

	if _, err := f.Write(line); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// markTurnInterruptedForConversation marca no store o turno em andamento da
// conversa como interrompido: fecha a mensagem assistant aberta, converte
// tools pendentes em "interrupted" e anexa a nota pt-BR explicando o que foi
// preservado. Usado quando o consumidor de eventos morre por pânico.
//
// Idempotente: MarkTurnInterruptedByID não reabre turno já fechado e a nota é
// anexada só se a última mensagem de erro não for exatamente ela.
func (s *Server) markTurnInterruptedForConversation(convID string) {
	if s == nil || s.store == nil || convID == "" {
		return
	}

	if row, err := s.store.LastOpenAssistant(convID); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("[journal] falha ao buscar assistant aberto de %s: %v", convID, err)
		}
	} else if row != nil {
		if err := s.store.MarkTurnInterruptedByID(row.ID); err != nil {
			log.Printf("[journal] falha ao marcar interrupção em %s (msg %d): %v", convID, row.ID, err)
		}
	}

	if _, err := s.store.MarkPendingToolsInterrupted(convID); err != nil {
		log.Printf("[journal] falha ao marcar tools interrompidas em %s: %v", convID, err)
	}

	// A nota não pode aparecer duas vezes (o panic pode ser seguido da
	// recuperação no próximo startup).
	if last, err := s.store.LastMessageByRole(convID, "error"); err == nil && last != nil && last.Content == turnInterruptedNote {
		return
	}
	_ = s.store.AppendMessage(&store.Message{
		ConversationID: convID,
		Role:           "error",
		Content:        turnInterruptedNote,
	})
}

// RemoveTurnJournalsForConversation apaga todos os journals da conversa (usado
// no delete da conversa). Não é erro se a pasta não existir.
func RemoveTurnJournalsForConversation(convID string) error {
	if err := validateConvID(convID); err != nil {
		return err
	}
	dir := filepath.Join(currentTurnJournalsDir(), convID)
	if err := os.RemoveAll(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("falha ao remover journals de %s: %w", convID, err)
	}
	return nil
}
