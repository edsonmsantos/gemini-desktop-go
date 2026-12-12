package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"geminidesktop-go/internal/acp"
	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/store"

	"github.com/google/uuid"
)

// TurnObserver recebe eventos em tempo real durante a execução de um turno ACP.
// Todos os callbacks são opcionais e executados na goroutine consumidora de eventos.
type TurnObserver struct {
	AutoApprovePermissions bool
	OnPermission           func(acp.PermissionRequest)
	OnProgress             func(toolTitle string, previewText string)
	OnScreenshot           func(string)
	OnDone                 func(TurnResult)
}

// TurnResult resume o resultado consolidado de um turno ACP executado de ponta a ponta.
type TurnResult struct {
	ConversationID string   `json:"conversationId"`
	SessionID      string   `json:"sessionId"`
	Text           string   `json:"text"`
	Error          string   `json:"error,omitempty"`
	StopReason     string   `json:"stopReason,omitempty"`
	Screenshots    []string `json:"screenshots,omitempty"`
	MediaFiles     []string `json:"mediaFiles,omitempty"`
}

// HeadlessConversationOptions define os parâmetros para criar uma conversa fora de uma rota HTTP.
type HeadlessConversationOptions struct {
	CWD           string
	ModelID       string
	ExecutionMode string
	Title         string
	Folder        string
}

// HeadlessTurnRequest descreve uma execução de turno disparada pelo agendador ou pelo bot remoto.
type HeadlessTurnRequest struct {
	ConversationID         string
	CWD                    string
	ModelID                string
	ExecutionMode          string
	Title                  string
	Folder                 string
	Text                   string
	Files                  []string
	AutoApprovePermissions bool
	OnPermission           func(acp.PermissionRequest)
	OnProgress             func(toolTitle string, previewText string)
}

// CreateHeadlessConversation cria e persiste uma nova conversa + sessão ACP.
func (s *Server) CreateHeadlessConversation(ctx context.Context, opts HeadlessConversationOptions) (*store.Conversation, error) {
	if !s.IsNativeEngine() && s.client == nil {
		return nil, errors.New("agente ACP indisponível")
	}

	convID := uuid.New().String()
	cwd := strings.TrimSpace(opts.CWD)
	isTemp := false
	if cwd == "" {
		tempBase := s.getTempWorkspacesDir()
		cwd = filepath.Join(tempBase, convID)
		if err := os.MkdirAll(cwd, 0700); err != nil {
			return nil, fmt.Errorf("falha ao criar workspace temporário: %w", err)
		}
		isTemp = true
	} else {
		if !filepath.IsAbs(cwd) {
			return nil, errors.New("cwd deve ser um caminho absoluto")
		}
		info, err := os.Stat(cwd)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("cwd inválido ou inexistente: %s", cwd)
		}
	}

	execMode := strings.ToLower(strings.TrimSpace(opts.ExecutionMode))
	if !config.IsValidExecutionMode(execMode) {
		execMode = s.GetDefaultExecutionMode()
	}

	var (
		sessID        string
		effectiveMode string
		agentTag      = "acp"
	)
	if s.IsNativeEngine() {
		sessID = "native-" + convID
		effectiveMode = execMode
		agentTag = "native"
	} else {
		sessCtx, cancel := sessionInitCtx(ctx)
		defer cancel()

		var err error
		sessID, err = s.client.NewSession(sessCtx, cwd)
		if err != nil {
			return nil, err
		}

		if opts.ModelID != "" {
			_ = s.client.SetModel(sessCtx, sessID, opts.ModelID)
		}

		effectiveMode = config.AgentModeForBinary(s.agentBinary, execMode)
		_ = s.client.SetMode(sessCtx, sessID, effectiveMode)
	}

	conv := &store.Conversation{
		ID:           convID,
		Title:        strings.TrimSpace(opts.Title),
		Agent:        agentTag,
		ModelID:      opts.ModelID,
		ModeID:       effectiveMode,
		Folder:       strings.TrimSpace(opts.Folder),
		CWD:          cwd,
		ACPSessionID: sessID,
	}

	if s.store != nil {
		if err := s.store.CreateConversation(conv); err != nil {
			return nil, fmt.Errorf("falha ao persistir conversa: %w", err)
		}
		if conv.Title != "" {
			_ = s.store.UpdateConversationTitle(conv.ID, conv.Title)
		}
		if conv.Folder != "" {
			_ = s.store.SetConversationFolder(conv.ID, conv.Folder)
		}
		if !isTemp {
			_ = s.store.TouchWorkspace(cwd)
		}
	}

	s.convMu.Lock()
	s.convSessions[convID] = sessID
	s.sessConvs[sessID] = convID
	s.convMu.Unlock()

	s.mu.Lock()
	s.currentSessionID = sessID
	s.mu.Unlock()

	s.broadcastJSON(map[string]interface{}{
		"type":           "conversations_updated",
		"conversationId": convID,
	})
	return conv, nil
}

