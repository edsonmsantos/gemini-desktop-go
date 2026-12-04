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
func DefaultIdentity() (email string, ok bool) {
	return IdentityForBinary("agy")()
}

// IdentityForBinary resolve o e-mail da conta Google associada ao binário do
// agente configurado. Para o agy, prioriza o keyring do sistema (Windows
// Credential Manager / Linux Secret Service) antes de cair em
// ~/.gemini/google_accounts.json.
func IdentityForBinary(agentBinary string) Identity {
	bin := strings.TrimSpace(agentBinary)
	if bin == "" {
		bin = "agy"
	}

	return func() (string, bool) {
		base := strings.ToLower(filepath.Base(strings.ReplaceAll(bin, "\\", "/")))
		preferAccountsFile := strings.HasPrefix(base, "gemini")

		if preferAccountsFile {
			if email := activeGoogleAccountEmail(); email != "" {
				return email, true
			}
			if account := agentAuthAccount(bin); account != "" {
				return account, true
			}
			return "", false
		}

		if account := agentAuthAccount(bin); account != "" {
			return account, true
		}
		if email := activeGoogleAccountEmail(); email != "" {
			return email, true
		}
		return "", false
	}
}

func activeGoogleAccountEmail() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return readActiveEmail(home)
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

// agentAuthAccount usa a detecção do agente como fonte de identidade (keyring
// no Windows/Linux, arquivo OAuth no restante).
func agentAuthAccount(agentBinary string) string {
	status := agentauth.Detect(agentBinary)
	if status.Determined && status.Authenticated {
		return strings.TrimSpace(status.Account)
	}
	return ""
}
