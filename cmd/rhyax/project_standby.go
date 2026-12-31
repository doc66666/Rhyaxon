package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Home is the one witness that already serializes all checkpoints. No
// election broadcast, change to the user's default or new task is needed.
type standbyWatch struct {
	busy         bool
	failed, next time.Time
}

func validMirror(j projectJournal) bool {
	f := j.Record.Files
	if !j.Automatic {
		return len(f) == 0
	}
	p, r := j.Record.View, j.Record.Resume
	if len(j.Digests) != len(p.Partial) || !r.Discover || r.Explicit || p.Parent != "" || len(f) != len(j.Digests) {
		return false
	}
	for step := range p.Partial {
		files := f[step]
		raw, err := json.Marshal(files)
		if err != nil || len(files) == 0 || files.Validate() != nil || projectDigest(string(raw)) != j.Digests[step] {
			return false
		}
	}
	return true
}

func (s *station) receiveJournal(ctx context.Context, actor string, q deskRequest) (any, error) {
	var sh bridge.Share
	if q.Step != "project.save" && q.Step != "project.publish" || decodeLocal(q.Data, &sh) != nil || !sh.Branch || sh.Peer != s.host.Node {
		return nil, c.ErrInvalid
	}
	data, err := s.receiveBundle(ctx, actor, &sh)
	if err != nil {
		return nil, err
	}
	return true, s.stageProject(actor, q.ID, data, q.Step == "project.publish")
}

func (s *station) projectStandby(ctx context.Context, goal string) string {
	pins := map[string]string{}
	for _, v := range s.link.localPeers().Peers {
		if !v.Connected || v.Subject != s.host.Owner {
			continue
		}
		s.desk.mu.Lock()
		pin := s.leaderPin(v.Node)
		s.desk.mu.Unlock()
		if pin != "" {
			pins[v.Node] = pin
		}
	}
	var best candidate
	for _, p := range s.availableFor(ctx, "", pins, true) {
		if !p.automatic || !slices.Contains(p.Tools, projectLanguage(goal)) {
			continue
		}
		if b, ok := s.link.(interface{ planBenefit(string) float64 }); ok {
			p.linkBenefit = b.planBenefit(p.Node)
		}
		if best.Node == "" || comparePlanBenefit(p, best, c.PlanStep{}) < 0 {
			best = p
		}
	}
	return best.Node
}

// A receipt can take as long as the original worker needs. Publish the
// fenced term immediately instead of letting the UI report the old leader
// as active (or blocked on restart) during reconciliation. Never advertise
// a launch, a new assignment or a delivery until it actually exists.
func (s *station) handoffViewsLocked(plans []planProgress) []planProgress {
	for id, j := range s.desk.state.Projects {
		v := j.Record.View
		if !j.Automatic || !j.Moving || j.Owner.Node != s.host.Node || j.Owner.Pin != s.fingerprint || v.Home != s.host.Node || v.Term+1 != j.Term || s.leaderPin(v.Coordinator) != v.CoordinatorPin || slices.ContainsFunc(plans, func(p planProgress) bool { return p.ID == id }) {
			continue
		}
		p := coopCopy(v)
		p.Term, p.Former, p.Coordinator, p.CoordinatorPin, p.Issuer = j.Term, v.Coordinator, s.host.Node, s.fingerprint, s.host.Node
		p.Resumable, p.Editable, p.Phase, p.Answer, p.Deliveries = false, false, "running", "", nil
		for k := range p.State {
			if p.Partial[k] == "" {
				if _, pending := j.Record.Resume.Pending[k]; pending {
					p.State[k] = "recovering"
				} else {
					p.State[k] = "queued"
				}
			}
		}
		plans = append(plans, p)
	}
	return plans
}

// Persist the pause independently of the planner's mutable branch maps.
// A racing probe can only take over the same unpaused term.
func (s *station) pauseMirror(actor string, q deskRequest) (any, error) {
	var a struct {
		Term   uint64
		Paused bool
	}
	if decodeLocal(q.Data, &a) != nil || a.Term == 0 {
		return nil, c.ErrInvalid
	}
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	j, ok := d.state.Projects[q.ID]
	if !ok || !j.Automatic || j.Moving || j.Term != a.Term || j.Owner.Node != actor || j.Owner.Pin != s.leaderPin(actor) {
		return nil, c.ErrConflict
	}
	if j.Record.View.Paused == a.Paused {
		return true, nil
	}
	j.Record.View.Paused = a.Paused
	return true, d.update(func(st *deskState) { st.Projects[q.ID] = j })
}

