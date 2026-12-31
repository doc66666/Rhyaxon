//go:build linux || darwin

package sandbox

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const Shell = "POSIX /bin/sh，变量 $RHYAX_TASKS、$RHYAX_HOME、$TMPDIR"

func (v View) run(ctx context.Context, command string) (string, int, error) {
	// A runtime error and a test failure can share an exit code.
	marker := "rhyax-" + rand.Text()
	script := `printf '%s\n' "$1"; exec /bin/sh -c "$2"`
	work := "/job/tasks/" + v.Home
	start := work
	if v.Start != "" {
		start = "/job/" + v.Start
	}
	env := []string{"HOME=/tmp", "TMPDIR=/tmp", "RHYAX_TASKS=/job/tasks", "RHYAX_HOME=" + work, "RHYAX_PROJECT=/job/project", "GOENV=off", "GOPROXY=off", "GOTOOLCHAIN=local", "GOMAXPROCS=3", "NPM_CONFIG_OFFLINE=true"}
	var cmd *exec.Cmd
	if image := os.Getenv("RHYAX_SANDBOX_IMAGE"); image != "" {
		if strings.HasPrefix(image, "-") || strings.ContainsAny(image, " \t\r\n") {
			return "", -1, errors.New("无效的本地沙箱镜像")
		}
		engine, err := exec.LookPath("podman")
		if err != nil {
			engine, err = exec.LookPath("docker")
		}
		if err != nil {
			return "", -1, unavailable(errors.New("未找到 Podman 或 Docker"))
		}
		if strings.Contains(v.Root, ",") {
			return "", -1, errors.New("容器临时路径不能含逗号")
		}
		name := "rhyax-" + strings.ToLower(rand.Text())
		args := []string{"run", "--rm", "--pull=never", "--name", name, "--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges",
			"--pids-limit=48", "--memory=1536m", "--cpus=3", "--tmpfs=/tmp:rw,nosuid,nodev,exec,size=512m",
			"--mount", "type=bind,src=" + v.Root + ",dst=/job,readonly", "--workdir", start, "--entrypoint=/bin/sh"}
		if !v.Review {
			args = append(args, "--mount", "type=bind,src="+v.work()+",dst="+work)
		}
		if filepath.Base(engine) == "podman" {
			args = append(args, "--userns=keep-id")
		}
		args = append(args, "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()))
		for _, item := range env {
			args = append(args, "--env", item)
		}
		cmd = exec.CommandContext(ctx, engine, append(args, image, "-c", script, "task", marker, command)...)
		defer func() {
			if ctx.Err() != nil {
				stop, cancel := context.WithTimeout(context.Background(), 4*time.Second)
				defer cancel()
				cleanup := exec.CommandContext(stop, engine, "rm", "-f", name)
				cleanup.Env = cmd.Env
				_ = cleanup.Run()
			}
		}()
	} else if runtime.GOOS == "linux" {
		bin, err := exec.LookPath("bwrap")
		if err != nil {
			return "", -1, unavailable(errors.New("需要本机 Bubblewrap 或配置本地 OCI 镜像 RHYAX_SANDBOX_IMAGE"))
		}
		args := []string{"--unshare-all", "--unshare-user", "--disable-userns", "--die-with-parent", "--new-session", "--cap-drop", "ALL", "--clearenv",
			"--ro-bind", "/usr", "/usr", "--ro-bind", "/bin", "/bin", "--ro-bind-try", "/lib", "/lib", "--ro-bind-try", "/lib64", "/lib64", "--proc", "/proc", "--dev", "/dev",
			"--size", "536870912", "--tmpfs", "/tmp", "--ro-bind", v.Root, "/job", "--chdir", start, "--setenv", "PATH", "/tools/go/bin:/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin"}
		// Discovery can find Go in a user toolchain outside /usr. Expose
		// the SDK components read-only, never the enclosing home or cache.
		if sdk := linuxGoSDK(); sdk != "" {
			for _, part := range []string{"bin/go", "bin/gofmt", "lib", "pkg/tool", "pkg/include", "src", "VERSION"} {
				args = append(args, "--ro-bind-try", filepath.Join(sdk, part), "/tools/go/"+part)
			}
			args = append(args, "--setenv", "GOROOT", "/tools/go")
		}
		// Offline engineering jobs need a compatible Node even on distributions
		// that still ship Node 18/20. Mount only the packaged executable.
		if exe, e := os.Executable(); e == nil {
			node := filepath.Join(filepath.Dir(exe), "tools", "node")
			if st, e := os.Lstat(node); e == nil && st.Mode().IsRegular() && st.Mode()&0111 != 0 {
				args = append(args, "--ro-bind", node, "/tools/node", "--setenv", "PATH", "/tools:/tools/go/bin:/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin")
			}
		}
		if !v.Review {
			args = append(args, "--bind", v.work(), work)
		}
		for _, item := range env {
			k, val, _ := strings.Cut(item, "=")
			args = append(args, "--setenv", k, val)
		}
		cmd = exec.CommandContext(ctx, bin, append(args, "--", "/bin/sh", "-c", "ulimit -c 0; ulimit -f 65536; "+script, "task", marker, command)...)
	} else {
		return "", -1, unavailable(errors.New("请配置本地 Podman/Docker 镜像 RHYAX_SANDBOX_IMAGE"))
	}
	cmd.Dir = v.Root
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "XDG_RUNTIME_DIR=" + os.Getenv("XDG_RUNTIME_DIR")}
	cmd.WaitDelay = 2 * time.Second
	var out capture
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err != nil && cmd.ProcessState == nil {
		return "", -1, unavailable(err)
	}
	if ctx.Err() != nil {
		return "", -1, ctx.Err()
	}
	_, output, ok := strings.Cut(out.String(), marker+"\n")
	if !ok {
		return "", -1, unavailable(fmt.Errorf("未收到隔离进程启动信号，exit %d", cmd.ProcessState.ExitCode()))
	}
	return output, cmd.ProcessState.ExitCode(), nil
}

func linuxGoSDK() string {
	path, err := FindTool("go")
	if err != nil || !filepath.IsAbs(path) {
		return ""
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil || filepath.Base(real) != "go" || filepath.Base(filepath.Dir(real)) != "bin" {
		return ""
	}
	root := filepath.Dir(filepath.Dir(real))
	if root == "/" || root == "/usr" || root == "/usr/local/go" {
		return ""
	}
	for _, part := range []string{"VERSION", "src/runtime/runtime.go", "pkg/tool/linux_" + runtime.GOARCH + "/compile"} {
		if info, e := os.Stat(filepath.Join(root, part)); e != nil || !info.Mode().IsRegular() {
			return ""
		}
	}
	return root
}
