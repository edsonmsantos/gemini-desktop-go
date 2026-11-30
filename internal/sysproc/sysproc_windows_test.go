//go:build windows

package sysproc

import (
	"os/exec"
	"syscall"
	"testing"
)

func TestHideConsole_SetsNoWindowFlags(t *testing.T) {
	cmd := exec.Command("cmd.exe")
	HideConsole(cmd)

	if cmd.SysProcAttr == nil {
		t.Fatal("SysProcAttr não deveria ser nil")
	}
	if !cmd.SysProcAttr.HideWindow {
		t.Error("esperava HideWindow=true")
	}
	if cmd.SysProcAttr.CreationFlags&createNoWindow == 0 {
		t.Errorf("esperava flag CREATE_NO_WINDOW, obteve %#x", cmd.SysProcAttr.CreationFlags)
	}
}

func TestHideConsole_PreservesExistingFlags(t *testing.T) {
	const existing = 0x00000008 // DETACHED_PROCESS
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: existing}
	HideConsole(cmd)

	if cmd.SysProcAttr.CreationFlags&existing == 0 {
		t.Errorf("flag existente foi perdida: %#x", cmd.SysProcAttr.CreationFlags)
	}
	if cmd.SysProcAttr.CreationFlags&createNoWindow == 0 {
		t.Errorf("CREATE_NO_WINDOW não aplicada: %#x", cmd.SysProcAttr.CreationFlags)
	}
}
