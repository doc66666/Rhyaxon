package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Only isolated project work is safe to recompute. This signal is never
// returned for ambiguous RPC results on an otherwise responsive device.
// A terminal lease_expired receipt is also an explicit loss of ownership.
var errProjectLost = errors.New("P2P 连续查询失败，独立配对探测确认离线")
var errLeaseEnded = errors.New("执行设备确认原租约已过期")

type takeover struct {
	Step       string `json:"step"`
	From       string `json:"from"`
	To         string `json:"to"`
	Revision   uint64 `json:"revision"`
	Slots      int    `json:"slots"`
	At         int64  `json:"at"`
	Reason     string `json:"reason,omitempty"`
	Returned   int64  `json:"returned,omitempty"`
	Rebalanced bool   `json:"rebalanced,omitempty"`
}

// The worker sampled its wall clock during this authenticated round trip.
// Use the later bound so transport delay never adds time to the lease.
func projectClockLag(start, end time.Time, workerMS int64) time.Duration {
	if workerMS <= 0 || end.Before(start) || end.Sub(start) > bridge.ClockMargin/2 {
		return 0
	}
	lag := end.Sub(time.UnixMilli(workerMS))
	if lag < bridge.ClockMargin/2 || lag > bridge.ProjectLease-bridge.ClockMargin {
		return 0
	}
	return lag
}

// The issuer never renews on lookup. Even if this RPC loses its reply,
// the issuer fences through the requested deadline before any handoff.
func (s *station) renewProject(ctx context.Context, who c.Principal, r c.Request, issued time.Time, lag time.Duration) {
	r.Arguments, _ = json.Marshal(r.OperationID)
	r.MessageID, r.OperationID = rand.Text(), bridge.PlanPrefix+rand.Text()
	r.Capability, r.CapabilityVersion = bridge.LeaseCapability, 1
	r.ExpiresAt = issued.Add(bridge.ProjectLease - lag)
	call, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_, _ = s.link.Send(call, who, r)
}

type assignmentDecision struct {
	Node      string `json:"node"`
	Wait      bool   `json:"wait"`
	Reason    string `json:"reason"`
	index     int
	revision  uint64
	available map[string]int
	err       error
}

type deviceStatus struct {
	c.Resources
	reuse    *bridge.ProjectReuse
	Eligible bool `json:"eligible"`
	Occupied bool `json:"occupied"`
}

// Preserve directory order. Validation supplies a set, never an implicit
// fallback. No peer pins, grant identifiers or source bodies reach the model.
func replacementOptions(st c.PlanStep, peers []candidate, occupied, rejected map[string]bool, busy map[string]time.Time) ([]deviceStatus, map[string]candidate) {
	now := time.Now()
	valid := map[string]candidate{}
	for _, p := range eligible(peers, st, now) {
		if p.Node != st.Node && !occupied[p.Node] && !rejected[p.Node] && !now.Before(busy[p.Node]) {
			valid[p.Node] = p
		}
	}
	var devices []deviceStatus
	for _, p := range peers {
		r := p.Resources
		r.Fingerprint, r.Expires = "", time.Time{}
		_, ok := valid[p.Node]
		devices = append(devices, deviceStatus{Resources: r, reuse: p.reuse, Eligible: ok, Occupied: occupied[p.Node]})
	}
	return devices, valid
}

func availableSlots(devices []deviceStatus) map[string]int {
	out := make(map[string]int)
	for _, peer := range devices {
		if peer.Eligible {
			out[peer.Node] = peer.Slots
		}
	}
	return out
}

func (v *voyage) reassign(ctx context.Context, i int, st c.PlanStep, devices []deviceStatus, cause string) assignmentDecision {
	p := v.snapshot()
	d := assignmentDecision{index: i, revision: p.Required[st.ID], available: availableSlots(devices)}
	data := map[string]any{
		"event": "execution_unavailable", "cause": cause, "affected": st,
		"goal": p.Goal, "steps": p.Steps, "state": p.State,
		"changes": p.Changes, "revision": d.revision, "currentDevices": devices,
	}
	if d.available[st.Node] > 0 {
		data["event"] = "load_changed"
	}
	if p.Project {
		list, total := v.projectDevices(devices, st.ID)
		data["currentDevices"] = list
		data["upstreamBytes"] = total
		data["remainingPath"] = bottomLevels(p.Steps, v.recovery.Effort, p.Partial)
		// Preserve the graph on a cold restore without repeating every
		// unrelated work instruction on each load update.
		edges := map[string][]string{}
		owners := map[string]string{}
		for _, step := range p.Steps {
			if p.State[step.ID] != "completed" {
				edges[step.ID] = step.Depends
				owners[step.ID] = step.Node
			}
		}
		delete(data, "steps")
		data["dependencies"], data["owners"] = edges, owners
	} else {
		// The same leader lane already has the plan. Only send a compact
		// update for peers with the capability in question.
		var relevant []deviceStatus
		for _, x := range devices {
			if !x.Eligible && x.Node != st.Node {
				continue
			}
			x.Tools = nil
			x.Resources = planningResources(x.Resources)
			relevant = append(relevant, x)
		}
		data = map[string]any{"event": data["event"], "cause": cause, "affected": st, "revision": d.revision, "currentDevices": relevant, "eligibleCount": len(d.available)}
	}
	d.err = v.think(ctx, "reschedule", data, &d)
	if !d.Wait && d.err == nil && d.available[d.Node] == 0 {
		d.err = c.ErrConflict
	}
	d.Reason = clipReport(strings.Join(strings.Fields(d.Reason), " "))
	if workspace.Redact(d.Reason) != d.Reason {
		d.Reason = ""
	}
	return d
}

