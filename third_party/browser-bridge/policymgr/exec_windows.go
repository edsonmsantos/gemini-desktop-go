//go:build windows

package policymgr

import (
	"os/exec"
	"syscall"
)

// CREATE_NO_WINDOW: o processo filho não cria janela de console.
const createNoWindow = 0x08000000

// hideConsole evita que subprocessos (reg.exe, etc.) abram uma janela de
// console visível quando o app host roda como GUI no Windows.
func hideConsole(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}
