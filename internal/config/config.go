package config

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"geminidesktop-go/internal/acp"
	"log"
	"time"
)

// AgentConfig define o comando e argumentos para execução do agente ACP
type AgentConfig struct {
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
}

// Config representa as configurações locais do Gemini Desktop
type Config struct {
	Agent                      AgentConfig `json:"agent"`
	CLIPath                    string      `json:"cliPath,omitempty"` // Mantido para retrocompatibilidade
	DefaultCWD                 string      `json:"defaultCwd"`
	Port                       int         `json:"port"`
	TempWorkspacesDir          string      `json:"tempWorkspacesDir,omitempty"`
	Notifications              *bool       `json:"notifications,omitempty"` // nil = habilitado (default)
	TurnTimeoutSec             *int        `json:"turnTimeoutSec,omitempty"`
	BrowserBridgePort          int         `json:"browserBridgePort,omitempty"`
	BrowserBridgeTokenPath     string      `json:"browserBridgeTokenPath,omitempty"`
	BrowserBridgeInProcess     *bool       `json:"browserBridgeInProcess,omitempty"`
	BrowserBridgeUpdateBaseURL string      `json:"browserBridgeUpdateBaseURL,omitempty"`
	UpdateBaseURL              string      `json:"updateBaseURL,omitempty"`
	AutoUpdateCheck            *bool       `json:"autoUpdateCheck,omitempty"` // nil = habilitado (default true)
	UpdateChannel              string      `json:"updateChannel,omitempty"`   // "stable" (default) ou "dev"
	LicenseBaseURL             string      `json:"licenseBaseURL,omitempty"`  // vazio usa updateBaseURL
	LicenseRequiredFlag        *bool       `json:"licenseRequired,omitempty"` // nil = true
	DeveloperMode              *bool       `json:"developerMode,omitempty"`   // nil ou false = desligado (default), true = ligado
	ScreenshotsBaseDir         string      `json:"screenshotsBaseDir,omitempty"`
	UserSkillsDir              string         `json:"userSkillsDir,omitempty"`
	DefaultExecutionMode       string         `json:"defaultExecutionMode,omitempty"` // "ask" (padrão) ou "full"
	Telegram                   TelegramConfig `json:"telegram,omitempty"`
}

// TelegramConfig armazena a configuração do bot de acesso remoto via Telegram.
type TelegramConfig struct {
	Enabled              bool   `json:"enabled"`
	BotToken             string `json:"botToken,omitempty"`
	DefaultCWD           string `json:"defaultCwd,omitempty"`
	DefaultExecutionMode string `json:"defaultExecutionMode,omitempty"`
}

// GetTelegramExecutionMode retorna o modo de execução padrão das sessões do bot.
func (c *Config) GetTelegramExecutionMode() string {
	if c != nil && IsValidExecutionMode(c.Telegram.DefaultExecutionMode) {
		return c.Telegram.DefaultExecutionMode
	}
	return c.GetDefaultExecutionMode()
}

// ExecutionModeAsk, ExecutionModeFull e ExecutionModeTotal são os valores
// aceitos em DefaultExecutionMode.
const (
	ExecutionModeAsk   = "ask"   // pergunta sempre (modo "default" do agente)
	ExecutionModeFull  = "full"  // acesso completo (modo "auto" do agente)
	ExecutionModeTotal = "total" // acesso total: auto-aprova TODA permissão
)

// IsValidExecutionMode informa se o valor é um tipo de execução conhecido.
func IsValidExecutionMode(mode string) bool {
	return mode == ExecutionModeAsk || mode == ExecutionModeFull || mode == ExecutionModeTotal
}

// GetDefaultExecutionMode normaliza o modo de execução padrão ("ask" por padrão).
func (c *Config) GetDefaultExecutionMode() string {
	if c == nil {
		return ExecutionModeAsk
	}
	if IsValidExecutionMode(c.DefaultExecutionMode) {
		return c.DefaultExecutionMode
	}
	return ExecutionModeAsk
}

