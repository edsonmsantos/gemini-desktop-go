package telemetry_test

import (
	"context"
	"os"
	"testing"
	"time"

	"geminidesktop-go/internal/telemetry"
)

// TestE2E_BackendLocal envia um heartbeat real e um evento com dados sensíveis
// para um servidor configurado em GMD_TELEMETRY_URL. Opt-in por env.
func TestE2E_BackendLocal(t *testing.T) {
	base := os.Getenv("GMD_TELEMETRY_URL")
	if base == "" {
		t.Skip("defina GMD_TELEMETRY_URL=http://127.0.0.1:PORTA para rodar")
	}
	c := telemetry.New(base, func() telemetry.Envelope {
		return telemetry.Envelope{
			DeviceID:   "device-e2e-000001",
			DeviceName: "pc-e2e",
			Platform:   "linux",
			Arch:       "amd64",
			AppVersion: "0.5.15",
			Engine:     "native",
			Provider:   "deepseek",
			DayUsage:   &telemetry.Usage{Day: time.Now().Format("2006-01-02"), Turns: 2, InputTokens: 500, OutputTokens: 20},
		}
	}, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.SendHeartbeat(ctx); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	c.ReportEvent(ctx, "llm_error", "HTTP 400 em /home/edson/projeto/segredo.go para edson@exemplo.com")
}