func (s *station) watchProjectsLocked(ctx context.Context, live map[string]bool) {
	d := &s.desk
	for id, j := range d.state.Projects {
		p := j.Record.View
		if !j.Automatic || p.Home != s.host.Node || p.Coordinator == s.host.Node || p.Phase != "running" && p.Phase != "review" || p.Paused || j.Published >= p.Revision || !j.Record.Resume.active(time.Now()) || s.leaderPin(p.Coordinator) != p.CoordinatorPin || j.Moving && j.Owner.Node != s.host.Node {
			delete(d.standby, id)
			continue
		}
		if d.standby == nil {
			d.standby = map[string]*standbyWatch{}
		}
		w := d.standby[id]
		if w == nil {
			w = &standbyWatch{}
			d.standby[id] = w
		}
		if w.busy || live[p.Coordinator] && !j.Moving && time.Now().Before(w.next) {
			continue
		}
		w.busy = true
		go func() {
			defer func() { d.mu.Lock(); w.busy = false; d.mu.Unlock() }()
			s.standbyTick(ctx, j, w)
		}()
	}
}

// Form only the return paths required by this task. A topology hint is
// never a grant: the referring device must verify both identities.
func (s *station) returnPath(ctx context.Context, via, node, pin string) error {
	if pin == "" {
		return c.ErrDenied
	}
	if s.planPin(node) == "" {
		l, ok := s.link.(interface {
			introducePinned(context.Context, string, string, string) error
		})
		if !ok {
			return c.ErrUnsupported
		}
		if err := l.introducePinned(ctx, via, node, pin); err != nil && s.planPin(node) == "" {
			return err
		}
	}
	s.desk.mu.Lock()
	defer s.desk.mu.Unlock()
	if s.leaderPin(node) != pin {
		return c.ErrDenied
	}
	return nil
}

func (s *station) prepareStandby(ctx context.Context, actor string, q deskRequest) (any, error) {
	d := &s.desk
	d.mu.Lock()
	j, ok := d.state.Projects[q.ID]
	pin := j.Record.Resume.Pins[q.Worker]
	allowed := ok && j.Automatic && !j.Moving && j.Owner.Node == actor && j.Owner.Pin == s.leaderPin(actor) && pin != "" && pin == q.Step
	d.mu.Unlock()
	if !allowed {
		return nil, c.ErrDenied
	}
	return true, s.returnPath(ctx, actor, q.Worker, pin)
}

func (s *station) standbyTick(ctx context.Context, j projectJournal, w *standbyWatch) {
	d := &s.desk
	p := j.Record.View
	if !j.Moving {
		interval := s.directoryWait(p.Coordinator)
		started := time.Now()
		call, cancel := context.WithTimeout(ctx, interval)
		raw, err := s.callDesk(call, p.Coordinator, deskRequest{Action: "project.pulse", ID: p.ID})
		cancel()
		var running bool
		if err == nil {
			wire, ok := raw.(json.RawMessage)
			if !ok || json.Unmarshal(wire, &running) != nil {
				return
			}
			if running {
				w.failed = time.Time{}
				// Outstanding workers have a shorter renewal horizon than
				// idle topology announcements. Sample ahead of that deadline.
				if len(j.Record.Resume.Pending) > 0 {
					interval = min(interval, bridge.ProjectLease/6)
				}
				w.next = started.Add(interval)
				return
			}
		} else if !errors.Is(err, c.ErrOffline) && !errors.Is(err, context.DeadlineExceeded) {
			return
		}
		if w.failed.IsZero() {
			w.failed = started
			return
		}
		if time.Since(w.failed) < interval {
			return
		}
		if ctx.Err() != nil || s.ownWorkPaused() || s.engine == nil || s.engine.PlanRoot() == "" {
			return
		}
		if _, ok := s.localCandidate(ctx, p.ID, "project"); !ok {
			return
		}
		// Re-read the journal after probing. A newer commit, pause or concurrent
		// manual handoff invalidates this decision, even if a probe was lost.
		d.mu.Lock()
		now, ok := d.state.Projects[p.ID]
		if !ok || now.Term != j.Term || now.Moving || now.Record.View.Paused || now.Published != j.Published || now.Record.Resume.Serial != j.Record.Resume.Serial || s.leaderPin(p.Coordinator) != p.CoordinatorPin || ctx.Err() != nil {
			d.mu.Unlock()
			return
		}
		j.Owner = deskChoice{s.host.Node, s.fingerprint, j.Owner.Version, s.host.Node}
		j.Term++
		j.Record.View.Updated = time.Now().UnixMilli()
		j.Record.View.Events = []string{fmt.Sprintf("原司南离线，第 %d 任核对 %d 个在途步骤", j.Term, len(j.Record.Resume.Pending))}
		j.Moving = true
		err = d.update(func(st *deskState) { st.Projects[p.ID] = j })
		d.mu.Unlock()
		if err != nil {
			return
		}
	}
	if ctx.Err() != nil {
		return
	}
	if err := s.activateStandby(ctx, j); err != nil && ctx.Err() == nil {
		d.mu.Lock()
		if cur := d.state.Projects[p.ID]; cur.Moving && cur.Term == j.Term {
			progress := d.state.Remote[p.ID]
			if progress.ID == p.ID {
				text := "接管中，正在核对原执行记录"
				if errors.Is(err, c.ErrDenied) {
					text = "接管中，正在恢复执行设备的可信连接"
				}
				if len(progress.Events) == 0 || progress.Events[len(progress.Events)-1] != text {
					progress.Events = append(slices.Clone(progress.Events[max(0, len(progress.Events)-15):]), text)
					d.state.Remote[p.ID] = progress
				}
			}
		}
		d.mu.Unlock()
	}
}

