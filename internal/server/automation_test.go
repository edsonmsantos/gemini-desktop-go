package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"geminidesktop-go/internal/store"
)

func TestSchedulesHTTP_CRUD(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.NewStore(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatalf("erro ao abrir store: %v", err)
	}
	defer st.Close()

	srv := NewServerV2(nil, tmp, nil, st)
	srv.SetSessionToken("tok-123")
	handler := srv.Handler()

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("X-Gemini-Token", "tok-123")
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}

	// 1. Rejeita expressão cron inválida
	rrBad := doReq(http.MethodPost, "/api/schedules", map[string]any{
		"name":         "Invalida",
		"prompt":       "Oi",
		"scheduleExpr": "bad cron",
	})
	if rrBad.Code != http.StatusBadRequest {
		t.Fatalf("esperava 400 para cron inválido, obteve %d (%s)", rrBad.Code, rrBad.Body.String())
	}

	// 2. Cria tarefa válida
	rrCreate := doReq(http.MethodPost, "/api/schedules", map[string]any{
		"name":              "Resumo matinal",
		"prompt":            "Verificar pendências",
		"cwd":               tmp,
		"executionMode":     "full",
		"scheduleExpr":      "0 8 * * *",
		"reuseConversation": true,
		"notifyTelegram":    true,
	})
	if rrCreate.Code != http.StatusCreated {
		t.Fatalf("esperava 201, obteve %d (%s)", rrCreate.Code, rrCreate.Body.String())
	}
	var created store.ScheduledTask
	if err := json.NewDecoder(rrCreate.Body).Decode(&created); err != nil {
		t.Fatalf("decode falhou: %v", err)
	}
	if created.ID == "" || created.NextRunAt <= 0 || !created.Enabled {
		t.Fatalf("tarefa criada inválida: %+v", created)
	}

	// 3. Toggle pausa/ativa
	rrToggle := doReq(http.MethodPost, "/api/schedules/"+created.ID+"/toggle", map[string]any{"enabled": false})
	if rrToggle.Code != http.StatusOK {
		t.Fatalf("toggle falhou: %d", rrToggle.Code)
	}
	var toggled store.ScheduledTask
	_ = json.NewDecoder(rrToggle.Body).Decode(&toggled)
	if toggled.Enabled || toggled.NextRunAt != 0 {
		t.Fatalf("esperava tarefa pausada com nextRunAt=0, obteve %+v", toggled)
	}

	// 4. Lista histórico (vazio) e remove tarefa
	rrRuns := doReq(http.MethodGet, "/api/schedules/"+created.ID+"/runs", nil)
	if rrRuns.Code != http.StatusOK {
		t.Fatalf("list runs falhou: %d", rrRuns.Code)
	}
	rrDel := doReq(http.MethodDelete, "/api/schedules/"+created.ID, nil)
	if rrDel.Code != http.StatusOK {
		t.Fatalf("delete falhou: %d", rrDel.Code)
	}
}

func TestTelegramHTTP_ConfigPairingAndMasking(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.NewStore(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatalf("erro ao abrir store: %v", err)
	}
	defer st.Close()

	srv := NewServerV2(nil, tmp, nil, st)
	srv.SetConfigPath(filepath.Join(tmp, "config.json"))
	srv.SetSessionToken("tok-123")
	handler := srv.Handler()

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("X-Gemini-Token", "tok-123")
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}

	// 1. Configura token (enabled=false para não fazer chamada externa à API do Telegram)
	rrCfg := doReq(http.MethodPost, "/api/telegram/config", map[string]any{
		"enabled":              false,
		"botToken":             "123456789:SECRET_TEST_TOKEN_9876",
		"defaultCwd":           tmp,
		"defaultExecutionMode": "full",
	})
	if rrCfg.Code != http.StatusOK {
		t.Fatalf("config falhou: %d (%s)", rrCfg.Code, rrCfg.Body.String())
	}
	bodyStr := rrCfg.Body.String()
	if bytes.Contains(rrCfg.Body.Bytes(), []byte("SECRET_TEST_TOKEN_9876")) {
		t.Fatalf("resposta HTTP não deve vazar o token completo: %s", bodyStr)
	}

	// 2. Gera código de pareamento
	rrPair := doReq(http.MethodPost, "/api/telegram/pairing-code", nil)
	if rrPair.Code != http.StatusOK {
		t.Fatalf("pairing-code falhou: %d", rrPair.Code)
	}
	var pairResp struct {
		Code      string `json:"code"`
		ExpiresAt int64  `json:"expiresAt"`
	}
	_ = json.NewDecoder(rrPair.Body).Decode(&pairResp)
	if pairResp.Code == "" || pairResp.ExpiresAt <= 0 {
		t.Fatalf("pairing-code inválido: %+v", pairResp)
	}

	// 3. Vincula chat na store e revoga via DELETE HTTP
	_ = st.UpsertTelegramChat(&store.TelegramChat{ChatID: 555123, Username: "teste", FirstName: "Teste"})
	rrDel := doReq(http.MethodDelete, "/api/telegram/chats/555123", nil)
	if rrDel.Code != http.StatusOK {
		t.Fatalf("delete chat falhou: %d", rrDel.Code)
	}
	if _, err := st.GetTelegramChat(555123); err == nil {
		t.Fatalf("chat deveria ter sido removido")
	}
}
