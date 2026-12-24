//go:build !windows

package mcp

import (
	"os/exec"
)

func hideCommand(cmd *exec.Cmd) {}
