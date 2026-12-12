package telegram

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/store"
)

const (
	pairingTTL            = 10 * time.Minute
	pairingAlphabet       = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	pollTimeoutSecond     = 25
	defaultMediaGroupWait = 700 * time.Millisecond
	maxQueuedPrompts      = 5
	progressEditInterval  = 3500 * time.Millisecond
)

// BotArtifact descreve um artefato resumido da conversa para listagem no Telegram.
type BotArtifact struct {
	Path string
	Name string
	Size int64
}

// BotPromptRequest descreve um turno originado no Telegram.
type BotPromptRequest struct {
	ConversationID string
	CWD            string
	ModelID        string
	ExecutionMode  string
	Title          string
	Folder         string
	Text           string
	Files          []string
	OnPermission   func(acp.PermissionRequest)
	OnProgress     func(toolTitle string, previewText string)
}

// BotPromptResult consolida o resultado do turno executado para o Telegram.
type BotPromptResult struct {
	ConversationID string
	Text           string
	Screenshots    []string
	MediaFiles     []string
}

// Backend abstrai as operações do Gemini Desktop usadas pelo bot.
type Backend interface {
	ExecuteBotPrompt(ctx context.Context, req BotPromptRequest) (BotPromptResult, error)
	RespondPermission(callID string, allow bool) error
	ResolveBrowserApproval(approvalID string, approve bool) error
	CancelConversationTurn(convID string) error
	ListRecentConversations(limit int) ([]*store.Conversation, error)
	ListWorkspaces() ([]*store.Workspace, error)
	ListModels() []acp.ModelInfo
	SetConversationModel(convID, modelID string) error
	ListConversationArtifacts(convID string, limit int) ([]BotArtifact, error)
	ExportLatestResponsePDF(convID string) (string, error)
	ListScheduledTasks() ([]*store.ScheduledTask, error)
	TriggerScheduledTask(taskID string) error
	ResolveValidDir(cwd string) (string, error)
	AttachmentsDir() string
	AttachmentsStats() (int, int64)
	GetSystemSummary() string
}

// Status descreve o estado atual do bot para exibição segura na UI.
type Status struct {
	Enabled              bool                  `json:"enabled"`
	Connected            bool                  `json:"connected"`
	BotUsername          string                `json:"botUsername,omitempty"`
	BotName              string                `json:"botName,omitempty"`
	HasToken             bool                  `json:"hasToken"`
	TokenPreview         string                `json:"tokenPreview,omitempty"`
	DefaultCWD           string                `json:"defaultCwd,omitempty"`
	DefaultExecutionMode string                `json:"defaultExecutionMode"`
	DefaultModel         string                `json:"defaultModel,omitempty"`
	PairingCode          string                `json:"pairingCode,omitempty"`
	PairingExpiresAt     int64                 `json:"pairingExpiresAt,omitempty"`
	LastError            string                `json:"lastError,omitempty"`
	AttachmentsCount     int                   `json:"attachmentsCount"`
	AttachmentsBytes     int64                 `json:"attachmentsBytes"`
	Chats                []*store.TelegramChat `json:"chats"`
}

// Bot gerencia o ciclo de long polling e comandos do Telegram.
type Bot struct {
	store      *store.Store
	backend    Backend
	apiBaseURL string

	mu                   sync.Mutex
	enabled              bool
	token                string
	defaultCWD           string
	defaultExecutionMode string
	defaultModel         string

	client      *Client
	connected   bool
	botUsername string
	botName     string
	lastError   string

	pairingCode    string
	pairingExpires time.Time

	cancel         context.CancelFunc
	wg             sync.WaitGroup
	chatBusy       map[int64]bool
	chatQueues     map[int64][]queuedPrompt
	perms          map[string]int64   // callID -> chatID
	browserPerms   map[string][]int64 // approvalID -> []chatID
	wsCache        map[string]string  // ws key -> cwd
	modelCache     map[string]string  // model key -> modelID
	artCache       map[string]string  // art key -> filePath
	activeTurnChat map[int64]string   // chatID -> conversationID (em andamento)
	mediaGroups    map[string]*pendingMediaGroup
	mediaGroupWait time.Duration

	onStatusChange func(Status)
}

type queuedPrompt struct {
	Text  string
	Files []string
}

type pendingMediaItem struct {
	Path  string
	Label string
}

type pendingMediaGroup struct {
	chatID   int64
	client   *Client
	items    []pendingMediaItem
	captions []string
	timer    *time.Timer
}

// NewBot cria uma instância do gerenciador do bot Telegram.
func NewBot(st *store.Store, backend Backend, apiBaseURL string) *Bot {
	return &Bot{
		store:                st,
		backend:              backend,
		apiBaseURL:           apiBaseURL,
		defaultExecutionMode: config.ExecutionModeAsk,
		chatBusy:             make(map[int64]bool),
		chatQueues:           make(map[int64][]queuedPrompt),
		perms:                make(map[string]int64),
		browserPerms:         make(map[string][]int64),
		wsCache:              make(map[string]string),
		modelCache:           make(map[string]string),
		artCache:             make(map[string]string),
		activeTurnChat:       make(map[int64]string),
		mediaGroups:          make(map[string]*pendingMediaGroup),
		mediaGroupWait:       defaultMediaGroupWait,
	}
}

// SetOnStatusChange registra um callback disparado quando conexão ou chats mudam.
func (b *Bot) SetOnStatusChange(fn func(Status)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.onStatusChange = fn
}

// ApplyConfig aplica novas configurações e inicia/reinicia/para o polling conforme necessário.
func (b *Bot) ApplyConfig(cfg config.TelegramConfig, fallbackCWD, fallbackMode string) {
	b.stopLoop()

	b.mu.Lock()
	b.enabled = cfg.Enabled
	b.token = strings.TrimSpace(cfg.BotToken)
	b.defaultCWD = strings.TrimSpace(cfg.DefaultCWD)
	b.defaultModel = strings.TrimSpace(cfg.ModelID)
	if b.defaultCWD == "" {
		b.defaultCWD = fallbackCWD
	}
	if config.IsValidExecutionMode(cfg.DefaultExecutionMode) {
		b.defaultExecutionMode = cfg.DefaultExecutionMode
	} else if config.IsValidExecutionMode(fallbackMode) {
		b.defaultExecutionMode = fallbackMode
	} else {
		b.defaultExecutionMode = config.ExecutionModeAsk
	}
	b.connected = false
	b.botUsername = ""
	b.botName = ""
	b.lastError = ""
	b.client = nil

	shouldStart := b.enabled && b.token != ""
	if shouldStart {
		b.client = NewClient(b.token, b.apiBaseURL)
	} else if b.enabled && b.token == "" {
		b.lastError = "token do bot não configurado"
	}
	b.mu.Unlock()

	if shouldStart {
		b.startLoop()
	} else {
		b.emitStatus()
	}
}

// Stop encerra o loop do bot e aguarda finalização limpa.
func (b *Bot) Stop() {
	b.stopLoop()
}

func (b *Bot) stopLoop() {
	b.mu.Lock()
	cancel := b.cancel
	b.cancel = nil
	for key, mg := range b.mediaGroups {
		if mg.timer != nil {
			mg.timer.Stop()
		}
		delete(b.mediaGroups, key)
	}
	b.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	b.wg.Wait()
}

func (b *Bot) startLoop() {
	ctx, cancel := context.WithCancel(context.Background())
	b.mu.Lock()
	b.cancel = cancel
	client := b.client
	b.mu.Unlock()

	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		b.runPolling(ctx, client)
	}()
}

