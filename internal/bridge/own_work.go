package bridge

import (
	"context"
	"slices"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const ownTaskWindow = 15 * time.Minute

type workKey struct {
	peer, kind string
	project    bool
}

func (h *Host) ResumeOwnWork() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stoppedWork = nil
}

// EnsureOwnWork uses the authenticated pairing epoch, never a caller-supplied
// label. Each accepted task keeps its own execution record and pinned profile.
func (h *Host) EnsureOwnWork(ctx context.Context, p c.Principal, project bool) {
	if p.Subject != h.Owner || p.Audience != "own-device" || !sameSwarmOwner(h.Owner, p.Node) || h.Node == p.Node || h.OwnEpoch == nil || h.Profile == nil || h.OpenText == nil {
		return
	}
	epoch := h.OwnEpoch(p)
	if epoch == "" {
		return
	}
	r := h.Profile()
	if r.ProfileVersion == 0 {
		return
	}
	needText, needProject, needSwarm := true, project && h.Inbox != nil, r.PeerReads && h.ProjectPin != nil && h.ProjectPin(p.Node) != ""
	h.mu.Lock()
	h.prune()
	needText = needText && !h.stoppedWork[workKey{p.Node, "plan", false}]
	needProject = needProject && !h.stoppedWork[workKey{p.Node, "plan", true}]
	needSwarm = needSwarm && !h.stoppedWork[workKey{p.Node, "swarm", false}]
	for k, v := range h.live {
		if v.Peer != p.Node {
			continue
		}
		if v.Automatic && v.ownEpoch != epoch {
			h.drop(k)
			continue
		}
		if v.bound != "" {
			continue
		}
		if v.Automatic && (v.Profile.ProfileVersion != r.ProfileVersion || v.Project && !project) {
			h.drop(k)
			continue
		}
		// A refresh from this same authenticated owner must still leave time
		// to plan. Keep the existing ID, so a concurrent planner can use it.
		if v.Automatic && time.Until(v.Expires) < ownTaskWindow/2 {
			v.Expires = time.Now().Add(ownTaskWindow)
			v.Profile.Expires = v.Expires
		}
		switch {
		case v.Kind == "swarm":
			needSwarm = false
		case v.Kind == "plan" && v.Project:
			needProject = false
		case v.Kind == "plan":
			needText = false
		}
	}
	h.mu.Unlock()
	if r.Slots <= 0 && !r.Queueable || (!needText && !needProject && !needSwarm) {
		return
	}
	tags := slices.DeleteFunc(slices.Clone(r.Tags), func(tag string) bool {
		tag = strings.ToLower(tag)
		return strings.HasPrefix(tag, "skill.") || strings.HasPrefix(tag, "mcp.")
	})
	// Publish only local resources configured for delegation. A project
	// gets sandboxed development tools, never a workstation path or API key.
	var refs []string
	for _, d := range r.Devices {
		if !d.ViewOnly && d.Online && !d.Busy && d.Ref != "" && len(refs) < 16 {
			refs = append(refs, d.Ref)
		}
	}
	workTags := slices.Clone(tags)
	if h.OwnExtensions != nil {
		for _, v := range h.OwnExtensions() {
			if len(workTags) < 24 {
				workTags = append(workTags, v)
			}
		}
	}
	if needText {
		_, _ = h.publishFor(ctx, p.Node, workTags, "plan", false, true, r.Material, epoch, refs...)
	}
	if needProject {
		_, _ = h.publishFor(ctx, p.Node, tags, "plan", true, false, "", epoch)
	}
	if needSwarm {
		_, _ = h.publishFor(ctx, p.Node, workTags, "swarm", false, true, r.Material, epoch, refs...)
	}
}

// Stopping admission leaves tasks that were already accepted intact.
func (h *Host) StopOwnWork() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, v := range h.live {
		if v.Automatic && v.bound == "" {
			h.drop(k)
		}
	}
}

// An idle offer has no worker or task state. It must not consume one of the
// 64 live transfer/work entries just because another device synced its directory.
func (h *Host) full() bool {
	if len(h.live) < 64 {
		return false
	}
	n := 0
	for _, v := range h.live {
		if v.Peer != h.Node && (!v.Automatic || v.bound != "") {
			n++
		}
	}
	return n >= 64
}
