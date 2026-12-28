package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
		Command                 string `json:"command"`
		Inputs, Outputs, Images []string
		Script                  string
		Cwd                     string `json:"cwd"`
		Purpose                 string `json:"purpose"`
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
	if (!j.input.assetAccess() || j.review || j.goDir != "") && (len(req.Outputs)+len(req.Images) > 0) {
		return "", errors.New("本任务不支持附件输出")
	}
	inputs, cmd, err := e.stageInputs(j, req.Inputs, req.Script, req.Command)
	if err != nil {
		return "", err
	}
	local := j.input.assetAccess() && !j.review && j.goDir == "" && s.Project == "" && len(s.Source) == 0
	hostDir := local && os.PathSeparator == '\\' && filepath.IsAbs(req.Cwd)
	if hostDir {
		if req.Script != "" {
			cmd = strings.Replace(cmd, " axon_scratch.", ` "%RHYAX_HOME%\axon_scratch.`, 1) + `"`
		}
		for i, p := range req.Outputs {
			if !filepath.IsAbs(p) {
				req.Outputs[i] = filepath.Join(req.Cwd, p)
			}
		}
	}
	if len(inputs) > 0 && !hostDir && req.Cwd != "" && req.Cwd != "." && req.Cwd != s.Home {
		return "", errors.New("输入副本位于本任务，请省略 cwd")
	}
	var watch outputWatch
	if local {
		req.Outputs, watch = watchOutputs(j.input.Goal+"\n"+j.instructions, req.Command+"\n"+req.Script, req.Outputs)
		paths := make([]string, 0, len(watch))
		for p := range watch {
			paths = append(paths, p)
		}
		if len(paths) > 0 {
			release, claimErr := e.claimOutputs(j, paths)
			if claimErr != nil {
				for p, stamp := range watch {
					if stamp.required {
						j.publication(p, claimErr)
					}
				}
				return "", claimErr
			}
			defer release()
		}
	}
	res, err := e.space.RunTask(runCtx, workspace.TaskMounts{Local: local, Inputs: inputs, Outputs: req.Outputs, Images: req.Images, Home: s.Home, Roots: s.Roots, Project: s.Project, Modules: s.Source, Review: j.review, Cwd: req.Cwd}, cmd)
	var external map[string]string
	var publishErr error
	if local {
		problem := err
		if problem == nil && res.Code != 0 {
			problem = fmt.Errorf("命令退出码 %d", res.Code)
		}
		for _, name := range req.Outputs {
			j.publication(s.Home+"/"+name, problem)
		}
		if problem == nil {
			external, publishErr = e.verifyExternal(j, watch)
		} else {
			for p, stamp := range watch {
				if stamp.required {
					j.publication(p, problem)
				}
			}
		}
	}
	if err == nil && len(res.Images) > 0 {
		j.toolImages = append(j.toolImages, res.Images...)
		res.Output += fmt.Sprintf("\n已附 %d 张图片供核对", len(res.Images))
	}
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
				j.publication(edit.Path, writeErr)
				check.Log += "\n未写回 " + edit.Path + " " + writeErr.Error()
				res.Output += "\n未写回 " + edit.Path + " " + writeErr.Error()
				continue
			}
			delete(j.unpublished, edit.Path)
			res.Output += "\n已写回 " + edit.Path
			j.lastTool.wrote = true
		}
	}
	if check.Stale {
		check.Exit = -1
		err = fmt.Errorf("命令输出没有全部保存。请读取当前版本后重试，不能报告交付成功。%s", check.Log)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	r, valid := e.currentShell(j)
	if !valid {
		return "", context.Canceled
	}
	if len(external) > 0 {
		a := e.owner().axon(j.key)
		if a == nil {
			return "", context.Canceled
		}
		for p, digest := range external {
			e.recordVerified(a, p, digest)
			res.Output += "\n已核验 " + p
			j.lastTool.wrote = true
		}
	}
	if r == nil && len(external) == 0 {
		return res.Output, errors.Join(err, publishErr)
	}
	if r != nil {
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
	}
	if saveErr := e.commit(); saveErr != nil {
		e.rollback()
		j.cancel()
		return "", saveErr
	}
	return res.Output, errors.Join(err, publishErr)
}
