//go:build windows

package license

import (
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func readPlatformMachineID() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE)
	if err == nil {
		defer k.Close()
		if guid, _, err := k.GetStringValue("MachineGuid"); err == nil && strings.TrimSpace(guid) != "" {
			return strings.TrimSpace(guid)
		}
	}
	return strings.TrimSpace(os.Getenv("COMPUTERNAME"))
}
