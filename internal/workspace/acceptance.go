package workspace

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

// CheckBatch runs independent disposable snapshots with at most two
// compilers per batch. Callers write disjoint slots, then reduce in input
// order. Never publish partial results, even when the parent is cancelled.
func CheckBatch(ctx context.Context, count int, check func(context.Context, int) error) error {
	batch, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	var next atomic.Int64
	for range min(count, 2) {
		wg.Go(func() {
			for batch.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= count {
					return
				}
				if err := check(batch, i); err != nil {
					cancel(err)
					return
				}
			}
		})
	}
	wg.Wait()
	return context.Cause(batch)
}

// Verification is collected by the runtime. A model cannot submit a verdict.
type Verification struct {
	FailedTests  []string `json:"failedTests,omitempty"`
	PassedAlone  []string `json:"passedAlone,omitempty"`
	IsolationLog string   `json:"isolationLog,omitempty"`
	crashed      bool
	Strength     *Strength `json:"strength,omitempty"`
	Before       *Strength `json:"before,omitempty"`
	Digest       string    `json:"digest"`
	Build        string    `json:"build"`
	Test         string    `json:"test"`
	Tests        []string  `json:"tests,omitempty"`
	Output       string    `json:"output,omitempty"`
	Millis       int64     `json:"millis"`
}

func (v *Verification) Passed() bool {
	return v != nil && v.Build == "pass" && v.Test == "pass" && len(v.Tests) > 0 && v.Digest != ""
}

type GoSnapshot struct {
	debugModule string
	Digest      string
	Tests       map[string]string
	names       []string
	src         map[string][]byte
	modules     []string
}

var goName = regexp.MustCompile(`^[\pL\pN][\pL\pN._-]*\.go$`)
var testPass = regexp.MustCompile(`(?m)^--- PASS: (Test[^ \r\n]*) \(`)
var testFail = regexp.MustCompile(`(?m)^--- FAIL: (Test[^ \r\n]*) \(`)
var testOverride = regexp.MustCompile(`(?m)^\s*func\s+TestMain\s*\(`)

// Only plain .go sources from one package enter the scratch directory. Do
// not copy module configuration, hidden files, links or compiler response files.
func (w *Workspace) SnapshotGo(dir string) (*GoSnapshot, error) {
	if w == nil {
		return nil, errors.New("未绑定工作目录")
	}
	local, err := w.clean(dir, true)
	if err != nil {
		return nil, err
	}
	s := &GoSnapshot{src: map[string][]byte{}, Tests: map[string]string{}}
	entries, err := fs.ReadDir(w.root.FS(), filepath.ToSlash(local))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("无法读取验收目录")
	}
	h := sha256.New()
	total := 0
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") {
			continue
		}
		if !goName.MatchString(name) || len(s.names) >= 64 {
			return nil, errors.New("验收仅支持最多 64 个普通 Go 源文件")
		}
		path, err := w.clean(filepath.ToSlash(filepath.Join(local, name)), false)
		if err != nil {
			return nil, err
		}
		b, _, err := w.read(path)
		if err != nil {
			return nil, err
		}
		total += len(b)
		if total > 2<<20 || credential.Match(b) {
			return nil, errors.New("验收源码超过 2 MiB 或含敏感信息")
		}
		if testOverride.Match(b) || strings.Contains(string(b), "//go:") || strings.Contains(string(b), "// +build") {
			return nil, errors.New("自动验收暂不支持 TestMain、编译指令或平台构建标记")
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(b))
		fmt.Fprintf(h, "%s\x00%s\n", name, digest)
		if strings.HasSuffix(name, "_test.go") {
			s.Tests[name] = digest
		}
		s.names = append(s.names, name)
		s.src[name] = b
	}
	s.Digest = fmt.Sprintf("%x", h.Sum(nil))
	return s, nil
}

// Build the exact snapshot with the installed toolchain. No user shell,
// inherited credentials, auto-downloaded toolchains, network dependencies,
// build scripts or workspace configuration.
func (s *GoSnapshot) Run(ctx context.Context) (*Verification, error) {
	return s.run(ctx, false)
}

