package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/sandbox"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Must hold e.mu. In particular a superseded review has no right to publish
// a late result into the next round, even when the owner stayed the same.
func (e *Engine) currentShell(j *job) (*Relay, bool) {
	if e.stopped || e.running[j.key] != j || j.ctx.Err() != nil {
		return nil, false
	}
	if j.scope == nil && !j.review && j.input.TaskID == "" {
		a := e.state.session(j.session).axon(j.key)
		return nil, a != nil && a.Relay == "" && a.Epoch == j.epoch && a.Status == "running" && !e.superseded(j, a) && j.input.Home == a.ID+"/"+a.Request
	}
	t := e.project(j.input.TaskID)
	if t == nil || t.Relay.Paused {
		return nil, false
	}
	r := t.Relay
	if j.review {
		if !j.input.Inspect || r.Epoch != j.epoch || r.Owner != j.input.Output || r.Phase != "review" {
			return nil, false
		}
	} else {
		a := e.owner().axon(j.key)
		if a == nil || a.Relay != t.ID || a.Epoch != j.epoch || a.Status != "running" || e.superseded(j, a) {
			return nil, false
		}
	}
	return r, true
}

func (e *Engine) taskShell(ctx context.Context, j *job, call functionCall) (string, error) {
	var req struct {
		Command string `json:"command"`
		Cwd     string `json:"cwd"`
		Purpose string `json:"purpose"`
	}
	dec := json.NewDecoder(strings.NewReader(call.Arguments))
	dec.DisallowUnknownFields()
	if !json.Valid([]byte(call.Arguments)) || dec.Decode(&req) != nil || strings.TrimSpace(req.Command) == "" || len(req.Command) > 6000 || strings.ContainsRune(req.Command, 0) {
		return "", errors.New("沙箱命令格式错误，目录和权限由运行时确定")
	}
	if req.Purpose != "" && (!j.review || req.Purpose != "verify" && req.Purpose != "probe") {
		return "", errors.New("无效的验收命令用途")
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	e.mu.Lock()
	_, valid := e.currentShell(j)
	e.mu.Unlock()
	if !valid {
		return "", context.Canceled
	}
	s := j.scope
	if s == nil {
		s = &taskSpace{Home: j.input.Home, Roots: []string{j.input.Home}}
	}
	if !j.review {
		if _, err := e.authorize(j, workspace.Action{Tool: "run_command", Directory: s.Home}); err != nil {
			return "", err
		}
	}
	runCtx := ctx
	if req.Purpose == "probe" {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	res, err := e.space.RunTask(runCtx, workspace.TaskMounts{Home: s.Home, Roots: s.Roots, Project: s.Project, Modules: s.Source, Review: j.review, Cwd: req.Cwd}, req.Command)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if errors.Is(err, sandbox.ErrUnavailable) && req.Purpose != "probe" {
		return "", e.lostSandbox(j, err)
	}
	check := CommandCheck{Command: clip(workspace.Redact(req.Command), 420), Directory: s.Home, Exit: res.Code, Review: j.review, Sandbox: true, Probe: req.Purpose == "probe"}
	if req.Cwd != "" && req.Cwd != "." && err == nil {
		check.Directory = req.Cwd
	}
	_, body, _ := strings.Cut(res.Output, "\n")
	check.Log = clip(body, 900)
	if err != nil {
		check.Exit = -1
		check.Log = clip(workspace.Redact(err.Error()), 900)
	}
	// Reuse the normal file tool, including conflict detection, file policy,
	// approvals, history and the actor's actual output list.
	if err == nil {
		for i := range res.Edits {
			edit := &res.Edits[i]
			encoded, _ := json.Marshal(workspace.Args{Path: edit.Path, Text: edit.Text})
			_, writeErr := e.checkedTool(ctx, j, functionCall{Name: "write_file", Arguments: string(encoded)}, edit)
			if writeErr != nil {
				if errors.Is(writeErr, errDenied) || ctx.Err() != nil {
					return "", writeErr
				}
				check.Stale = true
				check.Log += "\n未写回 " + edit.Path + " " + writeErr.Error()
				res.Output += "\n未写回 " + edit.Path + " " + writeErr.Error()
				continue
			}
			res.Output += "\n已写回 " + edit.Path
			j.lastTool.wrote = true
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	r, valid := e.currentShell(j)
	if !valid {
		return "", context.Canceled
	}
	if r == nil {
		if j.input.Simple && !j.review && (strings.Contains(body, "拒绝访问。") || strings.Contains(strings.ToLower(body), "access is denied.")) {
			res.Output += "\n命令输出含访问拒绝。不要假定前面的步骤成功。请使用独立文件工具读写，编译或测试只执行一条命令，不重定向、不拼接。"
		}
		return res.Output, err
	}
	if j.review && !check.Probe {
		if check.Exit != 0 {
			j.reviewFailure = fmt.Sprintf("exit %d %s %s", check.Exit, clip(check.Command, 160), clip(check.Log, 360))
		} else {
			j.reviewFailure = ""
		}
	}
	r.Commands = append(r.Commands, check)
	if len(r.Commands) > 24 {
		r.Commands = slices.Clone(r.Commands[len(r.Commands)-24:])
	}
	if n := len(r.History); n > 0 && len(r.History) == r.Round {
		r.History[n-1].Commands = slices.Clone(r.Commands)
	}
	if saveErr := e.commit(); saveErr != nil {
		e.rollback()
		j.cancel()
		return "", saveErr
	}
	return res.Output, err
}
