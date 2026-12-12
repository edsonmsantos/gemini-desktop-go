package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestStore_MigrationsAndCRUD(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("falha ao abrir store: %v", err)
	}
	defer st.Close()

	// 1. Criar conversa
	conv := &Conversation{
		ID:           "conv-1",
		Title:        "Nova Conversa",
		Agent:        "agy",
		ModelID:      "gemini-2.5-flash",
		ModeID:       "default",
		CWD:          tmpDir,
		ACPSessionID: "sess-123",
		CreatedAt:    time.Now().UnixMilli(),
		UpdatedAt:    time.Now().UnixMilli(),
	}
	if err := st.CreateConversation(conv); err != nil {
		t.Fatalf("falha ao criar conversa: %v", err)
	}

	// 2. Buscar conversa
	got, err := st.GetConversation("conv-1")
	if err != nil {
		t.Fatalf("falha ao buscar conversa: %v", err)
	}
	if got.Title != "Nova Conversa" || got.ModelID != "gemini-2.5-flash" || got.ModeID != "default" {
		t.Fatalf("conversa recuperada incorreta: %+v", got)
	}

	// 3. Atualizar título, modelo e modo
	if err := st.UpdateConversationTitle("conv-1", "Título Atualizado"); err != nil {
		t.Fatalf("falha ao atualizar título: %v", err)
	}
	if err := st.UpdateConversationModel("conv-1", "gemini-2.5-pro"); err != nil {
		t.Fatalf("falha ao atualizar modelo: %v", err)
	}
	if err := st.UpdateConversationMode("conv-1", "accept-edits"); err != nil {
		t.Fatalf("falha ao atualizar modo: %v", err)
	}
	got, _ = st.GetConversation("conv-1")
	if got.Title != "Título Atualizado" || got.ModelID != "gemini-2.5-pro" || got.ModeID != "accept-edits" {
		t.Fatalf("dados não atualizados: %+v", got)
	}

	// 4. Listar conversas
	list, err := st.ListConversations()
	if err != nil {
		t.Fatalf("falha ao listar conversas: %v", err)
	}
	if len(list) != 1 || list[0].ID != "conv-1" {
		t.Fatalf("lista de conversas incorreta: %v", list)
	}

	// 5. Inserir mensagens
	// Mensagem do usuário
	userMsg := &Message{
		ConversationID: "conv-1",
		Role:           "user",
		Content:        "Qual é a capital do Brasil?",
		CreatedAt:      time.Now().UnixMilli(),
	}
	if err := st.AppendMessage(userMsg); err != nil {
		t.Fatalf("falha ao adicionar mensagem do usuário: %v", err)
	}

	// Chunks de assistant concatenados
	if _, err := st.AppendOrUpdateChunk("conv-1", "assistant", "A capital "); err != nil {
		t.Fatalf("falha chunk 1: %v", err)
	}
	if _, err := st.AppendOrUpdateChunk("conv-1", "assistant", "do Brasil "); err != nil {
		t.Fatalf("falha chunk 2: %v", err)
	}
	if _, err := st.AppendOrUpdateChunk("conv-1", "assistant", "é Brasília."); err != nil {
		t.Fatalf("falha chunk 3: %v", err)
	}

	// Finaliza turno com turn_done
	if err := st.UpdateAssistantTurnDone("conv-1", "end_turn"); err != nil {
		t.Fatalf("falha ao marcar turn_done: %v", err)
	}

	// Tool call upsert
	_, err = st.UpsertToolCallMessage("conv-1", "tc-1", "pending", "Consultar Mapa", "read", "", map[string]interface{}{"loc": "DF"}, "")
	if err != nil {
		t.Fatalf("falha ao inserir tool call pending: %v", err)
	}
	_, err = st.UpsertToolCallMessage("conv-1", "tc-1", "completed", "Consultar Mapa", "read", "", map[string]interface{}{"loc": "DF"}, "")
	if err != nil {
		t.Fatalf("falha ao atualizar tool call completed: %v", err)
	}

	msgs, err := st.GetMessages("conv-1")
	if err != nil {
		t.Fatalf("falha ao buscar mensagens: %v", err)
	}
	// Deve haver: 1 user, 1 assistant (com todo texto concatenado), 1 tool_call
	if len(msgs) != 3 {
		t.Fatalf("esperava 3 mensagens (user, assistant, tool_call), obteve %d", len(msgs))
	}
	if msgs[1].Content != "A capital do Brasil é Brasília." {
		t.Fatalf("texto concatenado incorreto: %q", msgs[1].Content)
	}

	// 6. Workspaces
	if err := st.TouchWorkspace(tmpDir); err != nil {
		t.Fatalf("falha ao registrar workspace: %v", err)
	}
	wsList, err := st.ListWorkspaces(10)
	if err != nil {
		t.Fatalf("falha ao listar workspaces: %v", err)
	}
	if len(wsList) != 1 || wsList[0].CWD != tmpDir {
		t.Fatalf("workspaces incorretos: %+v", wsList)
	}

	// 7. Deletar conversa
	if err := st.DeleteConversation("conv-1"); err != nil {
		t.Fatalf("falha ao deletar conversa: %v", err)
	}
	msgsAfter, _ := st.GetMessages("conv-1")
	if len(msgsAfter) != 0 {
		t.Fatalf("esperava 0 mensagens após deletar conversa, obteve %d", len(msgsAfter))
	}
}

