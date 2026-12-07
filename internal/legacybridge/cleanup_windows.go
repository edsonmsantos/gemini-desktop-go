//go:build windows

package legacybridge

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// killProcessesByName encerra processos do binário legado.
//
// No Windows não há /proc: usamos `taskkill` filtrado pelo nome da imagem.
// O nome é específico (browser-bridge), e de todo modo apagar o arquivo
// falharia se ele estivesse em uso — então o risco de efeito colateral é baixo.
func killProcessesByName(binaryPath string) int {
	abs, err := filepath.Abs(binaryPath)
	if err != nil {
		return 0
	}
	imageName := filepath.Base(abs)
	out, err := exec.Command("taskkill", "/F", "/T", "/IM", imageName).CombinedOutput()
	if err != nil {
		return 0
	}
	lower := strings.ToLower(string(out))
	return strings.Count(lower, "success") + strings.Count(lower, "êxito")
}
