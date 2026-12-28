package workspace

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Limit capture, not just the response returned to the LLM.
type output struct{ strings.Builder }

// Resolve common local queries without launching a shell. Match whole strings
// so extra arguments or chained commands always take the approval path.
func (w *Workspace) query(cmd string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(cmd)) {
	case "pwd", "get-location":
		return w.Path(), true
	case "date", "get-date":
		return time.Now().Format(time.RFC3339), true
	}
	return "", false
}

func (o *output) Write(b []byte) (int, error) {
	if remaining := 32*1024 - o.Len(); remaining > 0 {
		o.Builder.Write(b[:min(remaining, len(b))])
	}
	return len(b), nil
}

func run(ctx context.Context, dir, command string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		bin, err := exec.LookPath("pwsh.exe")
		if err != nil {
			bin = "powershell.exe"
		}
		cmd = exec.CommandContext(ctx, bin, "-NoLogo", "-NonInteractive", "-NoProfile", "-Command", command)
	} else {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-c", command)
	}
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	for _, key := range []string{"PATH", "SystemRoot", "TEMP", "TMP", "HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "LANG", "COMSPEC", "PATHEXT"} {
		if v, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+v)
		}
	}
	out := &output{}
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil && cmd.ProcessState == nil {
		return "", fmt.Errorf("无法启动命令")
	}
	return fmt.Sprintf("exit %d\n%s", cmd.ProcessState.ExitCode(), bounded(Redact(out.String()), 6000)), nil
}