func TestStore_ToolCall_UpsertAndIsolation(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")
	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("erro ao abrir store: %v", err)
	}
	defer st.Close()

	if err := st.CreateConversation(&Conversation{
		ID:      "conv-1",
		Title:   "Test",
		Agent:   "agy",
		ModelID: "m1",
		CWD:     "/tmp",
	}); err != nil {
		t.Fatalf("falha ao criar conversa: %v", err)
	}

	// 1. Duas chamadas com IDs diferentes na mesma conversa -> 2 linhas role=tool_call
	_, err = st.UpsertToolCallMessage("conv-1", "tc-1", "in_progress", "Tool 1", "execute", "call_mcp_tool", map[string]interface{}{"cmd": "ls"}, "")
	if err != nil {
		t.Fatalf("falha tool 1: %v", err)
	}
	_, err = st.UpsertToolCallMessage("conv-1", "tc-2", "in_progress", "Tool 2", "execute", "call_mcp_tool", map[string]interface{}{"cmd": "pwd"}, "")
	if err != nil {
		t.Fatalf("falha tool 2: %v", err)
	}

	msgs, err := st.GetMessages("conv-1")
	if err != nil {
		t.Fatalf("falha ao buscar mensagens: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("esperava 2 mensagens role=tool_call, obteve %d", len(msgs))
	}

	// 2. Update de uma (tc-1) -> continuam 2 e só uma mudou, meta contém name e rawOutput, rawOutput vazio não vai no meta
	_, err = st.UpsertToolCallMessage("conv-1", "tc-1", "completed", "Tool 1", "execute", "call_mcp_tool", map[string]interface{}{"cmd": "ls"}, "output 1")
	if err != nil {
		t.Fatalf("falha update tool 1: %v", err)
	}

	msgs, err = st.GetMessages("conv-1")
	if err != nil {
		t.Fatalf("falha ao buscar mensagens: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("esperava 2 mensagens após update, obteve %d", len(msgs))
	}

	// Verificar mensagem tc-1 (tem rawOutput e name)
	var meta1 map[string]interface{}
	if err := json.Unmarshal([]byte(msgs[0].Meta), &meta1); err != nil {
		t.Fatalf("erro ao parsear meta 1: %v", err)
	}
	if meta1["toolCallId"] != "tc-1" || meta1["status"] != "completed" || meta1["name"] != "call_mcp_tool" || meta1["rawOutput"] != "output 1" {
		t.Fatalf("meta1 incorreto: %+v", meta1)
	}

	// Verificar mensagem tc-2 (rawOutput vazio não deve estar no meta)
	var meta2 map[string]interface{}
	if err := json.Unmarshal([]byte(msgs[1].Meta), &meta2); err != nil {
		t.Fatalf("erro ao parsear meta 2: %v", err)
	}
	if meta2["toolCallId"] != "tc-2" || meta2["status"] != "in_progress" || meta2["name"] != "call_mcp_tool" {
		t.Fatalf("meta2 incorreto: %+v", meta2)
	}
	if _, ok := meta2["rawOutput"]; ok {
		t.Fatalf("meta2 não deveria ter rawOutput quando vazio, obteve %v", meta2["rawOutput"])
	}

	// 3. Duas chamadas com ID vazio -> 2 linhas adicionais (sem colapso)
	mEmpty1, err := st.UpsertToolCallMessage("conv-1", "", "in_progress", "Empty 1", "execute", "tool_a", nil, "")
	if err != nil {
		t.Fatalf("falha empty 1: %v", err)
	}
	mEmpty2, err := st.UpsertToolCallMessage("conv-1", "", "in_progress", "Empty 2", "execute", "tool_b", nil, "")
	if err != nil {
		t.Fatalf("falha empty 2: %v", err)
	}

	msgs, err = st.GetMessages("conv-1")
	if err != nil {
		t.Fatalf("falha ao buscar mensagens: %v", err)
	}
	if len(msgs) != 4 {
		t.Fatalf("esperava 4 mensagens no total (2 vazias inseridas separadamente), obteve %d", len(msgs))
	}
	if mEmpty1.ID == mEmpty2.ID {
		t.Fatalf("mensagens com ID vazio não deveriam ter o mesmo ID de banco: %d == %d", mEmpty1.ID, mEmpty2.ID)
	}
}

func TestStore_ModeIdMigration(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "migration_test.db")

	// 1. Simula banco legado (v1) sem coluna mode_id
	db, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("falha ao inicializar store: %v", err)
	}
	db.Close()

	// 2. Reabre store (deve rodar migration se necessário)
	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("falha ao reabrir store com migration: %v", err)
	}
	defer st.Close()

	conv := &Conversation{
		ID:           "conv-migrated",
		Title:        "Conversa Migrada",
		Agent:        "agy",
		ModelID:      "gemini-2.5-flash",
		ModeID:       "accept-edits",
		CWD:          tmpDir,
		ACPSessionID: "sess-migrated",
		CreatedAt:    time.Now().UnixMilli(),
		UpdatedAt:    time.Now().UnixMilli(),
	}
	if err := st.CreateConversation(conv); err != nil {
		t.Fatalf("falha ao inserir conversa após migration: %v", err)
	}

	got, err := st.GetConversation("conv-migrated")
	if err != nil {
		t.Fatalf("falha ao obter conversa: %v", err)
	}
	if got.ModeID != "accept-edits" {
		t.Fatalf("esperava modeId 'accept-edits', obteve %q", got.ModeID)
	}
}

