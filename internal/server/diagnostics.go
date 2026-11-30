package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"geminidesktop-go/internal/updater"
)

// DiagnosticsResponse agrega informações sobre o estado do backend e do agente ACP
type DiagnosticsResponse struct {
	AgentBinary         string  `json:"agentBinary"`
	AgentFound          bool    `json:"agentFound"`
	AgentAlive          bool    `json:"agentAlive"`
	AgentAuthenticated  bool    `json:"agentAuthenticated"`
	AgentAuthDetermined bool    `json:"agentAuthDetermined"`
	AgentAccount        *string `json:"agentAccount"`
	GoogleEmail         *string `json:"googleEmail"`
	DbOk                bool    `json:"dbOk"`
	Port                int     `json:"port"`
	AppVersion          string  `json:"appVersion"`
	OS                  string  `json:"os"`
	Arch                string  `json:"arch"`
	GoVersion           string  `json:"goVersion"`
	DeveloperMode       bool    `json:"developerMode"`
	UpdateChannel       string  `json:"updateChannel"`
	Report              string  `json:"report"`
}

// GET /api/diagnostics
func (s *Server) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	binary := s.agentBinary
	found := false
	if binary != "" {
		if _, err := exec.LookPath(binary); err == nil {
			found = true
		}
	}

	alive := false
	if s.client != nil && s.client.IsAlive() {
		alive = true
	}

	port := s.port
	if port <= 0 {
		port = 8399
	}

	appVersion := updater.AppVersion
	osName := runtime.GOOS
	archName := runtime.GOARCH
	goVer := runtime.Version()
	devMode := s.IsDeveloperMode()
	updateChannel := s.GetUpdateChannel()

	emailPtr := s.readActiveGoogleEmail()

	authStatus := s.agentAuthStatus()
	var accountPtr *string
	if authStatus.Account != "" {
		account := authStatus.Account
		accountPtr = &account
		if emailPtr == nil {
			emailPtr = accountPtr
		}
	}

	reportBuilder := &strings.Builder{}
	reportBuilder.WriteString("### Gemini Desktop — Relatório de Diagnóstico\n\n")
	reportBuilder.WriteString(fmt.Sprintf("- **Versão da Aplicação:** `%s`\n", appVersion))
	reportBuilder.WriteString(fmt.Sprintf("- **Ambiente:** `%s/%s` (Go `%s`)\n", osName, archName, goVer))
	reportBuilder.WriteString(fmt.Sprintf("- **Porta do Servidor:** `%d`\n", port))
	reportBuilder.WriteString(fmt.Sprintf("- **Modo Desenvolvedor:** `%v`\n", devMode))
	reportBuilder.WriteString(fmt.Sprintf("- **Canal de Atualização:** `%s`\n", updateChannel))
	reportBuilder.WriteString(fmt.Sprintf("- **Agente ACP:** `%s` (Encontrado: `%v`, Em execução: `%v`)\n", binary, found, alive))
	authLine := "não verificado"
	if authStatus.Determined {
		if authStatus.Authenticated {
			authLine = "autenticado"
			if authStatus.Source != "" {
				authLine += " (" + authStatus.Source + ")"
			}
		} else {
			authLine = "deslogado"
		}
	}
	reportBuilder.WriteString(fmt.Sprintf("- **Autenticação do Agente:** `%s`\n", authLine))
	reportBuilder.WriteString(fmt.Sprintf("- **Banco SQLite:** `%v`\n", s.store != nil))
	if s.browserBridgePort > 0 {
		reportBuilder.WriteString(fmt.Sprintf("- **Browser Bridge:** Porta `%d`\n", s.browserBridgePort))
	}
	if emailPtr != nil && *emailPtr != "" {
		reportBuilder.WriteString("- **Conta Google:** `[configurada - oculta no relatório de suporte]`\n")
	} else {
		reportBuilder.WriteString("- **Conta Google:** `[nenhuma]`\n")
	}
	reportBuilder.WriteString(fmt.Sprintf("- **Timestamp:** `%s`\n", time.Now().UTC().Format(time.RFC3339)))

	resp := DiagnosticsResponse{
		AgentBinary:         binary,
		AgentFound:          found,
		AgentAlive:          alive,
		AgentAuthenticated:  authStatus.Authenticated,
		AgentAuthDetermined: authStatus.Determined,
		AgentAccount:        accountPtr,
		GoogleEmail:         emailPtr,
		DbOk:                s.store != nil,
		Port:                port,
		AppVersion:          appVersion,
		OS:                  osName,
		Arch:                archName,
		GoVersion:           goVer,
		DeveloperMode:       devMode,
		UpdateChannel:       updateChannel,
		Report:              reportBuilder.String(),
	}

	_ = json.NewEncoder(w).Encode(resp)
}

// readActiveGoogleEmail é helper compartilhado entre handleAgentInfo e handleDiagnostics
func (s *Server) readActiveGoogleEmail() *string {
	path := s.googleAccountsPath
	if path == "" {
		home, err := os.UserHomeDir()
		if err == nil {
			path = filepath.Join(home, ".gemini", "google_accounts.json")
		}
	}
	if path == "" {
		return nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	var parsed struct {
		Active string `json:"active"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil || strings.TrimSpace(parsed.Active) == "" {
		return nil
	}

	email := strings.TrimSpace(parsed.Active)
	return &email
}
