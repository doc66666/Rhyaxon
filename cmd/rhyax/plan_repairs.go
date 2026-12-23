package main

import (
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// A reviewer can repair several independently authored interfaces in one
// round. New read edges are explicit, additive and restricted to this plan.
type projectRepair struct {
	Step      string   `json:"step"`
	Feedback  string   `json:"feedback"`
	Depends   []string `json:"depends,omitempty"`
	Revisions []uint64 `json:"revisions,omitempty"`
}

// Called at the review barrier, with no operations in flight. Validate the
// entire proposal before touching the published graph or revision ledger.
func (v *voyage) repairGraph(boss string, steps []c.PlanStep, repairs []projectRepair, results map[string]string) ([]c.PlanStep, error) {
	if !v.view.Project || len(repairs) == 0 || len(repairs) > len(steps) || len(v.recovery.Pending) > 0 {
		return nil, c.ErrConflict
	}
	next := slices.Clone(steps)
	seen := map[string]bool{}
	for _, r := range repairs {
		i := slices.IndexFunc(next, func(st c.PlanStep) bool { return st.ID == r.Step })
		if i < 0 || seen[r.Step] || results[r.Step] == "" || strings.TrimSpace(r.Feedback) == "" || len(r.Feedback) > 4096 || workspace.Redact(r.Feedback) != r.Feedback {
			return nil, c.ErrInvalid
		}
		seen[r.Step] = true
		for _, rev := range r.Revisions {
			if !slices.ContainsFunc(v.view.Changes, func(a amendment) bool { return a.Revision == rev }) {
				return nil, c.ErrInvalid
			}
		}
		deps := slices.Clone(next[i].Depends)
		for _, id := range r.Depends {
			if results[id] == "" {
				return nil, c.ErrInvalid
			}
			if !slices.Contains(deps, id) {
				deps = append(deps, id)
			}
		}
		next[i].Depends = deps
	}
	var peers []c.VisiblePeer
	for id, g := range v.recovery.Grants {
		if g != "" && v.recovery.Pins[id] != "" {
			peers = append(peers, c.VisiblePeer{Node: id, Online: true, Capabilities: []c.Capability{{Name: bridge.ProjectCapability, Online: true}}})
		}
	}
	plan := c.AssignmentPlan{TaskID: v.view.ID, Boss: boss, Mode: c.Plan, Version: 1, Steps: next}
	if err := bridge.ValidatePlan(plan, c.Flow{Snapshot: c.Snapshot{TaskID: plan.TaskID}}, boss, peers, time.Now()); err != nil {
		return nil, err
	}
	return next, nil
}

// Extend only the selected branches and their dependants. A guide to a
// specific step must never silently become a broadcast to unrelated peers.
func (v *voyage) queueRepairsLocked(steps []c.PlanStep, repairs []projectRepair, results map[string]string) {
	v.view.Steps = slices.Clone(steps)
	clear(v.recovery.Fixes)
	for _, r := range repairs {
		v.recovery.Fixes[r.Step] = r.Feedback
	}
	for _, st := range steps {
		deps := ancestors(steps, st.ID)
		deps[st.ID] = true
		redo := false
		for _, r := range repairs {
			if !deps[r.Step] {
				continue
			}
			redo = true
			for i, a := range v.view.Changes {
				if !slices.Contains(r.Revisions, a.Revision) || slices.Contains(a.Affected, st.ID) {
					continue
				}
				v.view.Changes[i].Affected = append(slices.Clone(a.Affected), st.ID)
				v.view.Required[st.ID] = max(v.view.Required[st.ID], a.Revision)
			}
		}
		if !redo {
			continue
		}
		delete(results, st.ID)
		delete(v.view.Applied, st.ID)
		delete(v.files, st.ID)
		delete(v.origins, st.ID)
		v.view.State[st.ID] = "queued"
	}
}