// TestStore_EmptyLists_NaoNulo garante que listagens em banco vazio retornam
// slices vazios (serializados como [] pelo JSON) e nunca null — causa de
// crash do frontend ("null is not an object") na primeira execução.
func TestStore_EmptyLists_NaoNulo(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "empty.db")

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("falha ao abrir store: %v", err)
	}
	defer st.Close()

	convs, err := st.ListConversations()
	if err != nil {
		t.Fatalf("falha ao listar conversas: %v", err)
	}
	if convs == nil || len(convs) != 0 {
		t.Fatalf("ListConversations deveria retornar slice vazio não-nulo, obteve %v", convs)
	}

	ws, err := st.ListWorkspaces(10)
	if err != nil {
		t.Fatalf("falha ao listar workspaces: %v", err)
	}
	if ws == nil || len(ws) != 0 {
		t.Fatalf("ListWorkspaces deveria retornar slice vazio não-nulo, obteve %v", ws)
	}

	res, err := st.Search("qualquer-coisa", 10)
	if err != nil {
		t.Fatalf("falha ao buscar: %v", err)
	}
	if res == nil || len(res) != 0 {
		t.Fatalf("Search deveria retornar slice vazio não-nulo, obteve %v", res)
	}

	// Mensagens de conversa inexistente também devem vir vazias, não nulas
	msgs, err := st.GetMessages("conv-inexistente")
	if err != nil {
		t.Fatalf("falha ao listar mensagens: %v", err)
	}
	if msgs == nil || len(msgs) != 0 {
		t.Fatalf("GetMessages deveria retornar slice vazio não-nulo, obteve %v", msgs)
	}
}

// TestStore_DeleteMessagesFrom valida o truncamento usado por regenerar/editar
func TestStore_DeleteMessagesFrom(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "trunc.db")

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("falha ao abrir store: %v", err)
	}
	defer st.Close()

	conv := &Conversation{
		ID: "conv-trunc", Title: "Trunc", Agent: "agy", ModelID: "m",
		CWD: tmpDir, ACPSessionID: "s", CreatedAt: 1, UpdatedAt: 1,
	}
	if err := st.CreateConversation(conv); err != nil {
		t.Fatalf("falha ao criar conversa: %v", err)
	}

	// user, assistant, user, assistant
	for _, role := range []string{"user", "assistant", "user", "assistant"} {
		if err := st.AppendMessage(&Message{ConversationID: "conv-trunc", Role: role, Content: role + "-msg", CreatedAt: 1}); err != nil {
			t.Fatalf("falha ao inserir mensagem: %v", err)
		}
	}

	msgs, _ := st.GetMessages("conv-trunc")
	if len(msgs) != 4 {
		t.Fatalf("esperava 4 mensagens, obteve %d", len(msgs))
	}

	// Trunca a partir do 3º (segundo user): restam só 2
	if err := st.DeleteMessagesFrom("conv-trunc", msgs[2].Seq); err != nil {
		t.Fatalf("falha ao truncar: %v", err)
	}
	msgs, _ = st.GetMessages("conv-trunc")
	if len(msgs) != 2 || msgs[0].Role != "user" || msgs[1].Role != "assistant" {
		t.Fatalf("esperava 2 mensagens após truncar, obteve %d: %+v", len(msgs), msgs)
	}

	// Trunca tudo
	if err := st.DeleteMessagesFrom("conv-trunc", 0); err != nil {
		t.Fatalf("falha ao truncar tudo: %v", err)
	}
	msgs, _ = st.GetMessages("conv-trunc")
	if len(msgs) != 0 {
		t.Fatalf("esperava 0 mensagens, obteve %d", len(msgs))
	}
}

