// Package sandbox runs one command against a disposable projection of one task.
// Root and Home are trusted, newly-created directories, never model input.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Only bootstrap failures are eligible for a mode change. Program exits,
// malformed requests, cancellation and timeouts do not grant host execution.
var ErrUnavailable = errors.New("沙箱启动失败")

func unavailable(err error) error { return fmt.Errorf("%w: %w", ErrUnavailable, err) }
func Probe(ctx context.Context) error {
	tmp, err := os.MkdirTemp("", "rhyax-probe-")
	if err != nil {
		return unavailable(err)
	}
	defer os.RemoveAll(tmp)
	v := View{Root: tmp, Home: "probe", probe: true}
	if err = os.MkdirAll(v.work(), 0700); err != nil {
		return unavailable(err)
	}
	_, code, err := v.Run(ctx, "exit 0")
	if err != nil {
		return err
	}
	if code != 0 {
		return unavailable(fmt.Errorf("启动自检 exit %d", code))
	}
	return nil
}

type View struct {
	probe  bool
	Start  string // validated task directory or read-only project copy
	Root   string // private staging area, contains tasks/ and tmp/
	Home   string // relative to tasks/
	Review bool
}

func (v View) cwd() string {
	if v.Start == "" {
		return v.work()
	}
	return filepath.Join(v.Root, filepath.FromSlash(v.Start))
}

func (v View) work() string { return filepath.Join(v.Root, "tasks", v.Home) }
func (v View) temp() string { return filepath.Join(v.Root, "tmp") }

func (v View) Run(ctx context.Context, command string) (string, int, error) {
	if v.Start != "" && (!filepath.IsLocal(v.Start) || v.Start == ".") {
		return "", -1, errors.New("无效的沙箱启动目录")
	}
	if strings.TrimSpace(command) == "" || len(command) > 6000 || strings.ContainsRune(command, 0) || !filepath.IsLocal(v.Home) || v.Home == "." || !filepath.IsAbs(v.Root) {
		return "", -1, errors.New("无效的沙箱命令或任务目录")
	}
	if err := os.MkdirAll(v.temp(), 0700); err != nil {
		return "", -1, unavailable(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", -1, err
	}
	out, code, err := v.run(ctx, command)
	if ctx.Err() != nil {
		return "", -1, ctx.Err()
	}
	if err != nil {
		return "", -1, fmt.Errorf("沙箱未能执行: %w", err)
	}
	return strings.ToValidUTF8(out, "�"), code, nil
}

type capture struct{ strings.Builder }

func (b *capture) Write(data []byte) (int, error) {
	n := len(data)
	if room := 24576 - b.Len(); room > 0 {
		b.Builder.Write(data[:min(n, room)])
	}
	return n, nil
}
