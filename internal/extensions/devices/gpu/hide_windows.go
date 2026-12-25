package gpu

import (
	"os/exec"
	"syscall"
)

// Periodic checks in a desktop client should never flash a console.
func hideCommand(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }
