//go:build !windows

package legacybridge

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// sameFile informa se os dois caminhos apontam para o mesmo arquivo.
func sameFile(a, b string) (bool, error) {
	fa, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	fb, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(fa, fb), nil
}

// killProcessesByName encerra processos cujo executável é o caminho informado.
//
// Usa /proc em vez de `pkill` para não depender de utilitário externo e para
// conferir o alvo real (evita matar um processo homônimo de outro caminho).
//
// Dois testes são necessários:
//   - o link /proc/PID/exe identifica binários nativos (o caso real do bridge);
//   - o argv[0] identifica scripts, cujo `exe` aponta para o interpretador
//     (sh, python…) e não para o arquivo do bridge.
func killProcessesByName(binaryPath string) int {
	abs, err := filepath.Abs(binaryPath)
	if err != nil {
		return 0
	}
	resolved := abs
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		resolved = real
	}

	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	self := os.Getpid()
	killed := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 || pid == self {
			continue
		}
		base := filepath.Join("/proc", e.Name())

		matches := false
		if link, err := os.Readlink(filepath.Join(base, "exe")); err == nil {
			link = strings.TrimSuffix(link, " (deleted)")
			if link == abs || link == resolved {
				matches = true
			}
		}
		if !matches {
			if args, err := argvList(base); err == nil {
				for _, a := range args {
					if a == "" {
						continue
					}
					pa, err := filepath.Abs(a)
					if err != nil {
						continue
					}
					if pa == abs {
						matches = true
					} else if real, err := filepath.EvalSymlinks(pa); err == nil && real == resolved {
						matches = true
					}
					if matches {
						break
					}
				}
			}
		}
		if !matches {
			continue
		}
		if err := syscall.Kill(pid, syscall.SIGTERM); err == nil {
			killed++
		}
	}
	return killed
}

// argvList lê /proc/PID/cmdline inteiro (argumentos separados por NUL).
//
// Necessário para identificar scripts: com shebang, o kernel executa o
// interpretador, então `exe` aponta para /usr/bin/dash e `cmdline` fica
// `/bin/sh <caminho-do-script>`. O caminho do bridge aparece como argumento.
func argvList(procDir string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(procDir, "cmdline"))
	if err != nil || len(data) == 0 {
		return nil, err
	}
	parts := strings.Split(strings.TrimRight(string(data), "\x00"), "\x00")
	return parts, nil
}
