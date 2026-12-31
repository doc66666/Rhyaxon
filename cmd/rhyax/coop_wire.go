package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

var validCoopID = regexp.MustCompile(`^C-[A-Za-z0-9_-]{16,60}$`)

// Only an authenticated owner console can create a root. A peer can propose one
// branch or operate its original invitation; it has no RPC to create children.
func (s *station) coopRPC(ctx context.Context, p c.Principal, r c.Request) (any, error) {
	pin := s.coopEpoch(p.Node)
	if pin == "" || p.Subject == s.host.Owner || p.Audience != "member" {
		return nil, c.ErrDenied
	}
	b := &s.coop
	if r.Capability == "collab.attach" {
		return s.coopReceiveOffer(p, pin, r.Arguments)
	}
	if r.Capability == "collab.profile" {
		// Reading a published card must not start a paid request on the other account.
		if s.networkSetup {
			b.Lock()
			defer b.Unlock()
			return b.state.Profile, nil
		}
		return s.coopCard(ctx), nil
	}
	var m coopWire
	if decodeLocal(r.Arguments, &m) != nil || !validCoopID.MatchString(m.ID) {
		return nil, c.ErrInvalid
	}
	if r.Capability == "collab.bundle" {
		if m.Action == "dependency" {
			return s.offerDependency(ctx, p.Node, pin, m)
		}
		if m.Action == "outputs" {
			return s.offerOutputs(ctx, p.Node, pin, m)
		}
		return s.codeOffer(ctx, p.Node, pin, m)
	}
	if r.Capability == "collab.received" {
		b.Lock()
		run := b.runs[m.ID]
		if run == nil || run.grants[m.Action] != pin {
			b.Unlock()
			return nil, c.ErrDenied
		}
		delete(run.grants, m.Action)
		b.Unlock()
		s.host.Revoke(m.Action)
		return true, nil
	}
	b.Lock()
	defer b.Unlock()
	j := b.state.Jobs[m.ID]
	switch r.Capability {
	case "collab.amend":
		if j == nil || j.Spec.Origin != s.host.Node || j.Spec.Mode != "joint" || len(m.Notes) != 1 || m.ChangeID == "" {
			return nil, c.ErrDenied
		}
		i := slices.IndexFunc(j.Spec.Parties, func(a coopParty) bool { return a.Peer == p.Node })
		if i < 0 || i == j.Index || !j.currentWriter(i, p.Node, pin) || !j.canAmend(i) {
			return nil, c.ErrDenied
		}
		return b.appendNoteLocked(j, p.Node, m.ChangeID, m.Notes[0])
	case "collab.leave":
		if j == nil || j.Spec.Origin != s.host.Node {
			return nil, c.ErrDenied
		}
		i := slices.IndexFunc(j.Spec.Parties, func(a coopParty) bool { return a.Peer == p.Node })
		if i < 0 || j.Pins[i] != pin {
			return nil, c.ErrDenied
		}
		s.departLocked(j, i)
		return true, nil
	case "collab.offer":
		spec := m.Spec
		if spec == nil || spec.ID != m.ID || spec.Origin != p.Node || !validSpec(*spec) {
			return nil, c.ErrInvalid
		}
		if !coopNotesFit(m.Notes, "") || !m.validAuthors(*spec, nil) {
			return nil, c.ErrInvalid
		}
		for _, note := range m.Notes {
			if !cleanCoop(note, 128<<10) {
				return nil, c.ErrInvalid
			}
		}
		i := slices.IndexFunc(spec.Parties, func(a coopParty) bool { return a.Peer == s.host.Node })
		if i < 0 {
			return nil, c.ErrDenied
		}
		if j != nil {
			if j.OriginPin != pin || coopSum(*spec) != coopSum(j.Spec) {
				return nil, c.ErrConflict
			}
			return j.Reports[i], nil
		}
		if len(b.state.Jobs) > 0 && (spec.Mode != "simple" || b.state.SimpleGrants[p.Node] != pin) {
			pending := 0
			for _, old := range b.state.Jobs {
				if old.Spec.Origin == p.Node && old.Phase == "invited" {
					pending++
				}
			}
			if pending >= 16 {
				return nil, c.ErrBusy
			}
		}
		state := "invited"
		if spec.Mode == "simple" && !spec.Project && b.state.SimpleGrants[p.Node] == pin {
			state = "accepted"
		}
		j = &coopJob{Spec: *spec, Notes: m.Notes, NoteBy: m.NoteBy, Index: i, Phase: state, OriginPin: pin, Reports: make([]coopReport, len(spec.Parties))}
		if spec.Project {
			j.Build = newCoopBuild(len(spec.Parties))
		}
		j.Reports[i].State = state
		j.Reports[i].SharedView = spec.Mode == "joint"
		b.state.Jobs[m.ID] = j
		if err := b.change(j); err != nil {
			delete(b.state.Jobs, m.ID)
			return nil, err
		}
		b.run(j)

		return j.Reports[i], nil
	case "collab.control":
		if j == nil || j.Spec.Origin != p.Node || j.OriginPin != pin || j.Index < 0 {
			return nil, c.ErrDenied
		}
		report, err := s.coopControlLocked(j, m)
		report.SharedView = j.Spec.Mode == "joint"
		if err == nil && report.State == "running" && !j.Spec.Project && !j.Paused && j.Child != "" {
			// Project onto the outgoing copy before computing the delta. Do
			// not persist a second source of truth in the worker's own job.
			report.Progress = s.branchProgress(j)
		}
		if err == nil && m.Known != "" && m.Known == coopSum(report) {
			return coopReport{State: "unchanged"}, nil
		}
		return report, err
	}
	return nil, c.ErrUnsupported
}

