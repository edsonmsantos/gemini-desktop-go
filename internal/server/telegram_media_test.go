package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/store"
	"geminidesktop-go/internal/telegram"
)

func TestTelegramHTTP_SendMedia_AllowlistAndDedup(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("GEMINIDESKTOP_RUNTIME_FILE", filepath.Join(tmp, "runtime.json"))

	st, err := store.NewStore(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatalf("store falhou: %v", err)
	}
	defer st.Close()

	var tgMu sync.Mutex
	var tgMethods []string
	mockTG := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tgMu.Lock()
		tgMethods = append(tgMethods, filepath.Base(r.URL.Path))
		tgMu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": telegram.User{ID: 1, IsBot: true, Username: "test_bot"},
			})
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": []any{}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": telegram.Message{MessageID: 1}})
		}
	}))
	defer mockTG.Close()

	srv := NewServerV2(nil, tmp, nil, st)
	srv.SetPort(8499)
	srv.SetSessionToken("tok-media")
	srv.telegramBot = telegram.NewBot(st, srv, mockTG.URL)
	srv.telegramBot.ApplyConfig(config.TelegramConfig{
		Enabled:  true,
		BotToken: "123:ABC",
	}, tmp, config.ExecutionModeAsk)
	defer srv.telegramBot.Stop()

	if err := srv.WriteRuntimeInfo(); err != nil {
		t.Fatalf("WriteRuntimeInfo falhou: %v", err)
	}
	if _, err := os.Stat(RuntimeFilePath()); err != nil {
		t.Fatalf("runtime.json não criado: %v", err)
	}
	defer srv.RemoveRuntimeInfo()

	_ = st.UpsertTelegramChat(&store.TelegramChat{
		ChatID:               9001,
		FirstName:            "Edson",
		ActiveConversationID: "conv-1",
	})

	img := filepath.Join(tmp, "grafico.png")
	_ = os.WriteFile(img, []byte("fake-png"), 0600)

	handler := srv.Handler()
	doPost := func(path string, body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		req.Header.Set("X-Gemini-Token", "tok-media")
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}

	// 1. Chat não autorizado deve falhar
	rrDenied := doPost("/api/telegram/send-media", map[string]any{
		"chatId":   77777,
		"filePath": img,
	})
	if rrDenied.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400 para chat fora da allowlist, obteve %d", rrDenied.Code)
	}

	// 2. Chat autorizado recebe mídia e marca arquivo para dedup
	rrOK := doPost("/api/telegram/send-media", map[string]any{
		"conversationId": "conv-1",
		"filePath":       img,
		"caption":        "Gráfico pronto",
	})
	if rrOK.Code != http.StatusOK {
		t.Fatalf("send-media falhou: %d (%s)", rrOK.Code, rrOK.Body.String())
	}

	remaining := srv.filterUndeliveredTelegramMedia("conv-1", []string{img})
	if len(remaining) != 0 {
		t.Fatalf("arquivo já entregue deveria ser filtrado para evitar duplicata, sobrou %v", remaining)
	}

	// 3. send-message também envia ao chat resolvido automaticamente
	rrMsg := doPost("/api/telegram/send-message", map[string]any{
		"conversationId": "conv-1",
		"text":           "Progresso 50%",
	})
	if rrMsg.Code != http.StatusOK {
		t.Fatalf("send-message falhou: %d (%s)", rrMsg.Code, rrMsg.Body.String())
	}

	tgMu.Lock()
	joined := strings.Join(tgMethods, ",")
	tgMu.Unlock()
	if !strings.Contains(joined, "sendPhoto") || !strings.Contains(joined, "sendMessage") {
		t.Fatalf("esperava chamadas sendPhoto e sendMessage, obteve: %s", joined)
	}
}

func TestCollectTurnMediaFiles_FiltersUserAttachmentsAndSourceCode(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	ws := filepath.Join(tmp, "ws")
	attDir := filepath.Join(tmp, ".geminidesktop", "attachments")
	_ = os.MkdirAll(ws, 0755)
	_ = os.MkdirAll(attDir, 0755)

	st, err := store.NewStore(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatalf("store falhou: %v", err)
	}
	defer st.Close()

	srv := NewServerV2(nil, ws, nil, st)
	turnStart := time.Now()

	_ = st.CreateConversation(&store.Conversation{
		ID:    "c1",
		Agent: "acp",
		CWD:   ws,
	})

	inboundAtt := filepath.Join(attDir, "tg-1-voice.ogg")
	_ = os.WriteFile(inboundAtt, []byte("ogg"), 0600)

	goSource := filepath.Join(ws, "main.go")
	_ = os.WriteFile(goSource, []byte("package main"), 0600)

	outChart := filepath.Join(ws, "chart.png")
	_ = os.WriteFile(outChart, []byte("png"), 0600)

	outPDF := filepath.Join(tmp, "relatorio-externo.pdf")
	_ = os.WriteFile(outPDF, []byte("pdf"), 0600)

	reply := "Arquivo recebido: " + inboundAtt + "\nRelatório pronto: [PDF](file://" + outPDF + ")"
	collected := srv.collectTurnMediaFiles("c1", turnStart, reply, nil)

	joined := strings.Join(collected, "|")
	if !strings.Contains(joined, outChart) || !strings.Contains(joined, outPDF) {
		t.Fatalf("esperava chart.png e relatorio-externo.pdf, obteve: %v", collected)
	}
	if strings.Contains(joined, goSource) {
		t.Fatalf("não deveria enviar código-fonte .go automaticamente: %v", collected)
	}
	if strings.Contains(joined, inboundAtt) {
		t.Fatalf("não deveria reenviar anexo do usuário em attachments/: %v", collected)
	}
}

