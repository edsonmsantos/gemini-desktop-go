package license

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

const credentialsFileName = "license_auth.json"

// Credentials armazena o e-mail e o código de ativação informados pelo usuário.
type Credentials struct {
	Email          string `json:"email"`
	ActivationCode string `json:"activationCode,omitempty"`
}

func defaultCredentialsPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".geminidesktop", credentialsFileName)
}

func (v *Verifier) resolvedCredentialsPath() string {
	if strings.TrimSpace(v.opts.CredentialsPath) != "" {
		return strings.TrimSpace(v.opts.CredentialsPath)
	}
	if strings.TrimSpace(v.opts.CachePath) != "" {
		return filepath.Join(filepath.Dir(v.opts.CachePath), credentialsFileName)
	}
	return defaultCredentialsPath()
}

func loadCredentials(path string) (Credentials, bool) {
	if path == "" {
		return Credentials{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Credentials{}, false
	}
	var creds Credentials
	if err := json.Unmarshal(data, &creds); err != nil {
		return Credentials{}, false
	}
	creds.Email = strings.ToLower(strings.TrimSpace(creds.Email))
	creds.ActivationCode = strings.ToUpper(strings.TrimSpace(creds.ActivationCode))
	if creds.Email == "" && creds.ActivationCode == "" {
		return Credentials{}, false
	}
	return creds, true
}

func saveCredentials(path string, creds Credentials) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	creds.Email = strings.ToLower(strings.TrimSpace(creds.Email))
	creds.ActivationCode = strings.ToUpper(strings.TrimSpace(creds.ActivationCode))
	data, err := json.MarshalIndent(creds, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func clearCredentials(path string) {
	if path == "" {
		return
	}
	_ = os.Remove(path)
}
