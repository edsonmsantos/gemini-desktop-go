package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"
)

// UpdateInfo descreve uma atualização disponível, conforme o manifest
// retornado pelo endpoint /api/latest do backend PHP.
type UpdateInfo struct {
	Version    string `json:"version"`
	URL        string `json:"url"`
	SHA256     string `json:"sha256"`
	Size       int64  `json:"size"`
	Notes      string `json:"notes"`
	ReleasedAt string `json:"releasedAt"`
}

// updateHTTPClient segue o padrão de doBridgeRequest (internal/server/browser.go):
// cliente dedicado com timeout curto para não pendurar a inicialização.
var updateHTTPClient = &http.Client{Timeout: 5 * time.Second}

// ResolveBaseURL retorna a URL base do serviço de atualização.
// A variável de ambiente GEMINI_DESKTOP_UPDATE_URL tem precedência sobre a
// configuração (útil para testes). Retorna "" quando nada está configurado —
// nesse caso a verificação fica desligada.
func ResolveBaseURL(configured string) string {
	if env := strings.TrimSpace(os.Getenv("GEMINI_DESKTOP_UPDATE_URL")); env != "" {
		return env
	}
	return strings.TrimSpace(configured)
}

// CheckUpdate consulta o backend e retorna a atualização disponível no canal padrão.
func CheckUpdate(ctx context.Context, baseURL, current string) (*UpdateInfo, error) {
	return CheckUpdateWithChannel(ctx, baseURL, current, "")
}

// CheckUpdateWithChannel consulta o backend permitindo especificar o canal ("stable" ou "dev").
func CheckUpdateWithChannel(ctx context.Context, baseURL, current, channel string) (*UpdateInfo, error) {
	if strings.TrimSpace(baseURL) == "" {
		return nil, nil
	}
	endpoint := fmt.Sprintf(
		"%s/api/latest?app=geminidesktop&os=%s&arch=%s&current=%s",
		strings.TrimRight(baseURL, "/"),
		url.QueryEscape(runtime.GOOS),
		url.QueryEscape(runtime.GOARCH),
		url.QueryEscape(current),
	)
	if strings.TrimSpace(channel) != "" {
		endpoint += "&channel=" + url.QueryEscape(channel)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := updateHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("servidor respondeu %d", resp.StatusCode)
	}

	var manifest struct {
		UpToDate   bool   `json:"upToDate"`
		Version    string `json:"version"`
		URL        string `json:"url"`
		SHA256     string `json:"sha256"`
		Size       int64  `json:"size"`
		Notes      string `json:"notes"`
		ReleasedAt string `json:"releasedAt"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&manifest); err != nil {
		return nil, fmt.Errorf("manifest inválido: %w", err)
	}
	if manifest.UpToDate || strings.TrimSpace(manifest.Version) == "" {
		return nil, nil
	}
	// Sem versão nova comparável (igual, menor ou inválida) → nada a fazer.
	if CompareSemver(manifest.Version, current) <= 0 {
		return nil, nil
	}
	if strings.TrimSpace(manifest.URL) == "" || strings.TrimSpace(manifest.SHA256) == "" {
		return nil, errors.New("manifest incompleto: faltam url/sha256")
	}

	info := &UpdateInfo{
		Version:    manifest.Version,
		SHA256:     manifest.SHA256,
		Size:       manifest.Size,
		Notes:      manifest.Notes,
		ReleasedAt: manifest.ReleasedAt,
	}
	if strings.HasPrefix(manifest.URL, "http://") || strings.HasPrefix(manifest.URL, "https://") {
		info.URL = manifest.URL
	} else {
		// URL relativa devolvida pelo backend → resolve contra a base.
		info.URL = strings.TrimRight(baseURL, "/") + "/" + strings.TrimLeft(manifest.URL, "/")
	}
	return info, nil
}
