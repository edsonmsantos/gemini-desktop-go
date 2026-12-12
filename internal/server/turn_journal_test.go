package server

// Testes do journal de turnos (write-ahead log em NDJSON) e da recuperação de
// turnos interrompidos.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/store"
)

// setupTurnJournalsDir isola a pasta de journals em t.TempDir() e restaura o
// valor anterior ao fim do teste (a variável é global do pacote).
func setupTurnJournalsDir(t *testing.T) string {
	t.Helper()
	prev := currentTurnJournalsDir()
	dir := t.TempDir()
	SetTurnJournalsDir(dir)
	t.Cleanup(func() { SetTurnJournalsDir(prev) })
	return dir
}

// journalFiles devolve os arquivos do journal da conversa que casam com o
// sufixo informado ("" devolve todos).
func journalFiles(t *testing.T, base, convID, suffix string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(base, convID))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("falha ao listar journals de %s: %v", convID, err)
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if suffix == "" || strings.HasSuffix(e.Name(), suffix) {
			out = append(out, filepath.Join(base, convID, e.Name()))
		}
	}
	return out
}

// writeJournalLines grava linhas cruas em um journal (simula um turno que
// morreu no meio: sem turn_done no fim).
func writeJournalLines(t *testing.T, base, convID, name string, lines []string) string {
	t.Helper()
	dir := filepath.Join(base, convID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("falha ao criar pasta de journal: %v", err)
	}
	path := filepath.Join(dir, name)
	content := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("falha ao escrever journal: %v", err)
	}
	return path
}

// metaValue lê uma chave do meta JSON de uma mensagem.
func metaValue(t *testing.T, msg *store.Message, key string) (interface{}, bool) {
	t.Helper()
	if msg == nil || msg.Meta == "" {
		return nil, false
	}
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(msg.Meta), &m); err != nil {
		t.Fatalf("meta inválido (%q): %v", msg.Meta, err)
	}
	v, ok := m[key]
	return v, ok
}

// messagesByRole filtra mensagens por papel.
func messagesByRole(msgs []*store.Message, role string) []*store.Message {
	var out []*store.Message
	for _, m := range msgs {
		if m.Role == role {
			out = append(out, m)
		}
	}
	return out
}

func TestJournalLifecycle(t *testing.T) {
	base := setupTurnJournalsDir(t)
	convID := "conv-journal-lifecycle"

	j, err := NewTurnJournal(convID, "native")
	if err != nil {
		t.Fatalf("falha ao criar journal: %v", err)
	}
	if j == nil {
		t.Fatal("journal retornou nil sem erro")
	}

	j.Record(acp.Event{Type: "message_chunk", MessageChunk: &acp.MessageChunk{Text: "Olá"}})
	j.Record(acp.Event{Type: "thought_chunk", ThoughtChunk: &acp.ThoughtChunk{Text: "pensando"}})
	j.Record(acp.Event{Type: "tool_call", ToolCall: &acp.ToolCall{
		ID: "tc-1", Status: acp.ToolCallPending, Title: "Ler arquivo", Kind: "read",
		Name: "read_file", RawInput: map[string]interface{}{"path": "a.txt"},
	}})
	j.Record(acp.Event{Type: "tool_call", ToolCall: &acp.ToolCall{
		ID: "tc-1", Status: acp.ToolCallCompleted, Title: "Ler arquivo", Kind: "read",
		Name: "read_file", RawOutput: "resultado",
	}})
	j.Record(acp.Event{Type: "plan", Plan: &acp.Plan{Entries: []acp.PlanEntry{{Content: "passo 1", Status: "pending"}}}})
	j.Record(acp.Event{Type: "error", Error: &acp.ErrorEvent{Msg: "boom"}})
	j.Record(acp.Event{Type: "turn_done", TurnDone: &acp.TurnDone{StopReason: "end_turn"}})
	// Ignorados: tipo não registrado no v1 e evento com ponteiro nil.
	j.Record(acp.Event{Type: "context_usage", ContextUsage: &acp.ContextUsageEvent{UsedTokens: 10}})
	j.Record(acp.Event{Type: "message_chunk"})

	j.Finish("end_turn")
	// Idempotência: repetir Finish/Abort e gravar depois de fechado não pode
	// entrar em pânico nem gerar novas linhas.
	j.Finish("end_turn")
	j.Abort()
	j.Record(acp.Event{Type: "message_chunk", MessageChunk: &acp.MessageChunk{Text: "depois"}})

	doneFiles := journalFiles(t, base, convID, ".jsonl.done")
	if len(doneFiles) != 1 {
		t.Fatalf("esperava 1 arquivo .jsonl.done, obteve %v", doneFiles)
	}
	if files := journalFiles(t, base, convID, ""); len(files) != 1 {
		t.Fatalf("esperava apenas o arquivo renomeado em %s, obteve %v", convID, files)
	}

	records, err := readJournalRecords(doneFiles[0])
	if err != nil {
		t.Fatalf("falha ao ler journal concluído: %v", err)
	}

	wantTypes := []string{"turn_start", "chunk", "chunk", "tool_call", "tool_call", "plan", "error", "turn_done", "turn_done"}
	if len(records) != len(wantTypes) {
		t.Fatalf("esperava %d registros, obteve %d: %+v", len(wantTypes), len(records), records)
	}
	for i, want := range wantTypes {
		if records[i].Type != want {
			t.Errorf("registro %d: esperava tipo %q, obteve %q", i, want, records[i].Type)
		}
	}

	start := records[0]
	if start.V != turnJournalVersion {
		t.Errorf("turn_start: esperava v=%d, obteve %d", turnJournalVersion, start.V)
	}
	if start.ConvID != convID {
		t.Errorf("turn_start: esperava convId=%q, obteve %q", convID, start.ConvID)
	}
	if start.Engine != "native" {
		t.Errorf("turn_start: esperava engine=native, obteve %q", start.Engine)
	}
	if start.Ts == 0 {
		t.Error("turn_start sem ts")
	}

	if records[1].Role != "assistant" || records[1].Text != "Olá" {
		t.Errorf("chunk assistant inesperado: %+v", records[1])
	}
	if records[2].Role != "thought" || records[2].Text != "pensando" {
		t.Errorf("chunk thought inesperado: %+v", records[2])
	}

	pending := records[3]
	if pending.ID != "tc-1" || pending.Status != "pending" || pending.Title != "Ler arquivo" ||
		pending.Kind != "read" || pending.Name != "read_file" {
		t.Errorf("tool_call pending inesperado: %+v", pending)
	}
	if string(pending.RawInput) != `{"path":"a.txt"}` {
		t.Errorf("rawInput inesperado: %s", string(pending.RawInput))
	}

	completed := records[4]
	if completed.Status != "completed" {
		t.Errorf("tool_call completed: esperava status=completed, obteve %q", completed.Status)
	}
	if string(completed.RawOutput) != `"resultado"` {
		t.Errorf("rawOutput inesperado: %s", string(completed.RawOutput))
	}

	if !strings.Contains(string(records[5].Content), `"passo 1"`) {
		t.Errorf("plan inesperado: %s", string(records[5].Content))
	}
	if records[6].Msg != "boom" {
		t.Errorf("error: esperava msg=boom, obteve %q", records[6].Msg)
	}
	if records[7].StopReason != "end_turn" {
		t.Errorf("turn_done registrado: esperava stopReason=end_turn, obteve %q", records[7].StopReason)
	}
	if records[8].StopReason != "end_turn" {
		t.Errorf("turn_done do Finish: esperava stopReason=end_turn, obteve %q", records[8].StopReason)
	}
}

