package main

import (
	"cmp"
	"errors"
	"slices"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

var errRevision = errors.New("回执的需求版本与当前分工不符，已停止集成")
var errSource = errors.New("未收到可验证的工程文件")

type amendment struct {
	Author   string   `json:"author,omitempty"`
	Action   string   `json:"action,omitempty"`
	Revision uint64   `json:"revision"`
	Origin   string   `json:"origin"`
	Text     string   `json:"text"`
	Affected []string `json:"affected"`
}

func capability(v *voyage) string {
	if v.view.Project {
		return bridge.ProjectCapability
	}
	return bridge.PlanCapability
}

// A guide targets an active step. Its descendants cannot be running:
// admission waits for all predecessor receipts. The route lock serializes
// the accepted amendment with publication of this step's result.
func (v *voyage) applyChange(rev uint64, step, text string) {
	affected := map[string]bool{step: true}
	for changed := true; changed; {
		changed = false
		for _, st := range v.view.Steps {
			if !affected[st.ID] && slices.ContainsFunc(st.Depends, func(dep string) bool { return affected[dep] }) {
				affected[st.ID] = true
				changed = true
			}
		}
	}
	a := amendment{Revision: rev, Origin: step, Text: text}
	for _, st := range v.view.Steps {
		if affected[st.ID] {
			a.Affected = append(a.Affected, st.ID)
			v.view.Required[st.ID] = max(rev, v.view.Required[st.ID])
		}
	}
	v.view.Revision = max(v.view.Revision, rev)
	v.view.Changes = append(v.view.Changes, a)
	slices.SortFunc(v.view.Changes, func(a, b amendment) int { return cmp.Compare(a.Revision, b.Revision) })
	v.changes[step] = append(v.changes[step], text)
}

func (v *voyage) requirements(step string) ([]string, uint64) {
	var out []string
	for _, a := range v.view.Changes {
		if slices.Contains(a.Affected, step) {
			out = append(out, a.Text)
		}
	}
	return out, v.view.Required[step]
}

func (v *voyage) aligned() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, s := range v.view.Steps {
		if v.view.Required[s.ID] == 0 || v.view.Required[s.ID] != v.view.Applied[s.ID] {
			return false
		}
	}
	return true
}

func ancestors(steps []c.PlanStep, step string) map[string]bool {
	seen := map[string]bool{}
	var add func(string)
	add = func(id string) {
		for _, s := range steps {
			if s.ID != id {
				continue
			}
			for _, dep := range s.Depends {
				if !seen[dep] {
					seen[dep] = true
					add(dep)
				}
			}
		}
	}
	if step == "" {
		for _, s := range steps {
			seen[s.ID] = true
		}
	} else {
		add(step)
	}
	return seen
}
