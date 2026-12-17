package rhyax

import (
	"fmt"
	"slices"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// For ordinary projects consume results of already-approved commands. This
// observer has no authority to execute or approve a command. Only exact,
// single commands count, never a shell pipeline or text from a model.
type CommandCheck struct {
	Probe     bool   `json:"probe,omitempty"`
	Sandbox   bool   `json:"sandbox,omitempty"`
	Review    bool   `json:"review,omitempty"`
	Command   string `json:"command"`
	Directory string `json:"directory"`
	Exit      int    `json:"exit"`
	Log       string `json:"log,omitempty"`
	Stale     bool   `json:"stale,omitempty"`
}

func (r *Relay) observeCommand(action workspace.Action, output string, err error) {
	if r == nil || r.Acceptance != nil {
		return
	}
	switch action.Tool {
	case "write_file", "edit_file", "trash_file":
		if err == nil {
			for i := range r.Commands {
				r.Commands[i].Stale = true
			}
		}
		return
	case "run_command":
	default:
		return
	}
	command := strings.TrimSpace(action.Args.Command)
	switch command {
	case "go build", "go build ./...", "go test", "go test ./...", "go test -race ./...",
		"npm run build", "npm test", "npm run test", "npm.cmd run build", "npm.cmd test", "npm.cmd run test",
		"cargo build", "cargo test", "dotnet build", "dotnet test", "pytest", "python -m pytest":
	default:
		return
	}
	c := CommandCheck{Command: command, Directory: action.Directory, Exit: -1}
	if err != nil {
		c.Log = clip(workspace.Redact(err.Error()), 600)
	} else {
		header, body, _ := strings.Cut(output, "\n")
		if n, scanErr := fmt.Sscanf(header, "exit %d", &c.Exit); n != 1 || scanErr != nil {
			c.Exit = -1
		}
		c.Log = clip(workspace.Redact(body), 900)
	}
	for i, prev := range r.Commands {
		if prev.Command == c.Command && prev.Directory == c.Directory {
			r.Commands[i] = c
			return
		}
	}
	r.Commands = append(r.Commands, c)
}

func (r *Relay) pendingChecks() string {
	var pending []string
	for _, c := range r.Commands {
		if c.Sandbox {
			continue
		} // Debug attempts are evidence, not independent acceptance gates.
		if c.Exit != 0 || c.Stale {
			pending = append(pending, fmt.Sprintf("%s (目录 %s, exit %d, 修改后待重验 %t)", c.Command, c.Directory, c.Exit, c.Stale))
		}
	}
	if len(pending) == 0 {
		return ""
	}
	slices.Sort(pending)
	return "本机检查仍未通过或已过期，请修复后重新验证。" + clip(strings.Join(pending, "，"), 700)
}
