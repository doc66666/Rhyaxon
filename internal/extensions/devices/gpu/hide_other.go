//go:build !windows

package gpu

import "os/exec"

func hideCommand(*exec.Cmd) {}
