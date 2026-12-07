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

// IdentityToken fornece o e-mail e o ID token da conta Google logada no agente.
type IdentityToken func() (email string, idToken string, ok bool)

// DefaultIdentityWithToken lê o e-mail e o ID token do agente padrão (agy).
func DefaultIdentityWithToken() (email, idToken string, ok bool) {
	return IdentityWithTokenForBinary("agy")()
}

// IdentityWithTokenForBinary resolve o e-mail e o ID token da conta Google
// associada ao binário do agente configurado.
func IdentityWithTokenForBinary(agentBinary string) IdentityToken {
	bin := strings.TrimSpace(agentBinary)
	if bin == "" {
		bin = "agy"
	}
	emailFn := IdentityForBinary(bin)

	return func() (string, string, bool) {
		idToken, tokenEmail, tokOK := agentauth.ReadIDTokenForBinary(bin)
		tokenEmail = strings.ToLower(strings.TrimSpace(tokenEmail))
		email, emailOK := emailFn()
		email = strings.ToLower(strings.TrimSpace(email))

		// O e-mail e o id_token PRECISAM vir da mesma conta. O keyring do agy e
		// ~/.gemini/oauth_creds.json podem apontar para contas Google diferentes
		// (keyring desatualizado após trocar de conta). Misturar as fontes faz o
		// backend rejeitar com invalid_token ("e-mail não confere com o token"),
		// bloqueando o app. Quando divergem, o token decide — ele é assinado e
		// verificável, enquanto o e-mail é apenas um rótulo local.
		if tokenEmail != "" && email != "" && tokenEmail != email {
			email = tokenEmail
		}
		if email == "" {
			email = tokenEmail
		}
		if (!emailOK && email == "") && (!tokOK || idToken == "") {
			return "", "", false
		}
		return email, idToken, true
	}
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
// no Windows/Linux, arquivo OAuth no restante). Ignora usernames que não sejam
// endereços de e-mail (ex.: handle de usuário do Command Code).
func agentAuthAccount(agentBinary string) string {
	status := agentauth.Detect(agentBinary)
	if status.Determined && status.Authenticated {
		acc := strings.TrimSpace(status.Account)
		if strings.Contains(acc, "@") {
			return acc
		}
	}
	return ""
}
