package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/store"
	"geminidesktop-go/internal/telegram"
)

func (s *Server) initTelegramBot() {
	s.telegramBot = telegram.NewBot(s.store, s, "")
	s.telegramBot.SetOnStatusChange(func(st telegram.Status) {
		s.broadcastJSON(map[string]interface{}{
			"type":     "telegram_status",
			"telegram": st,
		})
	})
}

// ExecuteBotPrompt implementa telegram.Backend executando prompts recebidos do Telegram.
func (s *Server) ExecuteBotPrompt(ctx context.Context, req telegram.BotPromptRequest) (telegram.BotPromptResult, error) {
	res, err := s.RunPromptHeadless(ctx, HeadlessTurnRequest{
		ConversationID: req.ConversationID,
		CWD:            req.CWD,
		ModelID:        req.ModelID,
		ExecutionMode:  req.ExecutionMode,
		Title:          req.Title,
		Folder:         req.Folder,
		Text:           req.Text,
		Files:          req.Files,
		OnPermission:   req.OnPermission,
		OnProgress:     req.OnProgress,
	})
	shots := s.filterUndeliveredTelegramMedia(res.ConversationID, res.Screenshots)
	media := s.filterUndeliveredTelegramMedia(res.ConversationID, res.MediaFiles)
	s.resetTelegramMediaDelivered(res.ConversationID)
	return telegram.BotPromptResult{
		ConversationID: res.ConversationID,
		Text:           res.Text,
		Screenshots:    shots,
		MediaFiles:     media,
	}, err
}

func (s *Server) ListRecentConversations(limit int) ([]*store.Conversation, error) {
	if s.store == nil {
		return nil, nil
	}
	list, err := s.store.ListConversations()
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}

func (s *Server) ListWorkspaces() ([]*store.Workspace, error) {
	if s.store == nil {
		return nil, nil
	}
	return s.store.ListWorkspaces(10)
}

func (s *Server) ListScheduledTasks() ([]*store.ScheduledTask, error) {
	if s.store == nil {
		return nil, nil
	}
	return s.store.ListScheduledTasks()
}

func (s *Server) TriggerScheduledTask(taskID string) error {
	if s.scheduler == nil {
		return errors.New("agendador indisponível")
	}
	return s.scheduler.TriggerNow(taskID)
}

func (s *Server) ResolveValidDir(cwd string) (string, error) {
	clean := strings.TrimSpace(cwd)
	if !filepath.IsAbs(clean) {
		return "", errors.New("informe um caminho absoluto")
	}
	info, err := os.Stat(clean)
	if err != nil || !info.IsDir() {
		return "", errors.New("diretório inexistente")
	}
	return clean, nil
}

func (s *Server) AttachmentsDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "geminidesktop", "attachments")
	}
	return filepath.Join(home, ".geminidesktop", "attachments")
}

func (s *Server) AttachmentsStats() (int, int64) {
	dir := s.AttachmentsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	var count int
	var totalBytes int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if fi, err := e.Info(); err == nil {
			count++
			totalBytes += fi.Size()
		}
	}
	return count, totalBytes
}

// CleanupOldAttachments remove anexos do Telegram mais antigos que maxAge (0 = remove todos).
func (s *Server) CleanupOldAttachments(maxAge time.Duration) (int, int64) {
	dir := s.AttachmentsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	cutoff := time.Now().Add(-maxAge)
	var removed int
	var freed int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		if maxAge > 0 && fi.ModTime().After(cutoff) {
			continue
		}
		full := filepath.Join(dir, e.Name())
		if os.Remove(full) == nil {
			removed++
			freed += fi.Size()
		}
	}
	return removed, freed
}

func (s *Server) startAttachmentsCleanupLoop(maxAge time.Duration) {
	if s.attachmentsStopCh != nil {
		return
	}
	stopCh := make(chan struct{})
	s.attachmentsStopCh = stopCh
	go func() {
		if rem, bytes := s.CleanupOldAttachments(maxAge); rem > 0 {
			log.Printf("[telegram] limpeza inicial removeu %d anexos antigos (%d bytes)", rem, bytes)
		}
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				if rem, bytes := s.CleanupOldAttachments(maxAge); rem > 0 {
					log.Printf("[telegram] limpeza periódica removeu %d anexos antigos (%d bytes)", rem, bytes)
				}
			}
		}
	}()
}