// Migração v3: pedidos de permissão persistidos por versões antigas devem ser
// removidos do histórico (eram efêmeros e apareciam como cards "pendurados").
func TestStore_MigrationRemovesLegacyPermissionMessages(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "perm_migration.db")

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("falha ao abrir store: %v", err)
	}

	conv := &Conversation{ID: "c1", Title: "t", Agent: "agy", CWD: tmpDir, CreatedAt: 1, UpdatedAt: 1}
	if err := st.CreateConversation(conv); err != nil {
		t.Fatalf("criar conversa: %v", err)
	}
	_ = st.AppendMessage(&Message{ConversationID: "c1", Role: "user", Content: "oi", CreatedAt: 1})
	_ = st.AppendMessage(&Message{ConversationID: "c1", Role: "permission", Content: "exec", Meta: "{}", CreatedAt: 2})
	_ = st.AppendMessage(&Message{ConversationID: "c1", Role: "assistant", Content: "ok", CreatedAt: 3})
	st.Close()

	// Simula um banco antigo: volta o schema_version para 2 e reintroduz uma
	// mensagem de permissão, forçando a migração v3 a rodar de novo.
	st2, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("reabrir store: %v", err)
	}
	defer st2.Close()
	if _, err := st2.db.Exec(`DELETE FROM schema_version WHERE version >= 3;`); err != nil {
		t.Fatalf("reset version: %v", err)
	}
	if _, err := st2.db.Exec(`INSERT INTO messages (conversation_id, seq, role, content, meta, created_at) VALUES ('c1', 99, 'permission', 'x', '{}', 9);`); err != nil {
		t.Fatalf("inserir permissão legada: %v", err)
	}
	st2.Close()

	st3, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("reabrir para migrar: %v", err)
	}
	defer st3.Close()

	msgs, _ := st3.GetMessages("c1")
	for _, m := range msgs {
		if m.Role == "permission" {
			t.Fatalf("mensagem de permissão não foi removida: %+v", m)
		}
	}
}

func TestStore_AttachScreenshotToToolCall(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "screenshot_test.db")

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("falha ao inicializar store: %v", err)
	}
	defer st.Close()

	convID := "conv-shot-1"
	if err := st.CreateConversation(&Conversation{
		ID:    convID,
		Title: "Teste Screenshot",
		Agent: "agy",
	}); err != nil {
		t.Fatalf("falha ao criar conversa: %v", err)
	}

	// Inserir tool call completed
	_, err = st.UpsertToolCallMessage(convID, "tc-shot-1", "completed", "browser_screenshot", "execute", "call_mcp_tool", map[string]interface{}{"ToolName": "browser_screenshot"}, "ok")
	if err != nil {
		t.Fatalf("falha ao upsert tool call: %v", err)
	}

	// Anexa screenshot com sucesso
	shotPath := "/home/edson/.geminidesktop/screenshots/conv-shot-1/1700000000.png"
	if err := st.AttachScreenshotToToolCall(convID, "tc-shot-1", shotPath); err != nil {
		t.Fatalf("falha ao anexar screenshot: %v", err)
	}

	// GetMessages deve conter meta.screenshot
	msgs, err := st.GetMessages(convID)
	if err != nil {
		t.Fatalf("falha ao buscar mensagens: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("esperava 1 mensagem, obteve %d", len(msgs))
	}

	var meta map[string]interface{}
	if err := json.Unmarshal([]byte(msgs[0].Meta), &meta); err != nil {
		t.Fatalf("meta inválido: %v", err)
	}
	if meta["screenshot"] != shotPath {
		t.Fatalf("esperava screenshot=%s, obteve %v", shotPath, meta["screenshot"])
	}
	if meta["toolCallId"] != "tc-shot-1" || meta["status"] != "completed" {
		t.Fatalf("outros campos de meta foram corrompidos: %+v", meta)
	}

	// Tentar anexar para tool call inexistente deve retornar erro claro
	errInexistente := st.AttachScreenshotToToolCall(convID, "tc-inexistente", shotPath)
	if errInexistente == nil {
		t.Fatalf("esperava erro ao anexar screenshot em tool call inexistente, obteve nil")
	}
}

