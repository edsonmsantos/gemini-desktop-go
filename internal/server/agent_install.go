package server

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/sysproc"
)

// agyManifestBaseURL é o canal oficial de distribuição do Antigravity CLI.
// O manifesto informa versão, URL do binário e o SHA-512 esperado.
const agyManifestBaseURL = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app"

// agentHTTPClient cobre o download do binário (~235 MB) em conexões lentas.
var agentHTTPClient = &http.Client{Timeout: 15 * time.Minute}

// agentInstallMu serializa instalações concorrentes.
var agentInstallMu sync.Mutex

type agentInstallResponse struct {
	OK      bool   `json:"ok"`
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
	Error   string `json:"error,omitempty"`
}

// POST /api/agent/install
//
// Baixa o Antigravity CLI (agy) do canal oficial, confere o SHA-512, instala
// em %LOCALAPPDATA%\agy\bin, atualiza o PATH do processo, reconfigura e
// reinicia o cliente ACP. A autenticação Google continua sendo interativa.
func (s *Server) handleAgentInstall(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if runtime.GOOS != "windows" {
		w.WriteHeader(http.StatusNotImplemented)
		_ = json.NewEncoder(w).Encode(agentInstallResponse{
			Error: "instalação automática disponível apenas no Windows; instale o agy com o script oficial (antigravity.google/cli/install.sh)",
		})
		return
	}

	agentInstallMu.Lock()
	defer agentInstallMu.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()

	path, version, err := ensureAntigravityCLI(ctx)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(agentInstallResponse{Error: err.Error()})
		return
	}

	// O Windows herda o PATH no início do processo: sem isso o LookPath
	// continuaria falhando até o app ser reiniciado.
	prependProcessPath(filepath.Dir(path))

	s.SetAgentBinary(path)
	if s.client != nil {
		s.client.SetAgent(path, []string{"acp"})
		restartCtx, cancelRestart := context.WithTimeout(context.Background(), 10*time.Second)
		// Se o handshake não concluir (ex.: OAuth pendente), o processo sobe
		// mesmo assim e o app reconecta na primeira sessão.
		_ = s.client.Restart(restartCtx)
		cancelRestart()
	}

	s.persistAgentConfig(path, []string{"acp"})

	_ = json.NewEncoder(w).Encode(agentInstallResponse{OK: true, Path: path, Version: version})
}

// ensureAntigravityCLI garante que o agy está instalado e retorna caminho e versão.
func ensureAntigravityCLI(ctx context.Context) (string, string, error) {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return "", "", fmt.Errorf("variável LOCALAPPDATA não definida")
	}
	dir := filepath.Join(local, "agy", "bin")
	target := filepath.Join(dir, "agy.exe")

	if version, err := agyVersion(ctx, target); err == nil {
		return target, version, nil
	}

	platform := "windows_amd64"
	if runtime.GOARCH == "arm64" {
		platform = "windows_arm64"
	}

	var manifest struct {
		Version string `json:"version"`
		URL     string `json:"url"`
		SHA512  string `json:"sha512"`
	}
	manifestURL := agyManifestBaseURL + "/manifests/" + platform + ".json"
	if err := fetchJSON(ctx, manifestURL, &manifest); err != nil {
		return "", "", fmt.Errorf("falha ao consultar o manifesto do agy: %w", err)
	}
	if manifest.URL == "" || manifest.SHA512 == "" {
		return "", "", fmt.Errorf("manifesto do agy inválido (url/sha512 ausentes)")
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", fmt.Errorf("falha ao criar %s: %w", dir, err)
	}

	// O temporário fica no mesmo volume do destino para o rename ser atômico.
	tmp, err := os.CreateTemp(dir, "agy-*.exe")
	if err != nil {
		return "", "", fmt.Errorf("falha ao criar arquivo temporário: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	hasher := sha512.New()
	if err := downloadFile(ctx, manifest.URL, io.MultiWriter(tmp, hasher)); err != nil {
		_ = tmp.Close()
		return "", "", fmt.Errorf("falha ao baixar o agy: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", "", fmt.Errorf("falha ao finalizar o download do agy: %w", err)
	}

	got := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(got, manifest.SHA512) {
		return "", "", fmt.Errorf("SHA-512 do agy não confere (esperado %s, obtido %s)", manifest.SHA512, got)
	}

	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return "", "", fmt.Errorf("falha ao substituir %s (o agy está em execução?): %w", target, err)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return "", "", fmt.Errorf("falha ao instalar o agy em %s: %w", target, err)
	}

	// `agy install` registra o diretório no PATH do usuário (HKCU).
	installCtx, cancelInstall := context.WithTimeout(ctx, 2*time.Minute)
	installCmd := exec.CommandContext(installCtx, target, "install")
	sysproc.HideConsole(installCmd)
	_ = installCmd.Run()
	cancelInstall()

	version, err := agyVersion(ctx, target)
	if err != nil {
		return "", "", fmt.Errorf("agy instalado, mas não executou: %w", err)
	}
	return target, version, nil
}

// agyVersion executa `agy --version` e devolve a primeira linha.
func agyVersion(ctx context.Context, path string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	versionCmd := exec.CommandContext(runCtx, path, "--version")
	sysproc.HideConsole(versionCmd)
	out, err := versionCmd.Output()
	if err != nil {
		return "", err
	}
	version := strings.TrimSpace(string(out))
	if i := strings.IndexByte(version, '\n'); i >= 0 {
		version = strings.TrimSpace(version[:i])
	}
	if version == "" {
		return "", fmt.Errorf("saída de --version vazia")
	}
	return version, nil
}

func fetchJSON(ctx context.Context, url string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := agentHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d em %s", resp.StatusCode, url)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(dst)
}

func downloadFile(ctx context.Context, url string, dst io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := agentHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d em %s", resp.StatusCode, url)
	}
	_, err = io.Copy(dst, resp.Body)
	return err
}

// prependProcessPath adiciona dir ao PATH do processo atual (sem duplicar).
func prependProcessPath(dir string) {
	if dir == "" {
		return
	}
	clean := strings.TrimRight(dir, `\/`)
	current := os.Getenv("PATH")
	for _, entry := range filepath.SplitList(current) {
		if strings.EqualFold(strings.TrimRight(entry, `\/`), clean) {
			return
		}
	}
	_ = os.Setenv("PATH", dir+string(os.PathListSeparator)+current)
}

// persistAgentConfig grava o novo comando em ~/.geminidesktop/config.json.
func (s *Server) persistAgentConfig(binary string, args []string) {
	s.devMu.RLock()
	cfgPath := s.configPath
	s.devMu.RUnlock()

	if cfgPath == "" {
		p, err := config.ConfigFilePath()
		if err != nil {
			return
		}
		cfgPath = p
	}

	cfg, err := config.LoadOrInit(cfgPath)
	if err != nil {
		return
	}
	cfg.Agent = config.AgentConfig{Command: binary, Args: args}
	cfg.CLIPath = binary
	_ = cfg.Save(cfgPath)
}
