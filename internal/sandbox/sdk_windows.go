package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/windows"
)

var pythonDLL = regexp.MustCompile(`^(python3[0-9]*t?|vcruntime140(_1)?)\.dll$`)
var pythonArchive = regexp.MustCompile(`^python3[0-9]+t?\.zip$`)

// The Windows embeddable distribution puts compiled standard modules next
// to python.exe. An arbitrary .pyd, .dll or ._pth can belong to the host app.
var pythonEmbeddedModules = []string{
	"pyexpat.pyd", "select.pyd", "unicodedata.pyd", "winsound.pyd",
	"_asyncio.pyd", "_bz2.pyd", "_ctypes.pyd", "_decimal.pyd", "_elementtree.pyd",
	"_hashlib.pyd", "_lzma.pyd", "_multiprocessing.pyd", "_overlapped.pyd",
	"_queue.pyd", "_socket.pyd", "_sqlite3.pyd", "_ssl.pyd", "_uuid.pyd",
	"_wmi.pyd", "_zoneinfo.pyd", "libcrypto-3.dll", "libssl-3.dll", "libffi-8.dll", "sqlite3.dll",
}

// Only SDK distribution files are copied. Giving an AppContainer access to
// PATH or granting permissions on a user's tool installation would expose
// unrelated executables, user configuration and adjacent workspaces.
// Preparing a cold Go SDK can take longer than a complete Node/Python task.
var cacheLocks = map[string]chan struct{}{"python.exe": make(chan struct{}, 1), "go.exe": make(chan struct{}, 1), "node.exe": make(chan struct{}, 1)}

func goSDK(ctx context.Context) (string, error) {
	return sdk(ctx, "go.exe", []string{"bin/go.exe", "bin/gofmt.exe", "src", "lib", "pkg/tool", "pkg/include", "go.env", "VERSION", "LICENSE"})
}

// Separate the one-time SDK preparation from the per-command execution limit.
func (v *View) PrepareProjectGo(ctx context.Context) error {
	var err error
	v.projectGo, err = goSDK(ctx)
	return err
}

func bundledGo(src string) string {
	app, err := os.Executable()
	if err != nil || !strings.EqualFold(filepath.Clean(src), filepath.Join(filepath.Dir(app), "Tools", "go")) {
		return ""
	}
	bin := filepath.Join(src, "bin", "rhyaxon-go.exe")
	if st, err := os.Lstat(bin); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
		return bin
	}
	return ""
}

