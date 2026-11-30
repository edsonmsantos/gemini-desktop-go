package updater

import (
	"strconv"
	"strings"
)

// splitSemver decompõe uma versão em componentes numéricos + sufixo prerelease.
// Aceita prefixo "v" opcional; "+build" é descartado; "-pre" é capturado.
func splitSemver(s string) (major, minor, patch int, pre string, ok bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return 0, 0, 0, "", false
	}
	if i := strings.Index(s, "+"); i >= 0 {
		s = s[:i]
	}
	if i := strings.Index(s, "-"); i >= 0 {
		pre = s[i+1:]
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return 0, 0, 0, "", false
	}
	nums := [3]int{}
	for i, p := range parts {
		if p == "" || len(p) > 9 {
			return 0, 0, 0, "", false
		}
		for _, r := range p {
			if r < '0' || r > '9' {
				return 0, 0, 0, "", false
			}
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return 0, 0, 0, "", false
		}
		nums[i] = n
	}
	return nums[0], nums[1], nums[2], pre, true
}

// ParseSemver converte "1.2.3" (com ou sem prefixo "v") em componentes numéricos.
// Sufixos ("-beta.1", "+build.7") são ignorados no resultado numérico.
// Retorna ok=false para strings vazias, não numéricas ou com mais de 3 segmentos.
func ParseSemver(s string) (major, minor, patch int, ok bool) {
	m, n, p, _, ok2 := splitSemver(s)
	return m, n, p, ok2
}

// CompareSemver compara duas versões e retorna -1 (a<b), 0 (iguais) ou +1 (a>b).
// Regras semver simplificadas: números dominam; release final vence prerelease
// de mesmo número; dois prereleases de mesmo número são comparados
// lexicograficamente. Versões inválidas são tratadas como menores que qualquer
// versão válida; duas inválidas são consideradas iguais.
func CompareSemver(a, b string) int {
	am, an, ap, apre, aok := splitSemver(a)
	bm, bn, bp, bpre, bok := splitSemver(b)
	if !aok && !bok {
		return 0
	}
	if !aok {
		return -1
	}
	if !bok {
		return 1
	}
	if am != bm {
		return cmpInt(am, bm)
	}
	if an != bn {
		return cmpInt(an, bn)
	}
	if ap != bp {
		return cmpInt(ap, bp)
	}
	if apre != "" && bpre == "" {
		return -1
	}
	if apre == "" && bpre != "" {
		return 1
	}
	return strings.Compare(apre, bpre)
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}
