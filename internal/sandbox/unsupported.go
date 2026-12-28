//go:build !linux && !darwin && !windows

package sandbox

import (
	"context"
	"errors"
)

const Shell = "当前平台不支持沙箱命令"

func (v View) run(context.Context, string) (string, int, error) {
	return "", -1, unavailable(errors.New(Shell))
}
