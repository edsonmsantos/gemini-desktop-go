//go:build !windows

package updater

import (
	"os/exec"
	"syscall"
)

// spawnDetached cria um processo completamente desanexado (nova sessão) para
// sobreviver ao encerramento do processo pai.
func spawnDetached(name string, args ...string) (childProcess, error) {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return childProcess{}, err
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return childProcess{pid: cmd.Process.Pid, done: done}, nil
}

// processAlive consulta o PID no sistema (kill 0). PIDs inválidos = mortos.
// O app antigo nunca é filho deste processo, então não há caso de zumbi.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

// processExited decide se o app antigo já encerrou.
func processExited(p applyPaths, oldPid int) bool {
	return !processAlive(oldPid)
}

// canSwapFiles no Unix sempre retorna true, pois o SO permite unlinks/renames atômicos.
func canSwapFiles(self string) bool {
	return true
}
