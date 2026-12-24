//go:build !windows && !linux

package embedding

import "os/exec"

func hide(*exec.Cmd) {}

func supervise(*exec.Cmd) (func(), error) { return func() {}, nil }
