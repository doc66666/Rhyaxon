package workspace

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ProjectCheck is the model-facing part of a local command result. Keep
// the original log separate for audit. Only a fresh coordinator run can
// authorize delivery.
type ProjectCheck struct {
	Kind   string
	Brief  string
	Passed bool
}

var testCounts = regexp.MustCompile(`(?m)^# (tests|pass|fail|cancelled|skipped) ([0-9]+)\r?$`)

func shortLog(s string, limit int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= limit {
		return string(r)
	}
	return string(r[:limit-1]) + "…"
}

func AssessProject(command, out string, code int, err error) ProjectCheck {
	if errors.Is(err, ErrProjectTimeout) {
		return ProjectCheck{Kind: "timeout", Brief: "执行超时。检查死循环、未关闭的句柄和子进程。改动后再测，勿原样重试。"}
	}
	if err != nil {
		return ProjectCheck{Kind: "runtime", Brief: "沙箱未能启动或命令无效，检查命令与环境。"}
	}
	isTest := command == "node --test" || strings.HasPrefix(command, "node --test ")
	counts := map[string]int{}
	if isTest {
		for _, m := range testCounts.FindAllStringSubmatch(out, -1) {
			counts[m[1]], _ = strconv.Atoi(m[2])
		}
	}
	summary := ""
	if isTest {
		summary = fmt.Sprintf("# pass %d · # fail %d", counts["pass"], counts["fail"])
		if counts["skipped"] > 0 || counts["cancelled"] > 0 {
			summary += fmt.Sprintf(" · skipped %d · cancelled %d", counts["skipped"], counts["cancelled"])
		}
	}
	if code == 0 {
		if result, ok := nativeTestReport(command, out); ok {
			return result
		}
		if !isTest {
			return ProjectCheck{Passed: true, Brief: shortLog(out, 1000)}
		}
		n := counts["pass"]
		_, hasFailures := counts["fail"]
		if n == 0 || !hasFailures || counts["fail"] != 0 || counts["cancelled"] != 0 || counts["tests"] < n {
			return ProjectCheck{Kind: "incomplete", Brief: summary + "。没有完整通过的测试，请确认使用 node:test 且文件名可被 node --test 发现。"}
		}
		return ProjectCheck{Passed: true, Brief: summary}
	}
	kind, hint := "execution", "请修正错误后再验证。"
	switch {
	case strings.Contains(out, "ERR_ACCESS_DENIED") && (strings.Contains(out, "--allow-child-process") || strings.Contains(out, "node:child_process")):
		kind, hint = "child", "ERR_ACCESS_DENIED。沙箱不允许子进程。用 import 或 require 直接测试模块，示例单独用 node 文件名 执行，保留原断言。"
	case strings.Contains(out, "ERR_ACCESS_DENIED"):
		kind, hint = "permission", "ERR_ACCESS_DENIED。仅可读取工程内文件，文件改动须通过 write_file。"
	case strings.Contains(out, "ERR_MODULE_NOT_FOUND") || strings.Contains(out, "MODULE_NOT_FOUND") || strings.Contains(out, "does not provide an export"):
		kind, hint = "import", "核对上游文件名、相对路径和实际导出，不能安装依赖。"
	case strings.Contains(out, "SyntaxError"):
		kind, hint = "syntax", "按位置修正语法或模块类型。"
	case strings.Contains(out, "ERR_ASSERTION"):
		kind, hint = "assertion", "对照最新需求和实际值定位责任模块，不能仅为通过而放宽断言。"
	}
	// On TAP errors retain the failing case and its details, not the
	// unbounded list of successful cases. Include raw diagnostics for
	// Node failures occurring before TAP starts.
	lines := strings.Split(out, "\n")
	var details []string
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "not ok ") || strings.HasPrefix(s, "location:") || strings.HasPrefix(s, "error:") || strings.HasPrefix(s, "expected:") || strings.HasPrefix(s, "actual:") || strings.HasPrefix(s, "code:") || strings.Contains(s, "Error:") || strings.Contains(s, "<project>") && strings.Contains(s, "js:") {
			details = append(details, shortLog(s, 240))
		}
	}
	detail := strings.Join(details, "\n")
	if isTest && counts["fail"] > 1 && len([]rune(detail)) > 1100 {
		if groups := failureGroups(lines); groups != "" {
			detail = groups + "\n" + detail
		}
	}
	if detail == "" {
		detail = out
	}
	return ProjectCheck{Kind: kind, Brief: strings.TrimSpace(summary + "\n" + hint + "\n" + shortLog(detail, 1100))}
}

// A long series of identical assertion failures otherwise crowds every
// other symptom out of the model's bounded feedback window.
func failureGroups(lines []string) string {
	type sample struct{ title, expected, actual, reason string }
	var cur sample
	var keys []string
	titles := map[string]string{}
	counts := map[string]int{}
	flush := func() {
		if cur.title == "" {
			return
		}
		key := cur.reason
		if cur.expected != "" && cur.actual != "" {
			key = cur.expected + " / " + cur.actual
		}
		if key == "" || key == "error: |-" || key == "error: |" {
			return
		}
		if counts[key] == 0 {
			keys = append(keys, key)
			titles[key] = cur.title
		}
		counts[key]++
	}
	for _, line := range lines {
		s := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(s, "not ok "):
			flush()
			cur = sample{title: shortLog(s, 60)}
		case strings.HasPrefix(s, "expected: "):
			cur.expected = shortLog(s, 70)
		case strings.HasPrefix(s, "actual: "):
			cur.actual = shortLog(s, 70)
		case strings.HasPrefix(s, "error: "):
			cur.reason = shortLog(s, 130)
		}
	}
	flush()
	var out []string
	for _, k := range keys[:min(4, len(keys))] {
		out = append(out, fmt.Sprintf("%d × %s (%s)", counts[k], k, titles[k]))
	}
	return shortLog(strings.Join(out, "\n"), 540)
}