func (s *station) branchProgress(j *coopJob) *coopProgress {
	v := s.plans.get(j.Child)
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	p := &v.view
	if p.Parent != j.Spec.ID || p.Swarm != (j.Spec.Mode == "simple") || p.Phase != "running" || p.Paused || len(p.Steps) == 0 {
		return nil
	}
	counts := &coopProgress{Steps: len(p.Steps)}
	for _, step := range p.Steps {
		switch p.State[step.ID] {
		case "running":
			counts.Active++
		case "completed":
			counts.Done++
		}
	}
	return counts
}

func validSpec(t coopSpec) bool {
	now := time.Now()
	return t.Until > now.UnixMilli() && t.Until <= now.Add(25*time.Hour).UnixMilli() && validStoredSpec(t)
}

// Only the invitation expires. Restoring an already accepted delivery is not a new offer.
func validStoredSpec(t coopSpec) bool { return validCoopSpec(t, true) }
func validCoopSpec(t coopSpec, assigned bool) bool {
	if t.Round < 1 || t.Until <= 0 || t.Goal == "" || !cleanCoop(t.Goal, 8000) || len(t.Parties) < 1 || len(t.Parties) > 64 {
		return false
	}
	if t.Project && t.Mode != "joint" || !cleanCoop(t.Contract, 8192) || t.Mode != "simple" && t.Mode != "joint" || t.Mode == "simple" && len(t.Parties) != 1 {
		return false
	}
	paths := map[string]bool{}
	for _, p := range t.Parties {
		for _, name := range p.Outputs {
			if !t.Project || name == "" || !cleanCoop(name, 4096) || paths[strings.ToLower(name)] {
				return false
			}
			paths[strings.ToLower(name)] = true
		}
	}
	owners := map[string]bool{}
	origin, _, _ := strings.Cut(t.Origin, "/")
	for _, p := range t.Parties {
		o, _, ok := strings.Cut(p.Peer, "/")
		if !ok || o == "" || owners[o] || len(p.Peer) > 256 || assigned && p.Role == "" || !cleanCoop(p.Role, 1024) || !cleanCoop(p.Preference, 512) || o == origin && (p.Peer != t.Origin || t.Mode == "simple") {
			return false
		}
		owners[o] = true
	}
	if t.Mode == "joint" && (!owners[origin] || len(owners) < 2) {
		return false
	}
	return coopDAG(len(t.Parties), func(i int) []int { return t.Parties[i].Depends })
}
func coopDAG(n int, edges func(int) []int) bool {
	if n < 1 || n > 64 {
		return false
	}
	state := make([]int, n)
	var visit func(int) bool
	visit = func(i int) bool {
		if i < 0 || i >= n || state[i] == 1 {
			return false
		}
		if state[i] == 2 {
			return true
		}
		state[i] = 1
		for _, k := range edges(i) {
			if !visit(k) {
				return false
			}
		}
		state[i] = 2
		return true
	}
	for i := range n {
		if !visit(i) {
			return false
		}
	}
	return true
}
func validCoopGraph(g []coopStep) bool {
	for _, v := range g {
		if v.Name == "" || !cleanCoop(v.Name, 192) || len(v.Needs) > 64 {
			return false
		}
	}
	return coopDAG(len(g), func(i int) []int { return g[i].Needs })
}
func (s *station) coopControlLocked(j *coopJob, m coopWire) (coopReport, error) {
	b := &s.coop
	r := &j.Reports[j.Index]
	if j.terminal() {
		return *r, nil
	}
	if j.Phase == "invited" && j.Spec.Until <= time.Now().UnixMilli() {
		j.Phase = "hung"
		r.State = "left"
		s.cancelCoopLocked(j)
		return *r, b.change(j)
	}
	if m.Action == "stop" {
		j.Paused = false
		j.Phase = "stopped"
		if m.Known == "hung" {
			j.Phase = "hung"
			if r.State != "failed" || j.Reason == "" {
				j.Reason = "发起方的本轮协作已挂起，等待对方重新安排。"
			}
		}
		s.cancelCoopLocked(j)
		return *r, b.change(j)
	}
	// Validate roster and authors against the same snapshot. An unchanged
	// note prefix must not restore the old writer after a slot moves.
	candidate := *j
	if len(m.Roster) > 0 {
		if err := candidate.updateRoster(m.Roster); err != nil {
			return coopReport{}, err
		}
	}
	if m.SameNotes {
		m.Notes = candidate.Notes
		m.NoteBy = candidate.NoteBy
	}
	if !m.validAuthors(candidate.Spec, &candidate) {
		return coopReport{}, c.ErrConflict
	}
	if !coopNotesFit(m.Notes, "") || len(m.Notes) < len(j.Notes) || !slices.Equal(j.Notes, m.Notes[:len(j.Notes)]) {
		return coopReport{}, c.ErrConflict
	}
	for _, note := range m.Notes {
		if !cleanCoop(note, 128<<10) {
			return coopReport{}, c.ErrInvalid
		}
	}
	if j.Spec.Project && (m.Action == "run" || m.Action == "revise") || !j.Spec.Project && m.Action == "code" {
		return coopReport{}, c.ErrDenied
	}
	if m.Action == "run" || m.Action == "revise" {
		if !validDependencies(j.Spec.Parties[j.Index].Depends, m.Dependencies) ||
			!validInheritance(j.Spec, m.Inherited) || (m.Action == "revise" && !slices.Equal(j.Inherited, m.Inherited)) {
			return coopReport{}, c.ErrInvalid
		}
		n := len(j.Spec.Parties[j.Index].Depends)
		if len(m.Inputs) < n || len(m.Inputs) > n+1 {
			return coopReport{}, c.ErrInvalid
		}
		for _, text := range m.Inputs {
			if text == "" || !cleanCoop(text, 32<<10) {
				return coopReport{}, c.ErrInvalid
			}
		}
	}
	changed := false
	if len(m.Roster) > 0 {
		j.Spec = candidate.Spec
		changed = true
	}
	if j.applyPeerStates(m.PeerStates) {
		changed = true
	}
	if j.Paused != m.Pause {
		j.Paused = m.Pause
		s.pauseChild(j)
		changed = true
	}
	if len(m.Notes) > len(j.Notes) || !maps.Equal(m.NoteBy, j.NoteBy) {
		j.Notes = slices.Clone(m.Notes)
		j.NoteBy = m.NoteBy
		changed = true
	}
	if r.State == "invited" {
		if changed {
			return *r, b.change(j)
		}
		return *r, nil
	}
	run := b.runs[j.Spec.ID]
	if run == nil {
		run = b.run(j)
	}
	s.wakeCoopChildLocked(j, run)
	if j.Spec.Project && j.Bound && (m.Action == "poll" || m.Action == "code") {
		if err := s.wakeProjectLocked(j, run); err != nil {
			return coopReport{}, err
		}
	}
	if !j.Paused {
		switch m.Action {
		case "code":
			if err := s.startCodeLocked(j, run, m.Work); err != nil {
				return coopReport{}, err
			}
			changed = true
		case "reuse":
			if r.State == "accepted" {
				// Never let the requesting peer author a result in our name.
				// Recover only our own already delivered, versioned source.
				prev := b.state.Jobs[m.Previous]
				if prev == nil || prev.Index < 0 || prev.OriginPin != j.OriginPin || prev.Spec.Origin != j.Spec.Origin ||
					j.Spec.Mode != "joint" || prev.Spec.Mode != "joint" || prev.Spec.Round+1 != j.Spec.Round || prev.Spec.Goal != j.Spec.Goal || prev.Spec.Project != j.Spec.Project || j.Spec.Contract != prev.Spec.Contract ||
					len(prev.Notes) > len(j.Notes) || !slices.Equal(prev.Notes, j.Notes[:len(prev.Notes)]) {
					return coopReport{}, c.ErrDenied
				}
				old, current := prev.Spec.Parties[prev.Index], j.Spec.Parties[j.Index]
				result := prev.Reports[prev.Index]
				if len(old.Depends)+len(current.Depends) > 0 || old.Role != current.Role || old.Preference != current.Preference ||
					result.State != "done" || len(result.Outputs) > 0 || result.Version != len(prev.Notes) || result.Text == "" {
					return coopReport{}, c.ErrConflict
				}
				j.Previous = m.Previous
				*r = result
				r.Reused = true
				changed = true
			}
		case "prepare":
			if r.State == "accepted" {
				j.Phase = "preparing"
				r.State = "preparing"
				changed = true
				b.spawn(func() { s.coopWorker(run.ctx, j.Spec.ID, run.gate) })
			}
		case "bind":
			if !j.Bound && (r.State == "ready" || r.State == "done" && r.Reused) {
				if len(m.Graphs) != len(j.Reports) {
					return coopReport{}, c.ErrInvalid
				}
				for _, g := range m.Graphs {
					if !validCoopGraph(g) {
						return coopReport{}, c.ErrInvalid
					}
				}
				if coopSum(m.Graphs[j.Index]) != coopSum(r.Graph) {
					return coopReport{}, c.ErrDenied
				}
				for k, g := range m.Graphs {
					j.Reports[k].Graph = g
				}
				j.Bound = true
				j.Phase = "bound"
				if !r.Reused {
					r.State = "bound"
				}
				changed = true
			}
		case "revise":
			if j.Bound && (r.State == "running" || r.State == "done") && r.Version < len(j.Notes) {
				j.Inputs = m.Inputs
				j.Dependencies = m.Dependencies
				changed = true
			}
		case "run":
			if r.State == "bound" && j.Bound {
				j.Inputs = m.Inputs
				j.Dependencies = m.Dependencies
				j.Inherited = slices.Clone(m.Inherited)
				j.Receiving = j.Spec.Mode == "simple" && len(j.Inherited) > 0
				r.State = "running"
				r.Version = len(j.Notes)
				j.Phase = "running"
				if err := b.change(j); err != nil {
					return coopReport{}, err
				}
				run.gate.start <- coopContext(j.Notes, j.Inputs)
			}
		case "finish":
			if r.State != "done" || r.Version != len(j.Notes) {
				return coopReport{}, c.ErrConflict
			}
			if err := s.publishOutputs(j); err != nil {
				return coopReport{}, err
			}
			j.Answer = r.Text
			j.Phase = "done"
			changed = true
			run.cancel()
			s.coopDeliverLocked(j)
		case "poll":
		default:
			return coopReport{}, c.ErrInvalid
		}
		if !j.Spec.Project && r.State == "done" && r.Version < len(j.Notes) {
			changed = true
			r.State = "running"
			old, version := r.Text, r.Version
			b.spawn(func() { s.coopAmend(run.ctx, j.Spec.ID, old, version) })
		}
	}
	if changed {
		return *r, b.change(j)
	}
	return *r, nil
}

