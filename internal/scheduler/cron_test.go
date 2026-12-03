package scheduler

import (
	"testing"
	"time"
)

func TestCronNextRun_Standard(t *testing.T) {
	loc := time.FixedZone("BRT", -3*3600)
	base := time.Date(2026, 12, 3, 7, 30, 15, 0, loc)

	next, err := NextRun("0 8 * * *", base)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	want := time.Date(2026, 12, 3, 8, 0, 0, 0, loc)
	if !next.Equal(want) {
		t.Fatalf("esperava %v, obteve %v", want, next)
	}

	// Após 08:00, deve pular para o dia seguinte
	next2, err := NextRun("0 8 * * *", want)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	want2 := time.Date(2026, 12, 4, 8, 0, 0, 0, loc)
	if !next2.Equal(want2) {
		t.Fatalf("esperava %v, obteve %v", want2, next2)
	}
}

func TestCronNextRun_StepsRangesAndSunday7(t *testing.T) {
	loc := time.UTC
	// 2026-12-03 é quinta-feira (weekday=4). Domingo é 2026-12-06.
	base := time.Date(2026, 12, 3, 10, 14, 0, 0, loc)

	nextEvery15, err := NextRun("*/15 * * * *", base)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	if nextEvery15.Minute() != 15 || nextEvery15.Hour() != 10 {
		t.Fatalf("*/15 esperado em 10:15, obteve %v", nextEvery15)
	}

	nextSun, err := NextRun("30 9 * * 7", base)
	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}
	wantSun := time.Date(2026, 12, 6, 9, 30, 0, 0, loc)
	if !nextSun.Equal(wantSun) {
		t.Fatalf("domingo (7) esperado %v, obteve %v", wantSun, nextSun)
	}
}

func TestCronNextRun_AliasesEveryAndOnce(t *testing.T) {
	base := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	d, err := NextRun("@every 30m", base)
	if err != nil {
		t.Fatalf("@every falhou: %v", err)
	}
	if !d.Equal(base.Add(30 * time.Minute)) {
		t.Fatalf("esperava +30m, obteve %v", d)
	}

	if err := ValidateScheduleExpr("@every 10s"); err == nil {
		t.Fatalf("esperava rejeição para @every < 1m")
	}

	futureMs := base.Add(2 * time.Hour).UnixMilli()
	onceExpr := "once:" + strconvFormat(futureMs)
	onceNext, err := NextRun(onceExpr, base)
	if err != nil {
		t.Fatalf("once falhou: %v", err)
	}
	if onceNext.UnixMilli() != futureMs {
		t.Fatalf("esperava %d, obteve %d", futureMs, onceNext.UnixMilli())
	}

	expired, err := NextRun(onceExpr, base.Add(3*time.Hour))
	if err != nil || !expired.IsZero() {
		t.Fatalf("once expirado deveria retornar zero, obteve %v (%v)", expired, err)
	}
}

func strconvFormat(v int64) string {
	return time.UnixMilli(v).Format("")[:0] + itoa64(v)
}

func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [32]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

func TestValidateScheduleExpr_Invalid(t *testing.T) {
	invalid := []string{
		"",
		"* * *",
		"60 * * * *",
		"* 25 * * *",
		"* * 0 * *",
		"@every invalid",
		"once:abc",
	}
	for _, expr := range invalid {
		if err := ValidateScheduleExpr(expr); err == nil {
			t.Errorf("expressão %q deveria falhar na validação", expr)
		}
	}
}