// buildPromptContentBlocks valida arquivos anexados e monta os content blocks ACP + JSON de metadados.
func buildPromptContentBlocks(text string, files []string) ([]interface{}, string, []string, error) {
	trimmedText := strings.TrimSpace(text)
	if trimmedText == "" && len(files) == 0 {
		return nil, "", nil, errors.New("prompt text or files required")
	}
	if len(files) > 10 {
		return nil, "", nil, errors.New("máximo de 10 arquivos permitidos")
	}

	var invalidFiles []string
	for _, f := range files {
		if !filepath.IsAbs(f) {
			invalidFiles = append(invalidFiles, f)
			continue
		}
		if _, err := os.Stat(f); err != nil {
			invalidFiles = append(invalidFiles, f)
		}
	}
	if len(invalidFiles) > 0 {
		return nil, "", invalidFiles, errors.New("arquivos inexistentes ou invalidos")
	}

	for _, f := range files {
		if err := validateImageFile(f); err != nil {
			return nil, "", nil, fmt.Errorf("arquivo de imagem inválido: %s", f)
		}
	}

	var contentBlocks []interface{}
	if trimmedText != "" {
		contentBlocks = append(contentBlocks, map[string]string{
			"type": "text",
			"text": text,
		})
	}

	var metaFiles []string
	for _, f := range files {
		metaFiles = append(metaFiles, fmt.Sprintf("%s (%s)", filepath.Base(f), f))

		stat, err := os.Stat(f)
		if err == nil && !stat.IsDir() && isImageFile(f, stat.Size()) {
			data, err := os.ReadFile(f)
			if err == nil {
				mimeType := detectImageMime(f, data)
				encoded := base64.StdEncoding.EncodeToString(data)
				contentBlocks = append(contentBlocks, map[string]string{
					"type":     "image",
					"data":     encoded,
					"mimeType": mimeType,
				})
				continue
			}
		}

		contentBlocks = append(contentBlocks, map[string]string{
			"type": "text",
			"text": fmt.Sprintf("Arquivo anexado: %s", f),
		})
	}

	var metaJSON string
	if len(metaFiles) > 0 {
		b, _ := json.Marshal(metaFiles)
		metaJSON = string(b)
	}
	return contentBlocks, metaJSON, nil, nil
}

