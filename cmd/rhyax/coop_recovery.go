package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// A timeout does not constitute consent to reassign. Only the origin can
// retire a missing writer, after a grace period. Unreachable workers park
// on their own before this point; their output still requires a current pin.
const projectSilence = 45 * time.Second
const projectGrace = projectSilence + 20*time.Second

func (j *coopJob) noteLink(i int, connected bool, now time.Time) bool {
	if !j.Bound || j.Build == nil {
		return false
	}
	missing := j.Build.Missing
	if connected {
		if missing[i] == 0 {
			return false
		}
		delete(missing, i)
		return true
	}
	if missing[i] != 0 {
		return false
	}
	if missing == nil {
		j.Build.Missing = map[int]int64{}
	}
	j.Build.Missing[i] = now.Add(projectGrace).UnixMilli()
	return true
}

func (j *coopJob) replaceable(i int, now time.Time) bool {
	if j.Reports[i].State == "left" {
		return true
	}
	deadline := j.Build.Missing[i]
	return deadline > 0 && now.UnixMilli() >= deadline
}

// Validate persisted work against the same identity, approvals and workspace.
// A paired device with a new public key may not resume the previous job.
func (s *station) canRecoverProject(j *coopJob) bool {
	n := len(j.Spec.Parties)
	if j.terminal() || !j.Spec.Project || !j.Bound || j.Build == nil || !validStoredSpec(j.Spec) ||
		!validCoopID.MatchString(j.Spec.ID) || j.Index < 0 || j.Index >= n || len(j.Reports) != n ||
		len(j.Build.Seeds) != n || len(j.Build.Allowed) != n || s.host == nil || s.link == nil || j.Spec.Parties[j.Index].Peer != s.host.Node {
		return false
	}
	if j.Spec.Origin == s.host.Node {
		if j.OriginPin != "" || len(j.Pins) != n || s.engine == nil || j.Build.Root == "" || s.engine.PlanRoot() != j.Build.Root {
			return false
		}
		for k, p := range j.Spec.Parties {
			if j.Reports[k].State != "left" && (j.Pins[k] == "" || s.coopEpoch(p.Peer) != j.Pins[k]) {
				return false
			}
		}
	} else if j.OriginPin == "" || j.OriginPin != s.coopEpoch(j.Spec.Origin) {
		return false
	}
	r := j.Reports[j.Index]
	switch r.State {
	case "running":
		w := j.Build.Active
		return r.Code != nil && w != nil && w.Pass == r.Code.Pass && w.Version <= len(j.Notes) && r.Code.Request == coopSum(w)
	case "done":
		return r.Code != nil
	case "bound":
		return true
	}
	return false
}

// The participant never restarts a model from disk by itself. Wait for
// a fresh authenticated control from the original coordinator first.
func (s *station) recoverProjectLocked(j *coopJob) error {
	if !s.canRecoverProject(j) {
		return c.ErrDenied
	}
	b := &s.coop
	run := b.run(j)
	origin := j.Spec.Origin == s.host.Node
	if origin {
		j.Phase = "running"
		j.Reason = ""
	}
	run.parked = j.Reports[j.Index].State == "running"
	if err := b.change(j); err != nil {
		return err
	}
	if origin {
		id := j.Spec.ID
		b.spawn(func() { s.driveCoop(id, run) })
	}
	return nil
}

func (s *station) wakeProjectLocked(j *coopJob, run *coopRun) error {
	run.contact = time.Now()
	if !run.parked || j.Paused || j.terminal() || run.ctx.Err() != nil {
		return nil
	}
	r := j.Reports[j.Index]
	if j.Build.Active == nil || r.State != "running" || r.Code == nil {
		return c.ErrConflict
	}
	run.parked = false
	j.Build.Resumes++
	if err := s.coop.change(j); err != nil {
		return err
	}
	s.launchProjectLocked(j, run, true)
	return nil
}

