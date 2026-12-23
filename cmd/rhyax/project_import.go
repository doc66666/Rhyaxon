package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

type projectOwner struct {
	Node string
	Term uint64
}

func (s *station) checkProjectOwner(ctx context.Context, p planProgress) error {
	if !p.Project || p.Home == "" {
		return nil
	}
	value, err := s.callDesk(ctx, p.Home, deskRequest{Action: "project.owner", ID: p.ID})
	if err != nil {
		return errProjectFence
	}
	owner, ok := value.(projectOwner)
	if !ok {
		raw, ok := value.(json.RawMessage)
		if !ok || json.Unmarshal(raw, &owner) != nil {
			return errProjectFence
		}
	}
	if owner.Node != s.host.Node || owner.Term != p.Term {
		return errProjectFence
	}
	return nil
}

func (s *station) importProject(ctx context.Context, j projectJournal, check bool) (any, error) {
	d := &s.desk
	d.issue.Lock()
	defer d.issue.Unlock()
	p, r := j.Record.View, j.Record.Resume
	if !p.Project || p.Term == 0 || p.Coordinator == s.host.Node || p.CoordinatorPin != r.Local || !time.Now().Before(r.Until) || p.Revision <= j.Published || len(p.Steps) == 0 || len(p.Steps) > planStepLimit || len(j.Digests) != len(p.Partial) || r.Until.UnixMilli() != p.Deadline || s.engine == nil || s.engine.PlanRoot() == "" {
		return nil, c.ErrDenied
	}
	if old := s.plans.get(p.ID); old != nil {
		if old.snapshot().Term == j.Term {
			return true, nil
		}
		return nil, c.ErrConflict
	}
	if check {
		if err := probeProject(ctx); err != nil {
			return nil, err
		}
	}
	p.Former, p.Term = p.Coordinator, j.Term
	p.Coordinator, p.CoordinatorPin, p.Generation, p.Issuer = j.Owner.Node, j.Owner.Pin, j.Owner.Version, j.Owner.Writer
	if !check {
		if err := s.checkProjectOwner(ctx, p); err != nil {
			return nil, err
		}
	}
	r.Local = s.fingerprint
	if p.Partial == nil {
		p.Partial = map[string]string{}
	}
	if r.Pending == nil || p.State == nil || r.Grants == nil {
		return nil, c.ErrInvalid
	}
	v := &voyage{station: s, view: p, recovery: r, root: s.engine.PlanRoot(), files: map[string]rhyax.ProjectFiles{}, origins: map[string]bridge.Share{}, active: map[string]*guideRoute{}, changes: map[string][]string{}, next: p.Revision, path: s.plans.checkpointPath(p.ID)}
	for _, a := range p.Changes {
		v.changes[a.Origin] = append(v.changes[a.Origin], a.Text)
	}
	// Reauthorize only assigned workers. A spare device going offline must
	// not block the takeover. Prioritize the workers with unexpired leases.
	var nodes []string
	for _, t := range r.Pending {
		if !slices.Contains(nodes, t.To) {
			nodes = append(nodes, t.To)
		}
	}
	for _, st := range p.Steps {
		if !slices.Contains(nodes, st.Node) {
			nodes = append(nodes, st.Node)
		}
	}
	pins := map[string]string{}
	for _, id := range nodes {
		if r.Pins[id] == "" || r.Grants[id] == "" || s.link.Pin(id) != r.Pins[id] {
			return nil, c.ErrDenied
		}
		pins[id] = r.Pins[id]
	}
	candidates := s.available(ctx, p.ID, pins)
	v.recovery.Pins = pins
	v.recovery.Grants = map[string]string{}
	for _, id := range nodes {
		i := slices.IndexFunc(candidates, func(a candidate) bool { return a.Node == id && a.project && slices.Contains(a.Tools, "node") })
		if i < 0 {
			return nil, fmt.Errorf("%s 尚未向新司南开放工程授权：%w", id, c.ErrDenied)
		}
		v.recovery.Grants[id] = candidates[i].grant
	}
	for _, node := range nodes {
		claim := bridge.ProjectHandoff{Task: p.ID, From: p.Former, Grant: r.Grants[node], CheckOnly: check}
		claim.Digests = map[string]string{}
		for _, st := range p.Steps {
			if st.Node == node && p.Partial[st.ID] != "" {
				claim.Digests[st.ID] = j.Digests[st.ID]
			}
		}
		for _, t := range r.Pending {
			if t.To == node {
				claim.Pending = append(claim.Pending, t.OperationID)
			}
		}
		g := bridge.Share{Task: p.ID, ID: v.recovery.Grants[node]}
		var result bridge.HandoffResult
		if err := s.host.Call(ctx, s.link, node, g, bridge.ProjectHandoffCapability, claim, &result); err != nil {
			return nil, fmt.Errorf("迁移工程授权 %s：%w", node, err)
		}
		if check {
			continue
		}
		for id, g := range result.Outputs {
			v.origins[id] = g
		}
		for id, t := range r.Pending {
			if t.To != node {
				continue
			}
			switch status := result.Status[t.OperationID]; {
			case status == "":
				return nil, c.ErrConflict
			case status == "absent" || status == c.Cancelled && result.Codes[t.OperationID] == bridge.LeaseExpired:
				// The old grant has already been invalidated under the same worker
				// mutex. No late send can race a fresh attempt.
				delete(r.Pending, id)
			default:
				t.From, t.GrantRef = s.host.Node, g.ID
				r.Pending[id] = t
			}
		}
	}
	if check {
		return true, nil
	}
	for _, st := range p.Steps {
		if p.Partial[st.ID] == "" {
			p.State[st.ID] = "queued"
			continue
		}
		digest := j.Digests[st.ID]
		g := v.origins[st.ID]
		if g.Peer != s.host.Node || g.Artifact == nil || g.Artifact.SHA256 != digest {
			return nil, fmt.Errorf("找不到已确认的工程文件 %s：%w", st.ID, errSource)
		}
		files, err := s.receiveSource(ctx, st.Node, &g)
		if err != nil {
			return nil, err
		}
		body, err := json.Marshal(files)
		if err != nil || projectDigest(string(body)) != digest {
			return nil, errSource
		}
		v.files[st.ID], v.origins[st.ID] = files, g
		p.State[st.ID] = "completed"
	}
	v.view.Phase, v.view.Resumable, v.view.Answer = "running", false, ""
	v.view.Events = []string{fmt.Sprintf("司南已接管，保留 %d 项交付，核对 %d 项原回执", len(v.files), len(r.Pending))}
	if !v.validRecord(s.host.Node) {
		return nil, c.ErrInvalid
	}
	if err := v.saveLocalLocked(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	err := d.update(func(st *deskState) {
		delete(st.Remote, p.ID)
		if st.Issued == nil {
			st.Issued = map[string]deskSubmission{}
		}
		st.Issued[p.ID] = deskSubmission{Until: time.Now().Add(24 * time.Hour).UnixMilli()}
	})
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	b := &s.plans
	b.mu.Lock()
	defer b.mu.Unlock()
	b.items = append(b.items, v)
	s.launch(v)
	return true, nil
}
