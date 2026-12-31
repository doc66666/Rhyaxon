package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func (w *codeWork) allowed() codeTree {
	out := codeTree{}
	maps.Copy(out, w.Read)
	maps.Copy(out, w.Own)
	return out
}

// One numbered turn per branch. Lost responses retry the same turn, never
// start a second writer. Only a manager-owned project lane can run code.
func (s *station) startCodeLocked(j *coopJob, run *coopRun, w *codeWork) error {
	if !j.Spec.Project || !j.Bound || w == nil || w.Pass < 1 || w.Version != len(j.Notes) || !cleanCoop(w.Feedback, 8192) {
		return c.ErrInvalid
	}
	r := &j.Reports[j.Index]
	last := 0
	if r.Code != nil {
		last = r.Code.Pass
	}
	if w.Pass == last {
		if r.Code.Request != coopSum(w) {
			return c.ErrConflict
		}
		return nil
	}
	if w.Pass != last+1 || (r.State != "bound" && r.State != "done") {
		return c.ErrConflict
	}
	if last > 0 && !maps.Equal(w.Own, r.Code.Tree) {
		return c.ErrDenied
	}
	for d, input := range w.Inputs {
		if !slices.Contains(j.Spec.Parties[j.Index].Depends, d) || !cleanCoop(input, 4096) {
			return c.ErrInvalid
		}
	}
	files := w.allowed()
	if len(files) != len(w.Own)+len(w.Read) {
		return c.ErrConflict
	}
	if _, err := files.directory(); err != nil {
		return c.ErrInvalid
	}
	r.State = "running"
	r.Version = w.Version
	r.Reused = false
	r.Code = &coopCode{Pass: w.Pass, Seed: w.Own, Tree: w.Own, Request: coopSum(w), InputHash: coopSum(w.Read), Names: inputNames(w.Read)}
	j.Build.Active = coopCopy(w)
	j.Build.Starts = append(j.Build.Starts, codeStart{Slot: j.Index, Pass: w.Pass, Version: w.Version, Request: r.Code.Request, At: time.Now().UnixMilli()})
	j.Phase = "running"
	if err := s.coop.change(j); err != nil {
		return err
	}
	s.launchProjectLocked(j, run, false)
	return nil
}

