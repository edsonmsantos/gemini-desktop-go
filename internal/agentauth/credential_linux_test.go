//go:build linux

package agentauth

import (
	"os"
	"strings"
	"testing"
)

func TestDetect_AgyLinuxKeyring(t *testing.T) {
	if strings.TrimSpace(os.Getenv("DBUS_SESSION_BUS_ADDRESS")) == "" {
		t.Skip("sem sessão D-Bus ativa")
	}

	account, ok, supported := readCredential(CredentialTarget)
	if !supported {
		t.Skip("org.freedesktop.secrets indisponível ou item bloqueado nesta sessão")
	}

	st := Detect("agy")
	if !st.Determined {
		t.Fatalf("com keyring suportado, Detect(agy) deveria ser determinado: %+v", st)
	}
	if ok && (!st.Authenticated || st.Account != account) {
		t.Fatalf("esperava autenticado com conta %q, obteve %+v", account, st)
	}
	t.Logf("Linux Secret Service: supported=%v ok=%v account=%q", supported, ok, account)
}
