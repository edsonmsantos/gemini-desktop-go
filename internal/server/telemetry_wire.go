package server

import (
	"context"
	"os"
	"runtime"
	"strings"
	"time"

	"geminidesktop-go/internal/config"
	"geminidesktop-go/internal/license"
	"geminidesktop-go/internal/telemetry"
	"geminidesktop-go/internal/updater"
)

// StartTelemetry cria e inicia o coletor de telemetria a partir da configuração.
// Retorna nil quando desabilitado (opt-out) ou sem servidor de atualizações.
// O heartbeat carrega apenas metadados do dispositivo e o uso agregado do dia.
func (s *Server) StartTelemetry(cfg *config.Config, verifier *license.Verifier) *telemetry.Collector {
	if s == nil || cfg == nil || !cfg.TelemetryEnabled() {
		return nil
	}
	baseURL := strings.TrimSpace(cfg.GetUpdateBaseURL())
	if baseURL == "" {
		return nil
	}

	deviceID, deviceName := license.DefaultDevice()

	collector := telemetry.New(baseURL, func() telemetry.Envelope {
		env := telemetry.Envelope{
			DeviceID:   deviceID,
			DeviceName: deviceName,
			Platform:   runtime.GOOS,
			Arch:       runtime.GOARCH,
			AppVersion: updater.AppVersion,
			Channel:    cfg.GetUpdateChannel(),
		}
		if host, err := os.Hostname(); err == nil {
			env.OSVersion = strings.TrimSpace(host)
		}
		s.engineMu.RLock()
		env.Engine = s.engineType
		env.Provider = s.engineProvider
		s.engineMu.RUnlock()

		if verifier != nil {
			st := verifier.Last()
			env.Email = st.Email
		}
		env.DayUsage = s.telemetryUsage(time.Now())
		return env
	}, func() bool {
		return cfg.TelemetryEnabled()
	})

	s.SetTelemetry(collector)
	collector.Start(context.Background())
	return collector
}

// telemetryEnabledSetting lê o opt-in/opt-out do config atual (para a UI).
func (s *Server) telemetryEnabledSetting() bool {
	cfgPath := s.resolvedConfigPath()
	cfg, err := config.LoadOrInit(cfgPath)
	if err != nil {
		return false
	}
	return cfg.TelemetryEnabled()
}

// telemetryUsage devolve o uso acumulado das conversas conhecidas.
// Nunca inclui conteúdo: apenas contadores e tokens. O servidor agrega por dia
// no recebimento (não é um delta diário, é o total do dispositivo).
func (s *Server) telemetryUsage(now time.Time) *telemetry.Usage {
	if s.store == nil {
		return nil
	}
	rows, err := s.store.UsageTotals()
	if err != nil || len(rows) == 0 {
		return nil
	}
	u := &telemetry.Usage{Day: now.Format("2006-01-02")}
	for _, r := range rows {
		u.InputTokens += r.UncachedInputTokens
		u.CacheTokens += r.CacheReadTokens
		u.OutputTokens += r.OutputTokens
		u.Turns += r.Steps
	}
	return u
}
