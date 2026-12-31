package main

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type recordedEdit struct {
	Actor string
	Edit  bridge.PlanEdit
}

func (b *planBook) get(id string) *voyage {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, v := range b.items {
		if v.view.ID == id {
			return v
		}
	}
	return nil
}

// Project a topology and concise handoffs, never tools, source bundles,
// grant references, integration logs, private work paths or local actions.
func (s *station) planGraph(id string) (json.RawMessage, error) {
	v := s.plans.get(id)
	if v == nil {
		return nil, c.ErrNotFound
	}
	p := v.snapshot()
	p.planBinding = planBinding{}
	p.Folder, p.Answer, p.Resumable = "", "", false
	p.Assignments = nil
	p.Checks, p.Events = nil, nil
	p.Deliveries, p.Detail = nil, ""
	p.Steps = slices.Clone(p.Steps)
	for i := range p.Steps {
		p.Steps[i].Requires = nil
		p.Steps[i].Check = clipReport(workspace.Redact(p.Steps[i].Check))
	}
	for id, summary := range p.Partial {
		p.Partial[id] = clipReport(workspace.Redact(summary))
	}
	return json.Marshal(p)
}

func (v *voyage) attribute(rev uint64, author, action string) {
	for i := range v.view.Changes {
		if v.view.Changes[i].Revision == rev {
			v.view.Changes[i].Author = author
			v.view.Changes[i].Action = action
		}
	}
}

func (v *voyage) rememberEdit(actor string, e bridge.PlanEdit) {
	if e.ID == "" {
		return
	}
	if v.recovery.Seen == nil {
		v.recovery.Seen = map[string]bridge.PlanEdit{}
	}
	v.recovery.Seen[actor+"\x00"+e.ID] = e
}