type standbyReceipt struct {
	Status  c.Status
	Summary string
	Share   *bridge.Share
	Local   []byte `json:"-"`
}

func (s *station) readOutstanding(ctx context.Context, actor string, q deskRequest) (any, error) {
	var t c.Request
	if decodeLocal(q.Data, &t) != nil || t.TaskID != q.ID {
		return nil, c.ErrInvalid
	}
	status, summary, data, err := s.host.RecoverProject(actor, t)
	if err != nil {
		return nil, err
	}
	result := standbyReceipt{Status: status, Summary: summary}
	if status == c.Committed {
		if actor == s.host.Node {
			result.Local = data
		} else {
			sh, err := s.host.ShareBranch(ctx, actor, data)
			if err != nil {
				return nil, err
			}
			result.Share = &sh
		}
	}
	return result, nil
}

func (s *station) recoverStep(ctx context.Context, j *projectJournal, id string, t c.Request) error {
	p, r := &j.Record.View, &j.Record.Resume
	if s.planPin(t.To) == "" && r.Pins[t.To] != "" {
		// A common neighbour can repair a missed introduction after loss
		// of the original issuer. Never use a different key or unpaired owner.
		for _, via := range s.link.localPeers().Peers {
			if via.Connected && via.Node != t.To && via.Subject == s.host.Owner && s.returnPath(ctx, via.Node, t.To, r.Pins[t.To]) == nil {
				break
			}
		}
	}
	if t.TaskID != p.ID || t.StepID != id || t.From != p.Coordinator || t.PlanVersion != p.Required[id] || t.GrantRef != r.Grants[t.To] || s.planPin(t.To) != r.Pins[t.To] {
		return c.ErrDenied
	}
	data, _ := json.Marshal(t)
	raw, err := s.callDesk(ctx, t.To, deskRequest{Action: "project.recover", ID: p.ID, Data: data})
	if err != nil {
		return err
	}
	result, ok := raw.(standbyReceipt)
	if !ok {
		wire, ok := raw.(json.RawMessage)
		if !ok || json.Unmarshal(wire, &result) != nil {
			return c.ErrInvalid
		}
	}
	switch result.Status {
	case c.Accepted:
		return c.ErrBusy
	case "absent":
		if time.Now().Before(t.ExpiresAt.Add(bridge.ClockMargin)) {
			return c.ErrBusy
		}
	case c.Cancelled:
		// The worker has definitively stopped and did not commit any
		// output. A branch cut off from its input provider may report
		// worker_blocked as well as lease_expired. Requeue it in the
		// normal executor once, with dependencies from the mirror.
	case c.Committed:
		var files rhyax.ProjectFiles
		if t.To == s.host.Node {
			if json.Unmarshal(result.Local, &files) != nil || len(files) == 0 || files.Validate() != nil {
				return errSource
			}
		} else {
			if result.Share == nil || !result.Share.Branch || result.Share.Peer != s.host.Node {
				return c.ErrInvalid
			}
			files, err = s.receiveSource(ctx, t.To, result.Share)
			if err != nil {
				return err
			}
		}
		body, _ := json.Marshal(files)
		j.Record.Files[id] = files
		j.Digests[id] = projectDigest(string(body))
		p.Partial[id] = clipReport(result.Summary)
		p.Applied[id] = p.Required[id]
		p.State[id] = "completed"
	default:
		return c.ErrConflict
	}
	note := "原执行已停止，重新排队"
	if result.Summary == bridge.LeaseExpired {
		note = "原操作租约已结束，重新排队"
	}
	if result.Status == c.Committed {
		note = "已接收原操作的交付，未重发"
	}
	if result.Status == "absent" {
		note = "原派发未被接收，重新排队"
	}
	p.Events = append(p.Events, id+" · "+note)
	delete(r.Pending, id)
	return nil
}