func (s *station) launchProjectLocked(j *coopJob, run *coopRun, resume bool) {
	snap := coopCopy(j)
	w := snap.Build.Active
	if resume {
		w.Own = maps.Clone(snap.Reports[snap.Index].Code.Tree)
		w.Version = len(snap.Notes)
	}
	b := &s.coop
	ctx, cancel := context.WithCancel(run.ctx)
	b.spawn(func() {
		defer cancel()
		s.codeTurn(ctx, snap, w)
	})
	if j.OriginPin == "" {
		return
	}
	run.contact = time.Now()
	b.spawn(func() {
		timer := time.NewTimer(projectSilence)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				b.Lock()
				if ctx.Err() != nil || j.terminal() || j.Reports[j.Index].Code.Pass != w.Pass || j.Reports[j.Index].State != "running" {
					b.Unlock()
					return
				}
				left := projectSilence - time.Since(run.contact)
				if left <= 0 {
					cancel()
					run.parked = true
					b.Unlock()
					return
				}
				b.Unlock()
				timer.Reset(left)
			}
		}
	})
}

func inputNames(tree codeTree) string {
	names := make([]string, 0, len(tree))
	for path := range tree {
		names = append(names, path)
	}
	slices.Sort(names)
	return coopSum(names)
}

// A prompt sees all input filenames, but only fetched contents. Additions,
// removals, legacy checkpoints and unknown reads retain the full barrier.
func (r *coopCode) sameInputs(read codeTree) bool {
	if r.InputHash == coopSum(read) {
		return true
	}
	if len(r.Used) == 0 || r.Names != inputNames(read) {
		return false
	}
	for path, hash := range r.Used {
		if read[path] != hash {
			return false
		}
	}
	return true
}

// Restore the existing invitation and its decisions, not a second offer or
// a second local invocation. Only the origin can advance the handshake.
func (s *station) resumeCollaboration(j *coopJob) bool {
	if !s.resumeCommitted || j.terminal() {
		return false
	}
	if j.Spec.Mode == "simple" {
		return s.resumeSimple(j)
	}
	if j.Spec.Mode != "joint" || !validCoopID.MatchString(j.Spec.ID) || j.Index < 0 || j.Index >= len(j.Spec.Parties) || len(j.Reports) != len(j.Spec.Parties) || j.Spec.Parties[j.Index].Peer != s.host.Node {
		return false
	}
	r := j.Reports[j.Index]
	origin := j.Spec.Origin == s.host.Node
	if origin {
		if j.OriginPin != "" || len(j.Pins) != len(j.Spec.Parties) {
			return false
		}
		for i, p := range j.Spec.Parties {
			if j.Pins[i] == "" || s.coopEpoch(p.Peer) != j.Pins[i] {
				return false
			}
		}
	} else if j.OriginPin == "" || s.coopEpoch(j.Spec.Origin) != j.OriginPin {
		return false
	}
	if j.Gathering && origin && j.Phase == "draft" && !j.Bound && j.Child == "" && j.Spec.Until > time.Now().UnixMilli() {
		// No assignment has been attempted. Roles are still optional here.
		return validCoopSpec(j.Spec, false) && (!j.Spec.Project || j.Build != nil && s.engine != nil && j.Build.Root != "" && j.Build.Root == s.engine.PlanRoot())
	}
	if !validStoredSpec(j.Spec) {
		return false
	}
	if !j.Bound && j.Child == "" {
		if j.Spec.Project && (j.Build == nil || (origin && (s.engine == nil || j.Build.Root == "" || j.Build.Root != s.engine.PlanRoot()))) {
			return false
		}
		if origin {
			return j.Phase == "asking" && (r.State == "accepted" || r.Reused && r.State == "done") && (j.Spec.Until > time.Now().UnixMilli() || j.every("accepted", "done"))
		}
		return j.Phase == "accepted" && r.State == "accepted"
	}
	if !j.Spec.Project && s.canAttachChild(j) {
		return true
	}
	// Already completed our branch. Only exchange receipts and assemble
	// outstanding results. Project jobs have their own journal and recovery.
	return !j.Spec.Project && j.Bound && r.State == "done" && (j.Phase == "running" || origin && j.Phase == "review")
}

func (v *voyage) validChildRecord(node string) bool {
	if v.archived {
		return v.view.Phase == "completed" && !v.view.Resumable && v.view.Answer != "" && !v.view.Project && v.view.Coordinator == node
	}
	return v.validRecord(node)
}

