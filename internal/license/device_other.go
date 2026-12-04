//go:build !windows

package license

import (
	"os"
	"strings"
)

func readPlatformMachineID() string {
	candidates := []string{
		"/etc/machine-id",
		"/var/lib/dbus/machine-id",
		"/sys/class/dmi/id/product_uuid",
	}
	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if err == nil {
			if val := strings.TrimSpace(string(data)); val != "" {
				return val
			}
		}
	}
	return ""
}