// Called with the collaboration book locked. The origin stores all branch
// reports, whereas recipients see only their declared upstream inputs.
func (s *station) amendmentInputs(j *coopJob) ([]string, bool) {
	if j.Spec.Origin == s.host.Node {
		return j.depends(j.Index)
	}
	return slices.Clone(j.Inputs), true
}
func (s *station) coopAmend(ctx context.Context, id, old string, rev int) {
	b := &s.coop
	b.Lock()
	j := b.state.Jobs[id]
	spec := j.Spec
	notes := slices.Clone(j.Notes)
	idx := j.Index
	prior := slices.Clone(j.Reports[idx].Outputs)
	inputs, _ := s.amendmentInputs(j)
	b.Unlock()
	out, outputs, err := s.reviseCoop(ctx, spec, idx, old, prior, notes[rev:], inputs)
	b.Lock()
	defer b.Unlock()
	if ctx.Err() != nil || j.terminal() {
		return
	}
	r := &j.Reports[j.Index]
	if err != nil {
		r.State = "failed"
		r.Reason = "更新未完成"
	} else {
		r.State = "done"
		r.Text = out
		r.Outputs = outputs
		r.Version = len(notes)
	}
	_ = b.change(j)
}
func (s *station) hangLocked(j *coopJob, reason string) {
	j.Paused = false
	j.Reason = reason
	j.Phase = "hung"
	s.cancelCoopLocked(j)
	_ = s.coop.change(j)
}
func (s *station) coopSend(ctx context.Context, j *coopJob, i int, m coopWire) (coopReport, error) {
	m.ID = j.Spec.ID
	op := "control"
	if m.Action == "offer" {
		op = "offer"
		if m.Spec == nil {
			m.Spec = &j.Spec
		}
	}
	if !m.SameNotes {
		m.Notes = j.Notes
		if op != "offer" && j.Reports[i].SharedView {
			m.NoteBy = j.authorsFor(j.Spec)
		}
	}
	if m.Action == "run" || m.Action == "revise" {
		m.Inherited = j.Inherited
	}
	m.Pause = j.Paused
	var r coopReport
	err := s.coopCall(ctx, j.Spec.Parties[i].Peer, j.Pins[i], op, m, &r)
	if err == nil && r.State == "unchanged" {
		if m.Known == "" {
			return coopReport{}, c.ErrConflict
		}
		return j.Reports[i], nil
	}
	if p := r.Progress; p != nil && (r.State != "running" || j.Spec.Project || p.Steps < 1 ||
		p.Active < 0 || p.Active > p.Steps || p.Done < 0 || p.Done > p.Steps-p.Active) {
		// Cosmetic metadata must never change dispatch or block delivery.
		r.Progress = nil
	}
	if err == nil && (!slices.Contains([]string{"invited", "accepted", "preparing", "ready", "bound", "running", "done", "failed", "left"}, r.State) || r.Version < 0 || r.Version > len(j.Notes) ||
		r.State == "done" && (r.Text == "" || len(r.Graph) == 0) || !cleanCoop(r.Text, 32<<10) || len(r.Reason) > 256 || len(r.Graph) > 0 && !validCoopGraph(r.Graph)) {
		err = c.ErrInvalid
	}
	if err == nil && j.Spec.Project && (r.State == "done" || r.State == "running") && r.Code == nil {
		return coopReport{}, c.ErrInvalid
	}
	if err == nil && r.Code != nil && m.Action != "stop" && m.Action != "finish" && r.State != "left" {
		if !j.Spec.Project || r.Code.Pass < 1 {
			return coopReport{}, c.ErrInvalid
		}
		if prior := j.Reports[i].Code; prior != nil && j.Bound && (r.Code.Pass < prior.Pass || r.Code.Pass == prior.Pass && r.Code.Revision < prior.Revision) {
			return coopReport{}, c.ErrBusy
		}
		if _, err = s.pullCode(ctx, j.Spec.ID, j.Spec.Parties[i].Peer, j.Pins[i], r.Code.Tree); err != nil {
			if errors.Is(err, c.ErrConflict) || errors.Is(err, c.ErrDenied) && s.coopEpoch(j.Spec.Parties[i].Peer) == j.Pins[i] {
				// A newer write or withdrawal can revoke the object between poll
				// and fetch. Refresh the authenticated state before deciding.
				err = c.ErrBusy
			}
			if errors.Is(err, errSource) {
				err = c.ErrInvalid
			}
		}
	}
	return r, err
}