func (s *Server) ListModels() []acp.ModelInfo {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return s.ActiveModels(ctx)
}

func (s *Server) SetConversationModel(convID, modelID string) error {
	if s.store == nil || convID == "" || modelID == "" {
		return errors.New("conversa ou modelo inválido")
	}
	conv, err := s.store.GetConversation(convID)
	if err != nil {
		return err
	}
	if s.client != nil && conv.ACPSessionID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = s.client.SetModel(ctx, conv.ACPSessionID, modelID)
	}
	return s.store.UpdateConversationModel(convID, modelID)
}

func (s *Server) ListConversationArtifacts(convID string, limit int) ([]telegram.BotArtifact, error) {
	if s.store == nil {
		return nil, errors.New("store não configurado")
	}
	list, _, err := s.listConversationArtifactsRaw(convID)
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	out := make([]telegram.BotArtifact, 0, len(list))
	for _, a := range list {
		out = append(out, telegram.BotArtifact{
			Path: a.Path,
			Name: a.Name,
			Size: a.Size,
		})
	}
	return out, nil
}

func (s *Server) ExportLatestResponsePDF(convID string) (string, error) {
	if s.store == nil || convID == "" {
		return "", errors.New("conversa indisponível")
	}
	conv, err := s.store.GetConversation(convID)
	if err != nil {
		return "", err
	}
	msgs, err := s.store.GetMessages(convID)
	if err != nil {
		return "", err
	}
	var latestMD string
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i] != nil && msgs[i].Role == "assistant" && strings.TrimSpace(msgs[i].Content) != "" {
			latestMD = msgs[i].Content
			break
		}
	}
	if latestMD == "" {
		return "", errors.New("nenhuma resposta do assistente encontrada nesta conversa para exportar")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Downloads", "Gemini Desktop")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	title := strings.TrimSpace(conv.Title)
	if title == "" {
		title = "Resposta do Gemini"
	}
	base := SanitizeFilename(title)
	if base == "" {
		base = "resposta"
	}
	dest := filepath.Join(dir, fmt.Sprintf("%s-%s.pdf", base, time.Now().Format("20060102-150405")))
	if err := RenderMarkdownPDF(dest, title, latestMD); err != nil {
		return "", err
	}
	return dest, nil
}

func (s *Server) ResolveBrowserApproval(approvalID string, approve bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	status, err := s.resolveApproval(ctx, approvalID, approve)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("ponte retornou status HTTP %d", status)
	}
	return nil
}

func (s *Server) GetSystemSummary() string {
	lic := "licença ok"
	if s.licenseBlocked() {
		lic = "licença bloqueada"
	}
	// O motor nativo não usa o login do agente ACP; reportar "agente agy não
	// autenticado" aqui confundia o usuário ao rodar com outro provedor.
	if s.IsNativeEngine() {
		s.engineMu.RLock()
		prov := s.engineProvider
		s.engineMu.RUnlock()
		label := prov
		if prov == engineProviderStivetec {
			label = "Tokens Stivetec"
		}
		return fmt.Sprintf("Provedor %s, %s", label, lic)
	}
	auth := "autenticado"
	if s.agentAuthBlocked() {
		auth = "não autenticado"
	}
	s.mu.Lock()
	bin := s.agentBinary
	s.mu.Unlock()
	return fmt.Sprintf("Agente %s, %s, %s", filepath.Base(bin), auth, lic)
}

func (s *Server) resolvedConfigPath() string {
	s.devMu.RLock()
	cfgPath := s.configPath
	s.devMu.RUnlock()
	if cfgPath == "" {
		if p, err := config.ConfigFilePath(); err == nil {
			cfgPath = p
		}
	}
	return cfgPath
}

