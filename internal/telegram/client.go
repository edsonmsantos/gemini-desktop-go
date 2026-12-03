package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	defaultAPIBase     = "https://api.telegram.org"
	maxDownloadSize    = 20 * 1024 * 1024
	maxPhotoUploadSize = 10 * 1024 * 1024
	maxUploadSize      = 50 * 1024 * 1024
	maxCaptionRunes    = 1024
)

// MediaKind define o tipo de envio de mídia na API do Telegram.
type MediaKind string

const (
	MediaAuto      MediaKind = "auto"
	MediaPhoto     MediaKind = "photo"
	MediaDocument  MediaKind = "document"
	MediaAudio     MediaKind = "audio"
	MediaVoice     MediaKind = "voice"
	MediaVideo     MediaKind = "video"
	MediaAnimation MediaKind = "animation"
)

// Client encapsula chamadas HTTP para a Telegram Bot API.
type Client struct {
	token      string
	baseURL    string
	http       *http.Client
	uploadHTTP *http.Client
}

// NewClient cria um cliente da Telegram Bot API.
func NewClient(token, baseURL string) *Client {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = defaultAPIBase
	}
	return &Client{
		token:      strings.TrimSpace(token),
		baseURL:    base,
		http:       &http.Client{Timeout: 35 * time.Second},
		uploadHTTP: &http.Client{Timeout: 3 * time.Minute},
	}
}

type apiResponse[T any] struct {
	OK          bool   `json:"ok"`
	Result      T      `json:"result"`
	Description string `json:"description"`
	ErrorCode   int    `json:"error_code"`
}

// User representa um usuário ou o próprio bot no Telegram.
type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
}

// Chat representa uma conversa no Telegram.
type Chat struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
}

// PhotoSize representa uma variante de foto enviada ao bot.
type PhotoSize struct {
	FileID   string `json:"file_id"`
	FileSize int    `json:"file_size"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
}

// Document representa um arquivo enviado ao bot.
type Document struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
	FileSize int    `json:"file_size"`
}

// Audio representa um arquivo de áudio enviado ao bot.
type Audio struct {
	FileID    string `json:"file_id"`
	Duration  int    `json:"duration"`
	Performer string `json:"performer"`
	Title     string `json:"title"`
	FileName  string `json:"file_name"`
	MimeType  string `json:"mime_type"`
	FileSize  int    `json:"file_size"`
}

// Voice representa uma mensagem de voz gravada no Telegram.
type Voice struct {
	FileID   string `json:"file_id"`
	Duration int    `json:"duration"`
	MimeType string `json:"mime_type"`
	FileSize int    `json:"file_size"`
}

// Video representa um vídeo enviado ao bot.
type Video struct {
	FileID   string `json:"file_id"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Duration int    `json:"duration"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
	FileSize int    `json:"file_size"`
}

// VideoNote representa uma mensagem de vídeo circular.
type VideoNote struct {
	FileID   string `json:"file_id"`
	Length   int    `json:"length"`
	Duration int    `json:"duration"`
	FileSize int    `json:"file_size"`
}

// Animation representa um GIF ou animação MP4.
type Animation struct {
	FileID   string `json:"file_id"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Duration int    `json:"duration"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
	FileSize int    `json:"file_size"`
}

// Sticker representa uma figurinha enviada ao bot.
type Sticker struct {
	FileID     string `json:"file_id"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	IsAnimated bool   `json:"is_animated"`
	IsVideo    bool   `json:"is_video"`
	Emoji      string `json:"emoji"`
	FileSize   int    `json:"file_size"`
}

// Message representa uma mensagem recebida via getUpdates ou retornada em sendMessage.
type Message struct {
	MessageID      int64       `json:"message_id"`
	From           *User       `json:"from"`
	Chat           Chat        `json:"chat"`
	MediaGroupID   string      `json:"media_group_id"`
	ReplyToMessage *Message    `json:"reply_to_message"`
	Text           string      `json:"text"`
	Caption        string      `json:"caption"`
	Photo          []PhotoSize `json:"photo"`
	Document       *Document   `json:"document"`
	Audio          *Audio      `json:"audio"`
	Voice          *Voice      `json:"voice"`
	Video          *Video      `json:"video"`
	VideoNote      *VideoNote  `json:"video_note"`
	Animation      *Animation  `json:"animation"`
	Sticker        *Sticker    `json:"sticker"`
}

