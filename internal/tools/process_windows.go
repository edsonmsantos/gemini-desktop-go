//go:build windows

package tools

import (
	"os/exec"

	"geminidesktop-go/internal/sysproc"
)

func configureCommand(cmd *exec.Cmd) {
	sysproc.HideConsole(cmd)
}

func killCommandGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}

func shellCommand(command string) *exec.Cmd {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", command)
	sysproc.HideConsole(cmd)
	return cmd
}
