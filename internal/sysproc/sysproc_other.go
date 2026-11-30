//go:build !windows

// Package sysproc centraliza ajustes de processo específicos de plataforma.
package sysproc

import "os/exec"

// HideConsole não é necessário fora do Windows: não há janela de console a
// esconder para subprocessos de um app com UI nativa.
func HideConsole(cmd *exec.Cmd) {}
