package license

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"runtime"
	"strings"
)

// DefaultDevice devolve um identificador estável derivado do hardware/SO e um
// nome amigável para exibição no painel administrativo.
func DefaultDevice() (deviceID string, deviceName string) {
	rawID := strings.TrimSpace(readPlatformMachineID())
	hostname, _ := os.Hostname()
	hostname = strings.TrimSpace(hostname)

	if rawID == "" {
		rawID = hostname
	}
	if rawID == "" {
		rawID = "unknown-device"
	}

	deviceID = hashDeviceID(runtime.GOOS, rawID)
	deviceName = formatDeviceName(hostname, runtime.GOOS, runtime.GOARCH)
	return deviceID, deviceName
}

func hashDeviceID(goos, rawID string) string {
	sum := sha256.Sum256([]byte("geminidesktop-device-v1:" + goos + ":" + rawID))
	return hex.EncodeToString(sum[:])
}

func formatDeviceName(hostname, goos, goarch string) string {
	archInfo := fmt.Sprintf("%s/%s", goos, goarch)
	if hostname == "" {
		return archInfo
	}
	return fmt.Sprintf("%s (%s)", hostname, archInfo)
}