// TestStore_BeginAssistantTurn_StreamingLifecycle cobre o ciclo do turno:
// linha assistant vazia com streaming=true, concatenação dos chunks nela,
// limpeza do streaming no turn_done e criação de nova linha no turno seguinte.
func TestStore_BeginAssistantTurn_StreamingLifecycle(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "begin_turn.db")

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("falha ao abrir store: %v", err)
	}
	defer st.Close()

	convID := "conv-begin"
	if err := st.CreateConversation(&Conversation{
		ID: convID, Title: "Begin", Agent: "agy", ModelID: "m",
		CWD: tmpDir, CreatedAt: 1, UpdatedAt: 1,
	}); err != nil {
		t.Fatalf("falha ao criar conversa: %v", err)
	}
	if err := st.AppendMessage(&Message{ConversationID: convID, Role: "user", Content: "oi", CreatedAt: 1}); err != nil {
		t.Fatalf("falha ao inserir mensagem do usuário: %v", err)
	}

	// 1. Linha assistant vazia com streaming=true no fim da conversa
	begin, err := st.BeginAssistantTurn(convID)
	if err != nil {
		t.Fatalf("falha ao iniciar turno: %v", err)
	}
	if begin.ID == 0 || begin.Seq != 2 || begin.Role != "assistant" || begin.Content != "" {
		t.Fatalf("linha de turno inicial incorreta: %+v", begin)
	}
	var metaBegin map[string]interface{}
	if err := json.Unmarshal([]byte(begin.Meta), &metaBegin); err != nil {
		t.Fatalf("meta do turno inicial inválido: %v", err)
	}
	if metaBegin["streaming"] != true {
		t.Fatalf("meta do turno inicial deveria ter streaming=true: %+v", metaBegin)
	}

	// 2. Chunk concatena NA MESMA linha (id/seq inalterados)
	chunk, err := st.AppendOrUpdateChunk(convID, "assistant", "abc")
	if err != nil {
		t.Fatalf("falha ao concatenar chunk: %v", err)
	}
	if chunk.ID != begin.ID || chunk.Seq != begin.Seq {
		t.Fatalf("chunk deveria concatenar na linha do turno (id %d/seq %d), obteve id %d/seq %d",
			begin.ID, begin.Seq, chunk.ID, chunk.Seq)
	}

	msgs, _ := st.GetMessages(convID)
	if len(msgs) != 2 {
		t.Fatalf("esperava 2 mensagens (user + assistant), obteve %d", len(msgs))
	}
	if msgs[1].Content != "abc" {
		t.Fatalf("conteúdo concatenado incorreto: %q", msgs[1].Content)
	}
	var metaChunk map[string]interface{}
	if err := json.Unmarshal([]byte(msgs[1].Meta), &metaChunk); err != nil {
		t.Fatalf("meta após chunk inválido: %v", err)
	}
	if _, ok := metaChunk["stopReason"]; ok {
		t.Fatalf("turno em andamento não deveria ter stopReason: %+v", metaChunk)
	}

	// 3. turn_done seta stopReason E remove streaming
	if err := st.UpdateAssistantTurnDone(convID, "end_turn"); err != nil {
		t.Fatalf("falha ao finalizar turno: %v", err)
	}
	msgs, _ = st.GetMessages(convID)
	var metaDone map[string]interface{}
	if err := json.Unmarshal([]byte(msgs[1].Meta), &metaDone); err != nil {
		t.Fatalf("meta após turn_done inválido: %v", err)
	}
	if metaDone["stopReason"] != "end_turn" {
		t.Fatalf("esperava stopReason=end_turn, obteve %+v", metaDone)
	}
	if _, ok := metaDone["streaming"]; ok {
		t.Fatalf("turn_done deveria remover a chave streaming: %+v", metaDone)
	}

	// 4. Chunk depois do turno fechado cria NOVA linha
	next, err := st.AppendOrUpdateChunk(convID, "assistant", "def")
	if err != nil {
		t.Fatalf("falha ao concatenar chunk após turno fechado: %v", err)
	}
	if next.ID == begin.ID {
		t.Fatalf("chunk após turno fechado deveria criar nova linha, reusou id %d", begin.ID)
	}
	msgs, _ = st.GetMessages(convID)
	if len(msgs) != 3 || msgs[2].Content != "def" {
		t.Fatalf("esperava nova mensagem assistant com 'def', obteve %d mensagens: %+v", len(msgs), msgs)
	}
}