func (s *station) activateStandby(ctx context.Context, snap projectJournal) error {
	j := coopCopy(snap)
	p, r := &j.Record.View, &j.Record.Resume
	if !validMirror(j) || p.Term+1 != j.Term || !j.Moving || j.Owner.Node != s.host.Node || !j.Automatic {
		return c.ErrConflict
	}
	if p.Partial == nil {
		p.Partial = map[string]string{}
	}
	if j.Record.Files == nil {
		j.Record.Files = map[string]rhyax.ProjectFiles{}
	}
	var waiting error
	before := len(r.Pending)
	for id, t := range r.Pending {
		if err := s.recoverStep(ctx, &j, id, t); err != nil {
			waiting = fmt.Errorf("%s: %w", id, err)
		}
	}
	if len(r.Pending) != before {
		p.Updated = time.Now().UnixMilli()
		d := &s.desk
		d.mu.Lock()
		current := d.state.Projects[p.ID]
		if !current.Moving || current.Term != j.Term {
			d.mu.Unlock()
			return c.ErrConflict
		}
		err := d.update(func(st *deskState) { st.Projects[p.ID] = j })
		d.mu.Unlock()
		if err != nil {
			return err
		}
	}
	if waiting != nil {
		return waiting
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return s.restartFromMirror(ctx, coopCopy(j))
}

func (s *station) restartFromMirror(ctx context.Context, j projectJournal) error {
	p, r := j.Record.View, j.Record.Resume
	old := p.Coordinator
	pins := map[string]string{s.host.Node: s.fingerprint}
	for node, pin := range r.Pins {
		if node != old && s.planPin(node) == pin && pin != "" {
			pins[node] = pin
		}
	}
	peers := s.availableFor(ctx, p.ID, pins, true)
	peers = slices.DeleteFunc(peers, func(a candidate) bool {
		return a.Node != s.host.Node && !a.automatic || !slices.Contains(a.Tools, projectLanguage(p.Goal))
	})
	if len(peers) == 0 {
		return c.ErrBusy
	}
	p.Former, p.Term = old, j.Term
	p.Coordinator, p.CoordinatorPin, p.Issuer = s.host.Node, s.fingerprint, s.host.Node
	p.Resumable, p.Answer, p.Phase = false, "", "running"
	r.Local = s.fingerprint
	r.Pins = map[string]string{}
	r.Grants = map[string]string{}
	r.Profiles = nil
	r.Direct = map[string]bool{}
	r.PlannedSlots = nil
	if r.Fixes == nil {
		r.Fixes = map[string]string{}
	}
	if p.Partial == nil {
		p.Partial = map[string]string{}
	}
	v := &voyage{station: s, view: p, recovery: r, root: s.engine.PlanRoot(), path: s.plans.checkpointPath(p.ID), files: j.Record.Files, origins: map[string]bridge.Share{}, active: map[string]*guideRoute{}, next: p.Revision}
	if v.files == nil {
		v.files = map[string]rhyax.ProjectFiles{}
	}
	for _, a := range peers {
		v.recovery.Pins[a.Node] = a.Fingerprint
		v.recovery.Grants[a.Node] = a.grant
		v.assignedProfile(a)
	}
	for idx, st := range p.Steps {
		if p.Partial[st.ID] != "" {
			if v.recovery.Grants[st.Node] == "" {
				v.recovery.Grants[st.Node] = j.Record.Resume.Grants[st.Node]
				v.recovery.Pins[st.Node] = j.Record.Resume.Pins[st.Node]
				if a, ok := j.Record.Resume.Profiles[st.Node]; ok {
					v.recovery.Profiles[st.Node] = a
				}
			}
			continue
		}
		choices := eligible(peers, st, time.Now())
		if len(choices) == 0 {
			return c.ErrBusy
		}
		node := choices[0].Node
		if st.Node != node {
			v.view.Takeovers = append(v.view.Takeovers, takeover{Step: st.ID, From: st.Node, To: node, Revision: p.Required[st.ID], Reason: "原司南离线，按能力和连接收益接续", At: time.Now().UnixMilli()})
			v.view.Steps[idx].Node = node
		}
		v.view.State[st.ID] = "queued"
	}
	v.view.Events = append(p.Events, fmt.Sprintf("司南已自动接管，保留 %d 项交付，继续剩余步骤", len(p.Partial)))
	if !v.validRecord(s.host.Node) {
		return c.ErrInvalid
	}
	b := &s.plans
	b.mu.Lock()
	defer b.mu.Unlock()
	if s.leaving.Load() || ctx.Err() != nil {
		return c.ErrDisabled
	}
	for _, other := range b.items {
		if other.view.ID == p.ID {
			return c.ErrConflict
		}
	}
	if err := v.saveLocalLocked(); err != nil {
		return err
	}
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	cur := d.state.Projects[p.ID]
	if !cur.Moving || cur.Term != j.Term || s.leaderPin(old) != j.Record.View.CoordinatorPin {
		return c.ErrConflict
	}
	if err := d.update(func(st *deskState) { delete(st.Remote, p.ID); delete(st.Copies, p.ID) }); err != nil {
		return err
	}
	b.items = append(b.items, v)
	s.launch(v)
	return nil
}

// A worker may already be running when the issuer disappears. Its original
// index is still authoritative. Only this worker's exact attempt can poll
// its own ancestors, and the consumer verifies the original content digest.
func (s *station) mirroredInput(actor string, q deskRequest) (any, error) {
	var part bridge.ProjectChunk
	if decodeLocal(q.Data, &part) != nil || part.Attempt == "" || part.Offset < 0 {
		return nil, c.ErrInvalid
	}
	d := &s.desk
	d.mu.Lock()
	j := d.state.Projects[q.ID]
	pin, issuer := s.leaderPin(actor), s.leaderPin(q.Step)
	d.mu.Unlock()
	p, r := j.Record.View, j.Record.Resume
	if !j.Automatic || p.Home != s.host.Node || p.Coordinator != q.Step || issuer == "" || issuer != p.CoordinatorPin || pin == "" || pin != r.Pins[actor] || !r.active(time.Now()) || p.Phase != "running" {
		return nil, c.ErrDenied
	}
	for step, t := range r.Pending {
		if t.AttemptID != part.Attempt || t.To != actor || t.From != q.Step || t.TaskID != p.ID || t.StepID != step || t.PlanVersion != p.Required[step] {
			continue
		}
		if part.Path == "" && part.Offset == 0 {
			return []byte(p.Goal), nil
		}
		for id := range ancestors(p.Steps, step) {
			text, ok := j.Record.Files[id][part.Path]
			if !ok || p.Partial[id] == "" || p.Applied[id] != p.Required[id] {
				continue
			}
			if part.Offset >= len(text) {
				return nil, c.ErrInvalid
			}
			return []byte(text[part.Offset:min(len(text), part.Offset+bridge.ChunkSize)]), nil
		}
	}
	return nil, c.ErrDenied
}

func (s *station) readMirror(ctx context.Context, leader string, idx *bridge.ProjectIndex, q bridge.ProjectChunk) ([]byte, error) {
	data, _ := json.Marshal(q)
	out, err := s.callDesk(ctx, idx.Standby, deskRequest{Action: "project.input", ID: idx.Task, Step: leader, Data: data})
	if err != nil {
		return nil, err
	}
	if buf, ok := out.([]byte); ok {
		return buf, nil
	}
	raw, ok := out.(json.RawMessage)
	var buf []byte
	if !ok || json.Unmarshal(raw, &buf) != nil {
		return nil, c.ErrInvalid
	}
	return buf, nil
}
