package main

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type projectAgreement struct {
	Steps []string `json:"steps"`
	Text  string   `json:"text"`
}

// Send an identical short interface note to its actual participants, without
// serializing work on a documentation step or exposing sibling instructions.
func attachAgreements(steps []c.PlanStep, notes []projectAgreement) bool {
	index := map[string]int{}
	for i, st := range steps {
		index[st.ID] = i
	}
	for _, n := range notes {
		if len(n.Steps) < 2 || len(n.Steps) > len(steps) || strings.TrimSpace(n.Text) == "" || workspace.Redact(n.Text) != n.Text {
			return false
		}
		used := map[string]bool{}
		for _, id := range n.Steps {
			i, ok := index[id]
			if !ok || used[id] || strings.TrimSpace(steps[i].Check) == "" {
				return false
			}
			used[id] = true
			steps[i].Check += "\n共同约定：" + n.Text
		}
	}
	return true
}

// Relative effort is optional, local to the plan and never an admission rule.
// A malformed estimate must not force a second paid planning turn.
func (v *voyage) rememberEffort(steps []c.PlanStep, raw json.RawMessage) {
	var estimates map[string]json.RawMessage
	_ = json.Unmarshal(raw, &estimates)
	if v.recovery.Effort == nil {
		v.recovery.Effort = map[string]int{}
	}
	for _, st := range steps {
		var n int
		if json.Unmarshal(estimates[st.ID], &n) == nil && n >= 1 && n <= 9 {
			v.recovery.Effort[st.ID] = n
		}
	}
}

// Bottom levels on the validated DAG. Count a join once along the longest
// remaining branch, regardless of the order in which steps were declared.
func bottomLevels(steps []c.PlanStep, effort map[string]int, done map[string]string) map[string]int {
	children := make(map[string][]string)
	for _, st := range steps {
		for _, dep := range st.Depends {
			children[dep] = append(children[dep], st.ID)
		}
	}
	levels := make(map[string]int, len(steps))
	var visit func(string) int
	visit = func(id string) int {
		if done[id] != "" {
			return 0
		}
		if n, ok := levels[id]; ok {
			return n
		}
		levels[id] = 0
		tail := 0
		for _, child := range children[id] {
			tail = max(tail, visit(child))
		}
		levels[id] = min(9, max(1, effort[id])) + tail
		return levels[id]
	}
	for _, st := range steps {
		visit(st.ID)
	}
	return levels
}

func prioritize(ready []int, steps []c.PlanStep, levels map[string]int) {
	slices.SortStableFunc(ready, func(a, b int) int {
		return levels[steps[b].ID] - levels[steps[a].ID]
	})
}

// This is the only representation of project reuse sent to a planner.
// Same node does not imply same model conversation. File hints are matched
// against current ancestors only and are never proof of authorization.
type projectDevice struct {
	DisplayName   string   `json:"displayName,omitempty"`
	Role          string   `json:"role,omitempty"`
	Description   string   `json:"description,omitempty"`
	Node          string   `json:"node"`
	Subject       string   `json:"subject,omitempty"`
	OS            string   `json:"os"`
	Arch          string   `json:"arch"`
	CPU           int      `json:"cpu"`
	Slots         int      `json:"slots"`
	Tools         []string `json:"tools"`
	Tags          []string `json:"tags"`
	CapabilityIDs []string `json:"capabilityIds,omitempty"`
	Eligible      bool     `json:"eligible,omitempty"`
	Occupied      bool     `json:"occupied,omitempty"`
	Warm          []string `json:"warmSteps,omitempty"`
	Local         int      `json:"localBytes,omitempty"`
}

func (v *voyage) projectDevices(roster []deviceStatus, step string) ([]projectDevice, int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	deps := ancestors(v.view.Steps, step)
	files := map[string]int{}
	total := 0
	for _, st := range v.view.Steps {
		if !deps[st.ID] || v.view.State[st.ID] != "completed" || v.view.Applied[st.ID] != v.view.Required[st.ID] {
			continue
		}
		for path, text := range v.files[st.ID] {
			key := bridge.ProjectCacheKey(path, text)
			if _, seen := files[key]; !seen {
				files[key] = len(text)
				total += len(text)
			}
		}
	}
	out := make([]projectDevice, 0, len(roster))
	for _, d := range roster {
		p := projectDevice{DisplayName: d.DisplayName, Role: d.Role, Description: d.Description, Node: d.Node, Subject: d.Subject, OS: d.OS, Arch: d.Arch, CPU: d.CPU, Slots: d.Slots, Tools: d.Tools, Tags: planningTags(d.Tags), Eligible: d.Eligible, Occupied: d.Occupied}
		if len(d.MCP) > 0 {
			p.CapabilityIDs = bridge.CapabilityIDs(d.Resources)
		}
		if r := d.reuse; r != nil && len(r.Files) <= 96 && len(r.Steps) <= planStepLimit {
			for _, st := range v.view.Steps {
				if (step == "" || step == st.ID) && slices.Contains(r.Steps, st.ID) {
					p.Warm = append(p.Warm, st.ID)
				}
			}
			for key, size := range files {
				if slices.Contains(r.Files, key) {
					p.Local += size
				}
			}
		}
		out = append(out, p)
	}
	return out, total
}