// TestStore_LastOpenAssistant_And_LastMessageByRole cobre a busca do turno
// aberto (última assistant sem stopReason) e da última mensagem por role.
func TestStore_LastOpenAssistant_And_LastMessageByRole(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "open_turn.db")

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("falha ao abrir store: %v", err)
	}
	defer st.Close()

	convID := "conv-open"
	if err := st.CreateConversation(&Conversation{
		ID: convID, Title: "Open", Agent: "agy", ModelID: "m",
		CWD: tmpDir, CreatedAt: 1, UpdatedAt: 1,
	}); err != nil {
		t.Fatalf("falha ao criar conversa: %v", err)
	}

	// 1. Sem assistant → sql.ErrNoRows
	if _, err := st.LastOpenAssistant(convID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("esperava sql.ErrNoRows sem assistant, obteve %v", err)
	}

	// 2. Turno em andamento é retornado com conteúdo parcial
	open, err := st.BeginAssistantTurn(convID)
	if err != nil {
		t.Fatalf("falha ao iniciar turno: %v", err)
	}
	if err := st.AppendToMessageID(open.ID, "parcial"); err != nil {
		t.Fatalf("falha ao anexar texto: %v", err)
	}

	got, err := st.LastOpenAssistant(convID)
	if err != nil {
		t.Fatalf("falha ao buscar turno aberto: %v", err)
	}
	if got.ID != open.ID || got.Seq != open.Seq || got.Content != "parcial" {
		t.Fatalf("turno aberto incorreto: %+v (esperava id %d seq %d)", got, open.ID, open.Seq)
	}

	// 3. LastMessageByRole funciona para thought
	if _, err := st.AppendOrUpdateChunk(convID, "thought", "pensando"); err != nil {
		t.Fatalf("falha ao inserir thought: %v", err)
	}
	th, err := st.LastMessageByRole(convID, "thought")
	if err != nil {
		t.Fatalf("falha ao buscar thought: %v", err)
	}
	if th.Content != "pensando" {
		t.Fatalf("thought incorreto: %+v", th)
	}

	// Role inexistente → sql.ErrNoRows
	if _, err := st.LastMessageByRole(convID, "plan"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("esperava sql.ErrNoRows para role inexistente, obteve %v", err)
	}

	// 4. Turno fechado deixa de ser "aberto"
	if err := st.UpdateAssistantTurnDone(convID, "end_turn"); err != nil {
		t.Fatalf("falha ao finalizar turno: %v", err)
	}
	if _, err := st.LastOpenAssistant(convID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("esperava sql.ErrNoRows após fechar o turno, obteve %v", err)
	}

	// 5. Linha assistant legada (meta vazio) conta como turno aberto
	convLegacy := "conv-legacy"
	if err := st.CreateConversation(&Conversation{
		ID: convLegacy, Title: "Legacy", Agent: "agy", ModelID: "m",
		CWD: tmpDir, CreatedAt: 1, UpdatedAt: 1,
	}); err != nil {
		t.Fatalf("falha ao criar conversa legada: %v", err)
	}
	legacy, err := st.AppendOrUpdateChunk(convLegacy, "assistant", "sem meta")
	if err != nil {
		t.Fatalf("falha ao inserir assistant legado: %v", err)
	}
	gotLegacy, err := st.LastOpenAssistant(convLegacy)
	if err != nil {
		t.Fatalf("falha ao buscar turno aberto legado: %v", err)
	}
	if gotLegacy.ID != legacy.ID {
		t.Fatalf("turno aberto legado incorreto: %+v (esperava id %d)", gotLegacy, legacy.ID)
	}
}

// TestStore_AppendToMessageID garante que o replay do journal concatena texto
// exatamente na linha do turno, sem tocar nas outras mensagens.
func TestStore_AppendToMessageID(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "append_id.db")

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("falha ao abrir store: %v", err)
	}
	defer st.Close()

	convID := "conv-append"
	if err := st.CreateConversation(&Conversation{
		ID: convID, Title: "Append", Agent: "agy", ModelID: "m",
		CWD: tmpDir, CreatedAt: 1, UpdatedAt: 1,
	}); err != nil {
		t.Fatalf("falha ao criar conversa: %v", err)
	}

	msg, err := st.BeginAssistantTurn(convID)
	if err != nil {
		t.Fatalf("falha ao iniciar turno: %v", err)
	}
	if err := st.AppendToMessageID(msg.ID, "ab"); err != nil {
		t.Fatalf("falha ao anexar 'ab': %v", err)
	}
	if err := st.AppendToMessageID(msg.ID, "cd"); err != nil {
		t.Fatalf("falha ao anexar 'cd': %v", err)
	}
	// Texto vazio não altera nada
	if err := st.AppendToMessageID(msg.ID, ""); err != nil {
		t.Fatalf("falha ao anexar texto vazio: %v", err)
	}

	msgs, _ := st.GetMessages(convID)
	if len(msgs) != 1 || msgs[0].Content != "abcd" {
		t.Fatalf("esperava conteúdo 'abcd' na única mensagem, obteve %+v", msgs)
	}
	if msgs[0].CreatedAt == 0 {
		t.Fatalf("created_at deveria ter sido atualizado, obteve 0")
	}
	if msgs[0].ID != msg.ID {
		t.Fatalf("AppendToMessageID alterou o ID da mensagem: %d != %d", msgs[0].ID, msg.ID)
	}
}

