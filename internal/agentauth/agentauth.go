// Package agentauth detecta se o agente ACP configurado está autenticado.
//
// O Antigravity CLI (agy) persiste a sessão no Windows Credential Manager com
// o alvo "gemini:antigravity". Quando o usuário faz logout (ou nunca fez
// login), essa credencial não existe e o agente responde com
// "You are not logged into Antigravity." — por isso usamos sua presença como
// sinal de autenticação.
package agentauth

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CredentialTarget é o alvo usado pelo agy no Windows Credential Manager.
const CredentialTarget = "gemini:antigravity"

// Status descreve o estado de autenticação do agente.
type Status struct {
	// Determined indica se o estado pôde ser verificado nesta plataforma.
	// Quando false, a UI não deve bloquear o uso (evita falso negativo).
	Determined bool `json:"determined"`
	// Authenticated indica que há credenciais válidas conhecidas.
	Authenticated bool `json:"authenticated"`
	// Account é o e-mail associado, quando disponível.
	Account string `json:"account,omitempty"`
	// Source descreve de onde o estado foi lido.
	Source string `json:"source,omitempty"`
	// CheckedAt é o instante da verificação.
	CheckedAt time.Time `json:"checkedAt"`
}

// Detect inspeciona o binário do agente configurado e devolve o estado de
// autenticação. Comandos desconhecidos retornam Determined=false.
func Detect(agentBinary string) Status {
	now := time.Now()

	switch normalize(agentBinary) {
	case "agy":
		account, ok, supported := readCredential(CredentialTarget)
		if !supported {
			// Plataforma sem leitura de keyring: se houver credencial OAuth do
			// Gemini CLI, usa como pista; caso contrário, não bloqueia.
			if account, ok := readOAuthCredential(); ok {
				return Status{Determined: true, Authenticated: true, Account: account, Source: "oauth-file", CheckedAt: now}
			}
			return Status{Determined: false, Source: "credential-manager", CheckedAt: now}
		}
		if ok {
			return Status{Determined: true, Authenticated: true, Account: account, Source: "credential-manager", CheckedAt: now}
		}
		if envAPIKey() != "" {
			return Status{Determined: true, Authenticated: true, Source: "api-key", CheckedAt: now}
		}
		return Status{Determined: true, Authenticated: false, Source: "credential-manager", CheckedAt: now}

	case "gemini":
		if account, ok := readOAuthCredential(); ok {
			return Status{Determined: true, Authenticated: true, Account: account, Source: "oauth-file", CheckedAt: now}
		}
		if envAPIKey() != "" {
			return Status{Determined: true, Authenticated: true, Source: "api-key", CheckedAt: now}
		}
		return Status{Determined: true, Authenticated: false, Source: "oauth-file", CheckedAt: now}

	case "commandcode", "cmd":
		if account, ok := readCommandCodeAuth(); ok {
			return Status{Determined: true, Authenticated: true, Account: account, Source: "commandcode-auth", CheckedAt: now}
		}
		return Status{Determined: true, Authenticated: false, Source: "commandcode-auth", CheckedAt: now}

	case "opencode":
		return Status{Determined: false, Source: "opencode", CheckedAt: now}
	}

	return Status{Determined: false, Source: "unknown", CheckedAt: now}
}

// normalize reconhece "agy", "agy.exe", "GEMINI.CMD", caminhos absolutos, etc.
func normalize(binaryPath string) string {
	base := strings.ToLower(strings.TrimSpace(binaryPath))
	if idx := strings.LastIndexAny(base, `/\`); idx >= 0 {
		base = base[idx+1:]
	}
	for _, ext := range []string{".exe", ".cmd", ".bat", ".com"} {
		base = strings.TrimSuffix(base, ext)
	}
	return base
}

func envAPIKey() string {
	for _, key := range []string{"GEMINI_API_KEY", "GOOGLE_API_KEY", "ANTIGRAVITY_API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return ""
}

// readOAuthCredential tenta ler ~/.gemini/oauth_creds.json (Gemini CLI).
func readOAuthCredential() (string, bool) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", false
	}
	path := filepath.Join(home, ".gemini", "oauth_creds.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var creds struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(data, &creds); err != nil {
		return "", false
	}
	if strings.TrimSpace(creds.RefreshToken) == "" && strings.TrimSpace(creds.AccessToken) == "" {
		return "", false
	}
	return readGoogleAccount(home), true
}

// ReadOAuthIDToken lê o id_token (e o e-mail ativo) de ~/.gemini/oauth_creds.json.
func ReadOAuthIDToken() (idToken, email string, ok bool) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", "", false
	}
	data, err := os.ReadFile(filepath.Join(home, ".gemini", "oauth_creds.json"))
	if err != nil {
		return "", "", false
	}
	var creds struct {
		IDToken string `json:"id_token"`
	}
	if err := json.Unmarshal(data, &creds); err != nil {
		return "", "", false
	}
	tok := strings.TrimSpace(creds.IDToken)
	email = jwtEmail(tok)
	if email == "" {
		email = readGoogleAccount(home)
	}
	if tok == "" {
		return "", email, false
	}
	return tok, email, true
}

// ReadIDTokenForBinary devolve o id_token e o e-mail da conta logada para o
// binário do agente configurado (agy prioriza keyring; gemini prioriza oauth_creds.json).
func ReadIDTokenForBinary(agentBinary string) (idToken, email string, ok bool) {
	if normalize(agentBinary) == "gemini" {
		if tok, em, found := ReadOAuthIDToken(); found {
			return tok, em, true
		}
		return ReadIDToken(CredentialTarget)
	}
	if tok, em, found := ReadIDToken(CredentialTarget); found {
		return tok, em, true
	}
	return ReadOAuthIDToken()
}

// parseCredentialBlob extrai id_token e id_token_email do JSON gravado pelo agy
// no keyring (Windows Credential Manager / Linux Secret Service).
func parseCredentialBlob(blob []byte) (idToken, email string, ok bool) {
	if len(blob) == 0 {
		return "", "", false
	}
	var parsed struct {
		Email   string `json:"id_token_email"`
		IDToken string `json:"id_token"`
	}
	if err := json.Unmarshal(blob, &parsed); err != nil {
		return "", "", false
	}
	idTok := strings.TrimSpace(parsed.IDToken)
	email = strings.TrimSpace(parsed.Email)
	if claimEmail := jwtEmail(idTok); claimEmail != "" {
		email = claimEmail
	}
	return idTok, email, true
}

// jwtEmail extrai a claim "email" do payload de um JWT sem validar assinatura.
// Evita parear um id_token antigo com o e-mail de outra conta em arquivos locais.
func jwtEmail(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Email string `json:"email"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(claims.Email))
}

// readGoogleAccount lê o e-mail ativo em ~/.gemini/google_accounts.json.
func readGoogleAccount(home string) string {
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

func readCommandCodeAuth() (string, bool) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", false
	}
	data, err := os.ReadFile(filepath.Join(home, ".commandcode", "auth.json"))
	if err != nil {
		return "", false
	}
	var parsed struct {
		APIKey   string `json:"apiKey"`
		UserName string `json:"userName"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return "", false
	}
	if strings.TrimSpace(parsed.APIKey) == "" {
		return "", false
	}
	return strings.TrimSpace(parsed.UserName), true
}
