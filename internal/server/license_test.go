package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"geminidesktop-go/internal/license"
)

func newLicenseTestServer(t *testing.T, state license.State) *Server {
	t.Helper()
	srv := NewServerV2(nil, t.TempDir(), nil, nil)
	srv.SetLicenseFunc(func() license.State { return state })
	return srv
}

func TestLicenseEndpointReportsState(t *testing.T) {
	srv := newLicenseTestServer(t, license.State{
		Determined: true,
		Licensed:   true,
		Email:      "dev@example.com",
		Plan:       "default",
	})

	rec := httptest.NewRecorder()
	srv.handleLicense(rec, httptest.NewRequest(http.MethodGet, "/api/license", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("esperava 200, obteve %d", rec.Code)
	}

	var state license.State
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
	if !state.Licensed || state.Email != "dev@example.com" {
		t.Fatalf("estado inesperado: %+v", state)
	}
}

func TestRequireLicensedBlocksWithoutLicense(t *testing.T) {
	srv := newLicenseTestServer(t, license.State{
		Determined: true,
		Licensed:   false,
		Reason:     license.ReasonNotLicensed,
		Email:      "dev@example.com",
	})

	rec := httptest.NewRecorder()
	if srv.requireLicensed(rec) {
		t.Fatal("esperava bloqueio sem licença")
	}
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("esperava 412, obteve %d", rec.Code)
	}

	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
	if payload["code"] != "license_not_licensed" {
		t.Fatalf("código inesperado: %q", payload["code"])
	}
	if payload["reason"] != license.ReasonNotLicensed {
		t.Fatalf("motivo inesperado: %q", payload["reason"])
	}
}

func TestRequireLicensedAllowsLicensed(t *testing.T) {
	srv := newLicenseTestServer(t, license.State{Determined: true, Licensed: true})
	rec := httptest.NewRecorder()
	if !srv.requireLicensed(rec) {
		t.Fatal("licença válida não deveria bloquear")
	}
}

func TestRequireLicensedAllowsIndetermined(t *testing.T) {
	srv := newLicenseTestServer(t, license.State{Determined: false})
	rec := httptest.NewRecorder()
	if !srv.requireLicensed(rec) {
		t.Fatal("estado indeterminado não deveria bloquear")
	}
}

func TestRequireLicensedStillBlocksInDeveloperMode(t *testing.T) {
	srv := newLicenseTestServer(t, license.State{
		Determined: true,
		Licensed:   false,
		Reason:     license.ReasonNotLicensed,
	})
	srv.SetDeveloperMode(true)

	rec := httptest.NewRecorder()
	if srv.requireLicensed(rec) {
		t.Fatal("modo desenvolvedor não deve liberar uso sem licença")
	}
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("esperava 412, obteve %d", rec.Code)
	}
}

func TestHandleLicenseResolvesWhenNotYetDetermined(t *testing.T) {
	srv := NewServerV2(nil, t.TempDir(), nil, nil)
	v := license.New(license.Options{
		BaseURL:  "",
		DeviceID: "device-srv-test",
	})
	srv.SetLicenseVerifier(v)

	rec := httptest.NewRecorder()
	srv.handleLicense(rec, httptest.NewRequest(http.MethodGet, "/api/license", nil))

	var state license.State
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatalf("JSON inválido: %v", err)
	}
	if !state.Determined || !state.Blocked() {
		t.Fatalf("esperava resolução imediata e fail-closed, obteve %+v", state)
	}
}

func TestNoVerifierDoesNotBlock(t *testing.T) {
	srv := NewServerV2(nil, t.TempDir(), nil, nil)
	if srv.licenseBlocked() {
		t.Fatal("sem verificador configurado não deve bloquear")
	}
}