// Fetching a published capability card is read-only. Retry this RPC, never
// the planner call, and keep the invitation deadline independent of RPC timeouts.
func (s *station) waitCoopProfile(ctx context.Context, job *coopJob, i int) (coopProfile, error) {
	peer := job.Spec.Parties[i].Peer
	for delay := time.Second; ; delay = min(2*delay, 30*time.Second) {
		var card coopProfile
		call, cancel := context.WithTimeout(ctx, 6*time.Second)
		err := s.coopCall(call, peer, job.Pins[i], "profile", nil, &card)
		cancel()
		if err == nil {
			if !cleanCoop(card.Name, 96) || !cleanCoop(card.Manual, 512) || !cleanCoop(card.Summary, 512) {
				return coopProfile{}, c.ErrInvalid
			}
			return card, nil
		}
		if ctx.Err() != nil {
			return coopProfile{}, ctx.Err()
		}
		if errors.Is(err, c.ErrDenied) || errors.Is(err, c.ErrInvalid) || errors.Is(err, c.ErrConflict) || errors.Is(err, c.ErrUnsupported) {
			return coopProfile{}, fmt.Errorf("读取协作档案失败 %s: %w", peer, err)
		}
		b := &s.coop
		b.Lock()
		j := b.state.Jobs[job.Spec.ID]
		if j != nil && !j.terminal() && j.Reason == "" {
			j.Reason = "等待协作者重新上线，连接恢复后自动分工"
			err = b.change(j)
		} else {
			err = nil
		}
		b.Unlock()
		if err != nil {
			return coopProfile{}, err
		}
		select {
		case <-ctx.Done():
			return coopProfile{}, ctx.Err()
		case <-time.After(delay):
		}
	}
}

