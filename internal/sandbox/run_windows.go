package sandbox

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

const Shell = "Windows cmd.exe /d /s /c，无 PowerShell 或 Select-String。查文本用 search_text，读文件用 read_file。变量 %RHYAX_TASKS%、%RHYAX_HOME%、%TEMP%。直接调用 node 程序，避免使用 child_process、NUL 重定向或依赖上次命令的临时目录"
const (
	securityCapabilities = 0x20009
	jobList              = 0x2000d
	tokenIsAppContainer  = 29
)

type capabilities struct {
	sid             *windows.SID
	entries         *windows.SIDAndAttributes
	count, reserved uint32
}

func newIdentity(tmp string) (*windows.SID, func(), error) {
	lib := windows.NewLazySystemDLL("userenv.dll")
	create := lib.NewProc("CreateAppContainerProfile")
	remove := lib.NewProc("DeleteAppContainerProfile")
	if err := create.Find(); err != nil {
		return nil, nil, err
	}
	if err := remove.Find(); err != nil {
		return nil, nil, err
	}
	profile := "rhyaxon.task." + strings.ToLower(rand.Text())
	name, _ := windows.UTF16PtrFromString(profile)
	var sid *windows.SID
	hr, _, _ := create.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), 0, 0, uintptr(unsafe.Pointer(&sid)))
	if hr != 0 || sid == nil {
		return nil, nil, AppContainerError(hr)
	}
	cleanup := func() { windows.FreeSid(sid); remove.Call(uintptr(unsafe.Pointer(name))) }
	if err := os.MkdirAll(filepath.Join(tmp, "Packages", profile, "AC", "Temp"), 0700); err != nil {
		cleanup()
		return nil, nil, err
	}
	return sid, cleanup, nil
}

// Only called on the job's private, disposable copy. Never edit host workspace ACLs.
func allow(dir string, sid *windows.SID, write bool) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	mask := "0x1200a9" // read, traverse and execute
	if write {
		mask = "0x1301bf"
	} // modify, no ownership/DACL management
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + user.User.Sid.String() + ")(A;OICI;" + mask + ";;;" + sid.String() + ")")
	if err != nil {
		return err
	}
	d, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, d, nil)
}

func newJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	var lim windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	lim.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS | windows.JOB_OBJECT_LIMIT_JOB_MEMORY | windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	lim.BasicLimitInformation.ActiveProcessLimit = 48
	lim.JobMemoryLimit = 1536 << 20
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&lim)), uint32(unsafe.Sizeof(lim))); err != nil {
		windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

func (v View) run(ctx context.Context, command string) (result string, code int, launchErr error) {
	bootstrapping := true
	stage := "准备隔离身份"
	defer func() {
		if bootstrapping && launchErr != nil && ctx.Err() == nil {
			launchErr = unavailable(&startFailure{stage, launchErr})
		}
	}()
	var sid *windows.SID
	if !v.Local {
		var cleanup func()
		var err error
		sid, cleanup, err = newIdentity(v.temp())
		if err != nil {
			return "", -1, err
		}
		defer cleanup()
		stage = "设置隔离目录权限"
		if err = allow(v.Root, sid, false); err != nil {
			return "", -1, err
		}
		if !v.Review {
			if err = allow(v.work(), sid, true); err != nil {
				return "", -1, err
			}
		}
		if err = allow(v.temp(), sid, true); err != nil {
			return "", -1, err
		}
	}
	stage = "读取系统目录"
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return "", -1, err
	}
	win, err := windows.GetWindowsDirectory()
	if err != nil {
		return "", -1, err
	}
	shell := filepath.Join(sys, "cmd.exe")
	var program string
	env := []string{"SystemRoot=" + win, "WINDIR=" + win, "ComSpec=" + shell, "PATH=" + sys + ";" + win, "PATHEXT=.COM;.EXE;.BAT;.CMD",
		"RHYAX_PROJECT=" + filepath.Join(v.Root, "project"), "RHYAX_HOME=" + v.work(), "RHYAX_TASKS=" + filepath.Join(v.Root, "tasks"), "TEMP=" + v.temp(), "TMP=" + v.temp(), "HOME=" + v.temp(), "USERPROFILE=" + v.temp(), "APPDATA=" + v.temp(), "LOCALAPPDATA=" + v.temp(),
		"PYTHONUTF8=1", "PYTHONIOENCODING=utf-8", "NODE_OPTIONS=--preserve-symlinks --preserve-symlinks-main", "GOENV=off", "GOPROXY=off", "GOTOOLCHAIN=local", "CGO_ENABLED=0", "GOMAXPROCS=3", "NPM_CONFIG_OFFLINE=true"}
	if v.Local {
		// Use installed tools, but do not pass provider tokens or the parent's
		// entire environment to child processes. Keep scratch data per job.
		env = []string{"SystemRoot=" + win, "WINDIR=" + win, "ComSpec=" + shell, "PATH=" + os.Getenv("PATH"),
			"PATHEXT=.COM;.EXE;.BAT;.CMD", "RHYAX_HOME=" + v.work(), "RHYAX_TASKS=" + filepath.Join(v.Root, "tasks"),
			"TEMP=" + v.temp(), "TMP=" + v.temp(), "PYTHONUTF8=1", "PYTHONIOENCODING=utf-8", "PYTHONDONTWRITEBYTECODE=1"}
		for _, key := range []string{"USERPROFILE", "USERNAME", "APPDATA", "LOCALAPPDATA", "ProgramData", "ProgramFiles", "ProgramFiles(x86)", "SystemDrive", "HOMEDRIVE", "HOMEPATH", "OneDrive", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "CommonProgramFiles", "PSModulePath"} {
			if val := os.Getenv(key); val != "" && !strings.ContainsAny(val, "\r\n") {
				env = append(env, key+"="+val)
			}
		}
	} else if !v.probe {
		// An unavailable compiler is a toolchain problem, not an isolation failure.
		bootstrapping = false
		if strings.HasPrefix(command, "python ") {
			py, e := sdk(ctx, "python.exe", []string{"python.exe", "Lib", "DLLs", "LICENSE.txt"})
			if e != nil {
				return "", -1, e
			}
			env[3] += ";" + py
			program = filepath.Join(py, "python.exe")
		}
		if v.ProjectTool == "" || v.ProjectTool == "go" {
			goDir := v.projectGo
			var e error
			if goDir == "" {
				goDir, e = goSDK(ctx)
			}
			if e == nil {
				env[3] += ";" + filepath.Join(goDir, "bin")
				program = filepath.Join(goDir, "bin", "go.exe")
				env = append(env, "GOROOT="+goDir, "GOCACHE="+filepath.Join(v.temp(), "gocache"))
			} else if strings.Contains(command, "go ") {
				return "", -1, e
			}
		}
		if v.ProjectTool == "" || v.ProjectTool == "node" {
			items := []string{"node.exe"}
			if v.ProjectTool == "" {
				items = append(items, "npm.cmd", "node_modules/npm")
			}
			if nodeDir, e := sdk(ctx, "node.exe", items); e == nil {
				env[3] += ";" + nodeDir
				program = filepath.Join(nodeDir, "node.exe")
			} else if strings.Contains(command, "node ") {
				return "", -1, e
			}
		}
		bootstrapping = true
	}
	stage = "准备隔离环境变量"
	slices.Sort(env)
	block, err := syscall.UTF16FromString(strings.Join(env, "\n"))
	if err != nil {
		return "", -1, err
	}
	for i, c := range block {
		if c == '\n' {
			block[i] = 0
		}
	}
	block = append(block, 0)
	stage = "创建进程作业"
	job, err := newJob()
	if err != nil {
		return "", -1, err
	}
	defer windows.CloseHandle(job)
	stage = "创建输入输出管道"
	in, err := os.Open(os.DevNull)
	if err != nil {
		return "", -1, err
	}
	defer in.Close()
	r, w, err := os.Pipe()
	if err != nil {
		return "", -1, err
	}
	defer r.Close()
	defer w.Close()
	handles := []windows.Handle{windows.Handle(in.Fd()), windows.Handle(w.Fd())}
	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput, si.StdOutput, si.StdErr = handles[0], handles[1], handles[1]
	stage = "设置进程隔离属性"
	attrs, err := windows.NewProcThreadAttributeList(3)
	if err != nil {
		return "", -1, err
	}
	defer attrs.Delete()
	caps := capabilities{sid: sid}
	if !v.Local {
		if err = attrs.Update(securityCapabilities, unsafe.Pointer(&caps), unsafe.Sizeof(caps)); err != nil {
			return "", -1, err
		}
	}
	if err = attrs.Update(jobList, unsafe.Pointer(&job), unsafe.Sizeof(job)); err != nil {
		return "", -1, err
	}
	if err = attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), uintptr(len(handles))*unsafe.Sizeof(handles[0])); err != nil {
		return "", -1, err
	}
	si.ProcThreadAttributeList = attrs.List()
	lineText := syscall.EscapeArg(shell) + " /d /q /s /c \"" + command + "\""
	if len(v.argv) > 0 {
		if program == "" {
			return "", -1, errors.New("没有可用的工程运行时")
		}
		shell = program
		words := []string{syscall.EscapeArg(program)}
		for _, a := range v.argv[1:] {
			words = append(words, syscall.EscapeArg(a))
		}
		lineText = strings.Join(words, " ")
	}
	app, err := windows.UTF16PtrFromString(shell)
	if err != nil {
		return "", -1, err
	}
	line, err := windows.UTF16PtrFromString(lineText)
	if err != nil {
		return "", -1, err
	}
	cwd, err := windows.UTF16PtrFromString(v.cwd())
	if err != nil {
		return "", -1, err
	}
	for _, h := range handles {
		if err = windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
			return "", -1, err
		}
	}
	var pi windows.ProcessInformation
	flags := uint32(windows.CREATE_NO_WINDOW | windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_SUSPENDED | windows.CREATE_UNICODE_ENVIRONMENT)
	stage = "创建隔离进程"
	err = windows.CreateProcess(app, line, nil, nil, true, flags, &block[0], cwd, &si.StartupInfo, &pi)
	runtime.KeepAlive(caps)
	w.Close()
	in.Close()
	if err != nil {
		return "", -1, fmt.Errorf("AppContainer: %w", err)
	}
	defer windows.CloseHandle(pi.Process)
	defer windows.CloseHandle(pi.Thread)
	if !v.Local {
		stage = "验证隔离令牌"
		var token windows.Token
		if err = windows.OpenProcessToken(pi.Process, windows.TOKEN_QUERY, &token); err != nil {
			return "", -1, err
		}
		var check, size uint32
		err = windows.GetTokenInformation(token, tokenIsAppContainer, (*byte)(unsafe.Pointer(&check)), 4, &size)
		token.Close()
		if err != nil {
			return "", -1, err
		}
		if check != 1 {
			return "", -1, errors.New("AppContainer 令牌校验失败")
		}
	}
	if err = ctx.Err(); err != nil {
		return "", -1, err
	}
	stage = "启动隔离进程"
	if _, err = windows.ResumeThread(pi.Thread); err != nil {
		return "", -1, err
	}
	bootstrapping = false
	var wg sync.WaitGroup
	var out capture
	wg.Add(1)
	go func() { defer wg.Done(); _, _ = io.Copy(&out, r) }()
	for ctx.Err() == nil {
		status, waitErr := windows.WaitForSingleObject(pi.Process, 60)
		if waitErr != nil {
			err = waitErr
			break
		}
		if status == windows.WAIT_OBJECT_0 {
			break
		}
	}
	// A successful shell can leave detached children holding stdout or writing.
	if killErr := windows.TerminateJobObject(job, 1); killErr != nil {
		return "", -1, killErr
	}
	wg.Wait()
	if err != nil {
		return "", -1, err
	}
	var exit uint32
	if err = windows.GetExitCodeProcess(pi.Process, &exit); err != nil {
		return "", -1, err
	}
	text := out.String()
	if !utf8.ValidString(text) {
		// Console utilities can mix OEM diagnostics with UTF-8 program output.
		lines := strings.Split(text, "\n")
		for i, line := range lines {
			if utf8.ValidString(line) {
				continue
			}
			b := []byte(line)
			buf := make([]uint16, len(b))
			if n, e := windows.MultiByteToWideChar(1, 0, &b[0], int32(len(b)), &buf[0], int32(len(buf))); e == nil {
				lines[i] = windows.UTF16ToString(buf[:n])
			}
		}
		text = strings.Join(lines, "\n")
	}
	return text, int(exit), nil
}
