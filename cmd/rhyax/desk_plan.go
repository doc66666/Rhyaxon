package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

type deskSubmission struct {
	Choice deskChoice
	Digest string
	Until  int64
}

// Reserve a route before any network I/O. Even if the reply is lost,
// retrying the same operation cannot move it to the new default.
func (s *station) reservePlan(id string, in planInput, choice deskChoice) (deskChoice, error) {
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	digest := stampDesk(in)
	if old, ok := d.state.Submitted[id]; ok {
		if old.Digest != digest || old.Until != 0 && old.Until < time.Now().UnixMilli() || s.leaderPin(old.Choice.Node) != old.Choice.Pin {
			return deskChoice{}, c.ErrConflict
		}
		return old.Choice, nil
	}
	err := d.update(func(st *deskState) {
		if st.Submitted == nil {
			st.Submitted = map[string]deskSubmission{}
		}
		now := time.Now()
		for key, r := range st.Submitted {
			if r.Until != 0 && r.Until < now.Add(-24*time.Hour).UnixMilli() {
				delete(st.Submitted, key)
			}
		}
		st.Submitted[id] = deskSubmission{choice, digest, 0}
	})
	return choice, err
}

type planBinding struct {
	Home           string `json:"home,omitempty"`
	Term           uint64 `json:"term,omitempty"`
	Former         string `json:"former,omitempty"`
	Creator        string `json:"creator,omitempty"`
	Coordinator    string `json:"coordinator,omitempty"`
	CoordinatorPin string `json:"coordinatorPin,omitempty"`
	Generation     uint64 `json:"generation,omitempty"`
	Issuer         string `json:"issuer,omitempty"`
	Previous       string `json:"previous,omitempty"`
	Deadline       int64  `json:"deadline,omitempty"`
}

