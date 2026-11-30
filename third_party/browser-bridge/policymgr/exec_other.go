//go:build !windows

package policymgr

import "os/exec"

// hideConsole é no-op fora do Windows (não há janela de console a esconder).
func hideConsole(cmd *exec.Cmd) {}