// RunPromptHeadless executa um turno completo de forma síncrona (para o agendador e bot remoto),
// garantindo autenticação, licença, persistência no SQLite e transmissão WebSocket para a UI.
func (s *Server) RunPromptHeadless(ctx context.Context, req HeadlessTurnRequest) (TurnResult, error) {
	if !s.IsNativeEngine() && s.client == nil {
		return TurnResult{}, errors.New("agente ACP indisponível")
	}
	if s.store == nil {
		return TurnResult{}, errors.New("store não configurado")
	}
	// Os gates abaixo espelham os handlers HTTP (requireAgentAuthenticated /
	// requireLicensed): o motor nativo autentica pela chave do provedor e não
	// depende do login do agente ACP. Sem essa distinção, o bot do Telegram e o
	// agendador bloqueavam turnos do motor nativo (ex.: Tokens Stivetec) com
	// "agente não autenticado".
	if !s.IsNativeEngine() && s.agentAuthBlocked() {
		return TurnResult{}, errors.New("agente não autenticado; faça login no Gemini Desktop")
	}
	if s.licenseBlocked() {
		return TurnResult{}, errors.New("licença não autorizada para esta conta Google")
	}

	contentBlocks, metaJSON, _, err := buildPromptContentBlocks(req.Text, req.Files)
	if err != nil {
		return TurnResult{}, err
	}

	var conv *store.Conversation
	if strings.TrimSpace(req.ConversationID) != "" {
		c, err := s.store.GetConversation(req.ConversationID)
		if err == nil && c != nil {
			conv = c
		}
	}

	if conv == nil {
		cwd := strings.TrimSpace(req.CWD)
		if cwd == "" {
			cwd = s.defaultCWD
		}
		title := strings.TrimSpace(req.Title)
		if title == "" {
			title = strings.TrimSpace(req.Text)
			if title == "" && len(req.Files) > 0 {
				title = filepath.Base(req.Files[0])
			}
			if runes := []rune(title); len(runes) > 60 {
				title = string(runes[:60]) + "..."
			}
		}
		conv, err = s.CreateHeadlessConversation(ctx, HeadlessConversationOptions{
			CWD:           cwd,
			ModelID:       req.ModelID,
			ExecutionMode: req.ExecutionMode,
			Title:         title,
			Folder:        req.Folder,
		})
		if err != nil {
			return TurnResult{}, err
		}
	}

	sessID, err := s.ensureActiveSession(ctx, conv)
	if err != nil {
		return TurnResult{}, fmt.Errorf("falha ao inicializar sessão do agente: %w", err)
	}

	// Turnos sem modelo definido (bot do Telegram, agendador) usam o modelo
	// padrão do motor ativo em vez de deixar o agente escolher sozinho — era o
	// que fazia o bot cair no modelo padrão do agy.
	if strings.TrimSpace(req.ModelID) == "" && strings.TrimSpace(conv.ModelID) == "" {
		req.ModelID = s.effectiveHeadlessModel(ctx)
	}

	if strings.TrimSpace(req.ModelID) != "" && conv.ModelID != req.ModelID {
		if !s.IsNativeEngine() && s.client != nil {
			_ = s.client.SetModel(ctx, sessID, req.ModelID)
		}
		if s.store != nil {
			_ = s.store.UpdateConversationModel(conv.ID, req.ModelID)
		}
		conv.ModelID = req.ModelID
	}

	if config.IsValidExecutionMode(req.ExecutionMode) {
		targetMode := req.ExecutionMode
		if !s.IsNativeEngine() {
			targetMode = config.AgentModeForBinary(s.agentBinary, req.ExecutionMode)
		}
		if conv.ModeID != targetMode {
			if !s.IsNativeEngine() && s.client != nil {
				_ = s.client.SetMode(ctx, sessID, targetMode)
			}
			if s.store != nil {
				_ = s.store.UpdateConversationMode(conv.ID, targetMode)
			}
		}
	}

	if conv.Title == "" {
		title := strings.TrimSpace(req.Text)
		if title == "" && len(req.Files) > 0 {
			title = filepath.Base(req.Files[0])
		}
		if runes := []rune(title); len(runes) > 60 {
			title = string(runes[:60]) + "..."
		}
		if title != "" {
			_ = s.store.UpdateConversationTitle(conv.ID, title)
		}
	}

	userMsg := &store.Message{
		ConversationID: conv.ID,
		Role:           "user",
		Content:        req.Text,
		Meta:           metaJSON,
		CreatedAt:      time.Now().UnixMilli(),
	}
	_ = s.store.AppendMessage(userMsg)

	autoApprove := req.AutoApprovePermissions || config.AutoApprovePermissions(req.ExecutionMode)
	s.resetTelegramMediaDelivered(conv.ID)

	for attempt := 0; attempt < 2; attempt++ {
		doneCh := make(chan TurnResult, 1)
		eventCh := make(chan acp.Event, 200)
		s.startTurnWithObserver(conv.ID, sessID, contentBlocks, eventCh, &TurnObserver{
			AutoApprovePermissions: autoApprove,
			OnPermission:           req.OnPermission,
			OnProgress:             req.OnProgress,
			OnDone: func(res TurnResult) {
				select {
				case doneCh <- res:
				default:
				}
			},
		})

		select {
		case res := <-doneCh:
			if res.Error != "" {
				if attempt == 0 && isSessionNotFoundError(res.Error) {
					s.convMu.Lock()
					s.orphanSessions[sessID] = true
					delete(s.convSessions, conv.ID)
					s.convMu.Unlock()

					newSessID, recErr := s.ensureActiveSession(ctx, conv)
					if recErr == nil && newSessID != "" {
						sessID = newSessID
						continue
					}
				}
				return res, errors.New(res.Error)
			}
			return res, nil
		case <-ctx.Done():
			if !s.cancelNativeTurn(sessID) && s.client != nil {
				_ = s.client.Cancel(sessID)
			}
			return TurnResult{ConversationID: conv.ID, SessionID: sessID}, ctx.Err()
		}
	}
	return TurnResult{ConversationID: conv.ID, SessionID: sessID}, errors.New("falha ao recuperar sessão do agente")
}