// AgentModeForExecution traduz o tipo de execução para o ID de modo do ACP.
// "full" e "total" usam "auto" (o mais permissivo do agy); "ask" usa "default".
func AgentModeForExecution(execMode string) string {
	if execMode == ExecutionModeFull || execMode == ExecutionModeTotal {
		return "auto"
	}
	return "default"
}

// AutoApprovePermissions indica se as permissões devem ser aceitas sozinhas.
func AutoApprovePermissions(execMode string) bool {
	return execMode == ExecutionModeTotal
}

// IsDeveloperMode retorna se o modo desenvolvedor está ativo (default false)
func (c *Config) IsDeveloperMode() bool {
	return c != nil && c.DeveloperMode != nil && *c.DeveloperMode
}

// GetUpdateChannel retorna o canal configurado ("stable" por padrão, ou "dev")
func (c *Config) GetUpdateChannel() string {
	if c == nil || c.UpdateChannel == "" {
		return "stable"
	}
	return c.UpdateChannel
}

// GetScreenshotsBaseDir retorna o diretório base configurado para screenshots
func (c *Config) GetScreenshotsBaseDir() string {
	if c != nil && c.ScreenshotsBaseDir != "" {
		return c.ScreenshotsBaseDir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".geminidesktop", "screenshots")
}

// GetUserSkillsDir retorna o diretório de skills globais do usuário
func (c *Config) GetUserSkillsDir() string {
	if c != nil && c.UserSkillsDir != "" {
		return c.UserSkillsDir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".agents", "skills")
}

// BridgeInProcess retorna se o daemon do browser-bridge deve rodar em-processo (padrão true)
func (c *Config) BridgeInProcess() bool {
	return c == nil || c.BrowserBridgeInProcess == nil || *c.BrowserBridgeInProcess
}

// NotificationsEnabled retorna se notificações nativas de fim de turno estão habilitadas
func (c *Config) NotificationsEnabled() bool {
	return c == nil || c.Notifications == nil || *c.Notifications
}

// AutoUpdateEnabled retorna se a verificação automática de atualizações está habilitada (padrão true)
func (c *Config) AutoUpdateEnabled() bool {
	return c == nil || c.AutoUpdateCheck == nil || *c.AutoUpdateCheck
}

// GetUpdateBaseURL retorna a URL base configurada para o serviço de atualizações.
// Precedência de campos: UpdateBaseURL > BrowserBridgeUpdateBaseURL > "".
func (c *Config) GetUpdateBaseURL() string {
	if c == nil {
		return ""
	}
	if c.UpdateBaseURL != "" {
		return c.UpdateBaseURL
	}
	if c.BrowserBridgeUpdateBaseURL != "" {
		return c.BrowserBridgeUpdateBaseURL
	}
	return ""
}

// GetLicenseBaseURL retorna a URL base usada para validar licenças.
// Precedência: env GEMINI_DESKTOP_LICENSE_URL > LicenseBaseURL >
// GEMINI_DESKTOP_UPDATE_URL > updateBaseURL.
func (c *Config) GetLicenseBaseURL() string {
	if env := strings.TrimSpace(os.Getenv("GEMINI_DESKTOP_LICENSE_URL")); env != "" {
		return env
	}
	if c != nil && strings.TrimSpace(c.LicenseBaseURL) != "" {
		return strings.TrimSpace(c.LicenseBaseURL)
	}
	if env := strings.TrimSpace(os.Getenv("GEMINI_DESKTOP_UPDATE_URL")); env != "" {
		return env
	}
	return c.GetUpdateBaseURL()
}

// LicenseRequired indica se a verificação de licença deve bloquear o uso
// quando a conta não estiver autorizada (padrão true).
func (c *Config) LicenseRequired() bool {
	return c == nil || c.LicenseRequiredFlag == nil || *c.LicenseRequiredFlag
}