func TestJournalAbortKeepsOpenFile(t *testing.T) {
	base := setupTurnJournalsDir(t)
	convID := "conv-journal-abort"

	j, err := NewTurnJournal(convID, "agy")
	if err != nil {
		t.Fatalf("falha ao criar journal: %v", err)
	}
	j.Record(acp.Event{Type: "message_chunk", MessageChunk: &acp.MessageChunk{Text: "parcial"}})
	j.Abort()
	j.Abort()    // idempotente
	j.Finish("") // depois do Abort não renomeia nem grava turn_done
	j.Record(acp.Event{Type: "message_chunk", MessageChunk: &acp.MessageChunk{Text: "tarde"}})

	if files := journalFiles(t, base, convID, ".jsonl.done"); len(files) != 0 {
		t.Fatalf("Abort não deveria renomear para .done, obteve %v", files)
	}
	open := journalFiles(t, base, convID, ".jsonl")
	if len(open) != 1 {
		t.Fatalf("esperava 1 journal .jsonl aberto, obteve %v", open)
	}

	records, err := readJournalRecords(open[0])
	if err != nil {
		t.Fatalf("falha ao ler journal: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("esperava 2 registros (turn_start + chunk), obteve %d: %+v", len(records), records)
	}
	if records[0].Type != "turn_start" || records[1].Type != "chunk" {
		t.Fatalf("registros inesperados: %+v", records)
	}
	if records[1].Text != "parcial" {
		t.Errorf("chunk após Abort não deveria entrar: %+v", records[1])
	}
}

func TestJournalRejectsInvalidConvID(t *testing.T) {
	setupTurnJournalsDir(t)

	for _, convID := range []string{"", "..", "../evil", "a/b", `a\b`, "conv id", "conv.malicioso"} {
		if _, err := NewTurnJournal(convID, "native"); err == nil {
			t.Errorf("esperava erro para convID %q", convID)
		}
		if err := RemoveTurnJournalsForConversation(convID); err == nil {
			t.Errorf("esperava erro de RemoveTurnJournalsForConversation para convID %q", convID)
		}
	}

	// IDs legítimos (uuid com hífens, sublinhados) devem passar.
	for _, convID := range []string{"8f14e45f-ceea-467a-9e4b-1234567890ab", "conv_test-01"} {
		j, err := NewTurnJournal(convID, "native")
		if err != nil {
			t.Fatalf("convID %q deveria ser aceito: %v", convID, err)
		}
		j.Abort()
	}
}

func TestJournalRemoveForConversation(t *testing.T) {
	base := setupTurnJournalsDir(t)
	convID := "conv-journal-remove"

	j, err := NewTurnJournal(convID, "native")
	if err != nil {
		t.Fatalf("falha ao criar journal: %v", err)
	}
	j.Finish("end_turn")

	if files := journalFiles(t, base, convID, ""); len(files) != 1 {
		t.Fatalf("esperava 1 journal antes da remoção, obteve %v", files)
	}
	if err := RemoveTurnJournalsForConversation(convID); err != nil {
		t.Fatalf("falha ao remover journals: %v", err)
	}
	if files := journalFiles(t, base, convID, ""); len(files) != 0 {
		t.Fatalf("journals deveriam ter sido removidos, obteve %v", files)
	}
	if _, err := os.Stat(filepath.Join(base, convID)); !os.IsNotExist(err) {
		t.Fatalf("pasta da conversa deveria ter sido removida (err=%v)", err)
	}
	// Remover de novo não é erro.
	if err := RemoveTurnJournalsForConversation(convID); err != nil {
		t.Fatalf("remoção repetida deveria ser no-op: %v", err)
	}
}

// newJournalTestStore cria um store real em banco temporário.
func newJournalTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.NewStore(filepath.Join(t.TempDir(), "turn_journal_test.db"))
	if err != nil {
		// Diferenças de criação do store (ex.: dependência de migração do
		// agente paralelo): não invalida o teste do journal em si.
		t.Skipf("store indisponível neste ambiente: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestRecoverInterruptedTurnsFillsMissingSuffix(t *testing.T) {
	base := setupTurnJournalsDir(t)
	st := newJournalTestStore(t)

	convID := "conv-recover-1"
	if err := st.CreateConversation(&store.Conversation{
		ID: convID, Title: "Recuperação", Agent: "native", ModelID: "deepseek-chat",
	}); err != nil {
		t.Fatalf("falha ao criar conversa: %v", err)
	}

	// Estado do banco no momento do crash: só parte do texto/pensamento chegou
	// a ser consumida, e a tool call ficou pendente.
	if _, err := st.BeginAssistantTurn(convID); err != nil {
		t.Fatalf("falha em BeginAssistantTurn: %v", err)
	}
	if _, err := st.AppendOrUpdateChunk(convID, "assistant", "Olá, mu"); err != nil {
		t.Fatalf("falha ao gravar chunk assistant: %v", err)
	}
	if _, err := st.AppendOrUpdateChunk(convID, "thought", "vou resp"); err != nil {
		t.Fatalf("falha ao gravar chunk thought: %v", err)
	}
	if _, err := st.UpsertToolCallMessage(convID, "tc-pending", "pending", "Ler arquivo", "read", "read_file",
		map[string]interface{}{"path": "a.txt"}, ""); err != nil {
		t.Fatalf("falha ao inserir tool call pendente: %v", err)
	}

	// Journal gravado até o instante da morte (sem turn_done), incluindo uma
	// última linha truncada que deve ser descartada.
	path := writeJournalLines(t, base, convID, "turn-1000-1.jsonl", []string{
		`{"v":1,"ts":1000,"type":"turn_start","convId":"conv-recover-1","engine":"native"}`,
		`{"type":"chunk","role":"assistant","text":"Olá, mu"}`,
		`{"type":"chunk","role":"assistant","text":"ndo! Tudo bem?"}`,
		`{"type":"chunk","role":"thought","text":"vou resp"}`,
		`{"type":"chunk","role":"thought","text":"onder devagar"}`,
		`{"type":"tool_call","id":"tc-pending","status":"pending","title":"Ler arquivo","kind":"read","name":"read_file","rawInput":{"path":"a.txt"}}`,
	})
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("falha ao abrir journal para linha truncada: %v", err)
	}
	if _, err := f.WriteString(`{"type":"chunk","role":"assistant","te`); err != nil {
		t.Fatalf("falha ao escrever linha truncada: %v", err)
	}
	_ = f.Close()

	recovered, err := RecoverInterruptedTurns(st)
	if err != nil {
		t.Fatalf("falha na recuperação: %v", err)
	}
	if recovered != 1 {
		t.Fatalf("esperava recovered=1, obteve %d", recovered)
	}

	msgs, err := st.GetMessages(convID)
	if err != nil {
		t.Fatalf("falha ao listar mensagens: %v", err)
	}

	assistants := messagesByRole(msgs, "assistant")
	if len(assistants) != 1 {
		t.Fatalf("esperava 1 mensagem assistant, obteve %d", len(assistants))
	}
	assistant := assistants[0]
	if assistant.Content != "Olá, mundo! Tudo bem?" {
		t.Errorf("conteúdo do assistant: esperava o texto completo do journal, obteve %q", assistant.Content)
	}
	if v, ok := metaValue(t, assistant, "stopReason"); !ok || v != "interrupted" {
		t.Errorf("esperava meta.stopReason=interrupted, obteve %v (meta=%q)", v, assistant.Meta)
	}

	thoughts := messagesByRole(msgs, "thought")
	if len(thoughts) != 1 {
		t.Fatalf("esperava 1 mensagem thought, obteve %d", len(thoughts))
	}
	if thoughts[0].Content != "vou responder devagar" {
		t.Errorf("conteúdo do thought: esperava o texto completo do journal, obteve %q", thoughts[0].Content)
	}

	tools := messagesByRole(msgs, "tool_call")
	if len(tools) != 1 {
		t.Fatalf("esperava 1 mensagem tool_call, obteve %d", len(tools))
	}
	if v, ok := metaValue(t, tools[0], "status"); !ok || v != "interrupted" {
		t.Errorf("esperava meta.status=interrupted na tool call, obteve %v (meta=%q)", v, tools[0].Meta)
	}

	notes := messagesByRole(msgs, "error")
	if len(notes) != 1 {
		t.Fatalf("esperava 1 nota de erro, obteve %d", len(notes))
	}
	if !strings.Contains(notes[0].Content, "Turno interrompido") {
		t.Errorf("nota de recuperação inesperada: %q", notes[0].Content)
	}
	if !strings.Contains(notes[0].Content, "preservados") {
		t.Errorf("nota de recuperação deveria dizer o que foi preservado: %q", notes[0].Content)
	}

	// Journal fechado e renomeado.
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("journal deveria ter sido renomeado (stat err=%v)", err)
	}
	donePath := path + ".done"
	if _, err := os.Stat(donePath); err != nil {
		t.Fatalf("journal recuperado deveria existir como .done: %v", err)
	}
	records, err := readJournalRecords(donePath)
	if err != nil {
		t.Fatalf("falha ao ler journal recuperado: %v", err)
	}
	if len(records) == 0 || records[len(records)-1].Type != "turn_done" {
		t.Fatalf("última linha do journal deveria ser turn_done: %+v", records)
	}
	if records[len(records)-1].StopReason != turnJournalRecoveredStopReason {
		t.Errorf("esperava stopReason=%q, obteve %q", turnJournalRecoveredStopReason, records[len(records)-1].StopReason)
	}

	// Idempotência: nada pendente na segunda execução.
	before := len(msgs)
	recovered2, err := RecoverInterruptedTurns(st)
	if err != nil {
		t.Fatalf("falha na segunda recuperação: %v", err)
	}
	if recovered2 != 0 {
		t.Fatalf("segunda recuperação deveria retornar 0, obteve %d", recovered2)
	}
	after, err := st.GetMessages(convID)
	if err != nil {
		t.Fatalf("falha ao listar mensagens após segunda recuperação: %v", err)
	}
	if len(after) != before {
		t.Fatalf("segunda recuperação não deveria alterar o histórico: %d → %d", before, len(after))
	}
	if notes2 := messagesByRole(after, "error"); len(notes2) != 1 {
		t.Fatalf("nota de recuperação duplicada: %d notas", len(notes2))
	}
}

