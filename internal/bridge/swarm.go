package bridge

import (
	"context"
	"strings"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func sameSwarmOwner(owner, peer string) bool {
	name, device, ok := strings.Cut(peer, "/")
	return ok && owner != "" && name == owner && device != "" && !strings.Contains(device, "/")
}

// A swarm grant exposes a limited capability summary to the other holders.
// Never infer consent from an ordinary plan grant.
func (h *Host) AllowSwarm(ctx context.Context, peer string, tags []string, material string, refs []string) (Share, error) {
	if !sameSwarmOwner(h.Owner, peer) || h.OpenText == nil || h.ProjectPin == nil || h.ProjectPin(peer) == "" || len(refs) > 16 {
		return Share{}, c.ErrDenied
	}
	return h.publish(ctx, peer, tags, "swarm", false, true, material, refs...)
}

type SwarmPeer struct {
	MCP      []c.ToolHint  `json:"mcp,omitempty"`
	Skills   []c.SkillHint `json:"skills,omitempty"`
	Role     string        `json:"role,omitempty"`
	Node     string        `json:"node"`
	Tags     []string      `json:"tags,omitempty"`
	Slots    int           `json:"slots"`
	CPU      int           `json:"cpu"`
	Samples  []string      `json:"samples,omitempty"`
	Material string        `json:"material,omitempty"`
}
type SwarmTurn struct {
	FindHints []string    `json:"findHints,omitempty"`
	Discover  bool        `json:"discover,omitempty"`
	Missing   []string    `json:"missing,omitempty"`
	Self      string      `json:"self"`
	Roles     []string    `json:"roles,omitempty"`
	Material  string      `json:"material,omitempty"`
	Samples   []string    `json:"samples,omitempty"`
	Kind      string      `json:"kind"`
	Peers     []SwarmPeer `json:"peers,omitempty"`
	Local     []string    `json:"local,omitempty"`
	Ticket    string      `json:"ticket,omitempty"`
}
type SwarmOffer struct {
	Task, Step, Kind string
	Requires         c.Needs
}
type swarmAcceptance struct{ token, digest string }

// An acceptance is idempotent, bound to this peer and grant, and does not
// start any work. The coordinator must commit ownership before dispatch.
func (h *Host) offerSwarm(v *live, q SwarmOffer) (string, error) {
	if h.Profile == nil || q.Task == "" || len(q.Task) > 128 || q.Step == "" || len(q.Step) > 128 || (q.Kind != "consult" && q.Kind != "worker") || q.Kind != "consult" && q.Requires.Evidence() || len(q.Requires.Devices) > 0 {
		return "", c.ErrInvalid
	}
	profile := h.Profile()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune()
	if h.live[v.ID] != v || v.Profile == nil || !v.Profile.PeerReads || v.bound != "" && v.bound != q.Task {
		return "", c.ErrDenied
	}
	if v.Automatic && v.bound == "" && h.full() {
		return "", c.ErrConflict
	}
	key := fingerprint(q)
	if accepted, ok := v.offers[q.Step]; ok {
		if accepted.digest != key {
			return "", c.ErrConflict
		}
		return accepted.token, nil
	}
	if len(v.offers) >= 16 {
		return "", c.ErrConflict
	}
	profile = h.admissionProfile(v, profile)
	if !matchAdmission(profile, q.Requires, false) {
		return "", c.ErrConflict
	}
	if v.offers == nil {
		v.offers = map[string]swarmAcceptance{}
	}
	v.bound = q.Task
	token := nonce()
	v.offers[q.Step] = swarmAcceptance{token, key}
	return token, nil
}

// Only a gather's return to the same holder continues that worker's lane.
// A delegation, handoff or new task always gets an isolated lane.
func (v *live) laneKey(step string) string {
	if v.Kind == "swarm" {
		for strings.HasSuffix(step, ".r") {
			step = strings.TrimSuffix(step, ".r")
		}
	}
	return step
}

// A delegated branch can end on the device that originally requested it.
// Resolve that receipt locally within this grant instead of relaying the body.
func (v *live) localInputs(step string, w *TextWork) bool {
	if prior, resume := strings.CutSuffix(step, ".r"); resume {
		if w.Swarm.Kind != "worker" || v.laneKey(step) == "" || v.workers[v.laneKey(step)].Start == nil {
			return false
		}
		prev := v.committed(prior)
		if prev == nil || !prev.swarmWorker {
			return false
		}
	}
	for _, id := range w.Swarm.Local {
		if id == "" || w.Reads[id].Node != "" || w.Inputs[id] != "" {
			return false
		}
		prev := v.committed(id)
		if prev == nil {
			return false
		}
		if w.Inputs == nil {
			w.Inputs = map[string]string{}
		}
		w.Inputs[id] = prev.receipt.Result.Summary
	}
	w.Swarm.Local = nil
	return true
}

func (v *live) committed(step string) *turn {
	for _, t := range v.turns {
		if t.step == step && t.receipt.Status == c.Committed && t.receipt.Result != nil {
			return t
		}
	}
	return nil
}

func (h *Host) validSwarmTurn(v *live, r c.Request, w TextWork) bool {
	if w.Swarm == nil {
		return v.Kind == "plan"
	}
	if v.Kind != "swarm" || w.Project || w.Swarm.Ticket == "" || len(w.Swarm.Peers) > 16 || len(w.Inputs) > 0 && (r.From != h.Node || v.Peer != h.Node || w.Swarm.Kind != "worker") || len(w.Swarm.Local)+len(w.Reads) > 16 || w.Swarm.Kind == "consult" && (len(w.Swarm.Local)+len(w.Reads) > 0 || len(w.Swarm.Peers) > 0) {
		return false
	}
	for _, read := range w.Reads {
		if !sameSwarmOwner(h.Owner, read.Node) {
			return false
		}
	}
	for _, peer := range w.Swarm.Peers {
		if !sameSwarmOwner(h.Owner, peer.Node) {
			return false
		}
	}
	ack := v.offers[r.StepID]
	return ack.token == w.Swarm.Ticket && ack.digest == fingerprint(SwarmOffer{r.TaskID, r.StepID, w.Swarm.Kind, w.Requires})
}