// Retired operations never become writable again. Observe the original
// receipt on reconnect for reconciliation only, without renewing or
// importing a late result. The watcher ends with the plan run.
func (s *station) observeReturn(ctx context.Context, v *voyage, old c.Request) {
	tick := time.NewTimer(350 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			tick.Reset(1500 * time.Millisecond)
		}
		if s.planPin(old.To) != v.recovery.Pins[old.To] {
			return
		}
		call, cancel := context.WithTimeout(ctx, time.Second)
		r, err := s.queryPlan(call, s.host.OwnerFor(old.TaskID), old.Operation())
		cancel()
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, c.ErrNotFound) || err == nil && r.Operation == old.Operation() && r.TaskID == old.TaskID && (r.Status == c.Cancelled || r.Status == c.Committed || r.Status == c.Expired) {
			v.mu.Lock()
			for i := range v.view.Takeovers {
				m := &v.view.Takeovers[i]
				if m.Step == old.StepID && m.From == old.To && m.Returned == 0 {
					m.Returned = time.Now().UnixMilli()
					v.view.Events = append(v.view.Events, old.StepID+" "+v.nodeLabelLocked(old.To)+" 已重连，旧执行权已失效，保留当前分工")
					v.view.Updated = m.Returned
				}
			}
			v.mu.Unlock()
			return
		}
	}
}

func (s *station) offlineProjectPeer(ctx context.Context, v *voyage, req c.Request) bool {
	return v.view.Project && req.Capability == bridge.ProjectCapability && s.confirmOffline(ctx, v, req.To)
}

// Directory uses a fresh authenticated connection, independent of the
// pooled receipt path. A directory error or a missing identity proves nothing.
func (s *station) confirmOffline(ctx context.Context, v *voyage, node string) bool {
	if ctx.Err() != nil || v.recovery.Pins[node] == "" || s.planPin(node) != v.recovery.Pins[node] {
		return false
	}
	if node == s.host.Node {
		return false
	}
	if probe, ok := s.link.(interface {
		probeOffline(context.Context, string, string) bool
	}); ok {
		return probe.probeOffline(ctx, node, v.recovery.Pins[node])
	}
	list, err := s.link.Directory(ctx)
	if err != nil || ctx.Err() != nil {
		return false
	}
	for _, p := range list {
		if p.Node == node {
			return !p.Online && p.Route == "offline"
		}
	}
	return false
}

// Only the current ticket may publish, even for two attempts of the same
// requirement revision. The checkpoint contains the retired peer list in
// the projected history; no model messages, credentials or old output.
func (v *voyage) ownsAttemptLocked(req c.Request) bool {
	t, ok := v.recovery.Pending[req.StepID]
	return ok && req.AttemptID != "" && t.AttemptID == req.AttemptID && t.OperationID == req.OperationID && t.To == req.To && t.TaskID == req.TaskID
}

func (v *voyage) candidatePins(waiting map[string]c.Request) map[string]string {
	v.mu.Lock()
	defer v.mu.Unlock()
	pins := maps.Clone(v.recovery.Pins)
	if !v.view.Project {
		return pins
	}
	for _, old := range v.view.Takeovers {
		// A completed handoff has no remaining attempt to compete with.
		// For later work re-check the original pin, grant and live capacity
		// instead of permanently retiring this device for the whole plan.
		if !old.Rebalanced && v.view.State[old.Step] != "completed" {
			delete(pins, old.From)
		}
	}
	for _, req := range waiting {
		// A pre-admission load review has no lost ticket.
		if req.Capability != bridge.PlanCapability {
			delete(pins, req.To)
		}
	}
	return pins
}

// The planning roster contains only idle peers at planning time. It cannot
// be used as an authorization list when reviewing later assignments.
func (v *voyage) reviewAssignments(data map[string]any) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.view.Takeovers) == 0 {
		return
	}
	type handoff struct {
		takeover
		Delivered uint64 `json:"deliveredRevision,omitempty"`
	}
	var moves []handoff
	for _, change := range v.view.Takeovers {
		m := handoff{takeover: change}
		for _, st := range v.view.Steps {
			if st.ID == change.Step && st.Node == change.To && v.view.State[st.ID] == "completed" && v.view.Applied[st.ID] == v.view.Required[st.ID] {
				m.Delivered = v.view.Applied[st.ID]
			}
		}
		moves = append(moves, m)
	}
	data["runtimeTakeovers"] = moves
}

// Revoke the old attempt's access to the coordinator copy and ask direct
// producers to release only that attempt. Unreachable peers retain their
// bounded leases until expiry; they cannot publish into the new attempt.
func (s *station) releaseAttempt(ctx context.Context, v *voyage, old c.Request) {
	reader := bridge.ProjectReader{Task: old.TaskID, Attempt: old.AttemptID, Peer: old.To}
	s.host.ReleaseProject(reader)
	v.mu.Lock()
	deps := ancestors(v.view.Steps, old.StepID)
	sources := map[string]bridge.Share{}
	for _, st := range v.view.Steps {
		if src := v.origins[st.ID]; deps[st.ID] && src.ID != "" && st.Node != old.To {
			sources[st.Node] = src
		}
	}
	v.mu.Unlock()
	for peer, src := range sources {
		if s.planPin(peer) != v.recovery.Pins[peer] {
			continue
		}
		call, cancel := context.WithTimeout(ctx, time.Second)
		_ = s.host.Call(call, s.link, peer, src, "project.release", reader, nil)
		cancel()
	}
}
