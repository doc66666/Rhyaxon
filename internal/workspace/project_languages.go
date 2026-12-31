package workspace

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

func ProjectTest(tool string) string {
	switch tool {
	case "go":
		return "go test ./..."
	case "python", "python3":
		return "python -m unittest discover"
	case "node":
		return "node --test"
	}
	return ""
}

func (f ProjectFiles) nativeCommand(args []string) ([]string, error) {
	invalid := errors.New("请使用 go test ./...、go run 文件.go、python -m unittest discover 或 python 文件.py")
	cmd := strings.Join(args, " ")
	if args[0] == "go" {
		switch cmd {
		case "go test", "go test .", "go test ./...":
			target := "."
			if len(args) == 3 {
				target = args[2]
			}
			return []string{"go", "test", "-count=1", "-v", target}, nil
		}
		if len(args) >= 3 && args[1] == "run" && args[2] == "." {
			return args, nil
		}
		if len(args) >= 3 && args[1] == "run" && path.Ext(args[2]) == ".go" {
			if _, ok := f[args[2]]; ok {
				return args, nil
			}
		}
		return nil, invalid
	}
	exe := "python3"
	if runtime.GOOS == "windows" {
		exe = "python"
	}
	base := []string{exe, "-I", "-B", "-S", "-X", "utf8"}
	if len(args) >= 3 && args[1] == "-m" && args[2] == "unittest" && (len(args) == 3 || args[3] == "discover") {
		return append(base, "-m", "unittest", "discover", "-v"), nil
	}
	if len(args) >= 2 {
		name := strings.TrimPrefix(args[1], "./")
		if _, ok := f[name]; ok && path.Ext(name) == ".py" {
			return append(append(base, "-c", `import sys,runpy;sys.path.append('.');sys.argv=sys.argv[1:];runpy.run_path(sys.argv[0],run_name='__main__')`, name), args[2:]...), nil
		}
	}
	return nil, invalid
}

var pythonCount = regexp.MustCompile(`(?m)^Ran ([0-9]+) tests? in [^\n]+$`)
var goPass = regexp.MustCompile(`(?m)^\s*--- PASS: `)

func nativeTestReport(command, out string) (ProjectCheck, bool) {
	args := strings.Fields(command)
	if len(args) < 2 {
		return ProjectCheck{}, false
	}
	n := 0
	switch {
	case args[0] == "go" && args[1] == "test":
		n = len(goPass.FindAllString(out, -1))
	case (args[0] == "python" || args[0] == "python3") && strings.HasPrefix(strings.Join(args[1:], " "), "-m unittest"):
		if match := pythonCount.FindStringSubmatch(out); len(match) > 0 && strings.HasSuffix(strings.TrimSpace(out), "OK") {
			n, _ = strconv.Atoi(match[1])
		}
	default:
		return ProjectCheck{}, false
	}
	if n == 0 {
		return ProjectCheck{Kind: "incomplete", Brief: "未发现通过的测试，请检查测试文件命名与入口。" + shortLog(out, 350)}, true
	}
	return ProjectCheck{Passed: true, Brief: fmt.Sprintf("通过 %d 项测试", n)}, true
}