func (s *station) codeTurn(ctx context.Context, j *coopJob, w *codeWork) {
	b := &s.coop
	id, i := j.Spec.ID, j.Index
	spec := j.Spec
	peer := spec.Origin
	pin := j.OriginPin
	var failure error
	defer func() {
		if failure == nil || ctx.Err() != nil {
			return
		}
		b.Lock()
		defer b.Unlock()
		live := b.state.Jobs[id]
		if live.terminal() || ctx.Err() != nil {
			return
		}
		if errors.Is(failure, c.ErrOffline) || errors.Is(failure, c.ErrBusy) {
			if run := b.runs[id]; run != nil && live.OriginPin != "" {
				run.parked = true
				return
			}
		}
		r := &live.Reports[i]
		r.State = "failed"
		r.Reason = "工程分支未完成"
		live.Reason = workspace.Redact(failure.Error())
		_ = b.change(live)
	}()
	var own rhyax.ProjectFiles
	var err error
	if w.Pass > 1 || !maps.Equal(w.Own, j.Reports[i].Code.Seed) {
		// Existing own output was authored under the preceding turn. A private
		// checkpoint may not have reached the origin at all. Always rehash it.
		own, err = s.codeObjects(id, w.Own)
		if err != nil && maps.Equal(w.Own, j.Reports[i].Code.Seed) && peer != s.host.Node {
			own, err = s.pullCode(ctx, id, peer, pin, w.Own)
		}
	} else {
		own, err = s.pullCode(ctx, id, peer, pin, w.Own)
	}
	if err != nil {
		failure = err
		return
	}
	directory, err := w.Read.directory()
	if err != nil {
		failure = err
		return
	}
	used := maps.Clone(j.Reports[i].Code.Used)
	if used == nil {
		used = codeTree{}
	}
	part := spec.Parties[i]
	reserved := map[string]int{}
	for index, peer := range spec.Parties {
		for _, path := range peer.Outputs {
			if index != i {
				reserved[strings.ToLower(path)] = index + 1
			}
		}
	}
	p := &rhyax.ProjectTurn{Tool: projectLanguage(spec.Goal), Own: own,
		Load:     func(context.Context) (rhyax.ProjectFiles, error) { return directory, nil },
		ReadTask: func(context.Context) (string, error) { return spec.Goal, nil },
		Fetch: func(ctx context.Context, name string) (string, error) {
			digest, ok := w.Read[name]
			if !ok {
				return "", c.ErrDenied
			}
			f, err := s.pullCode(ctx, id, peer, pin, codeTree{name: digest})
			if err == nil {
				used[name] = digest
			}
			return f[name], err
		},
		Checkpoint: func(ctx context.Context, files rhyax.ProjectFiles) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			for path := range files {
				if owner := reserved[strings.ToLower(path)]; owner != 0 {
					return fmt.Errorf("%s 由第 %d 个分支交付，本次更改未写入", path, owner)
				}
			}
			tree, err := s.storeCode(id, files)
			if err != nil {
				return err
			}
			b.Lock()
			defer b.Unlock()
			live := b.state.Jobs[id]
			r := &live.Reports[i]
			if ctx.Err() != nil || live.terminal() || r.State != "running" || r.Code.Pass != w.Pass {
				return c.ErrConflict
			}
			updated := *r.Code
			updated.Tree = tree
			updated.Revision++
			updated.Used = maps.Clone(used)
			r.Code = &updated
			return b.change(live)
		},
	}
	enableBranchBrowser(p, part.Outputs, directory.Names(), own.Names())
	body := map[string]any{"postMerge": staticHostCapability, "instruction": part.Role, "goal": spec.Goal, "contract": spec.Contract, "files": directory.Names(), "writable": own.Names(), "changes": j.Notes}
	if len(part.Outputs) > 0 {
		body["outputs"] = part.Outputs
	}
	if len(reserved) > 0 {
		body["otherBranchOutputs"] = reserved
	}
	if len(w.Inputs) > 0 {
		body["inputs"] = w.Inputs
	}
	if w.Feedback != "" {
		body["feedback"] = w.Feedback
	}
	if len(own) > 0 {
		body["previous"] = "writable 是已有成果，从当前文件继续。"
	}
	raw, _ := json.Marshal(body)
	lane := s.engine.NewPlanLane()
	defer lane.Close()
	ch, err := lane.StartProject(ctx, projectPrompt(developerPolicy, p.Tool), string(raw), p)
	if err != nil {
		failure = err
		return
	}
	version := w.Version
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var result rhyax.PlanReply
	for {
		select {
		case <-ctx.Done():
			return
		case result = <-ch:
			goto complete
		case <-tick.C:
			// A dependent must wait for revised file digests, whereas a source
			// can absorb the amendment in the current transcript immediately.
			if len(part.Depends) > 0 {
				continue
			}
			b.Lock()
			live := b.state.Jobs[id]
			var note string
			if !live.Paused && len(live.Notes) > version {
				note = live.Notes[version]
			}
			b.Unlock()
			if note != "" && lane.Guide(note) == nil {
				version++
			}
		}
	}
complete:
	if result.Err != nil {
		failure = result.Err
		return
	}
	b.Lock()
	defer b.Unlock()
	live := b.state.Jobs[id]
	if ctx.Err() != nil || live.terminal() {
		return
	}
	r := &live.Reports[i]
	if r.Code.Pass != w.Pass {
		return
	}
	code := *r.Code
	code.Commands = p.Commands
	code.Used = used
	live.Build.Active = nil
	r.Code = &code
	if len(code.Tree) == 0 {
		r.State = "failed"
		r.Reason = "该分支未提交文件"
		live.Reason = clipReport(workspace.Redact(result.Text))
		_ = b.change(live)
		return
	}
	r.State = "done"
	r.Version = version
	r.Text = clipReport(workspace.Redact(result.Text))
	if r.Text == "" {
		r.Text = fmt.Sprintf("提交 %d 个文件", len(code.Tree))
	}
	_ = b.change(live)
}

func (s *station) assembleCode(j *coopJob) (rhyax.ProjectFiles, error) {
	all := rhyax.ProjectFiles{}
	for i, r := range j.Reports {
		if r.Code == nil || len(r.Code.Tree) == 0 {
			return nil, fmt.Errorf("分支 %d 尚无文件。%s", i+1, r.Text)
		}
		f, err := s.codeObjects(j.Spec.ID, r.Code.Tree)
		if err != nil {
			return nil, err
		}
		if err = all.Merge(f); err != nil {
			return nil, fmt.Errorf("分支 %d 合并失败 %w", i, err)
		}
	}
	return all, nil
}

