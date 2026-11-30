package policymgr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// PolicyTarget define o navegador e os destinos da política no Linux ou Windows.
type PolicyTarget struct {
	Browser     string `json:"browser"`
	ConfigPath  string `json:"config_path,omitempty"`  // Linux /etc path
	RegistryKey string `json:"registry_key,omitempty"` // Windows HKCU key
}

// ExtensionPolicyEntry define a estrutura interna de uma extensão no ExtensionSettings.
type ExtensionPolicyEntry struct {
	InstallationMode  string `json:"installation_mode"`
	UpdateURL         string `json:"update_url"`
	OverrideUpdateURL bool   `json:"override_update_url"`
}

// BuildExtensionSettingsJSON gera o JSON de configuração da política ExtensionSettings.
func BuildExtensionSettingsJSON(extensionID, updateURL string) string {
	policy := map[string]ExtensionPolicyEntry{
		extensionID: {
			InstallationMode:  "normal_installed",
			UpdateURL:         updateURL,
			OverrideUpdateURL: true,
		},
	}
	b, _ := json.MarshalIndent(policy, "", "  ")
	return string(b)
}

// GetPolicyTargets retorna os destinos de configuração por navegador para o SO indicado.
func GetPolicyTargets(goos, browserFilter string) []PolicyTarget {
	var targets []PolicyTarget

	switch goos {
	case "windows":
		targets = []PolicyTarget{
			{Browser: "brave", RegistryKey: `HKCU\Software\Policies\BraveSoftware\Brave`},
			{Browser: "chrome", RegistryKey: `HKCU\Software\Policies\Google\Chrome`},
			{Browser: "edge", RegistryKey: `HKCU\Software\Policies\Microsoft\Edge`},
			{Browser: "chromium", RegistryKey: `HKCU\Software\Policies\Chromium`},
		}
	default: // linux e outros unix-like
		targets = []PolicyTarget{
			{Browser: "brave", ConfigPath: "/etc/brave/policies/managed/browser_bridge.json"},
			{Browser: "chrome", ConfigPath: "/etc/opt/chrome/policies/managed/browser_bridge.json"},
			{Browser: "edge", ConfigPath: "/etc/opt/edge/policies/managed/browser_bridge.json"},
			{Browser: "chromium", ConfigPath: "/etc/chromium/policies/managed/browser_bridge.json"},
		}
	}

	filter := strings.ToLower(strings.TrimSpace(browserFilter))
	if filter == "" || filter == "all" {
		return targets
	}

	var filtered []PolicyTarget
	for _, t := range targets {
		if strings.EqualFold(t.Browser, filter) {
			filtered = append(filtered, t)
		}
	}
	return filtered
}

// PolicyWriter é a interface para gravação e inspeção de políticas de extensão.
type PolicyWriter interface {
	WritePolicy(target PolicyTarget, content string) error
	RemovePolicy(target PolicyTarget) error
	CheckPolicy(target PolicyTarget) (bool, string, error)
}

// FakePolicyWriter grava políticas em memória (usado para testes sem tocar no SO).
type FakePolicyWriter struct {
	Store map[string]string
}

func (f *FakePolicyWriter) key(target PolicyTarget) string {
	if target.ConfigPath != "" {
		return target.ConfigPath
	}
	return target.RegistryKey
}

func (f *FakePolicyWriter) WritePolicy(target PolicyTarget, content string) error {
	if f.Store == nil {
		f.Store = make(map[string]string)
	}
	f.Store[f.key(target)] = content
	return nil
}

func (f *FakePolicyWriter) RemovePolicy(target PolicyTarget) error {
	if f.Store != nil {
		delete(f.Store, f.key(target))
	}
	return nil
}

func (f *FakePolicyWriter) CheckPolicy(target PolicyTarget) (bool, string, error) {
	if f.Store == nil {
		return false, "", nil
	}
	val, ok := f.Store[f.key(target)]
	return ok, val, nil
}