// BotCommand descreve um comando exibido no menu "/" oficial do Telegram.
type BotCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

// MediaGroupItem representa um item para envio em lote (álbum) via sendMediaGroup.
type MediaGroupItem struct {
	Type     MediaKind
	FilePath string
	Caption  string
}

// CallbackQuery representa um clique em botão inline.
type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message"`
	Data    string   `json:"data"`
}

// Update representa um evento retornado por getUpdates.
type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message"`
	CallbackQuery *CallbackQuery `json:"callback_query"`
}

// InlineKeyboardButton define um botão em mensagem inline do Telegram.
type InlineKeyboardButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data,omitempty"`
}

// InlineKeyboardMarkup agrupa linhas de botões inline.
type InlineKeyboardMarkup struct {
	InlineKeyboard [][]InlineKeyboardButton `json:"inline_keyboard"`
}

type fileInfo struct {
	FileID   string `json:"file_id"`
	FilePath string `json:"file_path"`
	FileSize int64  `json:"file_size"`
}

func (c *Client) apiURL(method string) string {
	return fmt.Sprintf("%s/bot%s/%s", c.baseURL, c.token, method)
}

func doJSON[T any](ctx context.Context, c *Client, method string, body any) (T, error) {
	var zero T
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return zero, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiURL(method), reader)
	if err != nil {
		return zero, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return zero, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return zero, err
	}

	var parsed apiResponse[T]
	if err := json.Unmarshal(data, &parsed); err != nil {
		return zero, fmt.Errorf("resposta inválida da API do Telegram (%d): %w", resp.StatusCode, err)
	}
	if !parsed.OK {
		return zero, fmt.Errorf("telegram %s (%d): %s", method, parsed.ErrorCode, parsed.Description)
	}
	return parsed.Result, nil
}

// GetMe valida o token e retorna identidade do bot.
func (c *Client) GetMe(ctx context.Context) (User, error) {
	return doJSON[User](ctx, c, "getMe", nil)
}

// SetMyCommands registra o menu oficial de comandos "/" do bot no Telegram.
func (c *Client) SetMyCommands(ctx context.Context, commands []BotCommand) error {
	_, err := doJSON[bool](ctx, c, "setMyCommands", map[string]any{
		"commands": commands,
	})
	return err
}

// GetUpdates busca atualizações usando long polling.
func (c *Client) GetUpdates(ctx context.Context, offset int64, timeoutSec int) ([]Update, error) {
	payload := map[string]any{
		"offset":          offset,
		"timeout":         timeoutSec,
		"allowed_updates": []string{"message", "callback_query"},
	}
	return doJSON[[]Update](ctx, c, "getUpdates", payload)
}

// SendChatAction envia indicador de ação (ex.: "typing").
func (c *Client) SendChatAction(ctx context.Context, chatID int64, action string) error {
	_, err := doJSON[bool](ctx, c, "sendChatAction", map[string]any{
		"chat_id": chatID,
		"action":  action,
	})
	return err
}

// SendMessage envia texto (dividindo em blocos <= 4000 caracteres e formatando HTML seguro com fallback texto puro).
func (c *Client) SendMessage(ctx context.Context, chatID int64, text string, markup *InlineKeyboardMarkup) error {
	_, err := c.SendMessageReturningID(ctx, chatID, text, markup)
	return err
}

// SendMessageReturningID envia texto ao Telegram e retorna o message_id da última mensagem enviada.
func (c *Client) SendMessageReturningID(ctx context.Context, chatID int64, text string, markup *InlineKeyboardMarkup) (int64, error) {
	text = NormalizeEscapedNewlines(text)
	chunks := splitMessage(text, 4000)
	var lastID int64
	for i, chunk := range chunks {
		formatted := markdownToTelegramHTML(chunk)
		payload := map[string]any{
			"chat_id":    chatID,
			"text":       formatted,
			"parse_mode": "HTML",
		}
		if i == len(chunks)-1 && markup != nil {
			payload["reply_markup"] = markup
		}
		msg, err := doJSON[Message](ctx, c, "sendMessage", payload)
		if err != nil {
			// Fallback seguro para texto puro se algum trecho HTML for rejeitado
			payload["text"] = chunk
			delete(payload, "parse_mode")
			msg, err = doJSON[Message](ctx, c, "sendMessage", payload)
			if err != nil {
				return lastID, err
			}
		}
		lastID = msg.MessageID
	}
	return lastID, nil
}