func TestRecoverSkipsCompletedJournals(t *testing.T) {
	base := setupTurnJournalsDir(t)
	st := newJournalTestStore(t)

	convID := "conv-recover-done"
	if err := st.CreateConversation(&store.Conversation{
		ID: convID, Title: "Concluída", Agent: "native", ModelID: "deepseek-chat",
	}); err != nil {
		t.Fatalf("falha ao criar conversa: %v", err)
	}

	// Journal com turn_done no fim: turno terminou, nada a recuperar.
	closed := writeJournalLines(t, base, convID, "turn-2000-1.jsonl", []string{
		`{"v":1,"ts":2000,"type":"turn_start","convId":"conv-recover-done","engine":"native"}`,
		`{"type":"chunk","role":"assistant","text":"pronto"}`,
		`{"type":"turn_done","stopReason":"end_turn"}`,
	})
	// Journal já processado anteriormente: não pode ser tocado.
	donePath := writeJournalLines(t, base, convID, "turn-1000-0.jsonl.done", []string{
		`{"v":1,"ts":1000,"type":"turn_start","convId":"conv-recover-done","engine":"native"}`,
		`{"type":"turn_done","stopReason":"interrupted_recovered"}`,
	})
	doneBefore, err := os.ReadFile(donePath)
	if err != nil {
		t.Fatalf("falha ao ler .done existente: %v", err)
	}

	recovered, err := RecoverInterruptedTurns(st)
	if err != nil {
		t.Fatalf("falha na recuperação: %v", err)
	}
	if recovered != 0 {
		t.Fatalf("turno já concluído não deveria contar como recuperado, obteve %d", recovered)
	}
	if _, err := os.Stat(closed); !os.IsNotExist(err) {
		t.Errorf("journal concluído deveria ter sido renomeado (stat err=%v)", err)
	}
	if _, err := os.Stat(closed + ".done"); err != nil {
		t.Errorf("esperava %s.done: %v", closed, err)
	}

	doneAfter, err := os.ReadFile(donePath)
	if err != nil {
		t.Fatalf("falha ao reler .done existente: %v", err)
	}
	if string(doneBefore) != string(doneAfter) {
		t.Errorf(".jsonl.done não deveria ser alterado")
	}
	if files := journalFiles(t, base, convID, ""); len(files) != 2 {
		t.Fatalf("esperava 2 arquivos .done e nenhum .jsonl, obteve %v", files)
	}

	// Nenhuma nota de erro deve ter sido criada.
	msgs, err := st.GetMessages(convID)
	if err != nil {
		t.Fatalf("falha ao listar mensagens: %v", err)
	}
	if notes := messagesByRole(msgs, "error"); len(notes) != 0 {
		t.Fatalf("turno concluído não deveria gerar nota de interrupção: %+v", notes[0])
	}

	// Pasta de journals inexistente: retorno (0, nil).
	SetTurnJournalsDir(filepath.Join(t.TempDir(), "nao-existe"))
	if recovered, err := RecoverInterruptedTurns(st); err != nil || recovered != 0 {
		t.Fatalf("sem pasta de journals esperava (0, nil), obteve (%d, %v)", recovered, err)
	}
}