func sdk(ctx context.Context, exe string, items []string) (string, error) {
	lock := cacheLocks[exe]
	select {
	case lock <- struct{}{}:
		defer func() { <-lock }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	bin, err := FindTool(exe)
	if err != nil {
		return "", err
	}
	bin, err = filepath.EvalSymlinks(bin)
	if err != nil {
		return "", err
	}
	src := filepath.Dir(bin)
	var archive string
	if exe == "python.exe" {
		// Resolve launchers (including uv) outside the task in an isolated
		// interpreter, without loading site packages or any task code.
		cmd := exec.CommandContext(ctx, bin, "-I", "-S", "-X", "utf8", "-c", "import sys;print(sys.base_prefix)")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		cmd.Env = []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "PATH=" + os.Getenv("PATH"), "USERPROFILE=" + os.Getenv("USERPROFILE"), "LOCALAPPDATA=" + os.Getenv("LOCALAPPDATA")}
		b, err := cmd.Output()
		if err != nil {
			return "", err
		}
		src = strings.TrimSpace(string(b))
		if !filepath.IsAbs(src) {
			return "", fmt.Errorf("invalid Python installation")
		}
		bin = filepath.Join(src, "python.exe")
		ds, err := os.ReadDir(src)
		if err != nil {
			return "", err
		}
		for _, entry := range ds {
			if pythonDLL.MatchString(entry.Name()) {
				items = append(items, entry.Name())
			}
			if pythonArchive.MatchString(entry.Name()) && entry.Type().IsRegular() {
				base := strings.TrimSuffix(entry.Name(), ".zip")
				if st, e := os.Lstat(filepath.Join(src, base+".dll")); e == nil && st.Mode().IsRegular() {
					archive = entry.Name()
				}
			}
		}
		if archive != "" {
			items = append(items, archive)
			items = append(items, pythonEmbeddedModules...)
		}
	}
	var prepared string
	if exe == "go.exe" {
		src = filepath.Dir(src)
		prepared = bundledGo(src)
		if prepared != "" {
			bin = prepared
		}
	}
	st, err := os.Stat(bin)
	if err != nil {
		return "", err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(fmt.Sprint(bin, st.Size(), st.ModTime().UnixNano(), items)))
	root := filepath.Join(cache, "Rhyaxon", "sandbox-sdk")
	dst := filepath.Join(root, fmt.Sprintf("%s-%x", strings.TrimSuffix(exe, ".exe"), sum[:8]))
	if fi, err := os.Lstat(dst); err == nil && fi.IsDir() {
		return dst, nil
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(root, "install-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	sid, err := windows.StringToSid("S-1-15-2-1")
	if err != nil {
		return "", err
	}
	if err = allow(tmp, sid, false); err != nil {
		return "", err
	}
	var files []string
	for _, name := range items {
		path := filepath.Join(src, name)
		if st, err := os.Lstat(path); err != nil || st.Mode()&os.ModeSymlink != 0 {
			continue
		}
		err = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || d.Name() == "docs" || d.Name() == "man" || exe == "python.exe" && (strings.EqualFold(d.Name(), "site-packages") || d.Name() == "__pycache__" || d.Name() == "test" || d.Name() == "ensurepip") {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(src, p)
			if err != nil {
				return err
			}
			target := filepath.Join(tmp, rel)
			if d.IsDir() {
				return os.MkdirAll(target, 0700)
			}
			if !d.Type().IsRegular() || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			if p == path {
				if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
					return err
				}
			}
			files = append(files, rel)
			return ctx.Err()
		})
		if err != nil {
			return "", err
		}
	}
	queue := make(chan string, len(files))
	for _, rel := range files {
		queue <- rel
	}
	close(queue)
	workers, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for rel := range queue {
				if workers.Err() != nil {
					return
				}
				source := filepath.Join(src, rel)
				if prepared != "" && rel == filepath.Join("bin", "go.exe") {
					source = prepared
				}
				data, e := os.ReadFile(source)
				if e == nil {
					e = os.WriteFile(filepath.Join(tmp, rel), data, 0600)
				}
				if e != nil {
					stop(e)
					return
				}
			}
		})
	}
	wg.Wait()
	if err := context.Cause(workers); err != nil {
		return "", err
	}
	if archive != "" {
		// Preserve isolated import semantics, without host paths or site hooks.
		filename := strings.TrimSuffix(archive, ".zip") + "._pth"
		if err = os.WriteFile(filepath.Join(tmp, filename), []byte(archive+"\n.\n"), 0600); err != nil {
			return "", err
		}
	}
	if exe == "go.exe" && prepared == "" {
		if err = buildSandboxGo(ctx, src, tmp); err != nil {
			return "", err
		}
	}
	if err = os.Rename(tmp, dst); err != nil {
		if fi, e := os.Lstat(dst); e != nil || !fi.IsDir() {
			return "", err
		}
	}
	return dst, nil
}

// Some AppContainer policies deny opening the NUL device. Build a private
// cmd/go using a build overlay for os/exec's two null stream opens. The
// host SDK, global device ACLs and compiled user programs are unchanged.
func buildSandboxGo(ctx context.Context, src, dst string) error {
	input := filepath.Join(src, "src", "os", "exec", "exec.go")
	data, err := os.ReadFile(input)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "rhyax-go-tool-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	code := strings.NewReplacer("os.Open(os.DevNull)", `os.CreateTemp("", "in-")`, "os.OpenFile(os.DevNull, os.O_WRONLY, 0)", `os.CreateTemp("", "out-")`).Replace(string(data))
	target := filepath.Join(dir, "exec.go")
	if err = os.WriteFile(target, []byte(code), 0600); err != nil {
		return err
	}
	overlay, err := json.Marshal(map[string]map[string]string{"Replace": {input: target}})
	if err != nil {
		return err
	}
	config := filepath.Join(dir, "overlay.json")
	if err = os.WriteFile(config, overlay, 0600); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, filepath.Join(src, "bin", "go.exe"), "build", "-overlay", config, "-o", filepath.Join(dst, "bin", "go.exe"), "cmd/go")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Dir = dir
	cmd.Env = []string{"GOROOT=" + src, "GOENV=off", "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off", "CGO_ENABLED=0", "GOMAXPROCS=4"}
	for _, key := range []string{"SystemRoot", "WINDIR", "LOCALAPPDATA", "USERPROFILE", "TEMP", "TMP"} {
		cmd.Env = append(cmd.Env, key+"="+os.Getenv(key))
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("准备沙箱 Go 工具失败: %w %s", err, out)
	}
	return nil
}
