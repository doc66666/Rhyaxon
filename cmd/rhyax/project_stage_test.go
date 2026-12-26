package main

import (
	"strings"
	"testing"
)

func TestProjectStageSandboxScope(t *testing.T) {
	for _, role := range []string{"navigator", "reconcile"} {
		for _, prompt := range []string{projectStagePrompt(role, "node"), projectPrompt(developerPolicy, "node")} {
			if !strings.Contains(prompt, "禁用子进程") {
				t.Fatalf("%s missing Node sandbox context", role)
			}
		}
		for _, tool := range []string{"go", "python"} {
			if strings.Contains(projectStagePrompt(role, tool), "Node.js") {
				t.Fatalf("%s inherited Node constraints", tool)
			}
		}
	}
	if projectStagePrompt("reschedule", "node") != projectStages["reschedule"] {
		t.Fatal("resource scheduling should not carry test instructions")
	}
}
