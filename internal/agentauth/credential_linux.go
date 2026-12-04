//go:build linux

package agentauth

import (
	"os"
	"strings"

	"github.com/godbus/dbus/v5"
)

const (
	secretServiceBusName   = "org.freedesktop.secrets"
	secretServicePath      = dbus.ObjectPath("/org/freedesktop/secrets")
	secretServiceInterface = "org.freedesktop.Secret.Service"
	secretSessionInterface = "org.freedesktop.Secret.Session"
)

type dbusSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

// readCredential consulta o FreeDesktop Secret Service (GNOME Keyring / KWallet)
// pelo segredo salvo pelo agy (atributos service="gemini", username="antigravity").
func readCredential(target string) (account string, ok bool, supported bool) {
	blob, found, supported := readSecretBlob(target)
	if !supported || !found {
		return "", false, supported
	}
	_, email, _ := parseCredentialBlob(blob)
	return email, true, true
}

// ReadIDToken devolve o ID token do Google presente no segredo do keyring,
// quando disponível.
func ReadIDToken(target string) (idToken string, email string, ok bool) {
	blob, found, supported := readSecretBlob(target)
	if !supported || !found {
		return "", "", false
	}
	idToken, email, parsedOK := parseCredentialBlob(blob)
	if !parsedOK || idToken == "" {
		return "", email, false
	}
	return idToken, email, true
}

func readSecretBlob(target string) (blob []byte, found bool, supported bool) {
	if strings.TrimSpace(os.Getenv("DBUS_SESSION_BUS_ADDRESS")) == "" {
		return nil, false, false
	}

	service, username, hasSep := strings.Cut(target, ":")
	if !hasSep || service == "" || username == "" {
		return nil, false, false
	}

	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, false, false
	}

	svcObj := conn.Object(secretServiceBusName, secretServicePath)

	var ignored dbus.Variant
	var sessionPath dbus.ObjectPath
	if err := svcObj.Call(secretServiceInterface+".OpenSession", 0, "plain", dbus.MakeVariant("")).Store(&ignored, &sessionPath); err != nil {
		return nil, false, false
	}
	defer func() {
		_ = conn.Object(secretServiceBusName, sessionPath).Call(secretSessionInterface+".Close", 0).Err
	}()

	attrs := map[string]string{
		"service":  service,
		"username": username,
	}
	var unlocked, locked []dbus.ObjectPath
	if err := svcObj.Call(secretServiceInterface+".SearchItems", 0, attrs).Store(&unlocked, &locked); err != nil {
		return nil, false, false
	}
	if len(unlocked) == 0 {
		// Se o item existe mas está bloqueado, evita falso negativo de logout.
		if len(locked) > 0 {
			return nil, false, false
		}
		return nil, false, true
	}

	var secrets map[dbus.ObjectPath]dbusSecret
	if err := svcObj.Call(secretServiceInterface+".GetSecrets", 0, unlocked[:1], sessionPath).Store(&secrets); err != nil {
		return nil, false, false
	}

	sec, exists := secrets[unlocked[0]]
	if !exists {
		return nil, false, true
	}
	return sec.Value, true, true
}
