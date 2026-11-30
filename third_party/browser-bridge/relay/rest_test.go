package relay_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/edsonmsantos/browser-bridge/approval"
	"github.com/edsonmsantos/browser-bridge/cachestore"
	"github.com/edsonmsantos/browser-bridge/relay"
)

func TestREST_AuthAndEndpoints(t *testing.T) {
	tempDir := t.TempDir()
	cm, err := cachestore.NewCacheManager(tempDir)
	if err != nil {
		t.Fatalf("falha ao criar CacheManager: %v", err)
	}
	defer cm.Close()

	appr := approval.NewManagerWithConfig(approval.Config{Mode: "ask"})
	token := "secure-token-12345"

	getInfo := func() relay.BridgeInfo {
		connected := true
		return relay.BridgeInfo{
			Mode:               "primary",
			Port:               9223,
			ExtensionConnected: &connected,
			ApprovalsPending:   appr.PendingCount(),
		}
	}

	handler := relay.NewRESTHandler(token, "0.2.0", cm, appr, getInfo)

	// 1. Testa 401 em todas as rotas da API sem token
	apiRoutes := []struct {
		method string
		path   string
	}{
		{"GET", "/api/stats"},
		{"GET", "/api/query"},
		{"GET", "/api/entry?id=1"},
		{"GET", "/api/image?id=1"},
		{"POST", "/api/delete?id=1"},
		{"POST", "/api/clean-expired"},
		{"POST", "/api/clear-all"},
		{"GET", "/api/status"},
		{"GET", "/api/approvals"},
		{"POST", "/api/approvals/abc"},
	}

	for _, rt := range apiRoutes {
		req := httptest.NewRequest(rt.method, rt.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Errorf("esperava 401 para rota %s %s sem token, obteve %d", rt.method, rt.path, rec.Code)
		}
		if cors := rec.Header().Get("Access-Control-Allow-Origin"); cors != "" {
			t.Errorf("rota %s não deve conter Access-Control-Allow-Origin:*, obteve %q", rt.path, cors)
		}
	}

	// 2. /api/status funciona com Bearer token
	req := httptest.NewRequest("GET", "/api/status", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200 no /api/status com Bearer token, obteve %d", rec.Code)
	}
	var statusResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &statusResp); err != nil {
		t.Fatalf("erro decodificando status: %v", err)
	}
	if statusResp["version"] != "0.2.0" || statusResp["mode"] != "primary" {
		t.Fatalf("resposta inesperada do status: %+v", statusResp)
	}

	// 3. /api/query funciona com ?token=
	req = httptest.NewRequest("GET", "/api/query?token="+token, nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200 no /api/query com query token, obteve %d", rec.Code)
	}

	// 4. /cache retorna HTML
	req = httptest.NewRequest("GET", "/cache?token="+token, nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200 no /cache, obteve %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "<!DOCTYPE html>") {
		t.Fatalf("esperava HTML no dashboard /cache")
	}
}
