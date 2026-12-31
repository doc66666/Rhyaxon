package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// The desk channel never grants access to a caller-supplied filesystem path.
// Bind the download to an immutable step revision and a verified own device.
func (s *station) planOutput(ctx context.Context, actor string, q deskRequest) (any, error) {
	v := s.plans.get(q.ID)
	if v == nil {
		return nil, c.ErrNotFound
	}
	p := v.snapshot()
	if p.Coordinator != s.host.Node {
		return nil, c.ErrDenied
	}
	if q.Action == "plan.detail" {
		if q.Worker != stampDesk(p) {
			return nil, c.ErrConflict
		}
		raw, err := json.Marshal(p)
		if err != nil {
			return nil, err
		}
		return s.host.ShareBranch(ctx, actor, raw)
	}
	d, ok := p.Deliveries[q.Step]
	if !ok || p.missingSource(q.Step) || actor != p.Creator || p.Phase != "completed" || d.Digest == "" || q.Worker != d.Digest || p.Applied[q.Step] != p.Required[q.Step] {
		return nil, c.ErrDenied
	}
	raw, err := s.engine.ReadStepFiles(d.Folder, d.Files, d.Digest)
	if err != nil {
		return nil, err
	}
	return s.host.ShareBranch(ctx, actor, raw)
}

func (s *station) fetchPlanOutput(ctx context.Context, peer string, q deskRequest) ([]byte, error) {
	v, err := s.callDesk(ctx, peer, q)
	if err != nil {
		return nil, err
	}
	b, ok := v.(json.RawMessage)
	var ticket bridge.Share
	if !ok || json.Unmarshal(b, &ticket) != nil {
		return nil, c.ErrInvalid
	}
	return s.readStepBundle(ctx, peer, &ticket)
}

// Never publish an inaccessible producer path or a transport placeholder.
// Keep the stored remote snapshot unchanged until every file is verified.
func presentedPlan(p planProgress, node string) planProgress {
	if p.Phase == "completed" && receivesFiles(p, node) && (p.Detail != "" || pendingFiles(p, node)) {
		p.Phase = "receiving"
		p.Answer = ""
		p.Editable = false
		return p
	}
	missing := false
	for step, d := range p.Deliveries {
		if p.missingSource(step) {
			missing = true
			if d.Folder != "" && p.Coordinator == node {
				p.Answer = strings.ReplaceAll(p.Answer, d.Folder, "原交付目录")
			}
			p.Answer = strings.ReplaceAll(p.Answer, deliveryRef(d.Digest), "原交付目录")
			continue
		}
		if d.Digest != "" && d.Folder == "" {
			p.Answer = strings.ReplaceAll(p.Answer, deliveryRef(d.Digest), "交付目录")
		}
	}
	if missing && !strings.HasSuffix(p.Answer, "部分源文件已移除，已停止接收这些文件。已有副本保留。") {
		p.Answer += "\n\n部分源文件已移除，已停止接收这些文件。已有副本保留。"
	}
	return p
}

func receivesFiles(p planProgress, node string) bool {
	owner, _, _ := strings.Cut(node, "/")
	return p.Creator == node || (p.Parent == "" && validDeskPlanID(p.ID) && managedOwner(owner) && validManagedNode(p.Creator, owner))
}

func pendingFiles(p planProgress, node string) bool {
	if !receivesFiles(p, node) || p.Phase != "completed" {
		return false
	}
	for id, d := range p.Deliveries {
		if !p.missingSource(id) && d.Digest != "" && p.Applied[id] == p.Required[id] && d.Folder == "" {
			return true
		}
	}
	return false
}

