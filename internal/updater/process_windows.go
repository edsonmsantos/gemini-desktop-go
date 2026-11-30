//go:build windows

package updater

import (
	"os"
	"os/exec"
	"syscall"
)

// constDetachedProcess espelha DETACHED_PROCESS (0x8), ausente no syscall stdlib.
const constDetachedProcess = 0x00000008

// spawnDetached cria um processo sem janela e desanexado do console do pai.
func spawnDetached(name string, args ...string) (childProcess, error) {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: constDetachedProcess | syscall.CREATE_NEW_PROCESS_GROUP,
	}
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

// processAlive consulta o processo via OpenProcess (PROCESS_QUERY_LIMITED_INFORMATION).
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	const processQueryLimitedInformation = 0x1000
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return true // indeterminado: assume vivo (caminho conservador)
	}
	return code == 259 // STILL_ACTIVE
}

// exeUnlocked verifica se o executável já não está travado por um processo
// em execução (Windows trava o arquivo do exe ativo). Usa uma sondagem de
// renomeação revertida imediatamente.
func exeUnlocked(self string) bool {
	probe := self + ".updlock"
	if err := os.Rename(self, probe); err != nil {
		return false // ainda travado
	}
	_ = os.Rename(probe, self) // revert imediato
	return true
}

// processExited decide se o app antigo encerrou com base na verificação estrita do PID.
// A sonda de rename não deve ser usada como sinal de término do processo, pois o Windows
// permite renomear executáveis em execução.
func processExited(p applyPaths, oldPid int) bool {
	return !processAlive(oldPid)
}

// canSwapFiles verifica se o executável não está bloqueado por antivírus ou handles
// residuais antes de iniciar a operação de swap.
func canSwapFiles(self string) bool {
	return exeUnlocked(self)
}