// A graph and a child checkpoint are a pair. A task name or a phase alone
// never grants authority to start a replacement invocation.
func (s *station) canAttachChild(j *coopJob) bool {
	v := s.plans.children[j.Child]
	if v == nil || j.Child == "" || j.Spec.Project || s.engine == nil || v.root != s.engine.PlanRoot() ||
		j.Index < 0 || j.Index >= len(j.Reports) || !validStoredSpec(j.Spec) || !validCoopID.MatchString(j.Spec.ID) {
		return false
	}
	p, r := v.view, v.recovery
	local := j.Reports[j.Index]
	if p.ID != j.Child || p.Parent != j.Spec.ID || p.Coordinator != s.host.Node || p.Project ||
		p.Swarm != (j.Spec.Mode == "simple") || r.Local != s.fingerprint || !r.active(time.Now()) ||
		local.Reused || local.Version < 0 || local.Version > len(j.Notes) || !v.validChildRecord(s.host.Node) {
		return false
	}
	for node, pin := range r.Pins {
		if pin == "" || s.planPin(node) != pin {
			return false
		}
	}
	if v.archived && local.State != "running" {
		return false
	}
	if local.State == "preparing" && !j.Bound && !p.Swarm && j.Phase == "preparing" {
		// No graph was sent, and this checkpoint precedes all tool dispatch.
		return len(local.Graph) == 0 && len(r.Pending)+len(p.Partial) == 0 && (r.Queued || r.AwaitCoop)
	}
	if !p.Swarm && (len(local.Graph) == 0 || coopSum(coopGraph(p.Steps)) != coopSum(local.Graph)) {
		return false
	}
	if r.AwaitCoop && (p.Swarm || len(r.Pending)+len(p.Partial) != 0) {
		return false
	}
	switch local.State {
	case "ready":
		return !j.Bound && r.AwaitCoop && j.Phase == "preparing"
	case "bound":
		return r.AwaitCoop && (j.Bound && (j.Phase == "bound" || j.Phase == "running") || !j.Bound && j.Phase == "binding")
	case "running":
		return j.Bound && j.Phase == "running" && (p.Phase == "running" || p.Phase == "review" || p.Swarm && r.Queued || v.archived)
	}
	return false
}

// The exchange resumes exactly once. A returning participant stays parked
// until the authenticated origin confirms the job is still live.
func (s *station) wakeCoopChildLocked(j *coopJob, run *coopRun) {
	if (run.child == nil && !run.resumeTransfer) || j.Paused || j.terminal() {
		return
	}
	v := run.child
	run.child = nil
	run.resumeTransfer = false
	r := j.Reports[j.Index]
	if r.State == "running" {
		input := j.Inputs
		if j.OriginPin == "" {
			input, _ = j.depends(j.Index)
		}
		run.gate.start <- coopContext(j.Notes[:r.Version], input)
	}
	id := j.Spec.ID
	s.coop.spawn(func() { s.coopWorkerFrom(run.ctx, id, run.gate, v) })
}

// Re-arm only with a durable, same-attempt pre-effect receipt. A missing
// response, expired transport, or an executing marker is never sufficient.
func (s *station) recoverChildReceipts(ctx context.Context, v *voyage) error {
	for step, req := range v.recovery.Pending {
		if req.To != s.host.Node || req.Capability != bridge.PlanCapability || v.recovery.Pins[req.To] != s.fingerprint || req.PlanVersion != v.view.Required[step] {
			continue
		}
		rec, err := s.queryPlan(ctx, s.host.OwnerFor(req.TaskID), req.Operation())
		var info bridge.WorkResult
		if err != nil || rec.Operation != req.Operation() || rec.TaskID != req.TaskID || rec.Result == nil || json.Unmarshal(rec.Result.Data, &info) != nil || info.Revision != req.PlanVersion {
			continue
		}
		if rec.Status == c.Uncertain && rec.Code == bridge.InterruptedDuringTools {
			return fmt.Errorf("「%s」执行期间设备重启，写入或命令可能已执行，请核对原成果。未重复派发", step)
		}
		if rec.Status == c.Cancelled && rec.Code == bridge.InterruptedBeforeTools {
			delete(v.recovery.Pending, step)
			v.view.State[step] = "queued"
			v.view.Events = append(v.view.Events, step+" 已核实重启前尚未写入或执行命令，接续原分工")
		}
	}
	return nil
}
