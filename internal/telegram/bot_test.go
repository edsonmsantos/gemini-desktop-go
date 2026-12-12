package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/store"
)

type fakeBackend struct {
	mu               sync.Mutex
	lastPrompt       string
	lastModelID      string
	allPrompts       []string
	allFiles         [][]string
	attachDir        string
	returnMedia      []string
	returnShots      []string
	permReplies      []bool
	browserApprovals []string
	triggered        []string
	models           []acp.ModelInfo
	setModelCalls    []string
	artifacts        []BotArtifact
	exportPDFPath    string
	turnStarted      chan struct{}
	unblockTurn      chan struct{}
}

func (f *fakeBackend) ExecuteBotPrompt(ctx context.Context, req BotPromptRequest) (BotPromptResult, error) {
	f.mu.Lock()
	f.lastPrompt = req.Text
	f.lastModelID = req.ModelID
	f.allPrompts = append(f.allPrompts, req.Text)
	f.allFiles = append(f.allFiles, append([]string(nil), req.Files...))
	media := append([]string(nil), f.returnMedia...)
	shots := append([]string(nil), f.returnShots...)
	started := f.turnStarted
	unblock := f.unblockTurn
	f.mu.Unlock()
	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if unblock != nil {
		select {
		case <-unblock:
		case <-ctx.Done():
			return BotPromptResult{}, ctx.Err()
		}
	}
	if req.OnProgress != nil {
		req.OnProgress("Lendo arquivos", "Prévia em tempo real")
	}
	if req.OnPermission != nil && strings.Contains(req.Text, "askperm") {
		req.OnPermission(acp.PermissionRequest{
			CallID:   "call-42",
			ToolCall: acp.ToolCall{Title: "Executar comando"},
		})
	}
	return BotPromptResult{
		ConversationID: "conv-tg-1",
		Text:           "Resposta simulada para: " + req.Text,
		Screenshots:    shots,
		MediaFiles:     media,
	}, nil
}

func (f *fakeBackend) RespondPermission(callID string, allow bool) error {
	f.mu.Lock()
	f.permReplies = append(f.permReplies, allow)
	f.mu.Unlock()
	return nil
}

func (f *fakeBackend) ResolveBrowserApproval(approvalID string, approve bool) error {
	f.mu.Lock()
	val := approvalID + ":deny"
	if approve {
		val = approvalID + ":allow"
	}
	f.browserApprovals = append(f.browserApprovals, val)
	f.mu.Unlock()
	return nil
}

func (f *fakeBackend) CancelConversationTurn(convID string) error { return nil }
func (f *fakeBackend) ListRecentConversations(limit int) ([]*store.Conversation, error) {
	return []*store.Conversation{{ID: "conv-1", Title: "Conversa 1"}}, nil
}
func (f *fakeBackend) ListWorkspaces() ([]*store.Workspace, error) {
	return []*store.Workspace{{CWD: "/tmp/ws"}}, nil
}
func (f *fakeBackend) ListModels() []acp.ModelInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.models) > 0 {
		return f.models
	}
	return []acp.ModelInfo{
		{ID: "gemini-2.5-pro", Label: "Gemini 2.5 Pro"},
		{ID: "gemini-2.5-flash", Label: "Gemini 2.5 Flash"},
	}
}
func (f *fakeBackend) SetConversationModel(convID, modelID string) error {
	f.mu.Lock()
	f.setModelCalls = append(f.setModelCalls, convID+":"+modelID)
	f.mu.Unlock()
	return nil
}
func (f *fakeBackend) ListConversationArtifacts(convID string, limit int) ([]BotArtifact, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]BotArtifact(nil), f.artifacts...), nil
}
func (f *fakeBackend) ExportLatestResponsePDF(convID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.exportPDFPath, nil
}
func (f *fakeBackend) ListScheduledTasks() ([]*store.ScheduledTask, error) {
	return []*store.ScheduledTask{{ID: "t1", Name: "Relatório", ScheduleExpr: "0 8 * * *", Enabled: true}}, nil
}
func (f *fakeBackend) TriggerScheduledTask(taskID string) error {
	f.mu.Lock()
	f.triggered = append(f.triggered, taskID)
	f.mu.Unlock()
	return nil
}
func (f *fakeBackend) ResolveValidDir(cwd string) (string, error) { return cwd, nil }
func (f *fakeBackend) AttachmentsDir() string {
	if f.attachDir != "" {
		return f.attachDir
	}
	return "/tmp"
}
func (f *fakeBackend) AttachmentsStats() (int, int64) { return 0, 0 }
func (f *fakeBackend) GetSystemSummary() string       { return "Agente ok" }

