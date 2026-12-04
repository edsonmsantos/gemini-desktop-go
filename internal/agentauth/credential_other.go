//go:build !windows && !linux

package agentauth

// readCredential não é suportado fora do Windows e Linux (keyring do agy).
func readCredential(string) (string, bool, bool) {
	return "", false, false
}

// ReadIDToken não é suportado fora do Windows e Linux; o ID token vem de
// ~/.gemini/oauth_creds.json.
func ReadIDToken(string) (string, string, bool) {
	return "", "", false
}