func (s *Server) handleTelegramStatus(w http.ResponseWriter, r *http.Request) {
	if s.telegramBot == nil {
		http.Error(w, "bot indisponível", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.telegramBot.Status())
}

func (s *Server) handleTelegramConfig(w http.ResponseWriter, r *http.Request) {
	if s.telegramBot == nil {
		http.Error(w, "bot indisponível", http.StatusInternalServerError)
		return
	}

	var req struct {
		Enabled              *bool   `json:"enabled"`
		BotToken             *string `json:"botToken"`
		ClearToken           bool    `json:"clearToken"`
		DefaultCWD           *string `json:"defaultCwd"`
		DefaultExecutionMode *string `json:"defaultExecutionMode"`
		ModelID              *string `json:"modelId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "JSON inválido: "+err.Error(), http.StatusBadRequest)
		return
	}

	cfgPath := s.resolvedConfigPath()
	cfg, err := config.LoadOrInit(cfgPath)
	if err != nil {
		http.Error(w, "falha ao carregar configuração: "+err.Error(), http.StatusInternalServerError)
		return
	}

	if req.Enabled != nil {
		cfg.Telegram.Enabled = *req.Enabled
	}
	if req.ClearToken {
		cfg.Telegram.BotToken = ""
	} else if req.BotToken != nil {
		tok := strings.TrimSpace(*req.BotToken)
		if tok != "" {
			cfg.Telegram.BotToken = tok
		}
	}
	if req.DefaultCWD != nil {
		cwd := strings.TrimSpace(*req.DefaultCWD)
		if cwd != "" {
			if _, err := s.ResolveValidDir(cwd); err != nil {
				http.Error(w, "defaultCwd inválido: "+err.Error(), http.StatusBadRequest)
				return
			}
		}
		cfg.Telegram.DefaultCWD = cwd
	}
	if req.DefaultExecutionMode != nil {
		mode := strings.ToLower(strings.TrimSpace(*req.DefaultExecutionMode))
		if mode != "" && !config.IsValidExecutionMode(mode) {
			http.Error(w, "defaultExecutionMode inválido (use ask, full ou total)", http.StatusBadRequest)
			return
		}
		cfg.Telegram.DefaultExecutionMode = mode
	}
	if req.ModelID != nil {
		modelID := strings.TrimSpace(*req.ModelID)
		if modelID != "" {
			// Só aceita IDs que o motor ativo reconhece; catálogo vazio (ex.:
			// gateway offline) não impede salvar.
			if models := s.ListModels(); len(models) > 0 {
				valid := false
				for _, m := range models {
					if strings.EqualFold(m.ID, modelID) {
						valid = true
						break
					}
				}
				if !valid {
					http.Error(w, "modelId não pertence ao motor ativo", http.StatusBadRequest)
					return
				}
			}
		}
		cfg.Telegram.ModelID = modelID
	}

	if err := cfg.Save(cfgPath); err != nil {
		http.Error(w, "falha ao salvar configuração: "+err.Error(), http.StatusInternalServerError)
		return
	}

	s.telegramBot.ApplyConfig(cfg.Telegram, s.defaultCWD, s.GetDefaultExecutionMode())

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.telegramBot.Status())
}

func (s *Server) handleTelegramPairingCode(w http.ResponseWriter, r *http.Request) {
	if s.telegramBot == nil {
		http.Error(w, "bot indisponível", http.StatusInternalServerError)
		return
	}
	code, expiresAt, err := s.telegramBot.GeneratePairingCode()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"code":      code,
		"expiresAt": expiresAt,
	})
}

func (s *Server) handleTelegramDeleteChat(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}
	rawID := r.PathValue("chatId")
	chatID, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || chatID == 0 {
		http.Error(w, "chatId inválido", http.StatusBadRequest)
		return
	}
	if err := s.store.DeleteTelegramChat(chatID); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if s.telegramBot != nil {
		s.broadcastJSON(map[string]interface{}{
			"type":     "telegram_status",
			"telegram": s.telegramBot.Status(),
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"ok": true})
}

func (s *Server) handleTelegramUpdateChat(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		http.Error(w, "store não configurado", http.StatusInternalServerError)
		return
	}
	rawID := r.PathValue("chatId")
	chatID, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || chatID == 0 {
		http.Error(w, "chatId inválido", http.StatusBadRequest)
		return
	}
	if _, err := s.store.GetTelegramChat(chatID); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	var req struct {
		DefaultCWD    *string `json:"defaultCwd"`
		ExecutionMode *string `json:"executionMode"`
		ModelID       *string `json:"modelId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "JSON inválido: "+err.Error(), http.StatusBadRequest)
		return
	}

	if req.DefaultCWD != nil {
		cwd := strings.TrimSpace(*req.DefaultCWD)
		if cwd != "" {
			if _, err := s.ResolveValidDir(cwd); err != nil {
				http.Error(w, "defaultCwd inválido: "+err.Error(), http.StatusBadRequest)
				return
			}
		}
		if err := s.store.UpdateTelegramChatCWD(chatID, cwd); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if req.ExecutionMode != nil {
		mode := strings.ToLower(strings.TrimSpace(*req.ExecutionMode))
		if !config.IsValidExecutionMode(mode) {
			http.Error(w, "executionMode inválido (use ask, full ou total)", http.StatusBadRequest)
			return
		}
		if err := s.store.UpdateTelegramChatMode(chatID, mode); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if req.ModelID != nil {
		if err := s.store.UpdateTelegramChatModel(chatID, strings.TrimSpace(*req.ModelID)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	if s.telegramBot != nil {
		s.telegramBot.EmitStatusForExternalUpdate()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.telegramBot.Status())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"ok": true})
}

func (s *Server) handleTelegramTestChat(w http.ResponseWriter, r *http.Request) {
	if s.telegramBot == nil || s.store == nil {
		http.Error(w, "bot indisponível", http.StatusInternalServerError)
		return
	}
	rawID := r.PathValue("chatId")
	chatID, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || chatID == 0 {
		http.Error(w, "chatId inválido", http.StatusBadRequest)
		return
	}
	if _, err := s.store.GetTelegramChat(chatID); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	sendCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	msg := fmt.Sprintf("✅ **Teste de conexão do Gemini Desktop**\n\nBot ativo e pronto para receber textos, áudios/voz, fotos, vídeos e arquivos.\n• **%s**", s.GetSystemSummary())
	if err := s.telegramBot.SendMessageToChats(sendCtx, []int64{chatID}, msg); err != nil {
		http.Error(w, "falha ao enviar mensagem de teste: "+err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"ok": true})
}

func (s *Server) handleTelegramAttachmentsCleanup(w http.ResponseWriter, r *http.Request) {
	maxAge := 7 * 24 * time.Hour
	if r.URL.Query().Get("all") == "1" || r.URL.Query().Get("all") == "true" {
		maxAge = 0
	} else if r.Body != nil {
		var body struct {
			All bool `json:"all"`
		}
		if json.NewDecoder(r.Body).Decode(&body) == nil && body.All {
			maxAge = 0
		}
	}
	removed, freed := s.CleanupOldAttachments(maxAge)
	if s.telegramBot != nil {
		s.telegramBot.EmitStatusForExternalUpdate()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"ok":         true,
		"removed":    removed,
		"freedBytes": freed,
	})
}

const telegramMediaUploadLimit = 50 * 1024 * 1024

// RuntimeFilePath retorna o caminho onde a instância ativa registra porta e token locais.
func RuntimeFilePath() string {
	if env := strings.TrimSpace(os.Getenv("GEMINIDESKTOP_RUNTIME_FILE")); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(os.TempDir(), "geminidesktop", "runtime.json")
	}
	return filepath.Join(home, ".geminidesktop", "runtime.json")
}

// WriteRuntimeInfo publica porta e token da sessão atual em arquivo 0600 para o helper MCP local.
func (s *Server) WriteRuntimeInfo() error {
	p := RuntimeFilePath()
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	s.mu.Lock()
	port := s.port
	token := s.sessionToken
	s.mu.Unlock()

	payload, err := json.MarshalIndent(map[string]interface{}{
		"port":  port,
		"token": token,
		"pid":   os.Getpid(),
	}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, payload, 0600)
}

// RemoveRuntimeInfo remove o arquivo de runtime apenas se pertencer ao PID atual.
func (s *Server) RemoveRuntimeInfo() {
	p := RuntimeFilePath()
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var info struct {
		PID int `json:"pid"`
	}
	if json.Unmarshal(raw, &info) == nil && info.PID == os.Getpid() {
		_ = os.Remove(p)
	}
}

func (s *Server) resolveOutboundFilePath(rawPath, convID string) (string, error) {
	target := strings.TrimSpace(rawPath)
	if strings.HasPrefix(target, "file://") {
		target = strings.TrimPrefix(target, "file://")
	}
	if target == "" {
		return "", errors.New("filePath é obrigatório")
	}
	if !filepath.IsAbs(target) {
		base := s.defaultCWD
		if convID != "" && s.store != nil {
			if conv, err := s.store.GetConversation(convID); err == nil && conv != nil && strings.TrimSpace(conv.CWD) != "" {
				base = conv.CWD
			}
		}
		if base != "" {
			target = filepath.Join(base, target)
		}
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("arquivo não encontrado: %s", abs)
	}
	if info.IsDir() {
		return "", fmt.Errorf("caminho aponta para um diretório: %s", abs)
	}
	if info.Size() == 0 {
		return "", fmt.Errorf("arquivo vazio: %s", abs)
	}
	if info.Size() > telegramMediaUploadLimit {
		return "", fmt.Errorf("arquivo excede o limite de 50 MB do Telegram")
	}
	return filepath.Clean(abs), nil
}

func (s *Server) handleTelegramSendMedia(w http.ResponseWriter, r *http.Request) {
	if s.telegramBot == nil {
		http.Error(w, "bot indisponível", http.StatusInternalServerError)
		return
	}
	var req struct {
		ChatID         int64  `json:"chatId"`
		ConversationID string `json:"conversationId"`
		FilePath       string `json:"filePath"`
		MediaType      string `json:"mediaType"`
		Caption        string `json:"caption"`
		AsDocument     bool   `json:"asDocument"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "JSON inválido: "+err.Error(), http.StatusBadRequest)
		return
	}

	resolvedPath, err := s.resolveOutboundFilePath(req.FilePath, req.ConversationID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	chatIDs, err := s.telegramBot.ResolveTargetChats(req.ChatID, req.ConversationID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	sendCtx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	sentAs, err := s.telegramBot.SendMediaToChats(sendCtx, chatIDs, resolvedPath, req.Caption, telegram.MediaKind(req.MediaType), req.AsDocument)
	if err != nil {
		http.Error(w, "falha ao enviar mídia para o Telegram: "+err.Error(), http.StatusBadGateway)
		return
	}

	s.markTelegramMediaDelivered(req.ConversationID, resolvedPath)
	s.markTelegramMediaDelivered("*", resolvedPath)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"ok":       true,
		"sentAs":   sentAs,
		"filePath": resolvedPath,
		"chatIds":  chatIDs,
	})
}

func (s *Server) handleTelegramSendMessage(w http.ResponseWriter, r *http.Request) {
	if s.telegramBot == nil {
		http.Error(w, "bot indisponível", http.StatusInternalServerError)
		return
	}
	var req struct {
		ChatID         int64  `json:"chatId"`
		ConversationID string `json:"conversationId"`
		Text           string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "JSON inválido: "+err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		http.Error(w, "text é obrigatório", http.StatusBadRequest)
		return
	}

	chatIDs, err := s.telegramBot.ResolveTargetChats(req.ChatID, req.ConversationID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if err := s.telegramBot.SendMessageToChats(r.Context(), chatIDs, req.Text); err != nil {
		http.Error(w, "falha ao enviar mensagem para o Telegram: "+err.Error(), http.StatusBadGateway)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"ok":      true,
		"chatIds": chatIDs,
	})
}

func (s *Server) markTelegramMediaDelivered(convID, absPath string) {
	clean := filepath.Clean(absPath)
	if clean == "" {
		return
	}
	key := strings.TrimSpace(convID)
	if key == "" {
		key = "*"
	}
	s.tgSentMu.Lock()
	defer s.tgSentMu.Unlock()
	if s.tgSentMedia == nil {
		s.tgSentMedia = make(map[string]map[string]bool)
	}
	if s.tgSentMedia[key] == nil {
		s.tgSentMedia[key] = make(map[string]bool)
	}
	s.tgSentMedia[key][clean] = true
}

func (s *Server) resetTelegramMediaDelivered(convID string) {
	s.tgSentMu.Lock()
	defer s.tgSentMu.Unlock()
	if s.tgSentMedia == nil {
		return
	}
	if convID != "" {
		delete(s.tgSentMedia, convID)
	}
	delete(s.tgSentMedia, "*")
}

func (s *Server) filterUndeliveredTelegramMedia(convID string, paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	s.tgSentMu.Lock()
	deliveredConv := s.tgSentMedia[convID]
	deliveredGlobal := s.tgSentMedia["*"]
	s.tgSentMu.Unlock()

	seen := make(map[string]bool, len(paths))
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		clean := filepath.Clean(strings.TrimSpace(p))
		if clean == "" || clean == "." || seen[clean] {
			continue
		}
		if (deliveredConv != nil && deliveredConv[clean]) || (deliveredGlobal != nil && deliveredGlobal[clean]) {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return out
}

func isAutoTelegramMediaExt(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif",
		".ogg", ".oga", ".opus", ".mp3", ".m4a", ".wav", ".flac", ".aac",
		".mp4", ".mov", ".m4v", ".webm", ".mkv", ".pdf":
		return true
	default:
		return false
	}
}

func isDeliverableTelegramArtifactExt(path string) bool {
	if isAutoTelegramMediaExt(path) {
		return true
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".bmp", ".svg", ".docx", ".xlsx", ".pptx", ".csv", ".zip", ".txt", ".md", ".html":
		return true
	default:
		return false
	}
}

func (s *Server) collectTurnMediaFiles(convID string, turnStart time.Time, turnText string, shots []string) []string {
	since := turnStart.Add(-2 * time.Second)
	sinceMs := since.UnixMilli()

	var cwd string
	if s.store != nil && convID != "" {
		if conv, err := s.store.GetConversation(convID); err == nil && conv != nil {
			cwd = strings.TrimSpace(conv.CWD)
		}
	}

	skipDirs := []string{filepath.Clean(s.AttachmentsDir())}
	if s.screenshotsBaseDir != "" {
		skipDirs = append(skipDirs, filepath.Clean(s.screenshotsBaseDir))
	}

	seen := make(map[string]bool)
	for _, sh := range shots {
		if sh != "" {
			seen[filepath.Clean(sh)] = true
		}
	}

	var out []string
	addIfEligible := func(p string, allowOlder bool) {
		if len(out) >= 10 {
			return
		}
		clean := filepath.Clean(strings.TrimSpace(p))
		if clean == "" || seen[clean] {
			return
		}
		for _, sd := range skipDirs {
			if sd != "" && (clean == sd || strings.HasPrefix(clean, sd+string(filepath.Separator))) {
				return
			}
		}
		fi, err := os.Stat(clean)
		if err != nil || fi.IsDir() || fi.Size() == 0 || fi.Size() > telegramMediaUploadLimit {
			return
		}
		if !isDeliverableTelegramArtifactExt(clean) {
			return
		}
		if !allowOlder && fi.ModTime().Before(since) {
			return
		}
		seen[clean] = true
		out = append(out, clean)
	}

	// 1. Arquivos explicitamente linkados na resposta final ou criados em tool calls do turno.
	if turnText != "" {
		fromReply := extractArtifactsFromMessages([]*store.Message{{Content: turnText}}, cwd)
		for _, a := range fromReply {
			addIfEligible(a.Path, false)
		}
		home, _ := os.UserHomeDir()
		for _, m := range mdFileLinkRe.FindAllStringSubmatch(turnText, -1) {
			if len(m) > 2 {
				addIfEligible(cleanCandidatePath(m[2], cwd, home), true)
			}
		}
		for _, m := range bareFileRe.FindAllString(turnText, -1) {
			addIfEligible(cleanCandidatePath(m, cwd, home), true)
		}
	}

	if s.store != nil && convID != "" {
		if msgs, err := s.store.GetMessages(convID); err == nil {
			var recentMsgs []*store.Message
			for _, m := range msgs {
				if m != nil && m.CreatedAt >= sinceMs {
					recentMsgs = append(recentMsgs, m)
				}
			}
			for _, a := range extractArtifactsFromMessages(recentMsgs, cwd) {
				addIfEligible(a.Path, false)
			}
		}
	}

	// 2. Arquivos de mídia/PDF criados ou atualizados no workspace da conversa durante o turno.
	if cwd != "" && filepath.IsAbs(cwd) {
		if st, err := os.Stat(cwd); err == nil && st.IsDir() {
			for _, a := range walkArtifacts(cwd, cwd, 0, since) {
				if isAutoTelegramMediaExt(a.Path) {
					addIfEligible(a.Path, false)
				}
			}
		}
	}

	return out
}
