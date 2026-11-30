package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// safeVersionRegex garante que a versão não contém caracteres de traversal de diretório.
var safeVersionRegex = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// maxDownloadBytes protege contra exaustão de disco por servidores maliciosos (teto de 250MB).
const maxDownloadBytes = 250 * 1024 * 1024

// downloadTimeout limita o download inteiro (binários ~17-20MB em conexões normais).
const downloadTimeout = 10 * time.Minute

// downloadHTTPClient não usa Timeout fixo (o corte vem do contexto do caller),
// mas bloqueia downgrades inseguros de HTTPS para HTTP.
var downloadHTTPClient = &http.Client{
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("muitos redirecionamentos no download")
		}
		if len(via) > 0 && via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
			if req.URL.Hostname() != "127.0.0.1" && req.URL.Hostname() != "localhost" {
				return errors.New("redirecionamento inseguro de HTTPS para HTTP rejeitado")
			}
		}
		return nil
	},
}

// magicBytesOK faz uma checagem barata de que o arquivo baixado é um
// executável para o SO atual (defesa contra respostas HTML de proxy/portal).
func magicBytesOK(head []byte) bool {
	switch runtime.GOOS {
	case "windows":
		return len(head) >= 2 && head[0] == 'M' && head[1] == 'Z'
	case "linux":
		return len(head) >= 4 && head[0] == 0x7f && head[1] == 'E' && head[2] == 'L' && head[3] == 'F'
	default:
		return true // demais SOs: a validação fica por conta do hash
	}
}

// UpdatesDir retorna o diretório onde os binários baixados são guardados.
func UpdatesDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "geminidesktop", "updates")
	}
	return filepath.Join(home, ".geminidesktop", "updates")
}

// DownloadUpdate baixa o binário descrito em info para destDir conferindo,
// nesta ordem: hash SHA-256 (calculado durante o download), tamanho e magic
// bytes. Em qualquer divergência o arquivo parcial é removido e retorna erro —
// o app atual permanece intacto.
// Retorna o caminho final do binário verificado.
func DownloadUpdate(ctx context.Context, info *UpdateInfo, destDir string) (string, error) {
	if info == nil || strings.TrimSpace(info.URL) == "" || strings.TrimSpace(info.SHA256) == "" {
		return "", errors.New("informações de download incompletas")
	}
	// Defesa contra path traversal no nome do arquivo baixado
	cleanVersion := strings.TrimSpace(info.Version)
	if cleanVersion == "" || strings.Contains(cleanVersion, "/") || strings.Contains(cleanVersion, "\\") || !safeVersionRegex.MatchString(cleanVersion) {
		return "", fmt.Errorf("versão inválida ou não sanitizada no manifest: %q", info.Version)
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", fmt.Errorf("falha ao criar diretório de atualizações: %w", err)
	}

	finalPath := filepath.Join(destDir,
		fmt.Sprintf("geminidesktop-go-%s-%s-%s.new", cleanVersion, runtime.GOOS, runtime.GOARCH))
	partPath := finalPath + ".part"

	// 0. Cache hit: se o binário desta versão já foi baixado e verificado com sucesso, reutiliza sem baixar novamente
	if fi, err := os.Stat(finalPath); err == nil && !fi.IsDir() {
		if info.Size <= 0 || fi.Size() == info.Size {
			if verifyFileSHA256(finalPath, info.SHA256) {
				head := make([]byte, 4)
				if mf, err := os.Open(finalPath); err == nil {
					_, _ = io.ReadFull(mf, head)
					_ = mf.Close()
				}
				if magicBytesOK(head) {
					log.Printf("[updater] binário da versão %s já presente em cache e verificado com sucesso em %s", cleanVersion, finalPath)
					return finalPath, nil
				}
			}
		}
	}

	cleanupStaleDownloads(destDir, finalPath)

	dlCtx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, info.URL, nil)
	if err != nil {
		return "", err
	}
	resp, err := downloadHTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("falha no download: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download respondeu %d", resp.StatusCode)
	}

	// Limita leitura para proteger contra saturação deliberada de disco
	limit := int64(maxDownloadBytes)
	if info.Size > 0 && info.Size < maxDownloadBytes {
		limit = info.Size + (1 << 20) // 1MB de folga
	}
	reader := io.LimitReader(resp.Body, limit)

	hasher := sha256.New()
	part, err := os.Create(partPath)
	if err != nil {
		return "", fmt.Errorf("falha ao criar arquivo parcial: %w", err)
	}
	n, copyErr := io.Copy(io.MultiWriter(part, hasher), reader)
	syncErr := part.Sync()
	closeErr := part.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(partPath)
		if copyErr != nil {
			return "", fmt.Errorf("download interrompido: %w", copyErr)
		}
		if syncErr != nil {
			return "", fmt.Errorf("falha ao sincronizar arquivo em disco: %w", syncErr)
		}
		return "", fmt.Errorf("falha ao gravar arquivo parcial: %w", closeErr)
	}

	// 1. Integridade criptográfica (SHA-256, comparado sem diferenciar caixa)
	if got := hex.EncodeToString(hasher.Sum(nil)); !strings.EqualFold(got, strings.TrimSpace(info.SHA256)) {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("hash SHA-256 divergente: esperado %s, obtido %s", info.SHA256, got)
	}
	// 2. Tamanho anunciado pelo manifest
	if info.Size > 0 && n != info.Size {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("tamanho divergente: esperado %d, obtido %d", info.Size, n)
	}
	// 3. Magic bytes do executável esperado para este SO
	head := make([]byte, 4)
	if mf, err := os.Open(partPath); err == nil {
		_, _ = io.ReadFull(mf, head)
		_ = mf.Close()
	}
	if !magicBytesOK(head) {
		_ = os.Remove(partPath)
		return "", errors.New("arquivo baixado não é um executável válido para este sistema")
	}

	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("falha ao finalizar download: %w", err)
	}
	// Binário precisa ser executável após o swap (unix).
	if runtime.GOOS != "windows" {
		_ = os.Chmod(finalPath, 0o755)
	}
	return finalPath, nil
}

func verifyFileSHA256(path, expectedHash string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	got := hex.EncodeToString(h.Sum(nil))
	return strings.EqualFold(got, strings.TrimSpace(expectedHash))
}

// cleanupStaleDownloads remove resíduos ".new"/".part" de tentativas anteriores,
// preservando o binário final da versão atual se já existir.
func cleanupStaleDownloads(dir, keepFile string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		full := filepath.Join(dir, name)
		if keepFile != "" && full == keepFile {
			continue
		}
		if strings.HasSuffix(name, ".new") || strings.HasSuffix(name, ".part") {
			_ = os.Remove(full)
		}
	}
}