func TestBot_ZeroTrustPairingAndPromptFlow(t *testing.T) {
	var sentMu sync.Mutex
	var sent []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": User{ID: 1, IsBot: true, FirstName: "GeminiBot", Username: "geminidesktop_test_bot"},
			})
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			sentMu.Lock()
			if txt, ok := body["text"].(string); ok {
				sent = append(sent, txt)
			}
			sentMu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": Message{MessageID: 10}})
		case strings.HasSuffix(r.URL.Path, "/answerCallbackQuery"), strings.HasSuffix(r.URL.Path, "/editMessageText"), strings.HasSuffix(r.URL.Path, "/sendChatAction"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": []any{}})
		}
	}))
	defer srv.Close()

	st, err := store.NewStore(filepath.Join(t.TempDir(), "tg.db"))
	if err != nil {
		t.Fatalf("store falhou: %v", err)
	}
	defer st.Close()

	backend := &fakeBackend{}
	bot := NewBot(st, backend, srv.URL)
	client := NewClient("123456789:TEST_SECRET_TOKEN", srv.URL)

	// 1. Chat não autorizado deve ser bloqueado
	bot.handleUpdate(context.Background(), client, Update{
		UpdateID: 1,
		Message: &Message{
			Chat: Chat{ID: 999, Username: "intruso", FirstName: "Intruso"},
			Text: "oi",
		},
	})
	if _, err := st.GetTelegramChat(999); err == nil {
		t.Fatalf("chat não autorizado não deveria existir na store")
	}

	// 2. Gera código de pareamento e vincula
	code, _, err := bot.GeneratePairingCode()
	if err != nil || !strings.HasPrefix(code, "GMD-") {
		t.Fatalf("código inesperado: %q (%v)", code, err)
	}

	// Código errado falha
	bot.handleUpdate(context.Background(), client, Update{
		UpdateID: 2,
		Message: &Message{
			Chat: Chat{ID: 777, Username: "edson", FirstName: "Edson"},
			Text: "/vincular ERRADO12",
		},
	})
	if _, err := st.GetTelegramChat(777); err == nil {
		t.Fatalf("código inválido não deve vincular")
	}

	// Código válido vincula e invalida código após uso
	bot.handleUpdate(context.Background(), client, Update{
		UpdateID: 3,
		Message: &Message{
			Chat: Chat{ID: 777, Username: "edson", FirstName: "Edson"},
			Text: "/vincular " + code,
		},
	})
	if _, err := st.GetTelegramChat(777); err != nil {
		t.Fatalf("chat 777 deveria estar vinculado: %v", err)
	}
	if bot.verifyPairingCode(code) {
		t.Fatalf("código não deveria poder ser reutilizado")
	}

	// 3. Envia prompt e verifica resposta + permissão por callback
	bot.handleUpdate(context.Background(), client, Update{
		UpdateID: 4,
		Message: &Message{
			Chat: Chat{ID: 777, Username: "edson", FirstName: "Edson"},
			Text: "askperm testar",
		},
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		bot.mu.Lock()
		_, hasPerm := bot.perms["call-42"]
		bot.mu.Unlock()
		if hasPerm {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	bot.handleUpdate(context.Background(), client, Update{
		UpdateID: 5,
		CallbackQuery: &CallbackQuery{
			ID:      "cb-1",
			Data:    "perm:call-42:allow",
			Message: &Message{MessageID: 55, Chat: Chat{ID: 777}},
		},
	})
	bot.wg.Wait()

	backend.mu.Lock()
	if backend.lastPrompt != "askperm testar" {
		t.Fatalf("prompt inesperado: %q", backend.lastPrompt)
	}
	if len(backend.permReplies) != 1 || !backend.permReplies[0] {
		t.Fatalf("esperava callback de permissão allow=true, obteve %v", backend.permReplies)
	}
	backend.mu.Unlock()

	// 4. Token nunca deve aparecer completo no Status()
	bot.mu.Lock()
	bot.token = "123456789:SUPER_SECRET_BOT_TOKEN"
	bot.mu.Unlock()
	stOut := bot.Status()
	if stOut.TokenPreview == "123456789:SUPER_SECRET_BOT_TOKEN" || !strings.Contains(stOut.TokenPreview, "...") {
		t.Fatalf("token não mascarado corretamente: %q", stOut.TokenPreview)
	}
	_ = config.ExecutionModeAsk
}

func TestClient_SendMedia_RoutingAndFallbacks(t *testing.T) {
	tmp := t.TempDir()
	imgFile := filepath.Join(tmp, "grafico.png")
	pdfFile := filepath.Join(tmp, "relatorio.pdf")
	voiceFile := filepath.Join(tmp, "nota.ogg")
	mp3File := filepath.Join(tmp, "musica.mp3")
	mp4File := filepath.Join(tmp, "video.mp4")
	gifFile := filepath.Join(tmp, "anim.gif")
	for _, p := range []string{imgFile, pdfFile, voiceFile, mp3File, mp4File, gifFile} {
		if err := os.WriteFile(p, []byte("conteudo-teste"), 0600); err != nil {
			t.Fatalf("erro criando %s: %v", p, err)
		}
	}

	var mu sync.Mutex
	var calls []string
	rejectVoice := true
	rejectPhoto := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := strings.TrimPrefix(r.URL.Path, "/botTOK/")
		mu.Lock()
		calls = append(calls, method)
		rv := rejectVoice
		rp := rejectPhoto
		mu.Unlock()

		if method == "sendVoice" && rv {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": "VOICE_MESSAGES_FORBIDDEN"})
			return
		}
		if method == "sendPhoto" && rp {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": "PHOTO_INVALID_DIMENSIONS"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": Message{MessageID: 1}})
	}))
	defer srv.Close()

	client := NewClient("TOK", srv.URL)
	ctx := context.Background()

	if kind, err := client.SendMedia(ctx, 1, imgFile, "cap", MediaAuto, false); err != nil || kind != MediaPhoto {
		t.Fatalf("esperava photo, obteve kind=%s err=%v", kind, err)
	}
	if kind, err := client.SendMedia(ctx, 1, imgFile, "cap", MediaAuto, true); err != nil || kind != MediaDocument {
		t.Fatalf("asDocument esperava document, obteve kind=%s err=%v", kind, err)
	}
	if kind, err := client.SendMedia(ctx, 1, pdfFile, "", MediaAuto, false); err != nil || kind != MediaDocument {
		t.Fatalf("esperava document para pdf, obteve kind=%s err=%v", kind, err)
	}
	if kind, err := client.SendMedia(ctx, 1, mp3File, "", MediaAuto, false); err != nil || kind != MediaAudio {
		t.Fatalf("esperava audio para mp3, obteve kind=%s err=%v", kind, err)
	}
	if kind, err := client.SendMedia(ctx, 1, mp4File, "", MediaAuto, false); err != nil || kind != MediaVideo {
		t.Fatalf("esperava video para mp4, obteve kind=%s err=%v", kind, err)
	}
	if kind, err := client.SendMedia(ctx, 1, gifFile, "", MediaAuto, false); err != nil || kind != MediaAnimation {
		t.Fatalf("esperava animation para gif, obteve kind=%s err=%v", kind, err)
	}
	// Fallback de sendVoice -> sendAudio quando usuário bloqueia notas de voz
	if kind, err := client.SendMedia(ctx, 1, voiceFile, "", MediaAuto, false); err != nil || kind != MediaAudio {
		t.Fatalf("esperava fallback de voice para audio, obteve kind=%s err=%v", kind, err)
	}

	// Fallback de sendPhoto -> sendDocument quando foto tem dimensões inválidas
	mu.Lock()
	rejectPhoto = true
	mu.Unlock()
	if kind, err := client.SendMedia(ctx, 1, imgFile, "", MediaAuto, false); err != nil || kind != MediaDocument {
		t.Fatalf("esperava fallback de photo para document, obteve kind=%s err=%v", kind, err)
	}

	_ = calls
}

func TestBot_InboundVoiceAlbumAndOutboundMedia(t *testing.T) {
	tmp := t.TempDir()
	outImg := filepath.Join(tmp, "saida.png")
	outPDF := filepath.Join(tmp, "relatorio.pdf")
	_ = os.WriteFile(outImg, []byte("png-data"), 0600)
	_ = os.WriteFile(outPDF, []byte("pdf-data"), 0600)

	var mu sync.Mutex
	var sentMethods []string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/getFile"):
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			fp := "voice/msg.oga"
			if strings.HasPrefix(req["file_id"], "p") {
				fp = "photos/img.jpg"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": fileInfo{FileID: req["file_id"], FilePath: fp, FileSize: 8}})
		case strings.HasPrefix(p, "/file/bot"):
			_, _ = w.Write([]byte("filedata"))
		case strings.HasSuffix(p, "/sendMessage"), strings.HasSuffix(p, "/sendPhoto"), strings.HasSuffix(p, "/sendDocument"):
			mu.Lock()
			sentMethods = append(sentMethods, filepath.Base(p))
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": Message{MessageID: 11}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
		}
	}))
	defer srv.Close()

	st, err := store.NewStore(filepath.Join(tmp, "tg.db"))
	if err != nil {
		t.Fatalf("store falhou: %v", err)
	}
	defer st.Close()
	_ = st.UpsertTelegramChat(&store.TelegramChat{ChatID: 777, FirstName: "Edson"})

	backend := &fakeBackend{
		attachDir:   filepath.Join(tmp, "att"),
		returnMedia: []string{outImg, outPDF},
	}
	bot := NewBot(st, backend, srv.URL)
	bot.mediaGroupWait = 40 * time.Millisecond
	bot.mu.Lock()
	bot.enabled = true
	bot.token = "TOK"
	bot.client = NewClient("TOK", srv.URL)
	bot.mu.Unlock()
	client := bot.client

	// 1. Áudio de voz recebido deve baixar e enviar contexto + retornar mídias
	bot.handleUpdate(context.Background(), client, Update{
		UpdateID: 1,
		Message: &Message{
			Chat:  Chat{ID: 777, FirstName: "Edson"},
			Voice: &Voice{FileID: "v1", Duration: 14, MimeType: "audio/ogg"},
		},
	})
	bot.wg.Wait()

	backend.mu.Lock()
	if len(backend.allFiles) != 1 || len(backend.allFiles[0]) != 1 || !strings.HasSuffix(backend.allFiles[0][0], ".ogg") {
		t.Fatalf("esperava 1 arquivo .ogg baixado, obteve %+v", backend.allFiles)
	}
	if !strings.Contains(backend.lastPrompt, "áudio de voz (14s)") {
		t.Fatalf("prompt deveria descrever áudio de voz: %q", backend.lastPrompt)
	}
	backend.mu.Unlock()

	mu.Lock()
	joined := strings.Join(sentMethods, ",")
	mu.Unlock()
	if !strings.Contains(joined, "sendMessage") || !strings.Contains(joined, "sendPhoto") || !strings.Contains(joined, "sendDocument") {
		t.Fatalf("esperava envio de texto + foto + pdf no retorno, obteve: %v", joined)
	}

	// 2. Álbum (MediaGroupID igual) deve agrupar em 1 turno com 2 arquivos
	bot.handleUpdate(context.Background(), client, Update{
		UpdateID: 2,
		Message: &Message{
			Chat:         Chat{ID: 777, FirstName: "Edson"},
			MediaGroupID: "album-1",
			Caption:      "Compare estas duas imagens",
			Photo:        []PhotoSize{{FileID: "p1", Width: 800, Height: 600}},
		},
	})
	bot.handleUpdate(context.Background(), client, Update{
		UpdateID: 3,
		Message: &Message{
			Chat:         Chat{ID: 777, FirstName: "Edson"},
			MediaGroupID: "album-1",
			Photo:        []PhotoSize{{FileID: "p2", Width: 800, Height: 600}},
		},
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		backend.mu.Lock()
		n := len(backend.allFiles)
		backend.mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	bot.wg.Wait()

	backend.mu.Lock()
	if len(backend.allFiles) != 2 || len(backend.allFiles[1]) != 2 {
		t.Fatalf("álbum deveria consolidar 2 imagens em 1 turno, obteve %+v", backend.allFiles)
	}
	if !strings.Contains(backend.allPrompts[1], "Compare estas duas imagens") {
		t.Fatalf("legenda do álbum perdida: %q", backend.allPrompts[1])
	}
	backend.mu.Unlock()
}

func TestMarkdownToTelegramHTML_AndFallback(t *testing.T) {
	src := "# Título\nTexto com **negrito**, `inline_code`, snake_case_ok, <script> e [site](https://example.com).\n```go\nfmt.Println(\"hi\")\n```"
	out := markdownToTelegramHTML(src)
	for _, want := range []string{"<b>Título</b>", "<b>negrito</b>", "<code>inline_code</code>", "snake_case_ok", "&lt;script&gt;", `<a href="https://example.com">site</a>`, "<pre><code"} {
		if !strings.Contains(out, want) {
			t.Fatalf("esperava %q em %q", want, out)
		}
	}

	var mu sync.Mutex
	var attempts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		pm, _ := body["parse_mode"].(string)
		mu.Lock()
		attempts = append(attempts, pm)
		mu.Unlock()
		if pm == "HTML" {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": "Bad Request: can't parse entities"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": Message{MessageID: 99}})
	}))
	defer srv.Close()

	client := NewClient("TOK", srv.URL)
	id, err := client.SendMessageReturningID(context.Background(), 123, "**teste**", nil)
	if err != nil || id != 99 {
		t.Fatalf("esperava fallback bem-sucedido (id=99), obteve id=%d err=%v", id, err)
	}
	mu.Lock()
	if len(attempts) != 2 || attempts[0] != "HTML" || attempts[1] != "" {
		t.Fatalf("esperava HTML seguido de texto puro, obteve %v", attempts)
	}
	mu.Unlock()
}

