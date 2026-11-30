//go:build windows

// Package sysproc centraliza ajustes de processo específicos de plataforma.
package sysproc

import (
	"os/exec"
	"syscall"
)

// CREATE_NO_WINDOW: o processo filho não cria janela de console.
const createNoWindow = 0x08000000

// HideConsole garante que o subprocesso não abra uma janela de console visível.
// Necessário porque o app roda como GUI (windowsgui) sem console próprio: sem
// isso, cada filho cria uma janela preta na tela do usuário.
func HideConsole(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}