// Checkpoint the boundary before model execution. Guidance may have arrived
// while waiting for the other subnets or while the user paused this draft.
func (s *station) beginAssignment(ctx context.Context, snapshot *coopJob) error {
	b := &s.coop
	for {
		b.Lock()
		j := b.state.Jobs[snapshot.Spec.ID]
		if ctx.Err() != nil || j == nil || j.Phase != "draft" {
			b.Unlock()
			return context.Canceled
		}
		if !j.Paused {
			for i, p := range j.Spec.Parties {
				if s.coopEpoch(p.Peer) != j.Pins[i] {
					b.Unlock()
					return c.ErrDenied
				}
			}
			j.Gathering = false
			j.Reason = ""
			snapshot.Notes = slices.Clone(j.Notes)
			err := b.change(j)
			b.Unlock()
			return err
		}
		b.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(350 * time.Millisecond):
		}
	}
}

func (s *station) coopPropose(ctx context.Context, j *coopJob) error {
	t := &j.Spec
	if t.Mode == "simple" {
		t.Parties[0].Role = "直接委托"
		return nil
	}
	profiles := map[int]coopProfile{}
	for i, p := range t.Parties {
		if p.Peer == s.host.Node {
			continue
		}
		card, err := s.waitCoopProfile(ctx, j, i)
		if err != nil {
			return err
		}
		profiles[i] = card
	}
	if err := s.beginAssignment(ctx, j); err != nil {
		return err
	}
	profiles[j.Index] = s.coopCard(ctx)
	if t.Project && j.Build.Frozen {
		if !validSpec(*t) {
			return c.ErrInvalid
		}
		return nil
	}
	data := map[string]any{"goal": t.Goal, "changes": j.Notes, "members": t.Parties, "profiles": profiles}
	if len(j.HandoffNames) > 0 {
		data["inheritedFiles"] = j.HandoffNames
	}
	if len(j.Inputs) > 0 {
		data["priorResults"] = j.Inputs
	}
	prompt := `为各子网分工。按 members 原顺序返回 JSON {"parts":[{"role":"交付内容","depends":[0]}]}，依赖填上游下标（从0开始），无依赖填 []。保留指定职责，优先满足偏好，避免环路。`
	if t.Project {
		data["postMerge"] = staticHostCapability
		prompt += "这是共享工程，隔离环境仅支持 " + projectLanguage(t.Goal) + " 标准库。每项以 outputs 字符串数组列出该方负责提交的相对文件路径，含测试，路径归属唯一。顶层 contract 字段用简短字符串约定路径和调用方式。depends 只列需要读取其文件的分支。"
	}
	raw, err := s.coopAsk(ctx, "navigator", prompt, data)
	if err != nil {
		return err
	}
	var result struct {
		Contract string
		Parts    []struct {
			Role    string
			Outputs []string
			Depends []int
		}
	}
	if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(raw, "```json"), "```"))), &result) != nil || len(result.Parts) != len(t.Parties) {
		return errors.New("分工格式无效")
	}
	if t.Project {
		t.Contract = result.Contract
	}
	for i, part := range result.Parts {
		if t.Parties[i].Role == "" {
			t.Parties[i].Role = part.Role
		}
		if !j.Reports[i].Reused {
			t.Parties[i].Depends = part.Depends
			if t.Project {
				t.Parties[i].Outputs = part.Outputs
			}
		}
	}
	if !validSpec(*t) {
		return errors.New("分工无法形成有效依赖图")
	}
	return nil
}
