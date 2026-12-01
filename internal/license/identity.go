package license

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"geminidesktop-go/internal/agentauth"
)

// DefaultIdentity lê o e-mail da conta Google logada no agente — o mesmo que a
// interface exibe no rodapé da barra lateral.
//
// Fontes, em ordem: ~/.gemini/google_accounts.json (campo "active") e, no
// Windows, o blob do Credential Manager usado pelo agy.
func DefaultIdentity() (email string, ok bool) {
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		if email = readActiveEmail(home); email != "" {
			return email, true
		}
	}

	if account := agentAuthAccount(); account != "" {
		return account, true
	}

	return "", false
}

func readActiveEmail(home string) string {
	data, err := os.ReadFile(filepath.Join(home, ".gemini", "google_accounts.json"))
	if err != nil {
		return ""
	}
	var parsed struct {
		Active string `json:"active"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Active)
}

// agentAuthAccount usa a detecção do agente como fallback (Credential Manager
// no Windows, arquivo OAuth no restante).
func agentAuthAccount() string {
	status := agentauth.Detect("agy")
	if status.Determined && status.Authenticated {
		return strings.TrimSpace(status.Account)
	}
	return ""
}