// Validate at the coordinator. The remote sender cannot select an executor,
// supply a plan, extend a grant or address a different project.
func (s *station) changePlan(ctx context.Context, id, actor string, e bridge.PlanEdit, authorized func() bool) error {
	e.Text = strings.TrimSpace(e.Text)
	if e.ID == "" || len(e.ID) > 128 || (e.Step == "") != (e.Kind == "delivery") || len(e.Step) > 128 || e.Text == "" || workspace.Redact(e.Text) != e.Text || e.Revision == 0 {
		return c.ErrInvalid
	}
	v := s.plans.get(id)
	if v == nil {
		return c.ErrNotFound
	}
	v.editMu.Lock()
	defer v.editMu.Unlock()
	if err := s.checkProjectOwner(ctx, v.snapshot()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	b := &s.plans
	b.mu.Lock()
	v.mu.Lock()
	unlock := func() { v.mu.Unlock(); b.mu.Unlock() }
	if v.archived || v.view.Parent != "" || !slices.Contains(b.items, v) || !authorized() {
		unlock()
		return c.ErrDenied
	}
	if old, ok := v.recovery.Seen[actor+"\x00"+e.ID]; ok {
		unlock()
		if old != e {
			return c.ErrConflict
		}
		return nil
	}
	if v.view.Revision != e.Revision || v.recovery.Edit != nil || !v.recovery.active(time.Now()) {
		unlock()
		return c.ErrConflict
	}
	if v.view.Swarm && e.Kind != "guide" {
		unlock()
		return c.ErrUnsupported
	}
	if e.Kind == "guide" {
		route := v.active[e.Step]
		unlock()
		if route == nil || e.Attempt == "" {
			return c.ErrConflict
		}
		return s.steer(ctx, id, e.Step, route.request.To, e.Attempt, e.Text, actor, e, authorized)
	}
	defer unlock()
	amend := v.view.canAmendBlock() && len(v.recovery.Pending) == 0 && e.Kind == "redo" && v.view.State[e.Step] == "failed"
	completed := v.view.Phase == "completed" || amend
	if !completed && v.view.Phase != "running" {
		return c.ErrConflict
	}
	// An explicit note to the coordinator can change the final answer without
	// cancelling a read, altering step revisions or sending it to every peer.
	if e.Kind == "delivery" {
		if completed || v.view.Project || e.Attempt != "" || len(v.active) == 0 {
			return c.ErrConflict
		}
		old, next := v.view, v.next
		v.next++
		v.view.Revision = v.next
		v.view.Changes = append(v.view.Changes, amendment{Revision: v.next, Text: e.Text, Author: actor, Action: e.Kind})
		v.markLocked("", "", "running", "司南已收到交付补充")
		v.rememberEdit(actor, e)
		if err := v.saveLocked(); err != nil {
			v.view, v.next = old, next
			delete(v.recovery.Seen, actor+"\x00"+e.ID)
			return err
		}
		return nil
	}
	if e.Attempt != "" || (e.Kind != "redo" && e.Kind != "continue") || (e.Kind == "continue" && !completed && v.view.Project) {
		return c.ErrInvalid
	}
	state := v.view.State[e.Step]
	if !amend && state != "completed" && state != "queued" && !(e.Kind == "continue" && (state == "running" || state == "recovering")) {
		return c.ErrConflict
	}
	if completed {
		if s.fingerprint != v.recovery.Local || v.view.Project && s.engine.PlanRoot() != v.root {
			return c.ErrDenied
		}
		for peer := range v.recovery.Grants {
			if s.planPin(peer) != v.recovery.Pins[peer] {
				return c.ErrDenied
			}
		}
	}
	old := v.view
	v.recovery.Edit = &recordedEdit{Actor: actor, Edit: e}
	v.rememberEdit(actor, e)
	v.view.PendingStep = e.Step
	v.view.Updated = time.Now().UnixMilli()
	if completed {
		v.view.Phase = "running"
		v.view.Resumable = false
		v.view.Answer = ""
		v.view.Folder = ""
	}
	if err := v.saveLocked(); err != nil {
		v.view = old
		v.recovery.Edit = nil
		delete(v.recovery.Seen, actor+"\x00"+e.ID)
		return err
	}
	if completed {
		s.launch(v)
	}
	return nil
}

// Appending work does not invalidate already admitted operations. Let
// the original graph settle before designing its extension. Caller holds mu.
func (v *voyage) holdForEdit() bool {
	return v.recovery.Edit != nil && v.recovery.Edit.Edit.Kind != "continue"
}

// Only apply a rollback between dispatches. Every accepted sibling must have
// settled first. An uncertain operation keeps both the edit and its ticket.
func (s *station) applyEdit(ctx context.Context, v *voyage, change *recordedEdit, results map[string]string) error {
	e := change.Edit
	var extra []c.PlanStep
	if e.Kind == "continue" {
		pins := v.recovery.Pins
		if v.recovery.Discover {
			pins = s.projectShortlist(v, v.candidatePins(nil), []c.PlanStep{{Check: e.Text}}, true)
		}
		peers := slices.DeleteFunc(s.availableFor(ctx, v.view.ID, pins, v.view.Project), func(p candidate) bool {
			return p.project != v.view.Project || v.recovery.Grants[p.Node] != p.grant
		})
		if len(peers) == 0 {
			return errAwaitPeer
		}
		var err error
		extra, err = s.design(ctx, v, peers, change, false)
		if err != nil {
			return err
		}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.recovery.Pending) != 0 {
		return errUncertain
	}
	v.next++
	rev := v.next
	clear(v.recovery.Fixes)
	if len(extra) == 0 {
		v.applyChange(rev, e.Step, e.Text)
		for _, id := range v.view.Changes[len(v.view.Changes)-1].Affected {
			delete(results, id)
			delete(v.files, id)
			delete(v.view.Deliveries, id)
			delete(v.view.Applied, id)
			v.view.State[id] = "queued"
		}
		v.view.Events = append(v.view.Events, e.Step+" 已更新，重新执行受影响的分工")
	} else {
		v.view.Steps = append(v.view.Steps, extra...)
		a := amendment{Revision: rev, Text: e.Text, Origin: e.Step}
		for _, st := range extra {
			a.Affected = append(a.Affected, st.ID)
			v.view.State[st.ID] = "queued"
			v.view.Required[st.ID] = rev
			// New descendants also inherit corrections to their upstream inputs.
			upstream := ancestors(v.view.Steps, st.ID)
			for i, old := range v.view.Changes {
				if slices.ContainsFunc(old.Affected, func(id string) bool { return upstream[id] }) {
					v.view.Changes[i].Affected = append(slices.Clone(old.Affected), st.ID)
				}
			}
		}
		v.view.Revision = rev
		v.view.Changes = append(v.view.Changes, a)
		v.view.Events = append(v.view.Events, e.Step+" 继续分工："+strings.Join(a.Affected, "、"))
	}
	v.attribute(rev, change.Actor, e.Kind)
	v.view.Partial = maps.Clone(results)
	v.view.Round = 1
	v.view.PendingStep = ""
	v.recovery.Edit = nil
	return v.saveLocked()
}
