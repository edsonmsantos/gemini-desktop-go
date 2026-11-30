//go:build !windows

package agentauth

// readCredential não é suportado fora do Windows (keyring do agy).
func readCredential(string) (string, bool, bool) {
	return "", false, false
}