func (s *station) allPlans() []planProgress {
	plans := s.plans.list()
	for i, p := range plans {
		if len(p.Unavailable) > 0 {
			plans[i] = presentedPlan(p, s.host.Node)
		}
	}
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	plans = s.handoffViewsLocked(plans)
	positions := make(map[string]int, len(plans)+len(d.state.Remote))
	for i, p := range plans {
		positions[p.ID] = i
	}
	for id, p := range d.state.Interrupted {
		if _, ok := positions[id]; !ok {
			positions[id] = len(plans)
			plans = append(plans, p)
		}
	}
	if len(d.state.Remote) == 0 {
		return plans
	}
	epochs := s.ownerEpochs()
	for _, p := range d.state.Remote {
		if s.visibleCopyLocked(p, epochs) {
			p = presentedPlan(p, s.host.Node)
			if p.Deadline != 0 && time.Now().UnixMilli() >= p.Deadline {
				p.Resumable = false
				p.Editable = false
			}
			if i, found := positions[p.ID]; found {
				if plans[i].Home == p.Home && plans[i].Term < p.Term {
					plans[i] = p
				}
				continue
			}
			plans = append(plans, p)
		}
	}
	slices.SortStableFunc(plans, func(a, b planProgress) int {
		if a.Updated < b.Updated {
			return -1
		}
		if a.Updated > b.Updated {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return plans
}
func (s *station) planOwner(id string) string {
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state.Remote[id].Coordinator
}
func (s *station) ownerOffers(ctx context.Context) (any, error) {
	var offers []map[string]any
	for _, p := range s.link.localPeers().Peers {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		for _, g := range p.Shares {
			if g.Profile == nil || mobilePlatform(g.Profile.OS) || g.Kind != "plan" && g.Kind != "swarm" || g.BoundTask != "" || g.Peer != s.host.Node || !g.Expires.After(time.Now()) {
				continue
			}
			// The issuer keeps the actual grant and verifies it at dispatch.
			offers = append(offers, map[string]any{"peer": p.Node, "share": map[string]any{"kind": g.Kind, "project": g.Project, "expires": g.Expires, "profile": g.Profile}})
		}
	}
	return offers, nil
}
func (s *station) routePlan(ctx context.Context, in planInput, key string) (string, error) {
	if in.Discover && !in.Swarm && !in.Project && len(in.Peers) == 0 && continuePlan.MatchString(strings.TrimSpace(in.Goal)) {
		plans := s.allPlans()
		// An unrelated finished job or an ongoing chat must not swallow
		// the resume request for a paused task.
		var target, active string
		found := false
		for i := len(plans) - 1; i >= 0; i-- {
			p := plans[i]
			if p.Creator != s.host.Node || p.Parent != "" {
				continue
			}
			found = true
			if p.Paused || p.Phase == "blocked" && p.Resumable {
				if target != "" {
					return "", errors.New("有多个任务可以继续，请在任务流程中点选要恢复的任务")
				}
				target = p.ID
			} else if active == "" && (p.Phase == "running" || p.Phase == "planning" || p.Phase == "review") {
				active = p.ID
			}
		}
		if target != "" {
			_, err := s.action(ctx, request{Op: "resumePlan", ID: target})
			return target, err
		}
		if active != "" {
			return active, nil
		}
		if found {
			return "", c.ErrConflict
		}
		return "", c.ErrNotFound
	}
	d := &s.desk
	d.mu.Lock()
	choice := d.state.Choice
	if choice.Node == "" || in.Swarm {
		choice = deskChoice{s.host.Node, s.fingerprint, 1, s.host.Node}
	}
	pin := s.leaderPin(choice.Node)
	d.mu.Unlock()
	if pin == "" || choice.Pin != pin {
		return "", c.ErrDenied
	}
	if key == "" {
		key = rand.Text()
	}
	if len(key) > 128 {
		return "", c.ErrInvalid
	}
	id := "S-" + stampDesk([]string{s.host.Node, key})
	if managedOwner(s.host.Owner) {
		if in.Discover && !in.Swarm && len(in.Peers) == 0 && in.Backup == "" && choice.Node != s.host.Node {
			d.mu.Lock()
			_, reserved := d.state.Submitted[id]
			d.mu.Unlock()
			if !reserved && s.localPlanFallback(ctx, choice) {
				// Only this fresh task changes coordinator. Never move the
				// default, existing work, or a start with an uncertain reply.
				choice = deskChoice{s.host.Node, s.fingerprint, choice.Version, s.host.Node}
			}
		}
		var err error
		choice, err = s.reservePlan(id, in, choice)
		if err != nil {
			return "", err
		}
	}
	// Only the initiating owner may add context. Keep it out of submitted
	// request identity, network progress, discovery, grants and public views.
	in.Dialogue = ""
	if managedOwner(s.host.Owner) && s.engine != nil && in.gate == nil {
		in.Dialogue = s.engine.PlanContext(in.Goal)
	}
	planID, err := s.assignPlan(ctx, choice, in, id, "")
	if err == nil {
		for _, p := range s.allPlans() {
			if p.ID == planID {
				if p.Detail != "" {
					// Echo the input as entered, never the shortened control packet.
					// The full, verified answer will arrive through desk sync.
					p.Goal, p.Detail, p.Answer, p.Phase = in.Goal, "", "", "syncing"
				}
				s.projectChatTurn(p, false)
				break
			}
		}
	}
	return planID, err
}

// A side-effect-free preflight is the last safe point to fail over. Once
// "start" goes on the wire a missing response is not evidence of rejection.
func (s *station) localPlanFallback(ctx context.Context, choice deskChoice) bool {
	free, queueable, _ := s.engine.Capacity()
	if free == 0 && !queueable {
		return false
	}
	// Directory evidence already incorporates transport liveness and cooldown.
	// Unknown (cold start) still requires a probe. Do not pay a second RPC
	// timeout for a peer the transport has just declared unreachable.
	for _, p := range s.link.localPeers().Peers {
		if p.Node == choice.Node && !p.Connected && !p.Online && (p.Route == "offline" || p.Route == "stale") {
			return ctx.Err() == nil && s.samePlanLeader(choice)
		}
	}
	raw, err := s.callDesk(ctx, choice.Node, deskRequest{Action: "plan.available"})
	if ctx.Err() != nil {
		return false
	}
	if err == nil {
		var ready bool
		if json.Unmarshal(raw.(json.RawMessage), &ready) != nil || ready {
			return false
		}
	} else if errors.Is(err, c.ErrUnsupported) || errors.Is(err, c.ErrDenied) || errors.Is(err, c.ErrInvalid) || errors.Is(err, c.ErrConflict) {
		// Older coordinators may not provide the readiness RPC.
		return false
	}
	return s.samePlanLeader(choice)
}

func (s *station) samePlanLeader(choice deskChoice) bool {
	s.desk.mu.Lock()
	defer s.desk.mu.Unlock()
	return s.leaderPin(choice.Node) == choice.Pin
}

func (s *station) assignPlan(ctx context.Context, x deskChoice, in planInput, id, previous string) (string, error) {
	in.id = id
	in.binding = planBinding{Creator: s.host.Node, Coordinator: x.Node, CoordinatorPin: x.Pin, Generation: x.Version, Issuer: x.Writer, Previous: previous}
	// An explicit standby is local to the initiating coordinator. A
	// concurrent coordinator switch must not silently drop the preference.
	if in.Project && in.Backup != "" && x.Node != s.host.Node {
		return "", errors.New("司南已更换，请在当前司南上选择工程备份")
	}
	if x.Node == s.host.Node {
		if in.Project && in.Backup == s.host.Node {
			// An explicit local-only selection differs from automatic discovery.
			in.Backup = ""
		} else if in.Project && in.Discover && len(in.Peers) == 0 && in.Backup == "" && managedOwner(s.host.Owner) && s.networkSetup {
			in.Backup = s.projectStandby(ctx, in.Goal)
		}
		if in.Project && in.Backup != "" {
			if s.networkSetup && !s.eligibleLeader(in.Backup) {
				return "", errors.New("备用设备当前不能执行任务")
			}
			s.desk.mu.Lock()
			ok := s.grantedLocked(in.Backup)
			s.desk.mu.Unlock()
			if !ok {
				return "", c.ErrDenied
			}
			in.binding.Home, in.binding.Term = in.Backup, 1
		}
		return s.issueDeskPlan(in)
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	val, err := s.callDesk(ctx, x.Node, deskRequest{Action: "start", ID: id, Choice: &x, Data: raw, Step: previous})
	if err != nil {
		return "", err
	}
	var p planProgress
	if json.Unmarshal(val.(json.RawMessage), &p) != nil || p.ID != id || p.Creator != s.host.Node || p.Coordinator != x.Node || p.CoordinatorPin != x.Pin {
		return "", c.ErrConflict
	}
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	if !s.grantedLocked(x.Node) {
		return "", c.ErrDenied
	}
	return id, d.update(func(st *deskState) { st.remember(p) })
}

// Once the issuer has admitted this request, replay can only return the
// existing plan. If it has already been evicted or the process restarted
// without a recoverable checkpoint, fail closed instead of running it again.
func (s *station) issueDeskPlan(in planInput) (string, error) {
	if !managedOwner(s.host.Owner) {
		return s.startPlan(in)
	}
	d := &s.desk
	d.issue.Lock()
	defer d.issue.Unlock()
	identity := in
	identity.Dialogue = "" // replay can see newer chat, still the same operation
	digest := stampDesk([]any{identity, in.binding.Creator, in.binding.Previous})
	d.mu.Lock()
	if old, ok := d.state.Issued[in.id]; ok {
		d.mu.Unlock()
		if old.Digest == digest && s.plans.get(in.id) != nil {
			return in.id, nil
		}
		return "", c.ErrConflict
	}
	err := d.update(func(st *deskState) {
		if st.Issued == nil {
			st.Issued = map[string]deskSubmission{}
		}
		now := time.Now()
		for key, r := range st.Issued {
			if r.Until != 0 && r.Until < now.UnixMilli() {
				delete(st.Issued, key)
			}
		}
		st.Issued[in.id] = deskSubmission{Digest: digest, Until: 0}
	})
	d.mu.Unlock()
	if err != nil {
		return "", err
	}
	id, err := s.startPlan(in)
	if err != nil {
		d.mu.Lock()
		_ = d.update(func(st *deskState) { delete(st.Issued, in.id) })
		d.mu.Unlock()
	}
	return id, err
}
func validDeskPlanID(id string) bool {
	if len(id) != 26 || !strings.HasPrefix(id, "S-") {
		return false
	}
	for _, r := range id[2:] {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}
func (s *station) servePlan(ctx context.Context, actor string, q deskRequest) (any, error) {
	if q.Action == "start" {
		var in planInput
		if q.Choice == nil || !validDeskPlanID(q.ID) || decodeLocal(q.Data, &in) != nil || in.Swarm {
			return nil, c.ErrInvalid
		}
		x := *q.Choice
		if x.Node != s.host.Node || x.Pin != s.fingerprint {
			return nil, c.ErrDenied
		}
		in.id = q.ID
		in.binding = planBinding{Creator: actor, Coordinator: x.Node, CoordinatorPin: x.Pin, Generation: x.Version, Issuer: x.Writer, Previous: q.Step}
		if in.Project {
			in.binding.Home, in.binding.Term = actor, 1
		}
		id, err := s.issueDeskPlan(in)
		if err != nil {
			return nil, err
		}
		v := s.plans.get(id)
		if v == nil {
			return nil, c.ErrNotFound
		}
		return compactPlan(v.snapshot()), nil
	}
	v := s.plans.get(q.ID)
	if v == nil {
		return nil, c.ErrNotFound
	}
	p := v.snapshot()
	if p.Coordinator != s.host.Node || p.CoordinatorPin != s.fingerprint {
		return nil, c.ErrDenied
	}
	switch q.Action {
	case "pausePlan":
		return true, s.setPaused(q.ID, true)
	case "stopPlan":
		return true, s.plans.stop(q.ID)
	case "resumePlan":
		return true, s.resumePlan(q.ID)
	case "editPlan":
		var e bridge.PlanEdit
		if decodeLocal(q.Data, &e) != nil {
			return nil, c.ErrInvalid
		}
		return true, s.changePlan(ctx, q.ID, actor, e, func() bool { return true })
	case "guidePlan":
		var guide struct{ Attempt, Text string }
		if decodeLocal(q.Data, &guide) != nil {
			return nil, c.ErrInvalid
		}
		return true, s.steer(ctx, q.ID, q.Step, q.Worker, guide.Attempt, guide.Text, actor, bridge.PlanEdit{}, func() bool { return true })
	case "retire":
		if actor != p.Creator || p.Project || p.Swarm || !validDeskPlanID(q.Step) {
			return nil, c.ErrDenied
		}
		return s.retirePlan(ctx, v, q.Step)
	}
	return nil, c.ErrUnsupported
}

// Explicit handoff is separate from changing the default. Do not transfer
// project grants, replay writes or turn an uncertain receipt into success.
func (s *station) retirePlan(ctx context.Context, v *voyage, next string) (planProgress, error) {
	v.editMu.Lock()
	defer v.editMu.Unlock()
	v.mu.Lock()
	if v.view.Phase == "completed" {
		v.mu.Unlock()
		return planProgress{}, c.ErrConflict
	}
	v.cancel()
	done := v.done
	v.mu.Unlock()
	select {
	case <-ctx.Done():
		return planProgress{}, ctx.Err()
	case <-done:
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.view.Phase == "completed" || len(v.recovery.Pending) > 0 {
		return planProgress{}, c.ErrConflict
	}
	if err := v.forget(); err != nil {
		return planProgress{}, err
	}
	v.view.Resumable = false
	v.recovery.Until = time.Time{}
	v.view.Phase = "cancelled"
	v.view.Answer = "已停止派发，移交至 " + next
	v.view.Updated = time.Now().UnixMilli()
	if err := v.archiveLocked(); err != nil {
		return planProgress{}, err
	}
	return v.view, nil
}

func (s *station) takeoverDesk(ctx context.Context, id string) (string, error) {
	if s.communicationOnly() {
		return "", c.ErrDisabled
	}
	d := &s.desk
	d.mu.Lock()
	if _, ok := d.state.Projects[id]; ok {
		d.mu.Unlock()
		return s.takeProject(ctx, id)
	}
	p := d.state.Remote[id]
	choice := d.state.Choice
	old := d.state.Retired[id]
	d.mu.Unlock()
	if p.ID == "" || p.Creator != s.host.Node || p.Coordinator == choice.Node || p.Swarm || p.Project || p.Phase == "completed" {
		return "", c.ErrConflict
	}
	next := "S-" + stampDesk([]string{"handoff", id})
	if old != "" && old != choice.Node {
		return "", c.ErrConflict
	}
	// Before expiry require confirmation of retirement. After the issuer's
	// hard deadline and grace period only read-only text work can restart.
	if p.Deadline == 0 || time.Now().Before(time.UnixMilli(p.Deadline).Add(time.Minute)) {
		raw, err := s.callDesk(ctx, p.Coordinator, deskRequest{Action: "retire", ID: id, Step: next})
		if err != nil {
			return "", err
		}
		if json.Unmarshal(raw.(json.RawMessage), &p) != nil || p.ID != id {
			return "", c.ErrConflict
		}
	} else if strings.HasSuffix(p.Goal, "…") {
		return "", c.ErrConflict
	}
	d.mu.Lock()
	if old = d.state.Retired[id]; old != "" && old != choice.Node {
		d.mu.Unlock()
		return "", c.ErrConflict
	}
	err := d.update(func(st *deskState) { st.Retired[id] = choice.Node })
	d.mu.Unlock()
	if err != nil {
		return "", err
	}
	goal := p.Goal
	for _, m := range p.Changes {
		goal += "\n" + m.Text
	}
	return s.assignPlan(ctx, choice, planInput{Goal: goal, Discover: true}, next, id)
}
