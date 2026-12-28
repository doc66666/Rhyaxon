package main

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

var namedLanguage = regexp.MustCompile(`(?i)\b(python3?|golang|go|node(?:\.js)?)\b`)

// The original request is immutable across steering, resumption and takeover.
// Preserve the existing JS default for older submissions.
func projectLanguage(goal string) string {
	switch strings.ToLower(namedLanguage.FindString(goal)) {
	case "python", "python3":
		return "python"
	case "go", "golang":
		return "go"
	}
	return "node"
}
func projectTool(tools []string) string {
	for _, name := range tools {
		if name == "python" || name == "go" || name == "node" {
			return name
		}
	}
	return "node"
}
func projectStagePrompt(role, tool string) string {
	prompt := projectPrompt(projectStages[role], tool)
	// A planner assigning subprocess tests would contradict the worker sandbox.
	if tool == "node" && (role == "navigator" || role == "reconcile") {
		prompt += "Node.js 沙箱只读，禁用子进程。"
	}
	return prompt
}

func projectPrompt(base, tool string) string {
	if tool == "node" {
		return base
	}
	label := "Python 3（标准库 unittest，测试文件名 test*.py）"
	if tool == "go" {
		label = "Go（标准库，根目录 go.mod，测试文件名 *_test.go）"
	}
	return strings.NewReplacer("Node.js", label, "node --test", workspace.ProjectTest(tool)).Replace(base)
}
func probeLanguage(ctx context.Context, tool string) error {
	if tool == "node" {
		return probeProject(ctx)
	}
	f := workspace.ProjectFiles{"ready_test.go": "package ready\nimport \"testing\"\nfunc TestReady(t *testing.T){}", "go.mod": "module ready\n\ngo 1.23\n"}
	if tool == "python" {
		f = workspace.ProjectFiles{"test_ready.py": "import unittest\nclass Ready(unittest.TestCase):\n def test_ready(self): pass"}
	}
	cmd := workspace.ProjectTest(tool)
	out, code, err := f.Run(ctx, cmd)
	if err != nil {
		return fmt.Errorf("%s 工程沙箱不可用：%w", tool, err)
	}
	if check := workspace.AssessProject(cmd, out, code, nil); !check.Passed {
		return fmt.Errorf("%s 工程自检失败：%s", tool, check.Brief)
	}
	return nil
}
func supportsProjects(tools []string) bool {
	return slices.ContainsFunc(tools, func(t string) bool { return t == "node" || t == "go" || t == "python" })
}
