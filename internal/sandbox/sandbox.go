// Package sandbox runs one command against a disposable projection of one task.
// Root and Home are trusted, newly-created directories, never model input.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// Only bootstrap failures are eligible for a mode change. Program exits,
// malformed requests, cancellation and timeouts do not grant host execution.
var ErrUnavailable = errors.New("沙箱启动失败")

// Inventory and execution must agree. A Windows Store activation alias may
// resolve on PATH even when the interpreter is not installed. Don't launch it.
func FindTool(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil || runtime.GOOS != "windows" {
		return path, err
	}
	switch strings.TrimSuffix(strings.ToLower(name), ".exe") {
	case "python", "python3", "go", "node":
		if strings.EqualFold(filepath.Base(filepath.Dir(path)), "WindowsApps") ||
			!strings.EqualFold(filepath.Ext(path), ".exe") {
			return "", exec.ErrNotFound
		}
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return "", exec.ErrNotFound
		}
	}
	return path, nil
}

// AppContainerError preserves only the HRESULT from CreateAppContainerProfile.
// The rest of a bootstrap error can include private paths or process output.
type AppContainerError uint32

func (e AppContainerError) Error() string { return fmt.Sprintf("AppContainer SID: 0x%08X", uint32(e)) }

// Keep raw errors local. Only constant stage names and numeric codes may be
// shown by a workstation or a support report, never the process output.
type startFailure struct {
	stage string
	cause error
}

func (e *startFailure) Error() string { return e.stage + ": " + e.cause.Error() }
func (e *startFailure) Unwrap() error { return e.cause }

type probeExit uint32

func (e probeExit) Error() string { return fmt.Sprintf("自检进程退出 0x%08X", uint32(e)) }

func Diagnostic(err error) string {
	if !errors.Is(err, ErrUnavailable) {
		return ""
	}
	var hr AppContainerError
	if errors.As(err, &hr) {
		return hr.Error()
	}
	var exit probeExit
	if errors.As(err, &exit) {
		return exit.Error()
	}
	var step *startFailure
	if !errors.As(err, &step) {
		return ""
	}
	var code syscall.Errno
	if errors.As(err, &code) {
		return fmt.Sprintf("%s，系统错误 %d（0x%08X）", step.stage, uint32(code), uint32(code))
	}
	return step.stage
}

func unavailable(err error) error { return fmt.Errorf("%w: %w", ErrUnavailable, err) }
func Probe(ctx context.Context) error {
	tmp, err := os.MkdirTemp("", "rhyax-probe-")
	if err != nil {
		return unavailable(&startFailure{"创建临时目录", err})
	}
	defer os.RemoveAll(tmp)
	v := View{Root: tmp, Home: "probe", probe: true}
	if err = os.MkdirAll(v.work(), 0700); err != nil {
		return unavailable(&startFailure{"创建隔离工作目录", err})
	}
	_, code, err := v.Run(ctx, "exit 0")
	if err != nil {
		return err
	}
	if code != 0 {
		return unavailable(probeExit(code))
	}
	return nil
}

type View struct {
	Local       bool // Set only for an owner job, never by the command or a remote worker.
	probe       bool
	projectGo   string
	argv        []string
	ProjectTool string // Validated project command. Other shells retain the full environment.
	Start       string // validated task directory or read-only project copy
	Root        string // private staging area, contains tasks/ and tmp/
	Home        string // relative to tasks/
	Review      bool
}

func (v View) cwd() string {
	if v.Local && os.PathSeparator == '\\' && filepath.IsAbs(v.Start) {
		return v.Start
	}
	if v.Start == "" {
		return v.work()
	}
	return filepath.Join(v.Root, filepath.FromSlash(v.Start))
}

func (v View) work() string { return filepath.Join(v.Root, "tasks", v.Home) }
func (v View) temp() string { return filepath.Join(v.Root, "tmp") }

// RunProject receives a validated executable and separate argument values.
// Never concatenate user data into cmd.exe. Other task shells are unchanged.
func (v View) RunProject(ctx context.Context, argv []string) (string, int, error) {
	if len(argv) < 2 || argv[0] != v.ProjectTool || !v.Review || v.Local {
		return "", -1, errors.New("无效的工程程序")
	}
	switch argv[0] {
	case "node", "python", "python3", "go":
	default:
		return "", -1, errors.New("工程运行时无效")
	}
	if runtime.GOOS == "windows" {
		v.argv = argv
		return v.Run(ctx, strings.Join(argv, " "))
	}
	// The existing POSIX sandbox accepts a single /bin/sh -c argument.
	// Quote each word including blank strings, without shell expansion.
	words := make([]string, len(argv))
	for i, arg := range argv {
		words[i] = "'" + strings.ReplaceAll(arg, "'", "'\"'\"'") + "'"
	}
	return v.Run(ctx, strings.Join(words, " "))
}

func (v View) Run(ctx context.Context, command string) (string, int, error) {
	if v.Start != "" && !(v.Local && os.PathSeparator == '\\' && filepath.IsAbs(v.Start)) && (!filepath.IsLocal(v.Start) || v.Start == ".") {
		return "", -1, errors.New("无效的沙箱启动目录")
	}
	if strings.TrimSpace(command) == "" || len(command) > 6000 || strings.ContainsRune(command, 0) || !filepath.IsLocal(v.Home) || v.Home == "." || !filepath.IsAbs(v.Root) {
		return "", -1, errors.New("无效的沙箱命令或任务目录")
	}
	if err := os.MkdirAll(v.temp(), 0700); err != nil {
		return "", -1, unavailable(&startFailure{"创建临时工作目录", err})
	}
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