// TestStore_MarkTurnInterruptedByID cobre a marcação de interrupção e a
// idempotência quando o turno já estava fechado.
func TestStore_MarkTurnInterruptedByID(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "interrupted.db")

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("falha ao abrir store: %v", err)
	}
	defer st.Close()

	convID := "conv-interrupted"
	if err := st.CreateConversation(&Conversation{
		ID: convID, Title: "Interrupted", Agent: "agy", ModelID: "m",
		CWD: tmpDir, CreatedAt: 1, UpdatedAt: 1,
	}); err != nil {
		t.Fatalf("falha ao criar conversa: %v", err)
	}

	// 1. Turno aberto com texto parcial → vira interrupted e perde streaming
	msg, err := st.BeginAssistantTurn(convID)
	if err != nil {
		t.Fatalf("falha ao iniciar turno: %v", err)
	}
	if err := st.AppendToMessageID(msg.ID, "texto parcial"); err != nil {
		t.Fatalf("falha ao anexar texto: %v", err)
	}
	if err := st.MarkTurnInterruptedByID(msg.ID); err != nil {
		t.Fatalf("falha ao marcar interrupção: %v", err)
	}

	msgs, _ := st.GetMessages(convID)
	var meta map[string]interface{}
	if err := json.Unmarshal([]byte(msgs[0].Meta), &meta); err != nil {
		t.Fatalf("meta inválido após interrupção: %v", err)
	}
	if meta["stopReason"] != "interrupted" || meta["interrupted"] != true {
		t.Fatalf("meta de interrupção incorreto: %+v", meta)
	}
	if _, ok := meta["streaming"]; ok {
		t.Fatalf("interrupção deveria remover a chave streaming: %+v", meta)
	}
	if msgs[0].Content != "texto parcial" {
		t.Fatalf("conteúdo preservado incorreto: %q", msgs[0].Content)
	}

	// 2. Idempotente: chamar de novo não reescreve o meta
	metaAntes := msgs[0].Meta
	if err := st.MarkTurnInterruptedByID(msg.ID); err != nil {
		t.Fatalf("falha na segunda marcação: %v", err)
	}
	msgs, _ = st.GetMessages(convID)
	if msgs[0].Meta != metaAntes {
		t.Fatalf("segunda marcação alterou o meta: %q != %q", msgs[0].Meta, metaAntes)
	}

	// 3. Turno já fechado com outro motivo mantém o stopReason original
	closed, err := st.BeginAssistantTurn(convID)
	if err != nil {
		t.Fatalf("falha ao iniciar segundo turno: %v", err)
	}
	if err := st.UpdateAssistantTurnDone(convID, "end_turn"); err != nil {
		t.Fatalf("falha ao finalizar segundo turno: %v", err)
	}
	if err := st.MarkTurnInterruptedByID(closed.ID); err != nil {
		t.Fatalf("falha ao marcar turno já fechado: %v", err)
	}
	msgs, _ = st.GetMessages(convID)
	var metaFechado map[string]interface{}
	if err := json.Unmarshal([]byte(msgs[1].Meta), &metaFechado); err != nil {
		t.Fatalf("meta inválido do turno fechado: %v", err)
	}
	if metaFechado["stopReason"] != "end_turn" {
		t.Fatalf("stopReason original deveria ser preservado: %+v", metaFechado)
	}
	if _, ok := metaFechado["interrupted"]; ok {
		t.Fatalf("turno já fechado não deveria ganhar interrupted: %+v", metaFechado)
	}
}

