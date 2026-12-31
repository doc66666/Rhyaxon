package bridge

import (
	"context"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"slices"
	"time"
)

// A coordinator has an executor too. Keep its execution record private and
// task-scoped. Neither the directory nor the RPC listener accepts self calls.
func localPlanID(task string) string { return "local-" + fingerprint(task) }

func (h *Host) LocalPlan(ctx context.Context, task string) (Share, error) {
	return h.localWork(ctx, task, "plan")
}
func (h *Host) LocalSwarm(ctx context.Context, task string) (Share, error) {
	return h.localWork(ctx, task, "swarm")
}
func (h *Host) localWork(ctx context.Context, task, kind string) (Share, error) {
	if task == "" || h.OpenText == nil || h.Profile == nil || h.Node == "" {
		return Share{}, c.ErrDisabled
	}
	if err := ctx.Err(); err != nil {
		return Share{}, err
	}
	r := h.Profile()
	if r.CommunicationOnly() || r.Node != h.Node || r.Subject != h.Owner || r.Fingerprint == "" {
		return Share{}, c.ErrDenied
	}
	key := localPlanID(task)
	h.mu.Lock()
	h.prune()
	if v := h.live[key]; v != nil {
		defer h.mu.Unlock()
		v.refreshWork()
		out := v.Share
		current := h.admissionProfile(v, r)
		if v.Kind != kind {
			return Share{}, c.ErrConflict
		}
		current.PeerReads = kind == "swarm"
		out.Profile = &current
		return out, nil
	}
	h.mu.Unlock()
	if r.Slots < 1 && !r.Queueable {
		return Share{}, c.ErrBusy
	}
	r.Tags = slices.Clone(r.Tags)
	if h.OwnExtensions != nil {
		for _, tag := range h.OwnExtensions() {
			if !slices.Contains(r.Tags, tag) && len(r.Tags) < 24 {
				r.Tags = append(r.Tags, tag)
			}
		}
	}
	binding := TextBinding{Open: h.OpenText}
	if h.BindText != nil {
		var err error
		binding, err = h.BindText(r.Tags)
		if err != nil {
			return Share{}, err
		}
		r.Skills = binding.Skills
		if binding.MCP != nil {
			r.MCP = binding.MCP()
		}
	}
	r.CapabilityIDs = CapabilityIDs(r)
	r.PeerReads = kind == "swarm"
	r.Expires = time.Now().Add(ownTaskWindow)
	grant := Share{ID: key, Kind: kind, Peer: h.Node, Task: task, BoundTask: task, Expires: r.Expires, Profile: &r}
	h.mu.Lock()
	defer h.mu.Unlock()
	if v := h.live[key]; v != nil {
		if v.Kind != kind {
			return Share{}, c.ErrConflict
		}
		return v.Share, nil
	}
	if h.live == nil {
		h.live = map[string]*live{}
	}
	h.live[key] = &live{Share: grant, bound: task, openText: binding.Open, mcp: binding.MCP, skillLive: binding.SkillLive}
	return grant, nil
}

func (h *Host) LocalOffer(q SwarmOffer) (string, error) {
	h.mu.Lock()
	v := h.live[localPlanID(q.Task)]
	h.mu.Unlock()
	if v == nil || v.Kind != "swarm" || v.Peer != h.Node {
		return "", c.ErrDenied
	}
	return h.offerSwarm(v, q)
}

func (h *Host) LocalEvidence(d EvidenceDelegation) (string, error) {
	h.mu.Lock()
	v := h.live[localPlanID(d.Reader.Task)]
	h.mu.Unlock()
	if v == nil || v.Kind != "swarm" || v.Peer != h.Node {
		return "", c.ErrDenied
	}
	return h.delegateEvidence(v, d)
}

func (h *Host) RunLocal(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if p != h.OwnerFor(r.TaskID) || r.To != h.Node || r.From != h.Node || r.TaskID == "" || r.GrantRef != localPlanID(r.TaskID) || r.StepID == "" || r.AttemptID == "" || r.PlanVersion == 0 || !r.ExpiresAt.After(time.Now()) {
		return c.Receipt{}, c.ErrDenied
	}
	if ctx.Err() != nil {
		return c.Receipt{}, ctx.Err()
	}
	switch r.Capability {
	case PlanCapability:
		return h.acceptTurn(ctx, p, r)
	case ResultCapability, StopCapability, CollectedCapability:
		return h.controlTurn(p, r)
	case GuideCapability:
		return h.guideTurn(p, r)
	}
	return c.Receipt{}, c.ErrUnsupported
}
func (h *Host) CloseLocalPlan(task string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	key := localPlanID(task)
	if v := h.live[key]; v != nil && v.bound == task && v.Peer == h.Node {
		h.drop(key)
	}
}