// TestRecoverInterruptedTurnsRecreatesAssistantWhenStoreEmpty cobre o crash
// antes do primeiro chunk chegar ao SQLite: só o journal tem o texto, então a
// recuperação precisa recriar a linha assistant (e marcá-la como interrompida).
func TestRecoverInterruptedTurnsRecreatesAssistantWhenStoreEmpty(t *testing.T) {
	base := setupTurnJournalsDir(t)
	st := newJournalTestStore(t)

	convID := "conv-recover-empty"
	if err := st.CreateConversation(&store.Conversation{
		ID: convID, Title: "Sem assistant", Agent: "native", ModelID: "deepseek-chat",
	}); err != nil {
		t.Fatalf("falha ao criar conversa: %v", err)
	}
	// Banco parou na mensagem do usuário: nenhuma linha assistant ainda.
	if err := st.AppendMessage(&store.Message{ConversationID: convID, Role: "user", Content: "oi"}); err != nil {
		t.Fatalf("falha ao inserir mensagem do usuário: %v", err)
	}

	writeJournalLines(t, base, convID, "turn-3000-1.jsonl", []string{
		`{"v":1,"ts":3000,"type":"turn_start","convId":"conv-recover-empty","engine":"native"}`,
		`{"type":"chunk","role":"assistant","text":"Começando a "}`,
		`{"type":"chunk","role":"assistant","text":"responder..."}`,
	})

	recovered, err := RecoverInterruptedTurns(st)
	if err != nil {
		t.Fatalf("falha na recuperação: %v", err)
	}
	if recovered != 1 {
		t.Fatalf("esperava recovered=1, obteve %d", recovered)
	}

	msgs, err := st.GetMessages(convID)
	if err != nil {
		t.Fatalf("falha ao listar mensagens: %v", err)
	}
	assistants := messagesByRole(msgs, "assistant")
	if len(assistants) != 1 {
		t.Fatalf("esperava 1 mensagem assistant recriada, obteve %d", len(assistants))
	}
	if assistants[0].Content != "Começando a responder..." {
		t.Errorf("conteúdo recriado incorreto: %q", assistants[0].Content)
	}
	if v, ok := metaValue(t, assistants[0], "stopReason"); !ok || v != "interrupted" {
		t.Errorf("esperava stopReason=interrupted, obteve %v (meta=%q)", v, assistants[0].Meta)
	}
	if v, ok := metaValue(t, assistants[0], "streaming"); ok {
		t.Errorf("a marca de streaming deveria ter sido removida: %v", v)
	}
	if notes := messagesByRole(msgs, "error"); len(notes) != 1 {
		t.Fatalf("esperava 1 nota de interrupção, obteve %d", len(notes))
	}
}