// EditMessageText atualiza uma mensagem existente do bot usando HTML seguro (ignora "message is not modified").
func (c *Client) EditMessageText(ctx context.Context, chatID, messageID int64, text string) error {
	text = NormalizeEscapedNewlines(text)
	chunks := splitMessage(text, 4000)
	chunk := chunks[0]
	payload := map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
		"text":       markdownToTelegramHTML(chunk),
		"parse_mode": "HTML",
	}
	_, err := doJSON[any](ctx, c, "editMessageText", payload)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "message is not modified") {
			return nil
		}
		payload["text"] = chunk
		delete(payload, "parse_mode")
		_, errPlain := doJSON[any](ctx, c, "editMessageText", payload)
		if errPlain != nil && strings.Contains(strings.ToLower(errPlain.Error()), "message is not modified") {
			return nil
		}
		return errPlain
	}
	return nil
}

var (
	reFencedCode = regexp.MustCompile("(?s)```([a-zA-Z0-9_+-]*)\n?(.*?)```")
	reInlineCode = regexp.MustCompile("`([^`\n]+)`")
	reHeading    = regexp.MustCompile(`(?m)^#{1,6}\s+(.+)$`)
	reQuote      = regexp.MustCompile(`(?m)^&gt;\s?(.*)$`)
	reMdLink     = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^)\s]+)\)`)
	reBoldDouble = regexp.MustCompile(`\*\*([^\n*](?:.*?[^\n*])?)\*\*`)
	reBoldUnder  = regexp.MustCompile(`__([^\n_](?:.*?[^\n_])?)__`)
	reStrike     = regexp.MustCompile(`~~([^\n~](?:.*?[^\n~])?)~~`)
	reSingleStar = regexp.MustCompile(`(^|[^\w*\\])\*([^\s*\n](?:[^\n*]*?[^\s*\n])?)\*([^\w*]|$)`)
)

// markdownToTelegramHTML converte Markdown comum (inclusive **negrito**, `código`,
// blocos ```, títulos, links http/https) em HTML compatível com a Telegram Bot API.
func markdownToTelegramHTML(md string) string {
	if md == "" {
		return ""
	}

	var codeBlocks []string
	out := reFencedCode.ReplaceAllStringFunc(md, func(match string) string {
		m := reFencedCode.FindStringSubmatch(match)
		lang := strings.TrimSpace(m[1])
		body := strings.TrimRight(m[2], "\n")
		escaped := html.EscapeString(body)
		var htmlBlock string
		if lang != "" {
			htmlBlock = fmt.Sprintf("<pre><code class=\"language-%s\">%s</code></pre>", html.EscapeString(lang), escaped)
		} else {
			htmlBlock = fmt.Sprintf("<pre>%s</pre>", escaped)
		}
		token := fmt.Sprintf("\x00TG_CB_%d\x00", len(codeBlocks))
		codeBlocks = append(codeBlocks, htmlBlock)
		return token
	})

	var inlineCodes []string
	out = reInlineCode.ReplaceAllStringFunc(out, func(match string) string {
		m := reInlineCode.FindStringSubmatch(match)
		token := fmt.Sprintf("\x00TG_IC_%d\x00", len(inlineCodes))
		inlineCodes = append(inlineCodes, "<code>"+html.EscapeString(m[1])+"</code>")
		return token
	})

	var linkTags []string
	out = reMdLink.ReplaceAllStringFunc(out, func(match string) string {
		m := reMdLink.FindStringSubmatch(match)
		token := fmt.Sprintf("\x00TG_LK_%d\x00", len(linkTags))
		linkTags = append(linkTags, fmt.Sprintf("<a href=\"%s\">%s</a>", html.EscapeString(m[2]), html.EscapeString(m[1])))
		return token
	})

	out = html.EscapeString(out)
	out = reHeading.ReplaceAllString(out, "<b>$1</b>")
	out = reQuote.ReplaceAllString(out, "<blockquote>$1</blockquote>")
	out = reBoldDouble.ReplaceAllString(out, "<b>$1</b>")
	out = reBoldUnder.ReplaceAllString(out, "<b>$1</b>")
	out = reStrike.ReplaceAllString(out, "<s>$1</s>")
	out = reSingleStar.ReplaceAllString(out, "$1<b>$2</b>$3")

	for i, lk := range linkTags {
		out = strings.ReplaceAll(out, fmt.Sprintf("\x00TG_LK_%d\x00", i), lk)
	}
	for i, ic := range inlineCodes {
		out = strings.ReplaceAll(out, fmt.Sprintf("\x00TG_IC_%d\x00", i), ic)
	}
	for i, cb := range codeBlocks {
		out = strings.ReplaceAll(out, fmt.Sprintf("\x00TG_CB_%d\x00", i), cb)
	}
	return out
}