// Called with the desk mutex held. Only one download per origin at a time.
// Retain completed downloads when a later transfer needs to be resumed.
func (s *station) fetchPending(ctx context.Context, peer, epoch string) {
	d := &s.desk
	key := "output:" + peer
	if d.sending[key] || time.Now().Before(d.retry[key]) {
		return
	}
	for _, p := range d.state.Remote {
		m, signed := d.state.Copies[p.ID]
		from := p.Coordinator
		if signed {
			from = m.via()
			if m.Epoch != epoch || !s.visibleCopyLocked(p, s.ownerEpochs()) {
				continue
			}
		}
		if from != peer || p.Detail == "" && !pendingFiles(p, s.host.Node) {
			continue
		}
		d.sending[key] = true
		go func() {
			err := s.materialize(ctx, p, peer, epoch, signed)
			d.mu.Lock()
			defer d.mu.Unlock()
			delete(d.sending, key)
			if err != nil {
				d.retry[key] = time.Now().Add(5 * time.Second)
			}
		}()
		break
	}
}
func (s *station) materialize(ctx context.Context, p planProgress, peer, epoch string, signed bool) error {
	prefix := "plan."
	if signed {
		prefix = "plan.copy."
	}
	d := &s.desk
	previous := p.Detail
	if previous != "" {
		data, err := s.fetchPlanOutput(ctx, peer, deskRequest{Action: prefix + "detail", ID: p.ID, Worker: previous})
		if err != nil {
			return err
		}
		var full planProgress
		if json.Unmarshal(data, &full) != nil || stampDesk(full) != previous || full.ID != p.ID || full.Coordinator != p.Coordinator || full.CoordinatorPin != p.CoordinatorPin || full.Updated != p.Updated || full.Revision != p.Revision || full.Term != p.Term || full.Creator != p.Creator {
			return c.ErrConflict
		}
		p = portablePlan(full)
	} else {
		p = copyPlanFolders(p)
	}
	save := func() error {
		d.mu.Lock()
		defer d.mu.Unlock()
		old, ok := d.state.Remote[p.ID]
		if signed {
			m := d.state.Copies[p.ID]
			if m.via() != peer || m.Epoch != epoch || !s.visibleCopyLocked(old, s.ownerEpochs()) {
				return c.ErrConflict
			}
		}
		if !ok || old.Detail != previous || old.Coordinator != p.Coordinator || old.Updated != p.Updated || old.Revision != p.Revision || old.Term != p.Term || !s.grantedLocked(peer) || d.state.Allow[peer] != epoch {
			return c.ErrConflict
		}
		localDeliveryPaths(&p)
		err := d.update(func(st *deskState) { st.Remote[p.ID] = copyPlanFolders(p) })
		if err == nil {
			previous = ""
		}
		return err
	}
	if previous != "" {
		if err := save(); err != nil {
			return err
		}
	}
	if !pendingFiles(p, s.host.Node) {
		return nil
	}
	for id, v := range p.Deliveries {
		if p.missingSource(id) || v.Digest == "" || p.Applied[id] != p.Required[id] || v.Folder != "" {
			continue
		}
		data, err := s.fetchPlanOutput(ctx, peer, deskRequest{Action: prefix + "output", ID: p.ID, Step: id, Worker: v.Digest})
		if err != nil {
			return err
		}
		d.mu.Lock()
		old, exists := d.state.Remote[p.ID]
		fresh := exists && !old.missingSource(id) && old.Updated == p.Updated && old.Coordinator == p.Coordinator && old.Term == p.Term && old.Revision == p.Revision && old.Deliveries[id].Digest == v.Digest && old.Deliveries[id].Folder == "" && s.grantedLocked(peer) && d.state.Allow[peer] == epoch
		if signed && d.state.Copies[p.ID].via() != peer {
			fresh = false
		}
		d.mu.Unlock()
		if !fresh {
			return c.ErrConflict
		}
		v.Folder, v.Files, err = s.engine.ImportStepCopy(p.ID, data, v.Digest)
		if err != nil {
			return err
		}
		p.Deliveries[id] = v
		if err = save(); err != nil {
			return err
		}
	}
	return nil
}
func copyPlanFolders(p planProgress) planProgress {
	if p.Deliveries != nil {
		out := map[string]bridge.Delivery{}
		for k, d := range p.Deliveries {
			out[k] = d
		}
		p.Deliveries = out
	}
	return p
}
func deliveryRef(digest string) string { return "〔交付目录·" + digest + "〕" }
func localDeliveryPaths(p *planProgress) {
	for _, d := range p.Deliveries {
		if d.Folder != "" && d.Digest != "" {
			p.Answer = strings.ReplaceAll(p.Answer, deliveryRef(d.Digest), d.Folder)
		}
	}
}
func portablePlan(p planProgress) planProgress {
	p = copyPlanFolders(p)
	p.Folder = ""
	for id, d := range p.Deliveries {
		if d.Folder != "" && d.Digest != "" {
			p.Answer = strings.ReplaceAll(p.Answer, d.Folder, deliveryRef(d.Digest))
		}
		d.Folder = ""
		p.Deliveries[id] = d
	}
	return p
}