func (b *Bot) runPolling(ctx context.Context, client *Client) {
	var offset int64
	backoff := 2 * time.Second

	for ctx.Err() == nil {
		meCtx, cancelMe := context.WithTimeout(ctx, 10*time.Second)
		me, err := client.GetMe(meCtx)
		cancelMe()
		if err != nil {
			b.setConnState(false, "", "", err.Error())
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
				if backoff < 15*time.Second {
					backoff *= 2
				}
				continue
			}
		}

		backoff = 2 * time.Second
		b.setConnState(true, me.Username, me.FirstName, "")
		log.Printf("[telegram] conectado como @%s", me.Username)

		cmdCtx, cancelCmd := context.WithTimeout(ctx, 10*time.Second)
		if err := client.SetMyCommands(cmdCtx, defaultBotCommands()); err != nil {
			log.Printf("[telegram] aviso ao registrar menu de comandos: %v", err)
		}
		cancelCmd()

		for ctx.Err() == nil {
			updates, err := client.GetUpdates(ctx, offset, pollTimeoutSecond)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				b.setConnState(false, me.Username, me.FirstName, err.Error())
				break
			}

			for _, upd := range updates {
				if upd.UpdateID >= offset {
					offset = upd.UpdateID + 1
				}
				b.handleUpdate(ctx, client, upd)
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
	}
}

func (b *Bot) setConnState(connected bool, username, name, errMsg string) {
	b.mu.Lock()
	changed := b.connected != connected || b.botUsername != username || b.lastError != errMsg
	b.connected = connected
	b.botUsername = username
	b.botName = name
	b.lastError = errMsg
	b.mu.Unlock()
	if changed {
		b.emitStatus()
	}
}

// GeneratePairingCode gera um código aleatório de uso único válido por 10 minutos.
func (b *Bot) GeneratePairingCode() (string, int64, error) {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", 0, err
	}
	var codeBuf [8]byte
	for i := range raw {
		codeBuf[i] = pairingAlphabet[int(raw[i])%len(pairingAlphabet)]
	}
	code := fmt.Sprintf("GMD-%s-%s", string(codeBuf[:4]), string(codeBuf[4:]))
	exp := time.Now().Add(pairingTTL)

	b.mu.Lock()
	b.pairingCode = code
	b.pairingExpires = exp
	b.mu.Unlock()

	b.emitStatus()
	return code, exp.UnixMilli(), nil
}

// Status retorna o estado atual do bot sem expor o token completo.
func (b *Bot) Status() Status {
	b.mu.Lock()
	st := Status{
		Enabled:              b.enabled,
		Connected:            b.connected,
		BotUsername:          b.botUsername,
		BotName:              b.botName,
		HasToken:             b.token != "",
		TokenPreview:         maskToken(b.token),
		DefaultCWD:           b.defaultCWD,
		DefaultExecutionMode: b.defaultExecutionMode,
		DefaultModel:         b.defaultModel,
		LastError:            b.lastError,
		Chats:                []*store.TelegramChat{},
	}
	if b.pairingCode != "" && time.Now().Before(b.pairingExpires) {
		st.PairingCode = b.pairingCode
		st.PairingExpiresAt = b.pairingExpires.UnixMilli()
	}
	b.mu.Unlock()

	if b.backend != nil {
		st.AttachmentsCount, st.AttachmentsBytes = b.backend.AttachmentsStats()
	}
	if b.store != nil {
		if chats, err := b.store.ListTelegramChats(); err == nil {
			st.Chats = chats
		}
	}
	return st
}

// EmitStatusForExternalUpdate notifica ouvintes (WebSocket da UI) que estado externo (anexos/chats) mudou.
func (b *Bot) EmitStatusForExternalUpdate() {
	b.emitStatus()
}

func defaultBotCommands() []BotCommand {
	return []BotCommand{
		{Command: "nova", Description: "Iniciar nova conversa (opcional: caminho)"},
		{Command: "conversas", Description: "Alternar entre conversas recentes"},
		{Command: "workspaces", Description: "Escolher pasta de trabalho"},
		{Command: "modelo", Description: "Escolher modelo de IA"},
		{Command: "modo", Description: "Alterar permissões (ask/full/total)"},
		{Command: "artefatos", Description: "Listar e baixar arquivos da conversa"},
		{Command: "exportar", Description: "Exportar última resposta em PDF"},
		{Command: "tarefas", Description: "Listar e executar tarefas agendadas"},
		{Command: "status", Description: "Ver estado atual do bot e sistema"},
		{Command: "cancelar", Description: "Interromper execução e limpar fila"},
		{Command: "ajuda", Description: "Mostrar ajuda e comandos"},
		{Command: "desvincular", Description: "Remover este chat vinculado"},
	}
}

func (b *Bot) emitStatus() {
	b.mu.Lock()
	cb := b.onStatusChange
	b.mu.Unlock()
	if cb != nil {
		cb(b.Status())
	}
}

func (b *Bot) activeClient() (*Client, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.client, b.enabled && b.client != nil
}

// BroadcastToPairedChats envia uma mensagem (ex.: resumo de tarefa agendada) a todos os chats vinculados.
func (b *Bot) BroadcastToPairedChats(text string) {
	client, ok := b.activeClient()
	if !ok || b.store == nil {
		return
	}
	chats, err := b.store.ListTelegramChats()
	if err != nil || len(chats) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, c := range chats {
		if err := client.SendMessage(ctx, c.ChatID, text, nil); err != nil {
			log.Printf("[telegram] falha ao notificar chat %d: %v", c.ChatID, err)
		}
	}
}

// BroadcastMediaToPairedChats envia um arquivo de mídia para todos os chats vinculados.
func (b *Bot) BroadcastMediaToPairedChats(filePath, caption string) {
	client, ok := b.activeClient()
	if !ok || b.store == nil {
		return
	}
	chats, err := b.store.ListTelegramChats()
	if err != nil || len(chats) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for _, c := range chats {
		if _, err := client.SendMedia(ctx, c.ChatID, filePath, caption, MediaAuto, false); err != nil {
			log.Printf("[telegram] falha ao enviar mídia %s para chat %d: %v", filePath, c.ChatID, err)
		}
	}
}

// ResolveTargetChats resolve quais chats autorizados devem receber mensagens/mídias iniciadas pelo harness.
func (b *Bot) ResolveTargetChats(requestedChatID int64, conversationID string) ([]int64, error) {
	if b.store == nil {
		return nil, errors.New("store do Telegram indisponível")
	}
	if requestedChatID != 0 {
		chat, err := b.store.GetTelegramChat(requestedChatID)
		if err != nil || chat == nil {
			return nil, fmt.Errorf("chat_id %d não está autorizado na allowlist", requestedChatID)
		}
		return []int64{chat.ChatID}, nil
	}

	chats, err := b.store.ListTelegramChats()
	if err != nil {
		return nil, err
	}
	if len(chats) == 0 {
		return nil, errors.New("nenhum chat do Telegram vinculado (pareie um chat em Configurações → Bot Telegram)")
	}

	if conversationID != "" {
		var matched []int64
		for _, c := range chats {
			if c.ActiveConversationID == conversationID {
				matched = append(matched, c.ChatID)
			}
		}
		if len(matched) > 0 {
			return matched, nil
		}
	}

	b.mu.Lock()
	if len(b.activeTurnChat) == 1 {
		for cid := range b.activeTurnChat {
			b.mu.Unlock()
			return []int64{cid}, nil
		}
	}
	b.mu.Unlock()

	if len(chats) == 1 {
		return []int64{chats[0].ChatID}, nil
	}

	var opts []string
	for _, c := range chats {
		name := strings.TrimSpace(c.FirstName)
		if c.Username != "" {
			name += " (@" + c.Username + ")"
		}
		opts = append(opts, fmt.Sprintf("%d [%s]", c.ChatID, strings.TrimSpace(name)))
	}
	return nil, fmt.Errorf("múltiplos chats vinculados; informe chat_id (%s)", strings.Join(opts, ", "))
}

