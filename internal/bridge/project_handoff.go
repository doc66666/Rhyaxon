package bridge

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const ProjectHandoffCapability = "plan.project.handoff"

// Both grants must already have been issued by this worker. The outgoing
// grant reference is confined to the private recovery journal. A graph
// viewer or a new pairing cannot obtain the old invocation or its files.
type ProjectHandoff struct {
	Task, From, Grant string
	Pending           []string
	Digests           map[string]string
	CheckOnly         bool
}
type HandoffResult struct {
	Status  map[string]c.Status
	Codes   map[string]string
	Outputs map[string]Share
}

// Move the original grant's execution state, not a copy of it. A completion
// callback captures the same *live pointer. Acceptance, completion, lease
// renewal, file binding and transfer of authority all serialize on h.mu.
func (h *Host) handoffProject(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	var a ProjectHandoff
	if p.Subject != h.Owner || p.Audience != "own-device" || len(r.Arguments) > 16384 || json.Unmarshal(r.Arguments, &a) != nil || a.Task == "" || a.Task != r.TaskID || a.From == p.Node || a.Grant == "" || a.Grant == r.GrantRef || len(a.Pending) > 16 {
		return c.Receipt{}, c.ErrDenied
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if ctx.Err() != nil {
		return c.Receipt{}, ctx.Err()
	}
	h.prune()
	dest := h.live[r.GrantRef]
	if dest == nil || dest.Peer != p.Node || !dest.Project || dest.Kind != "plan" || dest.Profile == nil || !slices.ContainsFunc(dest.Profile.Tools, func(t string) bool { return t == "node" || t == "go" || t == "python" }) {
		return c.Receipt{}, c.ErrDenied
	}
	source := h.live[a.Grant]
	already := dest.bound == a.Task && dest.predecessor == a.Grant
	if already {
		source = dest
	} else if dest.bound != "" || source == nil || source.Peer != a.From || !source.Project || source.Kind != "plan" || source.bound != "" && source.bound != a.Task {
		return c.Receipt{}, c.ErrDenied
	}
	out := HandoffResult{Status: map[string]c.Status{}, Codes: map[string]string{}}
	// Bind each digest to its original task and step. Do not enumerate
	// unrelated files, even when the new owner has other file grants.
	verified := map[string]*live{}
	for _, t := range source.turns {
		if t.author.Subject != h.Owner || t.author.Audience != "own-device" || t.author.TaskID != a.Task {
			return c.Receipt{}, c.ErrDenied
		}
		if digest := a.Digests[t.step]; digest != "" && t.receipt.Status == c.Committed {
			if f := h.live[t.file]; f != nil && f.Project && f.Kind == "file" && f.Peer == source.Peer && f.Artifact != nil && f.Artifact.SHA256 == digest {
				verified[t.step] = f
			}
		}
	}
	if len(verified) != len(a.Digests) {
		return c.Receipt{}, c.ErrNotFound
	}
	for _, id := range a.Pending {
		if t := source.turns[id]; t != nil {
			t.checkLease()
			out.Status[id] = t.receipt.Status
			out.Codes[id] = t.receipt.Code
		} else {
			out.Status[id] = c.Status("absent")
		}
	}
	if !a.CheckOnly && !already {
		old := source.ID
		expires := minTime(dest.Expires, source.Expires)
		source.Share = dest.Share
		source.Expires = expires
		source.bound = a.Task
		source.predecessor = old
		delete(h.live, old)
		h.live[source.ID] = source
		for _, t := range source.turns {
			t.author = p
			if t.file != "" {
				if file := h.live[t.file]; file != nil {
					file.Peer = p.Node
					file.Expires = minTime(file.Expires, expires)
					t.bindFile(&file.Share)
				}
			}
			t.checkLease()
			if t.receipt.Status == c.Accepted && !t.lease.IsZero() {
				h.armLease(t, time.Now().Add(ProjectLease))
			}
		}
	}
	if !a.CheckOnly {
		// An expired sandbox can still be unwinding a cancelled command.
		// A replacement attempt must never reuse its mutable file set.
		for _, id := range a.Pending {
			if t := source.turns[id]; t != nil && t.receipt.Status == c.Cancelled && t.receipt.Code == LeaseExpired {
				key := source.laneKey(t.step)
				if w, ok := source.workers[key]; ok {
					if w.Close != nil {
						w.Close()
					}
					delete(source.workers, key)
				}
			}
		}
		out.Outputs = map[string]Share{}
		for id, f := range verified {
			out.Outputs[id] = f.Share
		}
	}
	raw, _ := json.Marshal(out)
	return c.Receipt{TaskID: r.TaskID, Operation: r.Operation(), Status: c.Committed, Result: &c.Result{Data: raw}}, nil
}
func (t *turn) bindFile(file *Share) {
	data, _ := json.Marshal(WorkResult{Revision: t.revision, Output: file})
	// An already returned receipt can still be in flight on the wire.
	result := *t.receipt.Result
	result.Data = data
	t.receipt.Result = &result
}