func isSessionNotFoundError(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "session not found") || strings.Contains(lower, "-32002")
}

// runQueuedSteer executa o próximo prompt enfileirado (steering) da conversa.
// O encadeamento seguinte acontece quando cada turno terminado chama esta função
// de novo (ver startTurnWithObserver), então aqui só disparamos um item.
func (s *Server) runQueuedSteer(convID string) {
	if s.store == nil || convID == "" {
		return
	}
	if s.turnRunning(convID) {
		return
	}
	item, ok := s.popSteer(convID)
	if !ok {
		return
	}
	if _, err := s.RunPromptHeadless(context.Background(), HeadlessTurnRequest{
		ConversationID:         convID,
		Text:                   item.Text,
		Files:                  item.Files,
		AutoApprovePermissions: config.AutoApprovePermissions(s.GetDefaultExecutionMode()),
	}); err != nil {
		log.Printf("[steer] falha ao executar prompt enfileirado (conv=%s): %v", convID, err)
	}
}

// RespondPermission responde uma solicitação de permissão ACP ou nativa pendente.
func (s *Server) RespondPermission(callID string, allow bool) error {
	if s.resolveNativePermission(callID, allow) {
		return nil
	}
	if s.client == nil {
		return errors.New("agente ACP indisponível")
	}
	return s.client.RespondPermission(callID, allow)
}

// CancelConversationTurn cancela o turno ativo da conversa informada.
func (s *Server) CancelConversationTurn(convID string) error {
	// Um cancelamento explícito descarta prompts pendentes de steering.
	s.clearSteerQueue(convID)
	if s.cancelNativeTurn(convID) {
		return nil
	}
	if s.client == nil {
		return errors.New("agente ACP indisponível")
	}
	s.convMu.RLock()
	sessID := s.convSessions[convID]
	s.convMu.RUnlock()
	if sessID == "" && s.store != nil {
		if conv, err := s.store.GetConversation(convID); err == nil && conv != nil {
			sessID = conv.ACPSessionID
		}
	}
	if sessID == "" {
		return errors.New("sessão ativa não encontrada")
	}
	return s.client.Cancel(sessID)
}

// BroadcastEvent envia um evento JSON arbitrário a todos os clientes WebSocket.
func (s *Server) BroadcastEvent(v interface{}) {
	s.broadcastJSON(v)
}

// NotifyDesktop dispara uma notificação nativa se notificações estiverem ativas.
func (s *Server) NotifyDesktop(title, body string) {
	if s.notifications {
		go s.desktopNotify(title, body)
	}
}

// Store retorna a instância SQLite associada ao servidor.
func (s *Server) Store() *store.Store {
	return s.store
}

// DefaultCWD retorna o diretório de trabalho padrão configurado no servidor.
func (s *Server) DefaultCWD() string {
	return s.defaultCWD
}
