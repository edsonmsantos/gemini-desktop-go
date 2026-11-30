package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"geminidesktop-go/internal/logger"
	"geminidesktop-go/internal/updater"
)

func TestUpdater_StatusAndCheck(t *testing.T) {
	srv := NewServer(nil, t.TempDir(), nil)

	// 1. GET /api/updater/status inicial (idle)
	req := httptest.NewRequest(http.MethodGet, "/api/updater/status", nil)
	rec := httptest.NewRecorder()
	srv.mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("esperava status 200, obteve %d", rec.Code)
	}

	var res map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("falha ao decodificar resposta: %v", err)
	}
	if res["status"] != "idle" {
		t.Errorf("esperava status idle, obteve %v", res["status"])
	}

	// 2. SetCheckUpdateFunc e POST /api/updater/check
	srv.SetCheckUpdateFunc(func() (*updater.UpdateInfo, error) {
		return &updater.UpdateInfo{
			Version: "0.9.9",
			URL:     "http://example.com/update",
			SHA256:  "abc123",
			Size:    1024,
		}, nil
	})

	checkReq := httptest.NewRequest(http.MethodPost, "/api/updater/check", nil)
	checkRec := httptest.NewRecorder()
	srv.mux.ServeHTTP(checkRec, checkReq)

	if checkRec.Code != http.StatusOK {
		t.Fatalf("esperava status 200, obteve %d", checkRec.Code)
	}

	var checkRes map[string]interface{}
	if err := json.Unmarshal(checkRec.Body.Bytes(), &checkRes); err != nil {
		t.Fatalf("falha ao decodificar resposta: %v", err)
	}
	upMap, ok := checkRes["update"].(map[string]interface{})
	if !ok || upMap["version"] != "0.9.9" {
		t.Errorf("esperava versão 0.9.9 no retorno do check, obteve %v", checkRes["update"])
	}
}

func TestLogs_PathTailAndReveal(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)
	t.Setenv("APPDATA", tmpDir)

	logPath, err := logger.Init("0.5.3-logtest")
	if err != nil {
		t.Fatalf("falha ao iniciar logger: %v", err)
	}

	srv := NewServer(nil, t.TempDir(), nil)

	var openedPath string
	srv.openFunc = func(p string) error {
		openedPath = p
		return nil
	}

	// 1. GET /api/logs/path
	reqPath := httptest.NewRequest(http.MethodGet, "/api/logs/path", nil)
	recPath := httptest.NewRecorder()
	srv.mux.ServeHTTP(recPath, reqPath)

	if recPath.Code != http.StatusOK {
		t.Fatalf("esperava status 200, obteve %d", recPath.Code)
	}

	var pathRes map[string]string
	_ = json.Unmarshal(recPath.Body.Bytes(), &pathRes)
	if pathRes["logPath"] != logPath {
		t.Errorf("esperava logPath=%s, obteve %s", logPath, pathRes["logPath"])
	}

	// 2. GET /api/logs/tail
	reqTail := httptest.NewRequest(http.MethodGet, "/api/logs/tail", nil)
	recTail := httptest.NewRecorder()
	srv.mux.ServeHTTP(recTail, reqTail)

	if recTail.Code != http.StatusOK {
		t.Fatalf("esperava status 200, obteve %d", recTail.Code)
	}
	var tailRes map[string]interface{}
	_ = json.Unmarshal(recTail.Body.Bytes(), &tailRes)
	content, _ := tailRes["content"].(string)
	if !strings.Contains(content, "0.5.3-logtest") {
		t.Errorf("tail não contém o cabeçalho esperado: %s", content)
	}

	// 3. POST /api/logs/reveal
	reqReveal := httptest.NewRequest(http.MethodPost, "/api/logs/reveal", nil)
	recReveal := httptest.NewRecorder()
	srv.mux.ServeHTTP(recReveal, reqReveal)

	if recReveal.Code != http.StatusOK {
		t.Fatalf("esperava status 200, obteve %d", recReveal.Code)
	}
	expectedDir := filepath.Dir(logPath)
	if openedPath != expectedDir {
		t.Errorf("esperava openedPath=%s, obteve %s", expectedDir, openedPath)
	}
}
