package scheduler

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// IsOnceExpr informa se a expressão representa uma execução única ("once:<unix_ms>").
func IsOnceExpr(expr string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(expr)), "once:")
}

// ValidateScheduleExpr valida expressões aceitas pelo agendador:
//   - cron de 5 campos ("min hora dia mes diasemana")
//   - apelidos "@hourly", "@daily", "@weekly"
//   - intervalo "@every 15m", "@every 2h" (mínimo 1m)
//   - disparo único "once:<unix_ms>"
func ValidateScheduleExpr(expr string) error {
	_, err := parseSchedule(expr)
	return err
}

// NextRun calcula o próximo instante estritamente posterior a `after`.
// Para "once:<unix_ms>", retorna erro caso o horário já tenha expirado no passado?
// Não: se `after` for anterior ao timestamp alvo, retorna o timestamp alvo;
// caso contrário retorna time.Time{} e nil (o chamador desabilita a tarefa).
func NextRun(expr string, after time.Time) (time.Time, error) {
	spec, err := parseSchedule(expr)
	if err != nil {
		return time.Time{}, err
	}
	return spec.next(after), nil
}

type scheduleSpec interface {
	next(after time.Time) time.Time
}

type everySpec struct {
	interval time.Duration
}

func (e everySpec) next(after time.Time) time.Time {
	return after.Add(e.interval).Truncate(time.Second)
}

type onceSpec struct {
	at time.Time
}

func (o onceSpec) next(after time.Time) time.Time {
	if o.at.After(after) {
		return o.at
	}
	return time.Time{}
}

type cronSpec struct {
	min         [60]bool
	hour        [24]bool
	dom         [32]bool
	month       [13]bool
	dow         [7]bool
	domWildcard bool
	dowWildcard bool
}

func parseSchedule(raw string) (scheduleSpec, error) {
	expr := strings.TrimSpace(raw)
	if expr == "" {
		return nil, errors.New("expressão de agendamento vazia")
	}

	lower := strings.ToLower(expr)
	switch {
	case lower == "@hourly":
		expr = "0 * * * *"
	case lower == "@daily" || lower == "@midnight":
		expr = "0 0 * * *"
	case lower == "@weekly":
		expr = "0 0 * * 0"
	case strings.HasPrefix(lower, "@every "):
		durStr := strings.TrimSpace(expr[len("@every "):])
		d, err := time.ParseDuration(durStr)
		if err != nil {
			return nil, fmt.Errorf("intervalo inválido em @every: %w", err)
		}
		if d < time.Minute {
			return nil, errors.New("o intervalo mínimo para @every é 1m")
		}
		return everySpec{interval: d}, nil
	case strings.HasPrefix(lower, "once:"):
		valStr := strings.TrimSpace(expr[len("once:"):])
		ms, err := strconv.ParseInt(valStr, 10, 64)
		if err != nil || ms <= 0 {
			return nil, errors.New("timestamp inválido em once:<ms>")
		}
		return onceSpec{at: time.UnixMilli(ms)}, nil
	}

	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, fmt.Errorf("expressão cron deve ter 5 campos (obteve %d)", len(fields))
	}

	var c cronSpec
	if err := parseField(fields[0], 0, 59, false, c.min[:]); err != nil {
		return nil, fmt.Errorf("campo minuto inválido: %w", err)
	}
	if err := parseField(fields[1], 0, 23, false, c.hour[:]); err != nil {
		return nil, fmt.Errorf("campo hora inválido: %w", err)
	}
	c.domWildcard = fields[2] == "*"
	if err := parseField(fields[2], 1, 31, false, c.dom[:]); err != nil {
		return nil, fmt.Errorf("campo dia-do-mês inválido: %w", err)
	}
	if err := parseField(fields[3], 1, 12, false, c.month[:]); err != nil {
		return nil, fmt.Errorf("campo mês inválido: %w", err)
	}
	c.dowWildcard = fields[4] == "*"
	if err := parseField(fields[4], 0, 7, true, c.dow[:]); err != nil {
		return nil, fmt.Errorf("campo dia-da-semana inválido: %w", err)
	}

	return c, nil
}

func parseField(field string, minVal, maxVal int, wrapSunday bool, dst []bool) error {
	parts := strings.Split(field, ",")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return errors.New("segmento vazio")
		}

		step := 1
		rangePart := part
		if idx := strings.IndexByte(part, '/'); idx >= 0 {
			rangePart = part[:idx]
			stepStr := part[idx+1:]
			s, err := strconv.Atoi(stepStr)
			if err != nil || s <= 0 {
				return fmt.Errorf("passo inválido: %q", stepStr)
			}
			step = s
		}

		start, end := minVal, maxVal
		if rangePart != "*" {
			if dash := strings.IndexByte(rangePart, '-'); dash >= 0 {
				a, err1 := strconv.Atoi(rangePart[:dash])
				b, err2 := strconv.Atoi(rangePart[dash+1:])
				if err1 != nil || err2 != nil || a > b {
					return fmt.Errorf("intervalo inválido: %q", rangePart)
				}
				start, end = a, b
			} else {
				v, err := strconv.Atoi(rangePart)
				if err != nil {
					return fmt.Errorf("valor inválido: %q", rangePart)
				}
				start, end = v, v
			}
		}

		if start < minVal || end > maxVal {
			return fmt.Errorf("valor fora dos limites [%d..%d]: %q", minVal, maxVal, rangePart)
		}

		for v := start; v <= end; v += step {
			idx := v
			if wrapSunday && idx == 7 {
				idx = 0
			}
			dst[idx] = true
		}
	}
	return nil
}

func (c cronSpec) matchDay(t time.Time) bool {
	domMatch := c.dom[t.Day()]
	dowMatch := c.dow[int(t.Weekday())]
	if c.domWildcard && c.dowWildcard {
		return true
	}
	if c.domWildcard {
		return dowMatch
	}
	if c.dowWildcard {
		return domMatch
	}
	return domMatch || dowMatch
}

func (c cronSpec) next(after time.Time) time.Time {
	// Começa no próximo minuto inteiro.
	t := after.Truncate(time.Minute).Add(time.Minute)
	limit := t.Add(4 * 366 * 24 * time.Hour)

	for t.Before(limit) {
		if !c.month[int(t.Month())] {
			// Avança para o primeiro dia do próximo mês.
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !c.matchDay(t) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
			continue
		}
		if !c.hour[t.Hour()] {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
			continue
		}
		if !c.min[t.Minute()] {
			t = t.Add(time.Minute)
			continue
		}
		return t
	}
	return time.Time{}
}