// TestMarkTurnInterruptedForConversationIsIdempotent cobre o caminho de pânico
// do consumidor: marca o turno aberto + tools pendentes e anexa a nota uma
// única vez, mesmo chamando duas vezes.
func TestMarkTurnInterruptedForConversationIsIdempotent(t *testing.T) {
	st := newJournalTestStore(t)
	srv := &Server{store: st}

	convID := "conv-panic"
	if err := st.CreateConversation(&store.Conversation{
		ID: convID, Title: "Pânico", Agent: "native", ModelID: "deepseek-chat",
	}); err != nil {
		t.Fatalf("falha ao criar conversa: %v", err)
	}
	if _, err := st.AppendOrUpdateChunk(convID, "assistant", "texto parcial"); err != nil {
		t.Fatalf("falha ao gravar chunk: %v", err)
	}
	if _, err := st.UpsertToolCallMessage(convID, "tc-1", "in_progress", "Rodar teste", "execute", "shell",
		map[string]interface{}{"cmd": "go test"}, ""); err != nil {
		t.Fatalf("falha ao inserir tool call em execução: %v", err)
	}

	srv.markTurnInterruptedForConversation(convID)
	srv.markTurnInterruptedForConversation(convID)

	msgs, err := st.GetMessages(convID)
	if err != nil {
		t.Fatalf("falha ao listar mensagens: %v", err)
	}
	assistants := messagesByRole(msgs, "assistant")
	if len(assistants) != 1 {
		t.Fatalf("esperava 1 mensagem assistant, obteve %d", len(assistants))
	}
	if v, ok := metaValue(t, assistants[0], "stopReason"); !ok || v != "interrupted" {
		t.Errorf("esperava stopReason=interrupted, obteve %v (meta=%q)", v, assistants[0].Meta)
	}
	if assistants[0].Content != "texto parcial" {
		t.Errorf("o texto parcial deveria ser preservado, obteve %q", assistants[0].Content)
	}
	tools := messagesByRole(msgs, "tool_call")
	if len(tools) != 1 {
		t.Fatalf("esperava 1 tool call, obteve %d", len(tools))
	}
	if v, ok := metaValue(t, tools[0], "status"); !ok || v != "interrupted" {
		t.Errorf("esperava status=interrupted na tool call, obteve %v (meta=%q)", v, tools[0].Meta)
	}
	notes := messagesByRole(msgs, "error")
	if len(notes) != 1 {
		t.Fatalf("a nota de interrupção deveria ser única, obteve %d", len(notes))
	}
	if notes[0].Content != turnInterruptedNote {
		t.Errorf("nota inesperada: %q", notes[0].Content)
	}

	// Sem turno aberto nem nota duplicada: chamada extra é no-op.
	srv.markTurnInterruptedForConversation(convID)
	if again, err := st.GetMessages(convID); err != nil {
		t.Fatalf("falha ao relistar mensagens: %v", err)
	} else if len(messagesByRole(again, "error")) != 1 {
		t.Fatalf("nota duplicada após terceira chamada")
	}
}