func TestTelegramChatManagementAndAttachmentCleanup(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	ws := filepath.Join(tmp, "ws-alt")
	_ = os.MkdirAll(ws, 0755)
	attDir := filepath.Join(tmp, ".geminidesktop", "attachments")
	_ = os.MkdirAll(attDir, 0755)

	st, err := store.NewStore(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatalf("store falhou: %v", err)
	}
	defer st.Close()

	var tgMu sync.Mutex
	var tgCalls []string
	mockTG := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tgMu.Lock()
		tgCalls = append(tgCalls, r.URL.Path)
		tgMu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": telegram.User{ID: 1, IsBot: true, Username: "tg_bot"}})
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": []any{}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": telegram.Message{MessageID: 1}})
		}
	}))
	defer mockTG.Close()

	srv := NewServerV2(nil, tmp, nil, st)
	srv.SetSessionToken("tok-admin")
	srv.telegramBot = telegram.NewBot(st, srv, mockTG.URL)
	srv.telegramBot.ApplyConfig(config.TelegramConfig{
		Enabled:  true,
		BotToken: "123:ABC",
	}, tmp, config.ExecutionModeAsk)
	defer srv.telegramBot.Stop()

	_ = st.UpsertTelegramChat(&store.TelegramChat{
		ChatID:        5001,
		FirstName:     "Edson",
		ExecutionMode: config.ExecutionModeAsk,
	})

	handler := srv.Handler()
	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req.Header.Set("X-Gemini-Token", "tok-admin")
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}

	// 1. PATCH /api/telegram/chats/{chatId}
	rrPatch := doReq(http.MethodPatch, "/api/telegram/chats/5001", map[string]any{
		"defaultCwd":    ws,
		"executionMode": "full",
		"modelId":       "gemini-2.5-pro",
	})
	if rrPatch.Code != http.StatusOK {
		t.Fatalf("PATCH chat falhou: %d (%s)", rrPatch.Code, rrPatch.Body.String())
	}
	ch, err := st.GetTelegramChat(5001)
	if err != nil {
		t.Fatalf("chat não encontrado: %v", err)
	}
	if ch.DefaultCWD != ws || ch.ExecutionMode != "full" || ch.ModelID != "gemini-2.5-pro" {
		t.Fatalf("chat não atualizado corretamente: %+v", ch)
	}

	// 2. POST /api/telegram/chats/{chatId}/test
	rrTest := doReq(http.MethodPost, "/api/telegram/chats/5001/test", map[string]any{})
	if rrTest.Code != http.StatusOK {
		t.Fatalf("POST test falhou: %d (%s)", rrTest.Code, rrTest.Body.String())
	}
	tgMu.Lock()
	joined := strings.Join(tgCalls, ",")
	tgMu.Unlock()
	if !strings.Contains(joined, "sendMessage") {
		t.Fatalf("esperava sendMessage de teste, obteve %v", tgCalls)
	}

	// 3. Limpeza de anexos (>7d vs all)
	oldFile := filepath.Join(attDir, "tg-antigo.ogg")
	newFile := filepath.Join(attDir, "tg-novo.png")
	_ = os.WriteFile(oldFile, []byte("old-bytes"), 0600)
	_ = os.WriteFile(newFile, []byte("new-bytes"), 0600)
	oldTime := time.Now().Add(-8 * 24 * time.Hour)
	_ = os.Chtimes(oldFile, oldTime, oldTime)

	rrCleanOld := doReq(http.MethodPost, "/api/telegram/attachments/cleanup", map[string]any{"all": false})
	if rrCleanOld.Code != http.StatusOK {
		t.Fatalf("cleanup >7d falhou: %d (%s)", rrCleanOld.Code, rrCleanOld.Body.String())
	}
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("arquivo antigo deveria ter sido removido")
	}
	if _, err := os.Stat(newFile); err != nil {
		t.Fatalf("arquivo recente deveria ser preservado: %v", err)
	}

	rrCleanAll := doReq(http.MethodPost, "/api/telegram/attachments/cleanup", map[string]any{"all": true})
	if rrCleanAll.Code != http.StatusOK {
		t.Fatalf("cleanup all falhou: %d (%s)", rrCleanAll.Code, rrCleanAll.Body.String())
	}
	if _, err := os.Stat(newFile); !os.IsNotExist(err) {
		t.Fatalf("arquivo recente deveria ter sido removido com all=true")
	}
}