// TurnTimeout retorna o timeout configurado para um turno.
// nil -> 900s (padrão); 0 -> 0 (sem limite); > 0 -> segundos; negativo -> 900s.
func (c *Config) TurnTimeout() time.Duration {
	if c == nil || c.TurnTimeoutSec == nil {
		return 900 * time.Second
	}
	sec := *c.TurnTimeoutSec
	if sec < 0 {
		return 900 * time.Second
	}
	if sec == 0 {
		return 0
	}
	return time.Duration(sec) * time.Second
}

// GetBrowserBridgePort retorna a porta da ponte do navegador (padrão 9223)
func (c *Config) GetBrowserBridgePort() int {
	if c != nil && c.BrowserBridgePort > 0 {
		return c.BrowserBridgePort
	}
	return 9223
}

// GetBrowserBridgeTokenPath retorna o caminho configurado ou padrão do token da ponte
func (c *Config) GetBrowserBridgeTokenPath() string {
	if c != nil && c.BrowserBridgeTokenPath != "" {
		return c.BrowserBridgeTokenPath
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".browser-bridge", "token.txt")
}

// GetTempWorkspacesDir retorna o diretório base para workspaces temporários
func (c *Config) GetTempWorkspacesDir() string {
	if c != nil && c.TempWorkspacesDir != "" {
		return c.TempWorkspacesDir
	}
	return filepath.Join(os.TempDir(), "geminidesktop")
}

// DefaultConfig retorna as configurações padrão com autodetecção do agente
func DefaultConfig() *Config {
	cwd, _ := os.Getwd()
	agentCmd := "gemini"
	agentArgs := []string{"--acp"}

	detected, err := acp.FindAgentBinary()
	if err == nil {
		agentCmd = detected
		if derived, errArgs := acp.DeriveAgentArgs(detected); errArgs == nil {
			agentArgs = derived
		}
	}

	return &Config{
		Agent: AgentConfig{
			Command: agentCmd,
			Args:    agentArgs,
		},
		CLIPath:    agentCmd,
		DefaultCWD: cwd,
		Port:       8399,
	}
}

// APIBaseURL retorna a URL base local formatada para a porta informada
func APIBaseURL(port int) string {
	if port <= 0 {
		port = 8399
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

// FormatInjectJS gera o script JavaScript injetado no Webview Wails com a porta real
func FormatInjectJS(port int) string {
	baseURL := APIBaseURL(port)
	return fmt.Sprintf("window.__GMD_API__ = %q; window.__GEMINI_DESKTOP_CONFIG__ = { port: %d, baseUrl: %q };", baseURL, port, baseURL)
}

// FormatInjectJSWithToken gera o script JavaScript injetado no Webview Wails com a porta e o token de sessão
func FormatInjectJSWithToken(port int, token string) string {
	baseURL := APIBaseURL(port)
	return fmt.Sprintf("window.__GMD_API__ = %q; window.__GEMINI_TOKEN__ = %q; window.__GEMINI_DESKTOP_CONFIG__ = { port: %d, baseUrl: %q };", baseURL, token, port, baseURL)
}

func ConfigFilePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".geminidesktop", "config.json"), nil
}

// OnboardingMarkerPath retorna o caminho do arquivo marcador de onboarding concluído
func OnboardingMarkerPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".geminidesktop", "onboarded"), nil
}

