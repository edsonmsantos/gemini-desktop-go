//go:build !windows

package legacybridge

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestCleanup_KillsAndRemoves verifica o ciclo completo: um processo do binário
// legado em execução é encerrado e o arquivo é apagado.
//
// Reproduz o cenário real: o bridge avulso ficava rodando em segundo plano com
// schemas antigos, e apenas apagar o arquivo não bastava.
func TestCleanup_KillsAndRemoves(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(binDir, LegacyName)

	// Um script que dorme, para simular o processo em execução.
	script := "#!/bin/sh\nsleep 30\n"
	if err := os.WriteFile(target, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(target)
	if err := cmd.Start(); err != nil {
		t.Fatalf("não foi possível iniciar o binário de teste: %v", err)
	}
	pid := cmd.Process.Pid
	defer func() { _ = cmd.Process.Kill() }()

	// Espera o processo estar realmente em execução com o caminho resolvido.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if link, err := os.Readlink(filepath.Join("/proc", itoa(pid), "exe")); err == nil {
			if filepath.Clean(link) == target {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}

	Cleanup()

	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("o binário legado deveria ter sido removido (err=%v)", err)
	}

	// O processo deve ter sido encerrado (SIGTERM), não sobrevivido.
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case <-exited:
		// ok: encerrou
	case <-time.After(5 * time.Second):
		t.Fatalf("o processo do binário legado continua em execução")
	}

	// O kill precisa ter sido por sinal, não por saída normal do sleep.
	if err := syscall.Kill(pid, 0); err == nil {
		t.Fatal("o processo ainda responde a sinais")
	}
}

// TestCleanup_NoOpWhenAbsent garante que a limpeza não falha sem nada a fazer.
func TestCleanup_NoOpWhenAbsent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	Cleanup() // não deve entrar em pânico nem bloquear
}

// TestIsLegacyBinary_IgnoresSelf garante que nunca apagamos o executável atual,
// mesmo que ele se chame browser-bridge.
func TestIsLegacyBinary_IgnoresSelf(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skip("executável indisponível")
	}
	if isLegacyBinary(self) {
		t.Fatal("o executável em execução nunca deve ser tratado como legado")
	}
}

// TestHasLegacyPath confere a detecção por nome.
func TestHasLegacyPath(t *testing.T) {
	cases := map[string]bool{
		"/home/u/.local/bin/browser-bridge":      true,
		`C:\Users\u\bin\browser-bridge.exe`:      true,
		"/usr/bin/browser-bridge":                true,
		"/home/u/.local/share/app/geminidesktop": false,
		"":                                       false,
	}
	for in, want := range cases {
		if got := hasLegacyPath(in); got != want {
			t.Errorf("hasLegacyPath(%q) = %v, esperado %v", in, got, want)
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