// SystemPolicyWriter aplica políticas reais no Windows (registry via os/exec reg add) e Linux (/etc).
type SystemPolicyWriter struct{}

// WrapManagedPolicyFile envolve o dicionário ExtensionSettings no formato de
// ARQUIVO de políticas gerenciadas do Linux, que mapeia NOME DE POLÍTICA → valor:
// {"ExtensionSettings": {"<id>": {...}}}. O Windows não usa (o valor do registro
// já fica sob a chave ...\ExtensionSettings).
func WrapManagedPolicyFile(innerJSON string) string {
	return fmt.Sprintf(`{"ExtensionSettings": %s}`, innerJSON)
}

func (s *SystemPolicyWriter) WritePolicy(target PolicyTarget, content string) error {
	if target.RegistryKey != "" {
		// Windows: reg add HKCU\Software\Policies\... /v ExtensionSettings /t REG_SZ /d "<content>" /f
		cmd := exec.Command("reg", "add", target.RegistryKey, "/v", "ExtensionSettings", "/t", "REG_SZ", "/d", content, "/f")
		hideConsole(cmd)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("falha ao gravar chave de registro no Windows: %v (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	}

	// Linux: arquivo gerenciado precisa do envelope {"ExtensionSettings": ...}
	content = WrapManagedPolicyFile(content)

	// escreve arquivo no /etc
	dir := filepath.Dir(target.ConfigPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		// Tenta via sudo se não tiver permissão
		return s.writeViaSudo(target.ConfigPath, content)
	}

	err := os.WriteFile(target.ConfigPath, []byte(content), 0644)
	if err != nil {
		if os.IsPermission(err) {
			return s.writeViaSudo(target.ConfigPath, content)
		}
		return err
	}
	return nil
}

func (s *SystemPolicyWriter) writeViaSudo(path, content string) error {
	dir := filepath.Dir(path)
	mkdirCmd := exec.Command("sudo", "mkdir", "-p", dir)
	hideConsole(mkdirCmd)
	_ = mkdirCmd.Run()

	cmd := exec.Command("sudo", "tee", path)
	hideConsole(cmd)
	cmd.Stdin = strings.NewReader(content)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Aviso: para instalar a política no Linux execute com permissões de administrador:\n  echo '%s' | sudo tee %s\n", content, path)
		return fmt.Errorf("falha ao gravar %s via sudo: %v (%s)", path, err, stderr.String())
	}
	return nil
}

func (s *SystemPolicyWriter) RemovePolicy(target PolicyTarget) error {
	if target.RegistryKey != "" {
		cmd := exec.Command("reg", "delete", target.RegistryKey, "/v", "ExtensionSettings", "/f")
		hideConsole(cmd)
		_ = cmd.Run()
		return nil
	}

	if target.ConfigPath != "" {
		if err := os.Remove(target.ConfigPath); err != nil && os.IsPermission(err) {
			_ = exec.Command("sudo", "rm", "-f", target.ConfigPath).Run()
		}
	}
	return nil
}

func (s *SystemPolicyWriter) CheckPolicy(target PolicyTarget) (bool, string, error) {
	if target.RegistryKey != "" {
		cmd := exec.Command("reg", "query", target.RegistryKey, "/v", "ExtensionSettings")
		hideConsole(cmd)
		out, err := cmd.Output()
		if err == nil && len(out) > 0 {
			return true, string(out), nil
		}
		return false, "", nil
	}

	if target.ConfigPath != "" {
		if data, err := os.ReadFile(target.ConfigPath); err == nil {
			return true, string(data), nil
		}
		return false, "", nil
	}
	return false, "", nil
}

// InstallOptions encapsula os parâmetros do comando install browsers.
type InstallOptions struct {
	Browser   string
	UpdateURL string
	Remove    bool
	OS        string
	Writer    PolicyWriter
}

// ApplyPolicy aplica ou remove a política para os navegadores selecionados.
func ApplyPolicy(opts InstallOptions, extensionID string) error {
	goos := opts.OS
	if goos == "" {
		goos = runtime.GOOS
	}

	writer := opts.Writer
	if writer == nil {
		writer = &SystemPolicyWriter{}
	}

	targets := GetPolicyTargets(goos, opts.Browser)
	if len(targets) == 0 {
		return fmt.Errorf("nenhum navegador correspondente ao filtro %q", opts.Browser)
	}

	content := BuildExtensionSettingsJSON(extensionID, opts.UpdateURL)

	for _, target := range targets {
		if opts.Remove {
			if err := writer.RemovePolicy(target); err != nil {
				return fmt.Errorf("erro ao remover política do %s: %w", target.Browser, err)
			}
		} else {
			if err := writer.WritePolicy(target, content); err != nil {
				return fmt.Errorf("erro ao gravar política do %s: %w", target.Browser, err)
			}
		}
	}

	return nil
}

// DetectInstalledBrowsers identifica quais navegadores suportados estão instalados.
func DetectInstalledBrowsers(goos string) map[string]bool {
	installed := map[string]bool{
		"brave":    false,
		"chrome":   false,
		"edge":     false,
		"chromium": false,
	}

	if goos == "windows" {
		winBravePaths := []string{
			os.ExpandEnv(`${ProgramFiles}\BraveSoftware\Brave-Browser\Application\brave.exe`),
			os.ExpandEnv(`${ProgramFiles(x86)}\BraveSoftware\Brave-Browser\Application\brave.exe`),
			os.ExpandEnv(`${LocalAppData}\BraveSoftware\Brave-Browser\Application\brave.exe`),
		}
		for _, p := range winBravePaths {
			if _, err := os.Stat(p); err == nil {
				installed["brave"] = true
				break
			}
		}

		winChromePaths := []string{
			os.ExpandEnv(`${ProgramFiles}\Google\Chrome\Application\chrome.exe`),
			os.ExpandEnv(`${ProgramFiles(x86)}\Google\Chrome\Application\chrome.exe`),
			os.ExpandEnv(`${LocalAppData}\Google\Chrome\Application\chrome.exe`),
		}
		for _, p := range winChromePaths {
			if _, err := os.Stat(p); err == nil {
				installed["chrome"] = true
				break
			}
		}

		winEdgePaths := []string{
			os.ExpandEnv(`${ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe`),
			os.ExpandEnv(`${ProgramFiles}\Microsoft\Edge\Application\msedge.exe`),
		}
		for _, p := range winEdgePaths {
			if _, err := os.Stat(p); err == nil {
				installed["edge"] = true
				break
			}
		}

		winChromiumPaths := []string{
			os.ExpandEnv(`${LocalAppData}\Chromium\Application\chrome.exe`),
		}
		for _, p := range winChromiumPaths {
			if _, err := os.Stat(p); err == nil {
				installed["chromium"] = true
				break
			}
		}
		return installed
	}

	// Linux: checa executáveis no PATH ou /opt
	checkExec := func(names ...string) bool {
		for _, name := range names {
			if _, err := exec.LookPath(name); err == nil {
				return true
			}
			if _, err := os.Stat(filepath.Join("/opt", name)); err == nil {
				return true
			}
		}
		return false
	}

	installed["brave"] = checkExec("brave", "brave-browser") || checkDir("/opt/brave.com")
	installed["chrome"] = checkExec("google-chrome", "google-chrome-stable") || checkDir("/opt/google/chrome")
	installed["edge"] = checkExec("microsoft-edge", "microsoft-edge-stable") || checkDir("/opt/microsoft/msedge")
	installed["chromium"] = checkExec("chromium", "chromium-browser")

	return installed
}

func checkDir(dir string) bool {
	fi, err := os.Stat(dir)
	return err == nil && fi.IsDir()
}