// SendMediaToChats envia um arquivo de mídia para os chats especificados (via harness/MCP/HTTP).
func (b *Bot) SendMediaToChats(ctx context.Context, chatIDs []int64, filePath, caption string, kind MediaKind, asDocument bool) (MediaKind, error) {
	client, ok := b.activeClient()
	if !ok {
		return "", errors.New("bot do Telegram está desativado ou sem token configurado")
	}
	if len(chatIDs) == 0 {
		return "", errors.New("nenhum chat de destino informado")
	}

	var sentAs MediaKind
	for _, chatID := range chatIDs {
		usedKind, err := client.SendMedia(ctx, chatID, filePath, caption, kind, asDocument)
		if err != nil {
			return usedKind, err
		}
		sentAs = usedKind
	}
	return sentAs, nil
}

// SendMessageToChats envia texto para os chats especificados (via harness/MCP/HTTP).
func (b *Bot) SendMessageToChats(ctx context.Context, chatIDs []int64, text string) error {
	client, ok := b.activeClient()
	if !ok {
		return errors.New("bot do Telegram está desativado ou sem token configurado")
	}
	if len(chatIDs) == 0 {
		return errors.New("nenhum chat de destino informado")
	}
	for _, chatID := range chatIDs {
		if err := client.SendMessage(ctx, chatID, text, nil); err != nil {
			return err
		}
	}
	return nil
}