// RunDelivery keeps the full suite authoritative. Only a real delivery gets
// failure diagnostics, never draft compilation, module checks or mutants.
func (s *GoSnapshot) RunDelivery(ctx context.Context) (*Verification, error) {
	return s.run(ctx, true)
}

func (s *GoSnapshot) run(ctx context.Context, diagnose bool) (*Verification, error) {
	started := time.Now()
	v := &Verification{Digest: s.Digest, Build: "fail", Test: "pending"}
	defer func() { v.Millis = time.Since(started).Milliseconds() }()
	if len(s.names) == len(s.Tests) {
		v.Output = "缺少 Go 实现文件"
		return v, nil
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		return nil, errors.New("请安装 Go 工具链并重新启动节点")
	}
	dir, err := os.MkdirTemp("", "rhyax-verify-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	var impl []string
	for _, name := range s.names {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, name), s.src[name], 0600); err != nil {
			return nil, err
		}
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			impl = append(impl, name)
		}
	}
	build := append([]string{"build", "-trimpath", "-o", "build.out"}, impl...)
	tests := s.names
	work, mode := "off", "off"
	if len(s.modules) > 0 {
		if len(impl) == 0 {
			v.Output = "项目已初始化，尚未实现业务模块"
			return v, nil
		}
		work, mode = filepath.Join(dir, "go.work"), "on"
		build = []string{"build", "-trimpath", "-buildvcs=false"}
		for _, mod := range s.modules {
			build = append(build, "./"+mod)
		}
		tests = []string{"./acceptance"}
		if s.debugModule != "" {
			tests = []string{"./" + s.debugModule}
		}
	}
	runGo := func(args ...string) (bool, error) {
		cmd := exec.CommandContext(ctx, goBin, args...)
		cmd.Dir = dir
		cmd.Env = []string{"GOPATH=" + filepath.Join(dir, "deps"), "GOWORK=" + work, "GOENV=off", "GO111MODULE=" + mode, "GOPROXY=off", "GOTOOLCHAIN=local", "CGO_ENABLED=0", "GOOS=wasip1", "GOARCH=wasm", "GOMAXPROCS=2", "GOTELEMETRY=off"}
		for _, key := range []string{"SystemRoot", "PATH", "HOME", "USERPROFILE", "LOCALAPPDATA", "TMP", "TEMP", "TMPDIR", "GOCACHE"} {
			if value, ok := os.LookupEnv(key); ok {
				cmd.Env = append(cmd.Env, key+"="+value)
			}
		}
		out := &output{}
		cmd.Stdout, cmd.Stderr = out, out
		cmd.WaitDelay = 2 * time.Second
		err := cmd.Run()
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err == nil {
			return true, nil
		}
		if cmd.ProcessState == nil {
			return false, errors.New("无法启动 Go 工具链")
		}
		v.Output = bounded(Redact(strings.ReplaceAll(out.String(), dir, ".")), 3000)
		return false, nil
	}
	if ok, err := runGo(build...); !ok {
		return v, err
	}
	v.Build = "pass"
	if len(s.Tests) == 0 || len(s.modules) > 0 && s.src[SuitePath] == nil && s.debugModule == "" {
		v.Test = "missing"
		v.Output = "缺少 _test.go，必须补上实际执行的测试"
		return v, nil
	}
	v.Test = "compile-fail"
	if ok, err := runGo(append([]string{"test", "-trimpath", "-buildvcs=false", "-c", "-o", "suite.wasm"}, tests...)...); !ok {
		return v, err
	}
	wasm, err := os.ReadFile(filepath.Join(dir, "suite.wasm"))
	if err != nil {
		return nil, errors.New("未生成测试程序")
	}
	// WASI gets no host directories, network, stdin, environment or external
	// processes. Bound guest memory, captured output, execution and compilation.
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithMemoryLimitPages(3072).WithCloseOnContextDone(true))
	defer rt.Close(context.Background())
	// Compiling a large Go WASI binary is CPU intensive under load. Keep
	// that work out of the test execution deadline, with its own limit.
	compile, stopCompile := context.WithTimeout(ctx, 45*time.Second)
	defer stopCompile()
	if _, err = wasi_snapshot_preview1.Instantiate(compile, rt); err != nil {
		return nil, err
	}
	module, err := rt.CompileModule(compile, wasm)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if compile.Err() != nil {
		v.Output = "WASI 测试模块编译超时"
		return v, nil
	}
	if err != nil {
		v.Output = "WASI 测试模块编译失败 " + bounded(Redact(err.Error()), 300)
		return v, nil
	}
	stopCompile()
	defer module.Close(context.Background())
	run, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	runSuite(run, rt, module, v, "")
	// Reuse the compiled program and original deadline. A fresh instance
	// resets package globals. Its results never enter Tests or change Test.
	if diagnose && v.Test == "fail" && !v.crashed {
		for _, name := range v.FailedTests {
			if run.Err() != nil {
				break
			}
			single := &Verification{}
			runSuite(run, rt, module, single, "^"+regexp.QuoteMeta(name)+"$")
			if single.Test == "pass" && len(single.Tests) == 1 && single.Tests[0] == name {
				v.PassedAlone = append(v.PassedAlone, name)
			} else if slices.Contains(single.FailedTests, name) && len(v.IsolationLog) < 3000 {
				// An early setup failure may have masked a business assertion.
				// Report only new diagnostics, separately from the suite log.
				for line := range strings.SplitSeq(single.Output, "\n") {
					if line == strings.TrimSpace(line) {
						continue
					}
					line = strings.TrimSpace(line)
					if line != "" && !strings.Contains(v.Output, line) {
						v.IsolationLog += bounded(name+" "+line, 360) + "\n"
						break
					}
				}
			}
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return v, nil
}

func runSuite(run context.Context, rt wazero.Runtime, module wazero.CompiledModule, v *Verification, filter string) {
	out := &output{}
	args := []string{"suite", "-test.v", "-test.count=1", "-test.timeout=10s"}
	if filter != "" {
		args = append(args, "-test.run="+filter)
	}
	cfg := wazero.NewModuleConfig().WithName("").WithArgs(args...).WithStdout(out).WithStderr(out)
	instance, err := rt.InstantiateModule(run, module, cfg)
	if instance != nil {
		defer instance.Close(context.Background())
	}
	log := Redact(out.String())
	v.crashed = strings.Contains(log, "panic:") || strings.Contains(log, "fatal error:")
	for _, failure := range testFail.FindAllStringSubmatch(log, 256) {
		if !slices.Contains(v.FailedTests, failure[1]) {
			v.FailedTests = append(v.FailedTests, failure[1])
		}
	}
	v.Test = "fail"
	if run.Err() != nil {
		v.Output = "隔离测试超时"
		return
	}
	if err != nil {
		var exit *sys.ExitError
		if !errors.As(err, &exit) {
			log = "隔离测试异常 " + bounded(Redact(err.Error()), 300) + "\n" + log
		}
	}
	for _, match := range testPass.FindAllStringSubmatch(log, 256) {
		if !slices.Contains(v.Tests, match[1]) {
			v.Tests = append(v.Tests, match[1])
		}
	}
	if err == nil && strings.HasSuffix(strings.TrimSpace(log), "\nPASS") && len(v.Tests) > 0 && !strings.Contains(log, "--- SKIP:") && !strings.Contains(log, "--- FAIL:") && len(log) < 32*1024 {
		v.Test = "pass"
	} else if err == nil {
		log = "未取得完整测试通过记录，检查是否缺少测试、跳过用例或输出过长\n" + log
	}
	if len(log) > 3000 {
		log = bounded(log, 750) + "\n…\n" + string([]rune(log)[max(0, len([]rune(log))-2000):])
	}
	v.Output = strings.TrimSpace(log)
}
