package relay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// BridgeInfo representa o estado atual da ponte.
type BridgeInfo struct {
	Mode               string          `json:"mode"` // "primary" | "agente"
	Port               int             `json:"port"`
	ExtensionConnected *bool           `json:"extensionConnected"` // nil em modo agente
	Extensions         []ExtensionInfo `json:"extensions"`
	ApprovalsPending   int             `json:"approvalsPending"`
}

// ExtensionInfo armazena dados de uma extensão conectada.
type ExtensionInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// BridgeError encapsula erros com código de erro estruturado.
type BridgeError struct {
	Code    string
	Message string
}

func (e *BridgeError) Error() string {
	return e.Message
}

// Bridge é a interface unificada implementada por HostBridge e AgentClientBridge.
type Bridge interface {
	SendCommand(ctx context.Context, cmd string, args any, timeout time.Duration) (any, error)
	Info() BridgeInfo
	Close() error
}

// BaseDir retorna o diretório base de configuração e dados (~/.browser-bridge ou BROWSER_BRIDGE_DIR).
func BaseDir() string {
	if dir := os.Getenv("BROWSER_BRIDGE_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".browser-bridge"
	}
	return filepath.Join(home, ".browser-bridge")
}

// TokenFilePath retorna o caminho completo do token.txt.
func TokenFilePath() string {
	return filepath.Join(BaseDir(), "token.txt")
}

// LoadOrCreateToken obtém o token existente ou gera um novo com 48 caracteres hexadecimais.
func LoadOrCreateToken() (string, error) {
	if envToken := os.Getenv("BROWSER_BRIDGE_TOKEN"); envToken != "" {
		return envToken, nil
	}
	filePath := TokenFilePath()
	if data, err := os.ReadFile(filePath); err == nil {
		token := strings.TrimSpace(string(data))
		if token != "" {
			return token, nil
		}
	}

	// Gera 24 bytes aleatórios (48 hex chars)
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("falha ao gerar bytes aleatórios: %w", err)
	}
	token := hex.EncodeToString(b)

	if err := os.MkdirAll(filepath.Dir(filePath), 0700); err != nil {
		return "", fmt.Errorf("falha ao criar diretório base: %w", err)
	}
	if err := os.WriteFile(filePath, []byte(token+"\n"), 0600); err != nil {
		return "", fmt.Errorf("falha ao salvar token: %w", err)
	}
	return token, nil
}

// PortFromEnv retorna a porta a partir de BROWSER_BRIDGE_PORT ou o padrão 9223.
func PortFromEnv() int {
	if pStr := os.Getenv("BROWSER_BRIDGE_PORT"); pStr != "" {
		if p, err := strconv.Atoi(pStr); err == nil && p > 0 && p < 65536 {
			return p
		}
	}
	return 9223
}