// LoadOrInit carrega a configuração ou cria o arquivo com defaults detectados
func LoadOrInit(customPath string) (*Config, error) {
	path := customPath
	if path == "" {
		p, err := ConfigFilePath()
		if err != nil {
			return DefaultConfig(), err
		}
		path = p
	}

	if data, err := os.ReadFile(path); err == nil {
		var cfg Config
		if err := json.Unmarshal(data, &cfg); err != nil {
			// JSON inválido: preserva o arquivo antes de sobrescrever com defaults
			backup := path + ".corrompido-" + time.Now().Format("20060102-150405")
			if rbErr := os.Rename(path, backup); rbErr == nil {
				log.Printf("[aviso] config.json inválido (%v) — original preservado em %s; criando defaults", err, filepath.Base(backup))
			} else {
				log.Printf("[aviso] config.json inválido (%v) e falha ao fazer backup: %v", err, rbErr)
			}
		}
		if err := json.Unmarshal(data, &cfg); err == nil {
			// Retrocompatibilidade: se agent.command estiver vazio mas cliPath existir
			if cfg.Agent.Command == "" && cfg.CLIPath != "" {
				cfg.Agent.Command = cfg.CLIPath
			}
			if cfg.CLIPath == "" && cfg.Agent.Command != "" {
				cfg.CLIPath = cfg.Agent.Command
			}

			// Snapshot para persistir apenas quando a migração mudar algo.
			origCmd := cfg.Agent.Command
			origArgs := append([]string(nil), cfg.Agent.Args...)

			// Autodetecção de args se ausentes
			if len(cfg.Agent.Args) == 0 && cfg.Agent.Command != "" {
				if args, err := acp.DeriveAgentArgs(cfg.Agent.Command); err == nil {
					cfg.Agent.Args = args
				}
			}

			// Config antiga gerada quando nenhum agente existia costuma fixar
			// o default "gemini". Se ele não está disponível mas outro agente
			// (ex.: agy) foi instalado depois, redetecta. Caminhos e comandos
			// customizados são sempre preservados.
			if strings.EqualFold(strings.TrimSpace(cfg.Agent.Command), "gemini") && !commandAvailable(cfg.Agent.Command) {
				if detected, derr := acp.FindAgentBinary(); derr == nil {
					cfg.Agent.Command = detected
					if args, aerr := acp.DeriveAgentArgs(detected); aerr == nil {
						cfg.Agent.Args = args
					}
					cfg.CLIPath = detected
				}
			}

			if cfg.Port == 0 {
				cfg.Port = 8399
			}

			// Persiste a migração (ex.: gemini -> agy) para que o arquivo em
			// disco reflita o agente realmente usado. Falhas não impedem o uso
			// da config em memória.
			if cfg.Agent.Command != origCmd || !slices.Equal(cfg.Agent.Args, origArgs) {
				if serr := cfg.Save(path); serr != nil {
					log.Printf("[aviso] falha ao persistir config migrado: %v", serr)
				} else {
					log.Printf("[config] agente atualizado em disco: %s %v", cfg.Agent.Command, cfg.Agent.Args)
				}
			}

			return &cfg, nil
		}
	}

	// Cria arquivo com defaults se ausente ou inválido
	cfg := DefaultConfig()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return cfg, err
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return cfg, err
	}

	if err := os.WriteFile(path, data, 0600); err != nil {
		log.Printf("[aviso] falha ao escrever config.json: %v", err)
	}
	return cfg, nil
}

// commandAvailable informa se o comando existe no PATH ou como caminho absoluto.
func commandAvailable(cmd string) bool {
	if _, err := exec.LookPath(cmd); err == nil {
		return true
	}
	if fi, err := os.Stat(cmd); err == nil && !fi.IsDir() {
		return true
	}
	return false
}

// Save grava a configuração em disco com garantia atômica (arquivo temporário + rename).
// Se customPath for vazio, salva em ConfigFilePath().
func (c *Config) Save(customPath string) error {
	if c == nil {
		return fmt.Errorf("configuração nula não pode ser salva")
	}
	path := customPath
	if path == "" {
		p, err := ConfigFilePath()
		if err != nil {
			return err
		}
		path = p
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("falha ao criar diretório para config: %w", err)
	}

	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("falha ao serializar config: %w", err)
	}

	tmpFile := filepath.Join(dir, fmt.Sprintf(".config.tmp-%d", time.Now().UnixNano()))
	if err := os.WriteFile(tmpFile, data, 0600); err != nil {
		return fmt.Errorf("falha ao escrever arquivo temporário: %w", err)
	}

	if err := os.Rename(tmpFile, path); err != nil {
		_ = os.Remove(tmpFile)
		return fmt.Errorf("falha ao renomear config temporária para %s: %w", path, err)
	}

	return nil
}