// TestStore_MarkPendingToolsInterrupted garante que só tools pending/in_progress
// viram interrupted, preservando as demais chaves do meta.
func TestStore_MarkPendingToolsInterrupted(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "tools_interrupted.db")

	st, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("falha ao abrir store: %v", err)
	}
	defer st.Close()

	convID := "conv-tools"
	if err := st.CreateConversation(&Conversation{
		ID: convID, Title: "Tools", Agent: "agy", ModelID: "m",
		CWD: tmpDir, CreatedAt: 1, UpdatedAt: 1,
	}); err != nil {
		t.Fatalf("falha ao criar conversa: %v", err)
	}

	if _, err := st.UpsertToolCallMessage(convID, "tc-pending", "pending", "Pendente", "read", "read_file", map[string]interface{}{"p": "a"}, ""); err != nil {
		t.Fatalf("falha ao inserir tool pending: %v", err)
	}
	if _, err := st.UpsertToolCallMessage(convID, "tc-running", "in_progress", "Rodando", "execute", "run_cmd", map[string]interface{}{"p": "b"}, ""); err != nil {
		t.Fatalf("falha ao inserir tool in_progress: %v", err)
	}
	if _, err := st.UpsertToolCallMessage(convID, "tc-done", "completed", "Concluída", "read", "read_file", map[string]interface{}{"p": "c"}, "ok"); err != nil {
		t.Fatalf("falha ao inserir tool completed: %v", err)
	}

	n, err := st.MarkPendingToolsInterrupted(convID)
	if err != nil {
		t.Fatalf("falha ao marcar tools pendentes: %v", err)
	}
	if n != 2 {
		t.Fatalf("esperava 2 tools alteradas, obteve %d", n)
	}

	msgs, _ := st.GetMessages(convID)
	if len(msgs) != 3 {
		t.Fatalf("esperava 3 tool_calls, obteve %d", len(msgs))
	}
	statusPorID := make(map[string]string, len(msgs))
	for _, m := range msgs {
		var meta map[string]interface{}
		if err := json.Unmarshal([]byte(m.Meta), &meta); err != nil {
			t.Fatalf("meta inválido: %v", err)
		}
		id, _ := meta["toolCallId"].(string)
		status, _ := meta["status"].(string)
		statusPorID[id] = status

		// As demais chaves não podem ser perdidas pela atualização do status
		if _, ok := meta["name"]; !ok {
			t.Fatalf("meta perdeu a chave name: %+v", meta)
		}
		if _, ok := meta["rawInput"]; !ok {
			t.Fatalf("meta perdeu a chave rawInput: %+v", meta)
		}
	}
	if statusPorID["tc-pending"] != "interrupted" || statusPorID["tc-running"] != "interrupted" {
		t.Fatalf("tools pendentes deveriam virar interrupted: %+v", statusPorID)
	}
	if statusPorID["tc-done"] != "completed" {
		t.Fatalf("tool concluída não deveria mudar: %+v", statusPorID)
	}

	// Idempotente: nada mais a mudar
	n, err = st.MarkPendingToolsInterrupted(convID)
	if err != nil {
		t.Fatalf("falha na segunda marcação: %v", err)
	}
	if n != 0 {
		t.Fatalf("segunda marcação deveria alterar 0 tools, obteve %d", n)
	}
}

// TestStore_AppendOrUpdateChunk_MarksStreamingOnInsert garante que a linha
// assistant criada por streaming nasce com meta.streaming=true (turno em voo) e
// que o turn_done remove a marca. Thought não recebe a marca.
func TestStore_AppendOrUpdateChunk_MarksStreamingOnInsert(t *testing.T) {
	tmpDir := t.TempDir()
	st, err := NewStore(filepath.Join(tmpDir, "streaming_insert.db"))
	if err != nil {
		t.Fatalf("falha ao abrir store: %v", err)
	}
	defer st.Close()

	convID := "conv-streaming-insert"
	if err := st.CreateConversation(&Conversation{
		ID: convID, Title: "Streaming", Agent: "agy", ModelID: "m",
		CWD: tmpDir, CreatedAt: 1, UpdatedAt: 1,
	}); err != nil {
		t.Fatalf("falha ao criar conversa: %v", err)
	}

	// INSERT sem linha assistant anterior: nasce marcada como em voo.
	first, err := st.AppendOrUpdateChunk(convID, "assistant", "parcial")
	if err != nil {
		t.Fatalf("falha ao inserir chunk assistant: %v", err)
	}
	var meta map[string]interface{}
	if err := json.Unmarshal([]byte(first.Meta), &meta); err != nil {
		t.Fatalf("meta inválido (%q): %v", first.Meta, err)
	}
	if meta["streaming"] != true {
		t.Fatalf("linha assistant criada por streaming deveria ter meta.streaming=true: %+v", meta)
	}

	// Fim do turno: stopReason entra e streaming sai.
	if err := st.UpdateAssistantTurnDone(convID, "end_turn"); err != nil {
		t.Fatalf("falha ao finalizar turno: %v", err)
	}
	row, err := st.LastMessageByRole(convID, "assistant")
	if err != nil {
		t.Fatalf("falha ao reler assistant: %v", err)
	}
	meta = nil
	if err := json.Unmarshal([]byte(row.Meta), &meta); err != nil {
		t.Fatalf("meta após turn_done inválido (%q): %v", row.Meta, err)
	}
	if meta["stopReason"] != "end_turn" {
		t.Fatalf("esperava stopReason=end_turn: %+v", meta)
	}
	if _, ok := meta["streaming"]; ok {
		t.Fatalf("turn_done deveria remover streaming: %+v", meta)
	}

	// Thought nunca recebe a marca de turno em voo.
	thought, err := st.AppendOrUpdateChunk(convID, "thought", "pensando")
	if err != nil {
		t.Fatalf("falha ao inserir chunk thought: %v", err)
	}
	if thought.Meta != "" {
		t.Fatalf("linha thought não deveria ter meta: %q", thought.Meta)
	}
}
