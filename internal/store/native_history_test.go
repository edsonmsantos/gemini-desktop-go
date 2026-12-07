package store

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

func TestConversationStateAndReplaceNativeMessages(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore falhou: %v", err)
	}
	defer st.Close()

	conv := &Conversation{ID: "c1", Agent: "native", ModelID: "deepseek-chat", CWD: "/tmp"}
	if err := st.CreateConversation(conv); err != nil {
		t.Fatalf("CreateConversation falhou: %v", err)
	}

	if err := st.AppendNativeMessage("c1", `{"role":"user","content":"msg1"}`); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendNativeMessage("c1", `{"role":"assistant","content":"resp1"}`); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceNativeMessages("c1", []string{`{"role":"user","content":"<compacted-summary>s</compacted-summary>"}`}); err != nil {
		t.Fatalf("ReplaceNativeMessages falhou: %v", err)
	}
	msgs, err := st.GetNativeMessages("c1")
	if err != nil || len(msgs) != 1 {
		t.Fatalf("esperava 1 mensagem após ReplaceNativeMessages, obteve %d (%v)", len(msgs), err)
	}

	if active, err := st.GetPlanActive("c1"); err != nil || active {
		t.Fatalf("esperava planActive=false inicialmente, obteve %v (%v)", active, err)
	}
	if err := st.SetPlanActive("c1", true); err != nil {
		t.Fatal(err)
	}
	if active, err := st.GetPlanActive("c1"); err != nil || !active {
		t.Fatalf("esperava planActive=true, obteve %v (%v)", active, err)
	}

	if err := st.SetTokenSnapshotJSON("c1", `{"usedTokens":1234,"contextWindow":128000}`); err != nil {
		t.Fatal(err)
	}
	snapJSON, err := st.GetTokenSnapshotJSON("c1")
	if err != nil || snapJSON == "" {
		t.Fatalf("esperava snapshot salvo, obteve %q (%v)", snapJSON, err)
	}

	if err := st.SetConversationTodosJSON("c1", `[{"content":"Passo 1","status":"in_progress"}]`); err != nil {
		t.Fatal(err)
	}
	todosJSON, err := st.GetConversationTodosJSON("c1")
	if err != nil || todosJSON == "" {
		t.Fatalf("esperava todos salvo, obteve %q (%v)", todosJSON, err)
	}
}

func TestRewindLastUserTurnNativeMessagesAndConcurrency(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore falhou: %v", err)
	}
	defer st.Close()

	if err := st.CreateConversation(&Conversation{ID: "c2", Agent: "native", ModelID: "deepseek-chat", CWD: "/tmp"}); err != nil {
		t.Fatal(err)
	}

	// Turno 1 + Turno 2 com tool result contendo string falsa `"role":"user"` dentro de content.
	items := []string{
		`{"role":"user","content":"turno 1"}`,
		`{"role":"assistant","content":"resposta 1"}`,
		`{"role":"user","content":"turno 2"}`,
		`{"role":"assistant","tool_calls":[{"id":"t1","name":"read_file","arguments":"{}"}]}`,
		`{"role":"tool","tool_call_id":"t1","content":"conteudo falso {\"role\":\"user\"}"}`,
		`{"role":"assistant","content":"resposta 2"}`,
	}
	for _, it := range items {
		if err := st.AppendNativeMessage("c2", it); err != nil {
			t.Fatal(err)
		}
	}

	if err := st.RewindLastUserTurnNativeMessages("c2"); err != nil {
		t.Fatalf("RewindLastUserTurnNativeMessages falhou: %v", err)
	}
	got, err := st.GetNativeMessages("c2")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != items[0] || got[1] != items[1] {
		t.Fatalf("rewind inesperado, esperava apenas turno 1 (2 msgs), obteve %d: %+v", len(got), got)
	}

	// Concorrência em AppendNativeMessage não pode perder itens nem duplicar seq.
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_ = st.AppendNativeMessage("c2", fmt.Sprintf(`{"role":"user","content":"c-%d"}`, idx))
		}(i)
	}
	wg.Wait()

	after, err := st.GetNativeMessages("c2")
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 22 {
		t.Fatalf("esperava 22 mensagens após 20 appends concorrentes, obteve %d", len(after))
	}
}
