package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/edsonmsantos/browser-bridge/crxsign"
	"github.com/edsonmsantos/browser-bridge/policymgr"
	"github.com/edsonmsantos/browser-bridge/relay"
)

// DoctorOptions parâmetros para execução do doctor.
type DoctorOptions struct {
	Port int
	Dir  string
	JSON bool
}

// DoctorReport encapsula o checklist completo do doctor.
type DoctorReport struct {
	DaemonMode          string            `json:"daemon_mode"`
	Port                int               `json:"port"`
	ExtensionConnected  *bool             `json:"extension_connected"`
	ExtensionVersion    string            `json:"extension_version,omitempty"`
	ExtensionIDExpected string            `json:"extension_id_expected"`
	Policies            map[string]string `json:"policies"`
	AgyPath             string            `json:"agy_path"`
	TokenPresent        bool              `json:"token_present"`
	RequireToken        bool              `json:"require_token"`
}

// RunDoctorDiagnostics executa o diagnóstico completo dos componentes do Browser Bridge.
func RunDoctorDiagnostics(opts DoctorOptions) DoctorReport {
	port := opts.Port
	if port <= 0 {
		port = relay.PortFromEnv()
	}

	report := DoctorReport{
		Port:                port,
		DaemonMode:          "offline",
		ExtensionIDExpected: crxsign.ExtensionID(),
		Policies:            make(map[string]string),
	}

	// 1. Checa token e configuração
	cfg := loadAppConfig(opts.Dir)
	report.RequireToken = cfg.RequireToken

	tokenFile := filepath.Join(relay.BaseDir(), "token.txt")
	if data, err := os.ReadFile(tokenFile); err == nil && len(data) > 0 {
		report.TokenPresent = true
	} else if os.Getenv("BROWSER_BRIDGE_TOKEN") != "" {
		report.TokenPresent = true
	}

	token, _ := relay.LoadOrCreateToken()

	// 2. Consulta estado do daemon via HTTP
	client := &http.Client{Timeout: 800 * time.Millisecond}
	reqURL := fmt.Sprintf("http://127.0.0.1:%d/api/status?token=%s", port, token)
	if resp, err := client.Get(reqURL); err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var bridgeInfo relay.BridgeInfo
			if err := json.NewDecoder(resp.Body).Decode(&bridgeInfo); err == nil {
				report.DaemonMode = bridgeInfo.Mode
				report.ExtensionConnected = bridgeInfo.ExtensionConnected
				if len(bridgeInfo.Extensions) > 0 {
					report.ExtensionVersion = bridgeInfo.Extensions[0].Version
				}
			} else {
				report.DaemonMode = "running"
			}
		}
	}

	// 3. Checa políticas instaladas por navegador
	writer := &policymgr.SystemPolicyWriter{}
	targets := policymgr.GetPolicyTargets(runtime.GOOS, "all")
	installedBrowsers := policymgr.DetectInstalledBrowsers(runtime.GOOS)

	for _, t := range targets {
		configured, _, _ := writer.CheckPolicy(t)
		if configured {
			report.Policies[t.Browser] = "configured"
		} else {
			if installedBrowsers[t.Browser] {
				report.Policies[t.Browser] = "installed_unconfigured"
			} else {
				report.Policies[t.Browser] = "not_installed"
			}
		}
	}

	// 4. Checa presença do agy no PATH
	if p, err := exec.LookPath("agy"); err == nil {
		report.AgyPath = p
	} else {
		home, _ := os.UserHomeDir()
		agyLocal := filepath.Join(home, ".local", "bin", "agy")
		if _, err := os.Stat(agyLocal); err == nil {
			report.AgyPath = agyLocal
		}
	}

	return report
}

// PrintDoctorText exibe o relatório formatado em texto para o usuário.
func PrintDoctorText(report DoctorReport) {
	fmt.Printf("=== Browser Bridge Doctor (v%s) ===\n", AppVersion)

	// Daemon
	if report.DaemonMode != "offline" {
		fmt.Printf("✔ Modo do daemon: %s (porta %d)\n", report.DaemonMode, report.Port)
	} else {
		fmt.Printf("✖ Modo do daemon: offline (porta %d)\n", report.Port)
	}

	// Extensão
	if report.ExtensionConnected != nil && *report.ExtensionConnected {
		ver := report.ExtensionVersion
		if ver == "" {
			ver = "conectada"
		}
		fmt.Printf("✔ Extensão do navegador: ativa (v%s)\n", ver)
	} else {
		fmt.Printf("✖ Extensão do navegador: desconectada\n")
	}

	// ID esperado
	fmt.Printf("✔ ID da extensão esperado: %s\n", report.ExtensionIDExpected)

	// Políticas por navegador
	for browser, status := range report.Policies {
		switch status {
		case "configured":
			fmt.Printf("✔ Política %-8s: configurada (normal_installed)\n", browser)
		case "installed_unconfigured":
			fmt.Printf("⚠ Política %-8s: navegador instalado, política ausente (rode: browser-bridge install browsers --browser %s)\n", browser, browser)
		default:
			fmt.Printf("- Política %-8s: navegador não detectado\n", browser)
		}
	}

	// agy no PATH
	if report.AgyPath != "" {
		fmt.Printf("✔ agy no PATH: %s\n", report.AgyPath)
	} else {
		fmt.Printf("⚠ agy no PATH: não encontrado (CLI antigravity ausente)\n")
	}

	// Token e autenticação
	tokenStatus := "ausente"
	if report.TokenPresent {
		tokenStatus = "presente"
	}
	reqStatus := "opcional"
	if report.RequireToken {
		reqStatus = "obrigatório (requireToken=true)"
	}
	fmt.Printf("✔ Token de segurança: %s (modo: %s)\n", tokenStatus, reqStatus)
}