// Snapshot refers to the same ordered requirements, participant slots and
// delivered trees. A late result cannot validate (or repair) their successors.
func (j *coopJob) sameCandidate(snap *coopJob) bool {
	if j == nil || j.Build == nil || snap == nil || snap.Build == nil || j.Phase != "review" || len(j.Build.Moves) != len(snap.Build.Moves) || !slices.Equal(j.Notes, snap.Notes) || len(j.Reports) != len(snap.Reports) {
		return false
	}
	for i, r := range j.Reports {
		old := snap.Reports[i]
		if r.State != "done" || r.Version != len(j.Notes) || j.Build.Refresh[i] || (r.Code == nil) != (old.Code == nil) {
			return false
		}
		// A missing branch in both snapshots is itself an assembly error.
		// Let it reach repair instead of repeatedly declaring it stale.
		if r.Code != nil && !maps.Equal(r.Code.Tree, old.Code.Tree) {
			return false
		}
	}
	return true
}

func (s *station) checkCode(ctx context.Context, snap *coopJob) {
	id := snap.Spec.ID
	b := &s.coop
	files, err := s.assembleCode(snap)
	cmd := workspace.ProjectTest(projectLanguage(snap.Spec.Goal))
	check := workspace.ProjectCheck{}
	var log string
	if err == nil {
		out, exit, e := files.Run(ctx, cmd)
		check = workspace.AssessProject(cmd, out, exit, e)
		log = fmt.Sprintf("%s · exit %d · %s", cmd, exit, check.Brief)
		if e != nil && !errors.Is(e, workspace.ErrProjectTimeout) {
			err = e
		}
	} else {
		log = workspace.Redact(err.Error())
		check.Brief = log
		err = nil
	}
	var fix struct {
		Index    *int
		Feedback string
	}
	if ctx.Err() != nil {
		return
	}
	var acceptance acceptanceRun
	defer func() {
		if acceptance.site != nil {
			acceptance.site.Close()
		}
	}()
	if err == nil && check.Passed {
		b.Lock()
		live := b.state.Jobs[id]
		if ctx.Err() != nil {
			b.Unlock()
			return
		}
		if !live.sameCandidate(snap) || live.Paused {
			if live != nil && live.Phase == "review" {
				live.Phase = "running"
				_ = b.change(live)
			}
			b.Unlock()
			return
		}
		b.Unlock()
		acceptance, err = s.acceptProject(ctx, snap.Spec.Goal, snap.Notes, files, snap.Build.WebHistory...)
		if err == nil {
			applyAcceptance(&check, acceptance)
			log += "\n独立验收 · " + map[bool]string{true: "通过", false: "需修订"}[check.Passed] + " · " + acceptance.summary()
		} else {
			log += "\n独立验收未完成 · " + workspace.Redact(err.Error())
		}
		if err == nil && !check.Passed && acceptance.File != "" {
			for i, r := range snap.Reports {
				if _, ok := r.Code.Tree[strings.TrimPrefix(acceptance.File, "./")]; ok {
					fix.Index = &i
					fix.Feedback = acceptance.Feedback
					break
				}
			}
		}
	}
	if err == nil && !check.Passed && fix.Index == nil {
		// An amendment while integration ran invalidates its repair prompt too.
		b.Lock()
		live := b.state.Jobs[id]
		stale := ctx.Err() != nil || live == nil || live.Phase != "review" || live.Build == nil || len(live.Build.Moves) != len(snap.Build.Moves)
		if !stale && len(live.Notes) != len(snap.Notes) {
			live.Phase = "running"
			_ = b.change(live)
			stale = true
		}
		b.Unlock()
		if stale {
			return
		}
		reports := make([]any, len(snap.Reports))
		for i, r := range snap.Reports {
			var paths []string
			if r.Code != nil {
				for name := range r.Code.Tree {
					paths = append(paths, name)
				}
			}
			slices.Sort(paths)
			reports[i] = map[string]any{"index": i, "role": snap.Spec.Parties[i].Role, "files": paths, "report": r.Text}
		}
		raw, e := s.coopAsk(ctx, "navigator", `据集成结果选一个负责修正的分支。返回 JSON {"index":从0开始的分支号,"feedback":"具体差异和修正方向"}。`, map[string]any{
			"goal": snap.Spec.Goal, "changes": snap.Notes, "contract": snap.Spec.Contract, "results": reports, "failure": check.Brief, "history": snap.Build.Checks,
		})
		if e != nil {
			err = e
		} else if json.Unmarshal([]byte(raw), &fix) != nil || fix.Index == nil || *fix.Index < 0 || *fix.Index >= len(reports) || fix.Feedback == "" || !cleanCoop(fix.Feedback, 4096) {
			err = errors.New("无法确定工程返工分支")
		}
	}
	for {
		b.Lock()
		j := b.state.Jobs[id]
		if ctx.Err() != nil || j == nil || j.Build == nil || j.Phase != "review" || len(j.Build.Moves) != len(snap.Build.Moves) {
			b.Unlock()
			return
		}
		if !j.Paused {
			break
		}
		b.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(150 * time.Millisecond):
		}
	}
	defer b.Unlock()
	j := b.state.Jobs[id]
	if !j.sameCandidate(snap) {
		j.Phase = "running"
		_ = b.change(j)
		return
	}
	log = fmt.Sprintf("需求补充 %d 条 · 文件摘要 %.12s\n%s", len(snap.Notes), coopSum(files), log)
	j.Build.Checks = append(j.Build.Checks, log)
	if len(acceptance.observations) > 0 && err == nil {
		j.Build.WebHistory = append(j.Build.WebHistory, browserHistory{Digest: coopSum(files), Revision: len(snap.Notes), Observations: acceptance.observations})
	}
	if err != nil {
		s.hangLocked(j, workspace.Redact(err.Error()))
		return
	}
	if !check.Passed {
		target := *fix.Index

		key := coopSum([]any{j.Spec.Goal, j.Notes, j.Spec.Parties, files, target})
		if j.Build.Rejected[key] {
			s.hangLocked(j, "相同交付版本仍未通过，已保留工程进度")
			return
		}
		if j.Build.Rejected == nil {
			j.Build.Rejected = map[string]bool{}
		}
		j.Build.Rejected[key] = true
		j.Build.Target = target
		j.Build.Repair = fix.Feedback + "\n" + check.Brief
		if acceptance.Status == "repair" {
			j.Build.Repair = clipReport(fix.Feedback) + "\n" + clipReport(acceptance.Evidence)
		}
		j.Phase = "running"
		_ = b.change(j)
		return
	}
	// A long user pause may have separated verification and publication.
	if acceptance.site != nil {
		if e := acceptance.site.Ready(ctx); e != nil {
			s.hangLocked(j, "交付前站点已不可访问："+workspace.Redact(e.Error()))
			return
		}
	}
	// Accept the exact tree that was tested. No file from a child can choose
	// an absolute target or replace an existing workspace directory.
	folder, e := s.engine.DeliverProject(id, j.Build.Root, files)
	if e != nil {
		s.hangLocked(j, e.Error())
		return
	}
	j.Build.Folder = folder
	j.Answer = fmt.Sprintf("已交付 %d 个文件至工作区 %s。\n%s", len(files), folder, log)
	if acceptance.site != nil {
		// Each branch reports before publication. Its local deployment status
		// is historical, not the final result. The UI retains the branch reports.
		j.Answer += "\n\n本机站点已在发起端启动。请在协作交付面板打开网站或复制当前地址。"
	} else {
		for i, r := range j.Reports {
			j.Answer += "\n\n" + fmt.Sprintf("分支 %d · %s", i+1, r.Text)
		}
	}
	j.Phase = "done"
	s.coopDeliverLocked(j)
	if err := s.codeArchive(j, files); err != nil {
		j.Phase = "hung"
		j.Reason = "工程已保存，压缩包生成失败"
	}
	if j.Phase == "done" && acceptance.site != nil {
		j.Build.Web = &siteSnapshot{Config: acceptance.site.Config, Digest: coopSum(files)}
		if b.change(j) == nil {
			b.keepSite(id, acceptance.site)
			acceptance.site = nil
		}
		return
	}
	_ = b.change(j)
}
func (s *station) codeArchive(j *coopJob, f rhyax.ProjectFiles) error {
	name := "project.zip"
	file, err := os.OpenFile(filepath.Join(s.coop.dir, "deliveries", j.Spec.ID, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	h := sha256.New()
	zw := zip.NewWriter(io.MultiWriter(file, h))
	for _, name := range f.Names() {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err = io.WriteString(w, f[name]); err != nil {
			return err
		}
	}
	if err = zw.Close(); err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	j.Files = append(j.Files, coopFile{name, fmt.Sprintf("%x", h.Sum(nil)), int(info.Size())})
	return nil
}