func TestNormalizeEscapedNewlines_PreservesCodeAndWindowsPaths(t *testing.T) {
	// 1. Caso MCP/JSON double-escaped sem quebras reais -> converte fora de crases
	raw := `✅ **Teste**\n\n• Item 1 com ` + "`\\n`" + ` inline\n• Item 2`
	got := NormalizeEscapedNewlines(raw)
	want := "✅ **Teste**\n\n• Item 1 com `\\n` inline\n• Item 2"
	if got != want {
		t.Fatalf("esperava %q, obteve %q", want, got)
	}

	// 2. Bloco de código com \n literal e texto já multilinhas -> preserva tudo
	multiline := "Linha 1\n```go\nfmt.Println(\"oi\\n\")\n```\nFim"
	if got2 := NormalizeEscapedNewlines(multiline); got2 != multiline {
		t.Fatalf("não deveria alterar código/multilinhas: %q", got2)
	}

	// 3. Caminho Windows como C:\notes -> não corrompe
	winPath := `Abra C:\notes\arquivo.txt`
	if got3 := NormalizeEscapedNewlines(winPath); got3 != winPath {
		t.Fatalf("não deveria alterar caminho Windows: %q", got3)
	}
}

func TestClient_SendMediaBatch_AlbumAndSetMyCommands(t *testing.T) {
	tmp := t.TempDir()
	p1 := filepath.Join(tmp, "a.png")
	p2 := filepath.Join(tmp, "b.png")
	_ = os.WriteFile(p1, []byte("png1"), 0600)
	_ = os.WriteFile(p2, []byte("png2"), 0600)

	var mu sync.Mutex
	var methods []string
	var cmdsCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := strings.TrimPrefix(r.URL.Path, "/botTOK/")
		mu.Lock()
		methods = append(methods, method)
		mu.Unlock()
		if method == "setMyCommands" {
			var body struct {
				Commands []BotCommand `json:"commands"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			cmdsCount = len(body.Commands)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
			return
		}
		if method == "sendMediaGroup" {
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": []Message{{MessageID: 1}, {MessageID: 2}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": Message{MessageID: 1}})
	}))
	defer srv.Close()

	client := NewClient("TOK", srv.URL)
	if err := client.SendMediaBatch(context.Background(), 555, []MediaGroupItem{
		{FilePath: p1, Caption: "Duas fotos"},
		{FilePath: p2},
	}); err != nil {
		t.Fatalf("SendMediaBatch falhou: %v", err)
	}
	if err := client.SetMyCommands(context.Background(), defaultBotCommands()); err != nil {
		t.Fatalf("SetMyCommands falhou: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(strings.Join(methods, ","), "sendMediaGroup") {
		t.Fatalf("esperava sendMediaGroup para 2 fotos, obteve %v", methods)
	}
	if cmdsCount < 8 {
		t.Fatalf("esperava menu oficial com comandos suficientes, obteve %d", cmdsCount)
	}
}

func TestBot_QueueReplyCommandsAndBrowserApproval(t *testing.T) {
	tmp := t.TempDir()
	artPath := filepath.Join(tmp, "plano.md")
	pdfPath := filepath.Join(tmp, "exportado.pdf")
	_ = os.WriteFile(artPath, []byte("# Plano"), 0600)
	_ = os.WriteFile(pdfPath, []byte("%PDF-1.4"), 0600)

	var mu sync.Mutex
	var sent []string
	var edited []string
	var docs []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/file/bot") {
			_, _ = w.Write([]byte("quoted-photo-bytes"))
			return
		}
		method := strings.TrimPrefix(r.URL.Path, "/botTOK/")
		if method == "sendDocument" {
			mu.Lock()
			docs = append(docs, method)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": Message{MessageID: 88}})
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch method {
		case "getFile":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"file_id": "qf1", "file_path": "photos/quoted.jpg"}})
		case "sendMessage":
			mu.Lock()
			if txt, ok := body["text"].(string); ok {
				sent = append(sent, txt)
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": Message{MessageID: 12}})
		case "editMessageText":
			mu.Lock()
			if txt, ok := body["text"].(string); ok {
				edited = append(edited, txt)
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": Message{MessageID: 12}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
		}
	}))
	defer srv.Close()

	st, err := store.NewStore(filepath.Join(t.TempDir(), "tg.db"))
	if err != nil {
		t.Fatalf("store falhou: %v", err)
	}
	defer st.Close()
	if err := st.UpsertTelegramChat(&store.TelegramChat{
		ChatID:               777,
		FirstName:            "Edson",
		ActiveConversationID: "conv-tg-1",
		ExecutionMode:        "ask",
	}); err != nil {
		t.Fatalf("upsert chat falhou: %v", err)
	}

	backend := &fakeBackend{
		attachDir:     filepath.Join(tmp, "attachments"),
		artifacts:     []BotArtifact{{Path: artPath, Name: "plano.md", Size: 7}},
		exportPDFPath: pdfPath,
		turnStarted:   make(chan struct{}, 2),
		unblockTurn:   make(chan struct{}),
	}
	bot := NewBot(st, backend, srv.URL)
	client := NewClient("TOK", srv.URL)
	bot.mu.Lock()
	bot.enabled = true
	bot.client = client
	bot.mu.Unlock()

	// 1. Dispara turno bloqueado e enfileira o segundo prompt
	bot.handleUpdate(context.Background(), client, Update{
		UpdateID: 1,
		Message: &Message{
			Chat: Chat{ID: 777, FirstName: "Edson"},
			Text: "primeiro turno",
		},
	})
	<-backend.turnStarted

	bot.handleUpdate(context.Background(), client, Update{
		UpdateID: 2,
		Message: &Message{
			Chat: Chat{ID: 777, FirstName: "Edson"},
			Text: "segundo na fila",
			ReplyToMessage: &Message{
				MessageID: 50,
				Text:      "Contexto citado",
				Photo:     []PhotoSize{{FileID: "qf1", Width: 200, Height: 200}},
			},
		},
	})

	mu.Lock()
	hasQueueMsg := strings.Contains(strings.Join(sent, "\n"), "Adicionado à fila")
	mu.Unlock()
	if !hasQueueMsg {
		t.Fatalf("esperava confirmação de enfileiramento, sent=%v", sent)
	}

	close(backend.unblockTurn)
	bot.wg.Wait()

	backend.mu.Lock()
	if len(backend.allPrompts) != 2 || !strings.Contains(backend.allPrompts[1], "Contexto citado") {
		t.Fatalf("segundo turno da fila deveria executar com contexto citado: %+v", backend.allPrompts)
	}
	if len(backend.allFiles[1]) != 1 {
		t.Fatalf("esperava mídia da mensagem respondida anexada no segundo turno, obteve %+v", backend.allFiles)
	}
	backend.mu.Unlock()

	// 2. Comandos /modelo -> callback, /artefatos -> callback, /exportar
	bot.handleUpdate(context.Background(), client, Update{UpdateID: 3, Message: &Message{Chat: Chat{ID: 777}, Text: "/modelo"}})
	bot.handleUpdate(context.Background(), client, Update{UpdateID: 4, CallbackQuery: &CallbackQuery{ID: "cb-m", Data: "model:1", Message: &Message{MessageID: 20, Chat: Chat{ID: 777}}}})

	chatAfter, _ := st.GetTelegramChat(777)
	if chatAfter.ModelID != "gemini-2.5-flash" {
		t.Fatalf("esperava modelId atualizado para gemini-2.5-flash, obteve %q", chatAfter.ModelID)
	}

	bot.handleUpdate(context.Background(), client, Update{UpdateID: 5, Message: &Message{Chat: Chat{ID: 777}, Text: "/artefatos"}})
	bot.handleUpdate(context.Background(), client, Update{UpdateID: 6, CallbackQuery: &CallbackQuery{ID: "cb-a", Data: "art:777-0", Message: &Message{MessageID: 21, Chat: Chat{ID: 777}}}})
	bot.handleUpdate(context.Background(), client, Update{UpdateID: 7, Message: &Message{Chat: Chat{ID: 777}, Text: "/exportar"}})

	mu.Lock()
	docCount := len(docs)
	mu.Unlock()
	if docCount < 2 {
		t.Fatalf("esperava pelo menos 2 sendDocument (artefato + exportar PDF), obteve %d", docCount)
	}

	// 3. NotifyBrowserApproval -> callback bperm
	bot.NotifyBrowserApproval("apr-9", "browser_click", "Clicar em Enviar", "https://exemplo.com")
	bot.handleUpdate(context.Background(), client, Update{UpdateID: 8, CallbackQuery: &CallbackQuery{ID: "cb-b", Data: "bperm:apr-9:allow", Message: &Message{MessageID: 22, Chat: Chat{ID: 777}}}})

	backend.mu.Lock()
	if len(backend.browserApprovals) != 1 || backend.browserApprovals[0] != "apr-9:allow" {
		t.Fatalf("esperava aprovação browser apr-9:allow, obteve %v", backend.browserApprovals)
	}
	backend.mu.Unlock()

	mu.Lock()
	editedJoined := strings.Join(edited, "\n")
	mu.Unlock()
	if !strings.Contains(editedJoined, "Resposta simulada") {
		t.Fatalf("esperava resposta editada via editMessageText, obteve %v", edited)
	}
}

func TestBot_DefaultModelAppliedWhenChatHasNone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": User{ID: 1, IsBot: true, FirstName: "Bot", Username: "bot_test"},
			})
		case strings.HasSuffix(r.URL.Path, "/sendMessage"), strings.HasSuffix(r.URL.Path, "/sendMessageReturningID"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": Message{MessageID: 10}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
		}
	}))
	defer srv.Close()

	st, err := store.NewStore(filepath.Join(t.TempDir(), "tg.db"))
	if err != nil {
		t.Fatalf("store falhou: %v", err)
	}
	defer st.Close()
	if err := st.UpsertTelegramChat(&store.TelegramChat{
		ChatID:        4242,
		FirstName:     "Edson",
		ExecutionMode: "ask",
	}); err != nil {
		t.Fatalf("upsert chat falhou: %v", err)
	}

	backend := &fakeBackend{}
	bot := NewBot(st, backend, srv.URL)
	bot.mu.Lock()
	bot.enabled = true
	bot.defaultModel = "stv/pro"
	bot.mu.Unlock()
	client := NewClient("TOK", srv.URL)

	bot.handleUpdate(context.Background(), client, Update{
		UpdateID: 1,
		Message:  &Message{Chat: Chat{ID: 4242}, Text: "oi"},
	})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		backend.mu.Lock()
		got := backend.lastModelID
		backend.mu.Unlock()
		if got != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	backend.mu.Lock()
	got := backend.lastModelID
	backend.mu.Unlock()
	if got != "stv/pro" {
		t.Fatalf("esperava modelo padrão do bot (stv/pro) no turno, obteve %q", got)
	}
}