// NormalizeEscapedNewlines converte sequências literais `\n` / `\r\n` em quebras de linha reais
// quando o texto (ex.: vindo de chamadas JSON/MCP com escape duplo) não possui quebras reais
// ou traz `\n\n` explícitos fora de blocos/trechos de código (`...` / ```...```).
func NormalizeEscapedNewlines(text string) string {
	if !strings.Contains(text, `\n`) {
		return text
	}

	var codeBlocks []string
	out := reFencedCode.ReplaceAllStringFunc(text, func(match string) string {
		tok := fmt.Sprintf("\x00NEN_CB_%d\x00", len(codeBlocks))
		codeBlocks = append(codeBlocks, match)
		return tok
	})
	var inlineCodes []string
	out = reInlineCode.ReplaceAllStringFunc(out, func(match string) string {
		tok := fmt.Sprintf("\x00NEN_IC_%d\x00", len(inlineCodes))
		inlineCodes = append(inlineCodes, match)
		return tok
	})

	// Só converte se o texto fora de código não tiver quebras reais (caso clássico de MCP/JSON double-escape)
	// ou se contiver `\n\n` explícitos, evitando quebrar caminhos Windows como C:\notes.
	hasRealNewline := strings.Contains(out, "\n")
	hasDoubleEscapedBlank := strings.Contains(out, `\n\n`)
	if (!hasRealNewline || hasDoubleEscapedBlank) && !strings.Contains(out, `:\`) {
		out = strings.ReplaceAll(out, `\r\n`, "\n")
		out = strings.ReplaceAll(out, `\n`, "\n")
	}

	for i, ic := range inlineCodes {
		out = strings.ReplaceAll(out, fmt.Sprintf("\x00NEN_IC_%d\x00", i), ic)
	}
	for i, cb := range codeBlocks {
		out = strings.ReplaceAll(out, fmt.Sprintf("\x00NEN_CB_%d\x00", i), cb)
	}
	return out
}

// AnswerCallbackQuery confirma o recebimento de um clique em botão inline.
func (c *Client) AnswerCallbackQuery(ctx context.Context, callbackID, text string) error {
	_, err := doJSON[bool](ctx, c, "answerCallbackQuery", map[string]any{
		"callback_query_id": callbackID,
		"text":              text,
	})
	return err
}

// SendPhoto envia uma imagem local (ex.: screenshot) para o chat.
func (c *Client) SendPhoto(ctx context.Context, chatID int64, filePath, caption string) error {
	return c.sendMultipartMedia(ctx, "sendPhoto", "photo", chatID, filePath, caption, nil)
}

// SendDocument envia qualquer arquivo como documento (até 50 MB, sem compressão).
func (c *Client) SendDocument(ctx context.Context, chatID int64, filePath, caption string) error {
	return c.sendMultipartMedia(ctx, "sendDocument", "document", chatID, filePath, caption, nil)
}

// SendAudio envia um arquivo de áudio reproduzível (MP3/M4A/WAV/FLAC).
func (c *Client) SendAudio(ctx context.Context, chatID int64, filePath, caption string) error {
	return c.sendMultipartMedia(ctx, "sendAudio", "audio", chatID, filePath, caption, nil)
}

// SendVoice envia uma nota de voz reproduzível (OGG/OPUS).
func (c *Client) SendVoice(ctx context.Context, chatID int64, filePath, caption string) error {
	return c.sendMultipartMedia(ctx, "sendVoice", "voice", chatID, filePath, caption, nil)
}

// SendVideo envia um vídeo com suporte a streaming.
func (c *Client) SendVideo(ctx context.Context, chatID int64, filePath, caption string) error {
	return c.sendMultipartMedia(ctx, "sendVideo", "video", chatID, filePath, caption, map[string]string{
		"supports_streaming": "true",
	})
}

// SendAnimation envia um GIF ou animação MP4.
func (c *Client) SendAnimation(ctx context.Context, chatID int64, filePath, caption string) error {
	return c.sendMultipartMedia(ctx, "sendAnimation", "animation", chatID, filePath, caption, nil)
}

// ResolveMediaKind determina o método ideal do Telegram para um arquivo local.
func ResolveMediaKind(filePath string, size int64, preferred MediaKind, asDocument bool) MediaKind {
	if asDocument {
		return MediaDocument
	}
	switch strings.ToLower(strings.TrimSpace(string(preferred))) {
	case string(MediaPhoto):
		if size > maxPhotoUploadSize {
			return MediaDocument
		}
		return MediaPhoto
	case string(MediaDocument):
		return MediaDocument
	case string(MediaAudio):
		return MediaAudio
	case string(MediaVoice):
		return MediaVoice
	case string(MediaVideo):
		return MediaVideo
	case string(MediaAnimation):
		return MediaAnimation
	}

	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp":
		if size > maxPhotoUploadSize {
			return MediaDocument
		}
		return MediaPhoto
	case ".gif":
		return MediaAnimation
	case ".ogg", ".oga", ".opus":
		return MediaVoice
	case ".mp3", ".m4a", ".wav", ".flac", ".aac":
		return MediaAudio
	case ".mp4", ".mov", ".m4v", ".webm", ".mkv", ".avi":
		return MediaVideo
	default:
		return MediaDocument
	}
}

// SendMedia envia mídia escolhendo automaticamente o endpoint adequado e com fallback
// automático para documento caso o Telegram recuse dimensões de foto ou formato de voz.
func (c *Client) SendMedia(ctx context.Context, chatID int64, filePath, caption string, kind MediaKind, asDocument bool) (MediaKind, error) {
	info, err := os.Stat(filePath)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("caminho aponta para um diretório: %s", filePath)
	}
	if info.Size() == 0 {
		return "", fmt.Errorf("arquivo vazio: %s", filePath)
	}
	if info.Size() > maxUploadSize {
		return "", fmt.Errorf("arquivo excede o limite de 50 MB do Telegram (%d bytes)", info.Size())
	}

	caption = NormalizeEscapedNewlines(caption)
	resolved := ResolveMediaKind(filePath, info.Size(), kind, asDocument)
	switch resolved {
	case MediaPhoto:
		if err := c.SendPhoto(ctx, chatID, filePath, caption); err != nil {
			if errDoc := c.SendDocument(ctx, chatID, filePath, caption); errDoc == nil {
				return MediaDocument, nil
			}
			return MediaPhoto, err
		}
		return MediaPhoto, nil
	case MediaVoice:
		if err := c.SendVoice(ctx, chatID, filePath, caption); err != nil {
			if errAud := c.SendAudio(ctx, chatID, filePath, caption); errAud == nil {
				return MediaAudio, nil
			}
			if errDoc := c.SendDocument(ctx, chatID, filePath, caption); errDoc == nil {
				return MediaDocument, nil
			}
			return MediaVoice, err
		}
		return MediaVoice, nil
	case MediaAudio:
		if err := c.SendAudio(ctx, chatID, filePath, caption); err != nil {
			if errDoc := c.SendDocument(ctx, chatID, filePath, caption); errDoc == nil {
				return MediaDocument, nil
			}
			return MediaAudio, err
		}
		return MediaAudio, nil
	case MediaVideo:
		if err := c.SendVideo(ctx, chatID, filePath, caption); err != nil {
			if errDoc := c.SendDocument(ctx, chatID, filePath, caption); errDoc == nil {
				return MediaDocument, nil
			}
			return MediaVideo, err
		}
		return MediaVideo, nil
	case MediaAnimation:
		if err := c.SendAnimation(ctx, chatID, filePath, caption); err != nil {
			if errDoc := c.SendDocument(ctx, chatID, filePath, caption); errDoc == nil {
				return MediaDocument, nil
			}
			return MediaAnimation, err
		}
		return MediaAnimation, nil
	default:
		if err := c.SendDocument(ctx, chatID, filePath, caption); err != nil {
			return MediaDocument, err
		}
		return MediaDocument, nil
	}
}

func (c *Client) doMultipartUpload(ctx context.Context, method string, writerFn func(mw *multipart.Writer) error) error {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	contentType := mw.FormDataContentType()

	go func() {
		var writeErr error
		defer func() {
			if closeErr := mw.Close(); closeErr != nil && writeErr == nil {
				writeErr = closeErr
			}
			_ = pw.CloseWithError(writeErr)
		}()
		writeErr = writerFn(mw)
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiURL(method), pr)
	if err != nil {
		_ = pr.Close()
		return err
	}
	req.Header.Set("Content-Type", contentType)

	httpClient := c.uploadHTTP
	if httpClient == nil {
		httpClient = c.http
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	var parsed apiResponse[json.RawMessage]
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fmt.Errorf("resposta inválida do Telegram em %s (%d): %w", method, resp.StatusCode, err)
	}
	if !parsed.OK {
		return fmt.Errorf("telegram %s (%d): %s", method, parsed.ErrorCode, parsed.Description)
	}
	return nil
}

func (c *Client) sendMultipartMedia(ctx context.Context, method, fieldName string, chatID int64, filePath, caption string, extraFields map[string]string) error {
	info, err := os.Stat(filePath)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("caminho é um diretório: %s", filePath)
	}
	if info.Size() == 0 {
		return fmt.Errorf("arquivo vazio: %s", filePath)
	}
	if info.Size() > maxUploadSize {
		return fmt.Errorf("arquivo excede o limite de 50 MB do Telegram")
	}

	caption = truncateCaption(caption, maxCaptionRunes)
	return c.doMultipartUpload(ctx, method, func(mw *multipart.Writer) error {
		f, err := os.Open(filePath)
		if err != nil {
			return err
		}
		defer f.Close()

		if err := mw.WriteField("chat_id", fmt.Sprintf("%d", chatID)); err != nil {
			return err
		}
		if caption != "" {
			if err := mw.WriteField("caption", caption); err != nil {
				return err
			}
		}
		for k, v := range extraFields {
			if err := mw.WriteField(k, v); err != nil {
				return err
			}
		}
		part, err := mw.CreateFormFile(fieldName, filepath.Base(filePath))
		if err != nil {
			return err
		}
		_, err = io.Copy(part, io.LimitReader(f, maxUploadSize))
		return err
	})
}

// SendMediaGroup envia de 2 a 10 itens compatíveis (fotos, documentos, vídeos ou áudios)
// como um álbum agrupado no Telegram.
func (c *Client) SendMediaGroup(ctx context.Context, chatID int64, items []MediaGroupItem) error {
	if len(items) < 2 || len(items) > 10 {
		return fmt.Errorf("sendMediaGroup requer entre 2 e 10 itens (recebido: %d)", len(items))
	}

	mediaSpec := make([]map[string]any, 0, len(items))
	for i, it := range items {
		info, err := os.Stat(it.FilePath)
		if err != nil {
			return err
		}
		if info.IsDir() || info.Size() == 0 || info.Size() > maxUploadSize {
			return fmt.Errorf("arquivo inválido para álbum: %s", it.FilePath)
		}
		field := fmt.Sprintf("file%d", i)
		entry := map[string]any{
			"type":  string(it.Type),
			"media": "attach://" + field,
		}
		if cap := truncateCaption(it.Caption, maxCaptionRunes); cap != "" {
			entry["caption"] = cap
		}
		mediaSpec = append(mediaSpec, entry)
	}

	mediaJSON, err := json.Marshal(mediaSpec)
	if err != nil {
		return err
	}

	return c.doMultipartUpload(ctx, "sendMediaGroup", func(mw *multipart.Writer) error {
		if err := mw.WriteField("chat_id", fmt.Sprintf("%d", chatID)); err != nil {
			return err
		}
		if err := mw.WriteField("media", string(mediaJSON)); err != nil {
			return err
		}
		for i, it := range items {
			f, err := os.Open(it.FilePath)
			if err != nil {
				return err
			}
			part, err := mw.CreateFormFile(fmt.Sprintf("file%d", i), filepath.Base(it.FilePath))
			if err != nil {
				_ = f.Close()
				return err
			}
			_, copyErr := io.Copy(part, io.LimitReader(f, maxUploadSize))
			_ = f.Close()
			if copyErr != nil {
				return copyErr
			}
		}
		return nil
	})
}

// SendMediaBatch envia uma lista de mídias usando sendMediaGroup automaticamente para lotes
// homogêneos de 2..10 fotos ou documentos, com fallback automático para envio individual.
func (c *Client) SendMediaBatch(ctx context.Context, chatID int64, items []MediaGroupItem) error {
	if len(items) == 0 {
		return nil
	}
	resolved := make([]MediaGroupItem, 0, len(items))
	for _, it := range items {
		info, err := os.Stat(it.FilePath)
		if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > maxUploadSize {
			if err != nil {
				return err
			}
			return fmt.Errorf("arquivo inválido ou excede 50 MB: %s", it.FilePath)
		}
		kind := ResolveMediaKind(it.FilePath, info.Size(), it.Type, false)
		resolved = append(resolved, MediaGroupItem{
			Type:     kind,
			FilePath: it.FilePath,
			Caption:  NormalizeEscapedNewlines(it.Caption),
		})
	}

	var photos, docs, others []MediaGroupItem
	for _, it := range resolved {
		switch it.Type {
		case MediaPhoto:
			photos = append(photos, it)
		case MediaDocument:
			docs = append(docs, it)
		default:
			others = append(others, it)
		}
	}

	sendGroupOrFallback := func(group []MediaGroupItem) error {
		for start := 0; start < len(group); start += 10 {
			end := start + 10
			if end > len(group) {
				end = len(group)
			}
			chunk := group[start:end]
			if len(chunk) >= 2 {
				if err := c.SendMediaGroup(ctx, chatID, chunk); err == nil {
					continue
				}
			}
			for _, single := range chunk {
				if _, err := c.SendMedia(ctx, chatID, single.FilePath, single.Caption, single.Type, single.Type == MediaDocument); err != nil {
					return err
				}
			}
		}
		return nil
	}

	if err := sendGroupOrFallback(photos); err != nil {
		return err
	}
	if err := sendGroupOrFallback(docs); err != nil {
		return err
	}
	for _, it := range others {
		if _, err := c.SendMedia(ctx, chatID, it.FilePath, it.Caption, it.Type, false); err != nil {
			return err
		}
	}
	return nil
}

func truncateCaption(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if s == "" || maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes <= 1 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-1]) + "…"
}

// DownloadFile baixa um arquivo enviado no Telegram para destDir.
func (c *Client) DownloadFile(ctx context.Context, fileID, destDir, preferredName string) (string, error) {
	info, err := doJSON[fileInfo](ctx, c, "getFile", map[string]any{"file_id": fileID})
	if err != nil {
		return "", err
	}
	if info.FilePath == "" {
		return "", fmt.Errorf("file_path vazio retornado pelo Telegram")
	}
	if info.FileSize > maxDownloadSize {
		return "", fmt.Errorf("arquivo excede o limite de 20 MB")
	}

	dlURL := fmt.Sprintf("%s/file/bot%s/%s", c.baseURL, c.token, strings.TrimLeft(info.FilePath, "/"))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download Telegram falhou: HTTP %d", resp.StatusCode)
	}

	if err := os.MkdirAll(destDir, 0755); err != nil {
		return "", err
	}
	baseName := sanitizeName(preferredName)
	if baseName == "" {
		baseName = sanitizeName(filepath.Base(info.FilePath))
	} else if filepath.Ext(baseName) == "" {
		if ext := filepath.Ext(info.FilePath); ext != "" {
			baseName += ext
		}
	}
	if baseName == "" {
		baseName = "telegram-file"
	}
	destPath := filepath.Join(destDir, fmt.Sprintf("tg-%d-%s", time.Now().UnixNano(), baseName))

	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return "", err
	}
	n, copyErr := io.Copy(out, io.LimitReader(resp.Body, maxDownloadSize+1))
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(destPath)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(destPath)
		return "", closeErr
	}
	if n > maxDownloadSize {
		_ = os.Remove(destPath)
		return "", fmt.Errorf("arquivo baixado excede o limite de 20 MB")
	}
	return destPath, nil
}

func sanitizeName(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "." || base == ".." || base == "/" || base == "\\" {
		return ""
	}
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

func splitMessage(text string, maxRunes int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return []string{"(sem resposta)"}
	}
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return []string{text}
	}

	var chunks []string
	for len(runes) > 0 {
		if len(runes) <= maxRunes {
			chunks = append(chunks, string(runes))
			break
		}
		cut := maxRunes
		for i := maxRunes - 1; i > maxRunes/2; i-- {
			if runes[i] == '\n' {
				cut = i + 1
				break
			}
		}
		chunks = append(chunks, strings.TrimSpace(string(runes[:cut])))
		runes = runes[cut:]
	}
	return chunks
}