// NotifyBrowserApproval envia um pedido de aprovação do browser-bridge ao Telegram com botões inline.
func (b *Bot) NotifyBrowserApproval(id, tool, summary, targetURL string) {
	client, ok := b.activeClient()
	if !ok || b.store == nil || id == "" {
		return
	}

	var chatIDs []int64
	if resolved, err := b.ResolveTargetChats(0, ""); err == nil && len(resolved) > 0 {
		chatIDs = resolved
	} else if chats, err := b.store.ListTelegramChats(); err == nil && len(chats) > 0 {
		for _, c := range chats {
			chatIDs = append(chatIDs, c.ChatID)
		}
	}
	if len(chatIDs) == 0 {
		return
	}

	b.mu.Lock()
	if b.browserPerms == nil {
		b.browserPerms = make(map[string][]int64)
	}
	b.browserPerms[id] = append([]int64(nil), chatIDs...)
	b.mu.Unlock()

	var sb strings.Builder
	sb.WriteString("🌐 **Aprovação do Navegador solicitada:**\n")
	if tool != "" {
		sb.WriteString(fmt.Sprintf("• **Ferramenta:** `%s`\n", tool))
	}
	if summary != "" {
		sb.WriteString(fmt.Sprintf("• **Ação:** %s\n", summary))
	}
	if targetURL != "" {
		sb.WriteString(fmt.Sprintf("• **URL:** %s", targetURL))
	}

	markup := &InlineKeyboardMarkup{
		InlineKeyboard: [][]InlineKeyboardButton{
			{
				{Text: "✅ Permitir navegador", CallbackData: "bperm:" + id + ":allow"},
				{Text: "❌ Negar", CallbackData: "bperm:" + id + ":deny"},
			},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, cid := range chatIDs {
		_ = client.SendMessage(ctx, cid, sb.String(), markup)
	}
}

func (b *Bot) handleUpdate(ctx context.Context, client *Client, upd Update) {
	if upd.CallbackQuery != nil {
		b.handleCallbackQuery(ctx, client, upd.CallbackQuery)
		return
	}
	if upd.Message == nil {
		return
	}
	msg := upd.Message
	chatID := msg.Chat.ID
	if chatID == 0 {
		return
	}

	text := strings.TrimSpace(msg.Text)
	if text == "" {
		text = strings.TrimSpace(msg.Caption)
	}

	username := msg.Chat.Username
	firstName := msg.Chat.FirstName
	if msg.From != nil {
		if username == "" {
			username = msg.From.Username
		}
		if firstName == "" {
			firstName = msg.From.FirstName
		}
	}

	// Pareamento (/vincular CODIGO ou /start CODIGO) funciona mesmo antes de estar na allowlist.
	if cmd, arg, ok := parseCommand(text); ok && (cmd == "vincular" || (cmd == "start" && arg != "")) {
		b.handlePairCommand(ctx, client, chatID, username, firstName, arg)
		return
	}

	// Zero-trust: verifica se chat_id está autorizado no SQLite.
	chat, err := b.store.GetTelegramChat(chatID)
	if err != nil || chat == nil {
		_ = client.SendMessage(ctx, chatID,
			"🔒 *Acesso não autorizado.*\n\nPara vincular este Telegram ao seu Gemini Desktop, gere um código em *Configurações → Bot Telegram* e envie:\n`/vincular CODIGO`",
			nil)
		return
	}
	_ = b.store.TouchTelegramChat(chatID, username, firstName, time.Now().UnixMilli())

	if cmd, arg, ok := parseCommand(text); ok {
		b.handleAuthorizedCommand(ctx, client, chat, cmd, arg)
		return
	}

	// Contexto de resposta (reply_to_message): preserva citação ou mídia referenciada.
	var replyContextText string
	var replyFiles []string
	var replyItems []pendingMediaItem
	if msg.ReplyToMessage != nil {
		quoted := strings.TrimSpace(msg.ReplyToMessage.Text)
		if quoted == "" {
			quoted = strings.TrimSpace(msg.ReplyToMessage.Caption)
		}
		if quoted != "" {
			if runes := []rune(quoted); len(runes) > 400 {
				quoted = string(runes[:400]) + "…"
			}
			replyContextText = fmt.Sprintf("[Em resposta à mensagem: %q]\n\n", quoted)
		}
	}

	// Mensagem livre (texto, foto, áudio/voz, vídeo, figurinha ou documento) -> dispara prompt no agente
	mediaSpec := extractInboundMedia(msg)
	if mediaSpec != nil {
		dlPath, dlErr := client.DownloadFile(ctx, mediaSpec.FileID, b.backend.AttachmentsDir(), mediaSpec.PreferredName)
		if dlErr != nil {
			_ = client.SendMessage(ctx, chatID, "⚠️ Falha ao baixar mídia do Telegram: "+dlErr.Error(), nil)
			return
		}
		if msg.MediaGroupID != "" {
			b.enqueueMediaGroup(ctx, client, chatID, msg.MediaGroupID, pendingMediaItem{
				Path:  dlPath,
				Label: mediaSpec.Label,
			}, replyContextText+text)
			return
		}
		promptText := composeInboundMediaPrompt(replyContextText+text, []pendingMediaItem{{Path: dlPath, Label: mediaSpec.Label}}, mediaSpec.DefaultPrompt)
		b.dispatchPrompt(ctx, client, chat, promptText, []string{dlPath})
		return
	}

	// Se o usuário respondeu a uma mídia antiga apenas com texto ("edita essa foto", "resume esse PDF")
	if msg.ReplyToMessage != nil {
		if replySpec := extractInboundMedia(msg.ReplyToMessage); replySpec != nil {
			if dlPath, dlErr := client.DownloadFile(ctx, replySpec.FileID, b.backend.AttachmentsDir(), replySpec.PreferredName); dlErr == nil {
				replyFiles = append(replyFiles, dlPath)
				replyItems = append(replyItems, pendingMediaItem{Path: dlPath, Label: replySpec.Label + " (citado)"})
			}
		}
	}

	combinedText := strings.TrimSpace(replyContextText + text)
	if combinedText == "" && len(replyFiles) == 0 {
		return
	}
	if len(replyFiles) > 0 {
		combinedText = composeInboundMediaPrompt(combinedText, replyItems, "Analise a mídia referenciada.")
	}

	b.dispatchPrompt(ctx, client, chat, combinedText, replyFiles)
}

type inboundMediaSpec struct {
	FileID        string
	PreferredName string
	Label         string
	DefaultPrompt string
}

func extractInboundMedia(msg *Message) *inboundMediaSpec {
	if msg == nil {
		return nil
	}
	switch {
	case len(msg.Photo) > 0:
		best := msg.Photo[len(msg.Photo)-1]
		return &inboundMediaSpec{
			FileID:        best.FileID,
			PreferredName: "telegram-photo.jpg",
			Label:         "imagem",
			DefaultPrompt: "Analise a imagem enviada.",
		}
	case msg.Voice != nil:
		label := "áudio de voz"
		if msg.Voice.Duration > 0 {
			label = fmt.Sprintf("áudio de voz (%ds)", msg.Voice.Duration)
		}
		return &inboundMediaSpec{
			FileID:        msg.Voice.FileID,
			PreferredName: fmt.Sprintf("voice-%ds.ogg", msg.Voice.Duration),
			Label:         label,
			DefaultPrompt: "Ouça ou transcreva o áudio de voz enviado e responda ao usuário.",
		}
	case msg.Audio != nil:
		name := strings.TrimSpace(msg.Audio.FileName)
		if name == "" {
			name = "telegram-audio.mp3"
		}
		label := "áudio"
		if msg.Audio.Title != "" || msg.Audio.Performer != "" {
			label = fmt.Sprintf("áudio (%s - %s)", strings.TrimSpace(msg.Audio.Performer), strings.TrimSpace(msg.Audio.Title))
		} else if msg.Audio.Duration > 0 {
			label = fmt.Sprintf("áudio (%ds)", msg.Audio.Duration)
		}
		return &inboundMediaSpec{
			FileID:        msg.Audio.FileID,
			PreferredName: name,
			Label:         label,
			DefaultPrompt: "Analise ou transcreva o áudio enviado.",
		}
	case msg.Video != nil:
		name := strings.TrimSpace(msg.Video.FileName)
		if name == "" {
			name = "telegram-video.mp4"
		}
		label := "vídeo"
		if msg.Video.Duration > 0 {
			label = fmt.Sprintf("vídeo (%ds)", msg.Video.Duration)
		}
		return &inboundMediaSpec{
			FileID:        msg.Video.FileID,
			PreferredName: name,
			Label:         label,
			DefaultPrompt: "Analise o vídeo enviado.",
		}
	case msg.VideoNote != nil:
		label := "vídeo-mensagem"
		if msg.VideoNote.Duration > 0 {
			label = fmt.Sprintf("vídeo-mensagem (%ds)", msg.VideoNote.Duration)
		}
		return &inboundMediaSpec{
			FileID:        msg.VideoNote.FileID,
			PreferredName: fmt.Sprintf("videonote-%ds.mp4", msg.VideoNote.Duration),
			Label:         label,
			DefaultPrompt: "Analise o vídeo-mensagem enviado.",
		}
	case msg.Animation != nil:
		name := strings.TrimSpace(msg.Animation.FileName)
		if name == "" {
			name = "telegram-animation.mp4"
		}
		return &inboundMediaSpec{
			FileID:        msg.Animation.FileID,
			PreferredName: name,
			Label:         "animação/GIF",
			DefaultPrompt: "Analise a animação enviada.",
		}
	case msg.Sticker != nil:
		name := "telegram-sticker.webp"
		if msg.Sticker.IsVideo {
			name = "telegram-sticker.webm"
		} else if msg.Sticker.IsAnimated {
			name = "telegram-sticker.tgs"
		}
		label := "figurinha"
		if msg.Sticker.Emoji != "" {
			label = "figurinha " + msg.Sticker.Emoji
		}
		return &inboundMediaSpec{
			FileID:        msg.Sticker.FileID,
			PreferredName: name,
			Label:         label,
			DefaultPrompt: "Responda considerando a figurinha enviada.",
		}
	case msg.Document != nil:
		name := strings.TrimSpace(msg.Document.FileName)
		if name == "" {
			name = "telegram-document"
		}
		label := "documento"
		if msg.Document.MimeType != "" {
			label = fmt.Sprintf("documento (%s)", msg.Document.MimeType)
		}
		return &inboundMediaSpec{
			FileID:        msg.Document.FileID,
			PreferredName: name,
			Label:         label,
			DefaultPrompt: "Analise o arquivo enviado.",
		}
	default:
		return nil
	}
}

func composeInboundMediaPrompt(text string, items []pendingMediaItem, defaultPrompt string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		trimmed = defaultPrompt
		if trimmed == "" {
			trimmed = "Analise as mídias enviadas."
		}
	}
	if len(items) == 0 {
		return trimmed
	}
	var sb strings.Builder
	sb.WriteString(trimmed)
	sb.WriteString("\n\n[Mídias recebidas via Telegram]")
	for _, it := range items {
		sb.WriteString(fmt.Sprintf("\n- %s: %s", it.Label, it.Path))
	}
	return sb.String()
}

func (b *Bot) enqueueMediaGroup(ctx context.Context, client *Client, chatID int64, groupID string, item pendingMediaItem, caption string) {
	key := fmt.Sprintf("%d:%s", chatID, groupID)
	b.mu.Lock()
	delay := b.mediaGroupWait
	if delay <= 0 {
		delay = defaultMediaGroupWait
	}
	mg, exists := b.mediaGroups[key]
	if !exists {
		mg = &pendingMediaGroup{
			chatID: chatID,
			client: client,
		}
		b.mediaGroups[key] = mg
	}
	if len(mg.items) < 10 {
		mg.items = append(mg.items, item)
	}
	if strings.TrimSpace(caption) != "" {
		mg.captions = append(mg.captions, strings.TrimSpace(caption))
	}
	if mg.timer != nil {
		mg.timer.Stop()
	}
	mg.timer = time.AfterFunc(delay, func() {
		b.flushMediaGroup(ctx, key)
	})
	b.mu.Unlock()
}

func (b *Bot) flushMediaGroup(ctx context.Context, key string) {
	b.mu.Lock()
	mg, ok := b.mediaGroups[key]
	if ok {
		delete(b.mediaGroups, key)
	}
	b.mu.Unlock()
	if !ok || len(mg.items) == 0 || b.store == nil {
		return
	}

	chat, err := b.store.GetTelegramChat(mg.chatID)
	if err != nil || chat == nil {
		return
	}
	files := make([]string, 0, len(mg.items))
	for _, it := range mg.items {
		files = append(files, it.Path)
	}
	combinedCaption := strings.Join(mg.captions, "\n")
	promptText := composeInboundMediaPrompt(combinedCaption, mg.items, "Analise as mídias enviadas.")
	b.dispatchPrompt(ctx, mg.client, chat, promptText, files)
}

func (b *Bot) handlePairCommand(ctx context.Context, client *Client, chatID int64, username, firstName, arg string) {
	if !b.verifyPairingCode(arg) {
		_ = client.SendMessage(ctx, chatID, "❌ Código de pareamento inválido ou expirado. Gere um novo código no Gemini Desktop.", nil)
		return
	}

	b.mu.Lock()
	defCWD := b.defaultCWD
	defMode := b.defaultExecutionMode
	b.mu.Unlock()

	err := b.store.UpsertTelegramChat(&store.TelegramChat{
		ChatID:        chatID,
		Username:      username,
		FirstName:     firstName,
		DefaultCWD:    defCWD,
		ExecutionMode: defMode,
		PairedAt:      time.Now().UnixMilli(),
		LastMessageAt: time.Now().UnixMilli(),
	})
	if err != nil {
		_ = client.SendMessage(ctx, chatID, "⚠️ Erro ao salvar pareamento: "+err.Error(), nil)
		return
	}

	b.emitStatus()
	_ = client.SendMessage(ctx, chatID,
		"✅ *Telegram vinculado com sucesso!*\n\nAgora você pode enviar mensagens diretamente aqui ou usar `/ajuda` para ver os comandos disponíveis.",
		nil)
}

func (b *Bot) verifyPairingCode(candidate string) bool {
	norm := func(s string) string {
		s = strings.ToUpper(strings.TrimSpace(s))
		s = strings.ReplaceAll(s, "-", "")
		s = strings.ReplaceAll(s, " ", "")
		return s
	}
	got := norm(candidate)

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pairingCode == "" || time.Now().After(b.pairingExpires) {
		return false
	}
	expected := norm(b.pairingCode)
	if len(got) == 0 || len(got) != len(expected) {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
		return false
	}
	b.pairingCode = ""
	b.pairingExpires = time.Time{}
	return true
}

func (b *Bot) handleAuthorizedCommand(ctx context.Context, client *Client, chat *store.TelegramChat, cmd, arg string) {
	switch cmd {
	case "start", "ajuda", "help":
		_ = client.SendMessage(ctx, chat.ChatID,
			"**Comandos do Gemini Desktop**\n\n"+
				"• Envie texto, fotos, álbuns, áudios/voz, vídeos ou documentos para conversar com o agente.\n"+
				"• Mídias e arquivos gerados pelo agente também são enviados de volta neste chat (fotos/docs em álbum).\n"+
				"• `/nova [pasta]` — iniciar nova conversa\n"+
				"• `/conversas` — alternar entre conversas recentes\n"+
				"• `/workspaces` — escolher pasta de trabalho\n"+
				"• `/modelo` — escolher modelo de IA\n"+
				"• `/modo [ask|full|total]` — alterar permissões de execução\n"+
				"• `/artefatos` — listar e baixar arquivos da conversa ativa\n"+
				"• `/exportar` — exportar última resposta em PDF\n"+
				"• `/tarefas` — listar e disparar tarefas agendadas\n"+
				"• `/status` — ver estado atual e fila\n"+
				"• `/cancelar` — interromper execução e limpar fila\n"+
				"• `/desvincular` — remover este Telegram", nil)

	case "nova":
		cwd := strings.TrimSpace(arg)
		if cwd != "" {
			resolved, err := b.backend.ResolveValidDir(cwd)
			if err != nil {
				_ = client.SendMessage(ctx, chat.ChatID, "⚠️ Pasta inválida: "+err.Error(), nil)
				return
			}
			_ = b.store.UpdateTelegramChatCWD(chat.ChatID, resolved)
		}
		_ = b.store.UpdateTelegramChatSession(chat.ChatID, "")
		_ = client.SendMessage(ctx, chat.ChatID, "🆕 Próxima mensagem iniciará uma nova conversa.", nil)

	case "conversas":
		convs, err := b.backend.ListRecentConversations(8)
		if err != nil || len(convs) == 0 {
			_ = client.SendMessage(ctx, chat.ChatID, "Nenhuma conversa salva ainda.", nil)
			return
		}
		var rows [][]InlineKeyboardButton
		for _, c := range convs {
			title := strings.TrimSpace(c.Title)
			if title == "" {
				title = "Sem título"
			}
			if runes := []rune(title); len(runes) > 36 {
				title = string(runes[:36]) + "…"
			}
			prefix := ""
			if c.ID == chat.ActiveConversationID {
				prefix = "✅ "
			}
			rows = append(rows, []InlineKeyboardButton{{
				Text:         prefix + title,
				CallbackData: "conv:" + c.ID,
			}})
		}
		_ = client.SendMessage(ctx, chat.ChatID, "💬 *Escolha a conversa ativa:*", &InlineKeyboardMarkup{InlineKeyboard: rows})

	case "workspaces":
		list, err := b.backend.ListWorkspaces()
		if err != nil || len(list) == 0 {
			_ = client.SendMessage(ctx, chat.ChatID, "Nenhum workspace recente encontrado. Use `/nova /caminho/da/pasta`.", nil)
			return
		}
		var rows [][]InlineKeyboardButton
		b.mu.Lock()
		for i, w := range list {
			if i >= 8 {
				break
			}
			key := strconv.Itoa(i)
			b.wsCache[key] = w.CWD
			label := filepath.Base(w.CWD)
			if label == "" || label == "." || label == "/" {
				label = w.CWD
			}
			if w.CWD == chat.DefaultCWD {
				label = "✅ " + label
			}
			rows = append(rows, []InlineKeyboardButton{{
				Text:         label + " (" + truncateMiddle(w.CWD, 28) + ")",
				CallbackData: "ws:" + key,
			}})
		}
		b.mu.Unlock()
		_ = client.SendMessage(ctx, chat.ChatID, "📁 *Selecione a pasta de trabalho:*", &InlineKeyboardMarkup{InlineKeyboard: rows})

	case "modo":
		argMode := strings.ToLower(strings.TrimSpace(arg))
		if argMode != "" {
			if !config.IsValidExecutionMode(argMode) {
				_ = client.SendMessage(ctx, chat.ChatID, "⚠️ Modo inválido. Use: `ask`, `full` ou `total`.", nil)
				return
			}
			_ = b.store.UpdateTelegramChatMode(chat.ChatID, argMode)
			_ = client.SendMessage(ctx, chat.ChatID, fmt.Sprintf("⚙️ Modo alterado para *%s*.", argMode), nil)
			return
		}
		rows := [][]InlineKeyboardButton{
			{
				{Text: modeLabel("ask", chat.ExecutionMode), CallbackData: "mode:ask"},
				{Text: modeLabel("full", chat.ExecutionMode), CallbackData: "mode:full"},
				{Text: modeLabel("total", chat.ExecutionMode), CallbackData: "mode:total"},
			},
		}
		_ = client.SendMessage(ctx, chat.ChatID, "⚙️ *Escolha o modo de execução:*\n• `ask`: pede confirmação\n• `full`: acesso completo com revisão\n• `total`: auto-aprova todas permissões", &InlineKeyboardMarkup{InlineKeyboard: rows})

	case "modelo":
		models := b.backend.ListModels()
		if len(models) == 0 {
			_ = client.SendMessage(ctx, chat.ChatID, "Nenhum modelo disponível no momento (verifique se o agente está ativo).", nil)
			return
		}
		var rows [][]InlineKeyboardButton
		b.mu.Lock()
		for i, m := range models {
			if i >= 12 {
				break
			}
			key := strconv.Itoa(i)
			b.modelCache[key] = m.ID
			label := strings.TrimSpace(m.Label)
			if label == "" {
				label = m.ID
			}
			if m.ID == chat.ModelID {
				label = "✅ " + label
			}
			rows = append(rows, []InlineKeyboardButton{{
				Text:         label,
				CallbackData: "model:" + key,
			}})
		}
		b.mu.Unlock()
		_ = client.SendMessage(ctx, chat.ChatID, "🤖 **Escolha o modelo de IA:**", &InlineKeyboardMarkup{InlineKeyboard: rows})

	case "artefatos":
		if chat.ActiveConversationID == "" {
			_ = client.SendMessage(ctx, chat.ChatID, "Nenhuma conversa ativa selecionada. Use `/conversas` ou envie uma mensagem primeiro.", nil)
			return
		}
		arts, err := b.backend.ListConversationArtifacts(chat.ActiveConversationID, 8)
		if err != nil || len(arts) == 0 {
			_ = client.SendMessage(ctx, chat.ChatID, "📁 Nenhum artefato encontrado na conversa ativa.", nil)
			return
		}
		var rows [][]InlineKeyboardButton
		b.mu.Lock()
		for i, a := range arts {
			key := fmt.Sprintf("%d-%d", chat.ChatID, i)
			b.artCache[key] = a.Path
			rows = append(rows, []InlineKeyboardButton{{
				Text:         fmt.Sprintf("📎 %s (%s)", truncateMiddle(a.Name, 32), formatHumanBytes(a.Size)),
				CallbackData: "art:" + key,
			}})
		}
		b.mu.Unlock()
		_ = client.SendMessage(ctx, chat.ChatID, "📁 **Artefatos recentes da conversa:**\nToque para receber o arquivo aqui:", &InlineKeyboardMarkup{InlineKeyboard: rows})

	case "exportar":
		if chat.ActiveConversationID == "" {
			_ = client.SendMessage(ctx, chat.ChatID, "Nenhuma conversa ativa para exportar.", nil)
			return
		}
		pdfPath, err := b.backend.ExportLatestResponsePDF(chat.ActiveConversationID)
		if err != nil {
			_ = client.SendMessage(ctx, chat.ChatID, "⚠️ "+err.Error(), nil)
			return
		}
		if err := client.SendDocument(ctx, chat.ChatID, pdfPath, "📕 Resposta exportada em PDF"); err != nil {
			_ = client.SendMessage(ctx, chat.ChatID, "⚠️ Falha ao enviar PDF: "+err.Error(), nil)
		}

	case "tarefas":
		tasks, err := b.backend.ListScheduledTasks()
		if err != nil || len(tasks) == 0 {
			_ = client.SendMessage(ctx, chat.ChatID, "⏰ Nenhuma tarefa agendada cadastrada.", nil)
			return
		}
		var sb strings.Builder
		sb.WriteString("⏰ *Tarefas Agendadas:*\n\n")
		var rows [][]InlineKeyboardButton
		for i, t := range tasks {
			state := "⏸️ Pausada"
			if t.Enabled {
				state = "🟢 Ativa"
			}
			sb.WriteString(fmt.Sprintf("%d. *%s* (%s — `%s`)\n", i+1, t.Name, state, t.ScheduleExpr))
			if i < 6 {
				rows = append(rows, []InlineKeyboardButton{{
					Text:         "▶️ Executar: " + truncateMiddle(t.Name, 26),
					CallbackData: "task:" + t.ID,
				}})
			}
		}
		_ = client.SendMessage(ctx, chat.ChatID, sb.String(), &InlineKeyboardMarkup{InlineKeyboard: rows})

	case "status":
		cwd := chat.DefaultCWD
		if cwd == "" {
			b.mu.Lock()
			cwd = b.defaultCWD
			b.mu.Unlock()
		}
		convLabel := chat.ActiveConversationID
		if convLabel == "" {
			convLabel = "(nova ao enviar mensagem)"
		}
		modelLabel := chat.ModelID
		if modelLabel == "" {
			b.mu.Lock()
			modelLabel = b.defaultModel
			b.mu.Unlock()
		}
		if modelLabel == "" {
			modelLabel = "(padrão do provedor)"
		}
		b.mu.Lock()
		qLen := len(b.chatQueues[chat.ChatID])
		busy := b.chatBusy[chat.ChatID]
		b.mu.Unlock()
		queueLine := "livre"
		if busy {
			queueLine = fmt.Sprintf("em execução (fila: %d)", qLen)
		}
		_ = client.SendMessage(ctx, chat.ChatID,
			fmt.Sprintf("📊 **Status do Gemini Desktop**\n\n• %s\n• **Conversa ativa:** `%s`\n• **Workspace:** `%s`\n• **Modelo:** `%s`\n• **Modo:** `%s`\n• **Estado:** %s",
				b.backend.GetSystemSummary(), convLabel, cwd, modelLabel, chat.ExecutionMode, queueLine), nil)

	case "cancelar":
		b.mu.Lock()
		cleared := len(b.chatQueues[chat.ChatID])
		delete(b.chatQueues, chat.ChatID)
		b.mu.Unlock()
		if chat.ActiveConversationID == "" {
			if cleared > 0 {
				_ = client.SendMessage(ctx, chat.ChatID, fmt.Sprintf("🗑️ Fila limpa (%d mensagens removidas).", cleared), nil)
			} else {
				_ = client.SendMessage(ctx, chat.ChatID, "Nenhuma conversa ativa para cancelar.", nil)
			}
			return
		}
		if err := b.backend.CancelConversationTurn(chat.ActiveConversationID); err != nil {
			if cleared > 0 {
				_ = client.SendMessage(ctx, chat.ChatID, fmt.Sprintf("🗑️ Fila limpa (%d mensagens). (%v)", cleared, err), nil)
				return
			}
			_ = client.SendMessage(ctx, chat.ChatID, "⚠️ "+err.Error(), nil)
			return
		}
		if cleared > 0 {
			_ = client.SendMessage(ctx, chat.ChatID, fmt.Sprintf("🛑 Cancelamento solicitado e fila limpa (%d removidas).", cleared), nil)
		} else {
			_ = client.SendMessage(ctx, chat.ChatID, "🛑 Cancelamento solicitado.", nil)
		}

	case "desvincular":
		_ = b.store.DeleteTelegramChat(chat.ChatID)
		b.emitStatus()
		_ = client.SendMessage(ctx, chat.ChatID, "👋 Telegram desvinculado deste Gemini Desktop.", nil)

	default:
		_ = client.SendMessage(ctx, chat.ChatID, "Comando desconhecido. Envie `/ajuda` para ver a lista.", nil)
	}
}

func (b *Bot) handleCallbackQuery(ctx context.Context, client *Client, cb *CallbackQuery) {
	if cb.Message == nil {
		return
	}
	chatID := cb.Message.Chat.ID
	chat, err := b.store.GetTelegramChat(chatID)
	if err != nil || chat == nil {
		_ = client.AnswerCallbackQuery(ctx, cb.ID, "Não autorizado.")
		return
	}

	parts := strings.SplitN(cb.Data, ":", 2)
	if len(parts) != 2 {
		_ = client.AnswerCallbackQuery(ctx, cb.ID, "Ação inválida.")
		return
	}
	kind, val := parts[0], parts[1]

	switch kind {
	case "perm":
		permParts := strings.SplitN(val, ":", 2)
		if len(permParts) != 2 {
			_ = client.AnswerCallbackQuery(ctx, cb.ID, "Permissão inválida.")
			return
		}
		callID, decision := permParts[0], permParts[1]
		b.mu.Lock()
		ownerChat, exists := b.perms[callID]
		if exists && ownerChat == chatID {
			delete(b.perms, callID)
		}
		b.mu.Unlock()

		if !exists || ownerChat != chatID {
			_ = client.AnswerCallbackQuery(ctx, cb.ID, "Solicitação expirada.")
			return
		}
		allow := decision == "allow"
		if err := b.backend.RespondPermission(callID, allow); err != nil {
			_ = client.AnswerCallbackQuery(ctx, cb.ID, "Erro: "+err.Error())
			return
		}
		label := "❌ Permissão negada."
		if allow {
			label = "✅ Permissão concedida."
		}
		_ = client.AnswerCallbackQuery(ctx, cb.ID, label)
		_ = client.EditMessageText(ctx, chatID, cb.Message.MessageID, label)

	case "conv":
		_ = b.store.UpdateTelegramChatSession(chatID, val)
		_ = client.AnswerCallbackQuery(ctx, cb.ID, "Conversa selecionada!")
		_ = client.EditMessageText(ctx, chatID, cb.Message.MessageID, "✅ Conversa ativa alterada.")

	case "ws":
		b.mu.Lock()
		cwd := b.wsCache[val]
		b.mu.Unlock()
		if cwd == "" {
			_ = client.AnswerCallbackQuery(ctx, cb.ID, "Lista expirada. Envie /workspaces novamente.")
			return
		}
		_ = b.store.UpdateTelegramChatCWD(chatID, cwd)
		_ = b.store.UpdateTelegramChatSession(chatID, "")
		_ = client.AnswerCallbackQuery(ctx, cb.ID, "Workspace atualizado!")
		_ = client.EditMessageText(ctx, chatID, cb.Message.MessageID, "📁 Workspace definido: "+cwd+"\n(Próxima mensagem abrirá nova conversa nele.)")

	case "mode":
		if !config.IsValidExecutionMode(val) {
			_ = client.AnswerCallbackQuery(ctx, cb.ID, "Modo inválido.")
			return
		}
		_ = b.store.UpdateTelegramChatMode(chatID, val)
		_ = client.AnswerCallbackQuery(ctx, cb.ID, "Modo atualizado!")
		_ = client.EditMessageText(ctx, chatID, cb.Message.MessageID, "⚙️ Modo atualizado para: "+val)

	case "task":
		if err := b.backend.TriggerScheduledTask(val); err != nil {
			_ = client.AnswerCallbackQuery(ctx, cb.ID, err.Error())
			return
		}
		_ = client.AnswerCallbackQuery(ctx, cb.ID, "Tarefa iniciada!")
		_ = client.SendMessage(ctx, chatID, "🚀 Tarefa iniciada em segundo plano. Você será avisado quando concluir (se notificações no Telegram estiverem ativas na tarefa).", nil)

	case "bperm":
		permParts := strings.SplitN(val, ":", 2)
		if len(permParts) != 2 {
			_ = client.AnswerCallbackQuery(ctx, cb.ID, "Aprovação inválida.")
			return
		}
		approvalID, decision := permParts[0], permParts[1]
		b.mu.Lock()
		owners := b.browserPerms[approvalID]
		authorized := false
		for _, cid := range owners {
			if cid == chatID {
				authorized = true
				break
			}
		}
		if authorized {
			delete(b.browserPerms, approvalID)
		}
		b.mu.Unlock()
		if !authorized {
			_ = client.AnswerCallbackQuery(ctx, cb.ID, "Solicitação expirada ou já respondida.")
			return
		}
		allow := decision == "allow"
		if err := b.backend.ResolveBrowserApproval(approvalID, allow); err != nil {
			_ = client.AnswerCallbackQuery(ctx, cb.ID, "Erro: "+err.Error())
			return
		}
		label := "❌ Navegador: ação negada."
		if allow {
			label = "✅ Navegador: ação permitida."
		}
		_ = client.AnswerCallbackQuery(ctx, cb.ID, label)
		_ = client.EditMessageText(ctx, chatID, cb.Message.MessageID, label)

	case "model":
		b.mu.Lock()
		modelID := b.modelCache[val]
		b.mu.Unlock()
		if modelID == "" {
			_ = client.AnswerCallbackQuery(ctx, cb.ID, "Lista expirada. Envie /modelo novamente.")
			return
		}
		_ = b.store.UpdateTelegramChatModel(chatID, modelID)
		if chat.ActiveConversationID != "" {
			_ = b.backend.SetConversationModel(chat.ActiveConversationID, modelID)
		}
		_ = client.AnswerCallbackQuery(ctx, cb.ID, "Modelo atualizado!")
		_ = client.EditMessageText(ctx, chatID, cb.Message.MessageID, fmt.Sprintf("🤖 Modelo atualizado para: `%s`", modelID))

	case "art":
		b.mu.Lock()
		artPath := b.artCache[val]
		b.mu.Unlock()
		if artPath == "" {
			_ = client.AnswerCallbackQuery(ctx, cb.ID, "Lista expirada. Envie /artefatos novamente.")
			return
		}
		_ = client.AnswerCallbackQuery(ctx, cb.ID, "Enviando arquivo...")
		sendCtx, cancelSend := context.WithTimeout(ctx, 2*time.Minute)
		defer cancelSend()
		if _, err := client.SendMedia(sendCtx, chatID, artPath, "📎 "+filepath.Base(artPath), MediaAuto, false); err != nil {
			_ = client.SendMessage(ctx, chatID, "⚠️ Falha ao enviar arquivo: "+err.Error(), nil)
		}

	case "qclear":
		b.mu.Lock()
		n := len(b.chatQueues[chatID])
		delete(b.chatQueues, chatID)
		b.mu.Unlock()
		_ = client.AnswerCallbackQuery(ctx, cb.ID, "Fila limpa!")
		_ = client.EditMessageText(ctx, chatID, cb.Message.MessageID, fmt.Sprintf("🗑️ Fila limpa (%d itens removidos).", n))
	}
}

func (b *Bot) dispatchPrompt(ctx context.Context, client *Client, chat *store.TelegramChat, text string, files []string) {
	chatID := chat.ChatID

	b.mu.Lock()
	if b.chatBusy[chatID] {
		q := b.chatQueues[chatID]
		if len(q) >= maxQueuedPrompts {
			b.mu.Unlock()
			_ = client.SendMessage(ctx, chatID, fmt.Sprintf("⚠️ Fila cheia (%d mensagens aguardando). Aguarde ou envie `/cancelar`.", maxQueuedPrompts), nil)
			return
		}
		q = append(q, queuedPrompt{Text: text, Files: files})
		b.chatQueues[chatID] = q
		pos := len(q)
		b.mu.Unlock()
		markup := &InlineKeyboardMarkup{
			InlineKeyboard: [][]InlineKeyboardButton{{
				{Text: "🗑️ Limpar fila", CallbackData: "qclear:all"},
			}},
		}
		_ = client.SendMessage(ctx, chatID, fmt.Sprintf("📥 **Adicionado à fila** (posição %d). Executarei assim que o turno atual terminar.", pos), markup)
		return
	}
	b.chatBusy[chatID] = true
	b.activeTurnChat[chatID] = chat.ActiveConversationID
	b.mu.Unlock()

	b.wg.Add(1)
	go func(initialPrompt queuedPrompt) {
		defer b.wg.Done()
		defer func() {
			b.mu.Lock()
			delete(b.chatBusy, chatID)
			delete(b.activeTurnChat, chatID)
			b.mu.Unlock()
		}()

		nextItem := &initialPrompt
		for nextItem != nil && ctx.Err() == nil {
			latestChat, err := b.store.GetTelegramChat(chatID)
			if err != nil || latestChat == nil {
				latestChat = chat
			}
			b.mu.Lock()
			b.activeTurnChat[chatID] = latestChat.ActiveConversationID
			b.mu.Unlock()

			b.executeSingleTurn(ctx, client, latestChat, nextItem.Text, nextItem.Files)

			b.mu.Lock()
			q := b.chatQueues[chatID]
			if len(q) > 0 && ctx.Err() == nil {
				popped := q[0]
				if len(q) == 1 {
					delete(b.chatQueues, chatID)
				} else {
					b.chatQueues[chatID] = q[1:]
				}
				nextItem = &popped
			} else {
				nextItem = nil
			}
			b.mu.Unlock()
		}
	}(queuedPrompt{Text: text, Files: files})
}

func (b *Bot) executeSingleTurn(ctx context.Context, client *Client, chat *store.TelegramChat, text string, files []string) {
	chatID := chat.ChatID

	b.mu.Lock()
	fallbackCWD := b.defaultCWD
	fallbackMode := b.defaultExecutionMode
	b.mu.Unlock()

	cwd := chat.DefaultCWD
	if cwd == "" {
		cwd = fallbackCWD
	}
	execMode := chat.ExecutionMode
	if !config.IsValidExecutionMode(execMode) {
		execMode = fallbackMode
	}
	// Modelo: override do chat (/modelo) > padrão do bot > padrão do motor
	// ativo (resolvido no backend quando o valor chega vazio).
	modelID := strings.TrimSpace(chat.ModelID)
	if modelID == "" {
		b.mu.Lock()
		modelID = b.defaultModel
		b.mu.Unlock()
	}

	// Mantém indicador "digitando..." enquanto o turno processa.
	typingCtx, stopTyping := context.WithCancel(ctx)
	defer stopTyping()
	go func() {
		_ = client.SendChatAction(typingCtx, chatID, "typing")
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-typingCtx.Done():
				return
			case <-ticker.C:
				_ = client.SendChatAction(typingCtx, chatID, "typing")
			}
		}
	}()

	// Mensagem de progresso ao vivo editada com throttling (a cada 3.5s)
	statusMsgID, _ := client.SendMessageReturningID(ctx, chatID, "⏳ **Processando…**", nil)
	var progMu sync.Mutex
	var lastEdit time.Time
	var lastStatusText string

	updateProgress := func(toolTitle, previewText string) {
		if statusMsgID == 0 {
			return
		}
		progMu.Lock()
		if !lastEdit.IsZero() && time.Since(lastEdit) < progressEditInterval {
			progMu.Unlock()
			return
		}
		var sb strings.Builder
		sb.WriteString("⏳ **Processando…**")
		if toolTitle != "" {
			sb.WriteString(fmt.Sprintf("\n🔧 `%s`", truncateMiddle(toolTitle, 60)))
		}
		trimmed := strings.TrimSpace(previewText)
		if trimmed != "" {
			if runes := []rune(trimmed); len(runes) > 300 {
				trimmed = "…" + string(runes[len(runes)-300:])
			}
			sb.WriteString("\n\n")
			sb.WriteString(trimmed)
		}
		msgTxt := sb.String()
		if msgTxt == lastStatusText {
			progMu.Unlock()
			return
		}
		lastEdit = time.Now()
		lastStatusText = msgTxt
		progMu.Unlock()

		editCtx, cancelEdit := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelEdit()
		_ = client.EditMessageText(editCtx, chatID, statusMsgID, msgTxt)
	}

	turnCtx, cancelTurn := context.WithTimeout(ctx, 15*time.Minute)
	defer cancelTurn()

	res, err := b.backend.ExecuteBotPrompt(turnCtx, BotPromptRequest{
		ConversationID: chat.ActiveConversationID,
		CWD:            cwd,
		ModelID:        modelID,
		ExecutionMode:  execMode,
		Folder:         "Telegram",
		Text:           text,
		Files:          files,
		OnProgress:     updateProgress,
		OnPermission: func(pr acp.PermissionRequest) {
			b.mu.Lock()
			b.perms[pr.CallID] = chatID
			b.mu.Unlock()

			title := pr.ToolCall.Title
			if title == "" {
				title = pr.ToolCall.Name
			}
			if title == "" {
				title = "Ação do agente"
			}
			markup := &InlineKeyboardMarkup{
				InlineKeyboard: [][]InlineKeyboardButton{
					{
						{Text: "✅ Permitir", CallbackData: "perm:" + pr.CallID + ":allow"},
						{Text: "❌ Negar", CallbackData: "perm:" + pr.CallID + ":deny"},
					},
				},
			}
			_ = client.SendMessage(context.Background(), chatID, fmt.Sprintf("🔐 **Permissão solicitada:**\n`%s`", title), markup)
		},
	})
	stopTyping()

	if res.ConversationID != "" && res.ConversationID != chat.ActiveConversationID {
		_ = b.store.UpdateTelegramChatSession(chatID, res.ConversationID)
	}

	if err != nil {
		if errors.Is(err, context.Canceled) {
			if statusMsgID != 0 {
				_ = client.EditMessageText(context.Background(), chatID, statusMsgID, "🛑 Execução cancelada.")
			}
			return
		}
		errMsg := "⚠️ " + err.Error()
		if statusMsgID != 0 {
			if editErr := client.EditMessageText(context.Background(), chatID, statusMsgID, errMsg); editErr == nil {
				return
			}
		}
		_ = client.SendMessage(context.Background(), chatID, errMsg, nil)
		return
	}

	reply := strings.TrimSpace(res.Text)
	hasMedia := len(res.Screenshots) > 0 || len(res.MediaFiles) > 0
	if reply != "" || !hasMedia {
		if reply == "" {
			reply = "✅ Concluído."
		}
		chunks := splitMessage(reply, 4000)
		if statusMsgID != 0 {
			if editErr := client.EditMessageText(context.Background(), chatID, statusMsgID, chunks[0]); editErr == nil {
				for _, extra := range chunks[1:] {
					_ = client.SendMessage(context.Background(), chatID, extra, nil)
				}
			} else {
				_ = client.SendMessage(context.Background(), chatID, reply, nil)
			}
		} else {
			_ = client.SendMessage(context.Background(), chatID, reply, nil)
		}
	} else if statusMsgID != 0 {
		_ = client.EditMessageText(context.Background(), chatID, statusMsgID, "✅ Mídias enviadas abaixo:")
	}

	seen := make(map[string]bool)
	var batch []MediaGroupItem
	addItem := func(path, caption string) {
		clean := filepath.Clean(path)
		if clean == "" || seen[clean] {
			return
		}
		seen[clean] = true
		batch = append(batch, MediaGroupItem{
			Type:     MediaAuto,
			FilePath: clean,
			Caption:  caption,
		})
	}
	for _, shot := range res.Screenshots {
		addItem(shot, "📸 Captura do navegador")
	}
	for _, mf := range res.MediaFiles {
		addItem(mf, "📎 "+filepath.Base(mf))
	}

	if len(batch) > 0 {
		sendCtx, cancelSend := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancelSend()
		if err := client.SendMediaBatch(sendCtx, chatID, batch); err != nil {
			log.Printf("[telegram] falha ao enviar mídias do turno: %v", err)
			_ = client.SendMessage(context.Background(), chatID, "⚠️ Falha ao enviar algumas mídias: "+err.Error(), nil)
		}
	}
}

func formatHumanBytes(n int64) string {
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.0f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func parseCommand(text string) (cmd, arg string, ok bool) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return "", "", false
	}
	parts := strings.SplitN(text[1:], " ", 2)
	rawCmd := strings.ToLower(strings.TrimSpace(parts[0]))
	if at := strings.IndexByte(rawCmd, '@'); at >= 0 {
		rawCmd = rawCmd[:at]
	}
	if rawCmd == "" {
		return "", "", false
	}
	if len(parts) == 2 {
		arg = strings.TrimSpace(parts[1])
	}
	return rawCmd, arg, true
}

func maskToken(token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return ""
	}
	if len(token) <= 10 {
		return "****"
	}
	return token[:6] + "..." + token[len(token)-4:]
}

func modeLabel(mode, current string) string {
	if mode == current {
		return "✅ " + mode
	}
	return mode
}

func truncateMiddle(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max || max < 8 {
		return s
	}
	half := (max - 1) / 2
	return string(runes[:half]) + "…" + string(runes[len(runes)-half:])
}
