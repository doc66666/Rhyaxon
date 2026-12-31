package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Only signed, portable top-level work crosses another hop. The path is
// loop prevention, not a grant. Authority always stays at the origin.
type planCopy struct {
	View           planProgress
	Key, Signature []byte
	Path           []string
	Epoch          string `json:",omitempty"`
}
type planSealer interface {
	SealPlan([sha256.Size]byte) ([]byte, []byte)
}

func copyHash(v planProgress) [sha256.Size]byte {
	b, _ := json.Marshal(v)
	return sha256.Sum256(b)
}
func (m planCopy) via() string {
	if len(m.Path) == 0 {
		return ""
	}
	return m.Path[len(m.Path)-1]
}
func (m planCopy) authentic(owner, actor, local string) bool {
	p := m.View
	if !managedOwner(owner) || !validManagedNode(p.Coordinator, owner) || !validManagedNode(p.Creator, owner) || !validDeskPlanID(p.ID) || p.Parent != "" || p.Folder != "" || p.Coordinator == local || len(m.Key) != ed25519.PublicKeySize || m.via() != actor || len(m.Path) == 0 || m.Path[0] != p.Coordinator {
		return false
	}
	for _, v := range p.Deliveries {
		if v.Folder != "" {
			return false
		}
	}
	seen := map[string]bool{local: true}
	for _, id := range m.Path {
		if !validManagedNode(id, owner) || seen[id] {
			return false
		}
		seen[id] = true
	}
	h := sha256.Sum256(m.Key)
	if hex.EncodeToString(h[:8]) != p.CoordinatorPin {
		return false
	}
	b, _ := json.Marshal([]any{"rhyaxon/owner-plan/v1", owner, p.Coordinator, copyHash(p)})
	return ed25519.Verify(m.Key, b, m.Signature)
}
func (s *station) visibleCopyLocked(p planProgress, epochs map[string]string) bool {
	st := &s.desk.state
	epoch := epochs[p.Coordinator]
	if st.Departed[p.Coordinator] != "" {
		return false
	}
	if epoch != "" {
		return st.Allow[p.Coordinator] == epoch && strings.HasPrefix(epoch, p.CoordinatorPin+"@")
	}
	m, ok := st.Copies[p.ID]
	if !ok || m.View.Coordinator != p.Coordinator || m.View.CoordinatorPin != p.CoordinatorPin {
		return false
	}
	return m.Epoch != "" && epochs[m.via()] == m.Epoch && st.Allow[m.via()] == m.Epoch
}

// Keep the existing direct protocol for private children and older identities.
func (s *station) planCopiesLocked(plans []planProgress, epochs map[string]string) ([]planProgress, []planCopy) {
	d := &s.desk
	signer, ok := s.link.(planSealer)
	if !ok || !managedOwner(s.host.Owner) {
		return plans, nil
	}
	var legacy []planProgress
	var out []planCopy
	// Keep transient signatures and per-neighbour cursors bounded by the
	// actual task history, including after a coordinator change.
	active := map[string]bool{}
	for _, p := range plans {
		active[p.ID] = true
	}
	for id := range d.sealed {
		if !active[id] {
			delete(d.sealed, id)
		}
	}
	for peer, acks := range d.copyAck {
		if epochs[peer] == "" {
			delete(d.copyAck, peer)
			continue
		}
		for id := range acks {
			if !active[id] && d.state.Copies[id].via() == "" {
				delete(acks, id)
			}
		}
	}
	for _, p := range plans {
		if newer, ok := d.state.Remote[p.ID]; ok && newer.Term > p.Term {
			continue
		}
		if p.Parent != "" || !validDeskPlanID(p.ID) || !validManagedNode(p.Creator, s.host.Owner) || p.Coordinator != s.host.Node || p.CoordinatorPin != s.fingerprint {
			legacy = append(legacy, p)
			continue
		}
		snap := compactPlan(portablePlan(p))
		h := copyHash(snap)
		m := d.sealed[p.ID]
		if m.View.ID == "" || copyHash(m.View) != h {
			k, sig := signer.SealPlan(h)
			m = planCopy{View: snap, Key: k, Signature: sig, Path: []string{s.host.Node}}
			d.sealed[p.ID] = m
		}
		out = append(out, m)
	}
	for id, m := range d.state.Copies {
		p, exists := d.state.Remote[id]
		if !exists || !s.visibleCopyLocked(p, epochs) || p.Detail != "" || pendingFiles(p, s.host.Node) {
			continue
		}
		m.Path = append(slices.Clone(m.Path), s.host.Node)
		m.Epoch = ""
		out = append(out, m)
	}
	return legacy, out
}

func (s *station) sendPlanCopiesLocked(ctx context.Context, peer, epoch string, copies []planCopy) {
	d := &s.desk
	key := "copies:" + peer
	if d.sending[key] || time.Now().Before(d.retry[key]) {
		return
	}
	var pending []planCopy
	for _, m := range copies {
		if slices.Contains(m.Path, peer) || d.copyAck[peer][m.View.ID] == string(m.Signature) {
			continue
		}
		pending = append(pending, m)
	}
	if len(pending) == 0 {
		return
	}
	d.sending[key] = true
	go func() {
		defer func() { d.mu.Lock(); delete(d.sending, key); d.mu.Unlock() }()
		for _, m := range pending {
			if ctx.Err() != nil {
				return
			}
			d.mu.Lock()
			valid := d.state.Allow[peer] == epoch
			d.mu.Unlock()
			if !valid {
				return
			}
			raw, err := json.Marshal(m)
			if err == nil {
				_, err = s.callDesk(ctx, peer, deskRequest{Action: "plan.copy", Data: raw})
			}
			if errors.Is(err, c.ErrUnsupported) && len(m.Path) == 1 {
				_, err = s.callDesk(ctx, peer, deskRequest{Action: "sync", Delta: &deskDelta{Plans: []planProgress{m.View}}})
			}
			d.mu.Lock()
			if err == nil && d.state.Allow[peer] == epoch {
				if d.copyAck[peer] == nil {
					d.copyAck[peer] = map[string]string{}
				}
				d.copyAck[peer][m.View.ID] = string(m.Signature)
			} else {
				d.retry[key] = time.Now().Add(4 * time.Second)
			}
			d.mu.Unlock()
			if err != nil && !errors.Is(err, c.ErrUnsupported) && !errors.Is(err, c.ErrConflict) && !errors.Is(err, c.ErrDenied) {
				return
			}
		}
	}()
}

func (s *station) receivePlanCopy(peer string, raw []byte) error {
	var m planCopy
	if json.Unmarshal(raw, &m) != nil || !m.authentic(s.host.Owner, peer, s.host.Node) {
		return c.ErrInvalid
	}
	p := m.View
	if v := s.plans.get(p.ID); v != nil {
		current := v.snapshot()
		if current.Term > p.Term && p.Project && current.Home == p.Home && current.Creator == p.Creator {
			return nil
		}
		if current.Term == 0 || !p.Project || current.Home != p.Home || current.Creator != p.Creator || current.Term >= p.Term {
			return c.ErrConflict
		}
	}
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	st := &d.state
	if !s.grantedLocked(peer) || st.Departed[p.Coordinator] != "" || st.Departed[peer] != "" {
		return c.ErrDenied
	}
	if pin := s.link.Pin(p.Coordinator); pin != "" && (pin != p.CoordinatorPin || !s.grantedLocked(p.Coordinator)) {
		return c.ErrDenied
	}
	if j, ok := st.Projects[p.ID]; ok && j.Term > p.Term {
		return nil
	}
	if j, ok := st.Projects[p.ID]; ok && (j.Owner.Node != p.Coordinator || j.Term != p.Term) {
		return c.ErrConflict
	}
	m.Epoch = st.Allow[peer]
	if old, ok := st.Remote[p.ID]; ok {
		if old.Creator != p.Creator || old.Coordinator == p.Coordinator && old.CoordinatorPin != p.CoordinatorPin || old.Coordinator != p.Coordinator && (old.Home == "" || old.Home != p.Home || old.Term == p.Term) {
			return c.ErrConflict
		}
		if old.Term > p.Term || old.Term == p.Term && (old.Revision > p.Revision || old.Updated > p.Updated) {
			return nil
		}
		prev := st.Copies[p.ID]
		if slices.Equal(prev.Signature, m.Signature) && s.visibleCopyLocked(old, s.ownerEpochs()) {
			// Acknowledge a completed copy, never replace the materialized
			// paths by a duplicate compact snapshot. Pending alternate senders
			// retry until the receiver can fetch from them or confirm receipt.
			if old.Detail == "" && !pendingFiles(old, s.host.Node) {
				return nil
			}
			if prev.via() == peer {
				return nil
			}
			if !time.Now().Before(d.retry["output:"+prev.via()]) {
				return c.ErrConflict
			}
			return d.update(func(st *deskState) { st.Copies[p.ID] = m })
		}
		if old.Term == p.Term && old.Revision == p.Revision && old.Updated == p.Updated && old.Phase == "completed" && p.Phase != "completed" {
			return nil
		}
	}
	return d.update(func(st *deskState) {
		delete(st.Copies, p.ID)
		st.remember(copyPlanFolders(p))
		if _, ok := st.Remote[p.ID]; !ok {
			return
		}
		if st.Copies == nil {
			st.Copies = map[string]planCopy{}
		}
		st.Copies[p.ID] = m
	})
}

// A fresh receiver-bound share, restricted to this committed revision.
// Never relay another device's ticket or filesystem location.
func (s *station) servePlanCopy(ctx context.Context, actor string, q deskRequest) (any, error) {
	var p planProgress
	if v := s.plans.get(q.ID); v != nil {
		p = v.snapshot()
	}
	d := &s.desk
	d.mu.Lock()
	if p.ID == "" {
		if j := d.state.Projects[q.ID]; j.Moving {
			for _, view := range s.handoffViewsLocked(nil) {
				if view.ID == q.ID {
					p = view
					break
				}
			}
		}
	}
	m, ok := d.state.Copies[q.ID]
	if ok && (p.ID == "" || p.Term < m.View.Term) && s.visibleCopyLocked(m.View, s.ownerEpochs()) && !slices.Contains(m.Path, actor) {
		p = d.state.Remote[q.ID]
	}
	d.mu.Unlock()
	if p.ID == "" || p.Parent != "" || p.Detail != "" || !validDeskPlanID(p.ID) || !validManagedNode(p.Creator, s.host.Owner) {
		return nil, c.ErrDenied
	}
	if q.Action == "plan.copy.detail" {
		v := portablePlan(p)
		if q.Worker != stampDesk(v) {
			return nil, c.ErrConflict
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		return s.host.ShareBranch(ctx, actor, raw)
	}
	v, ok := p.Deliveries[q.Step]
	if !ok || p.Phase != "completed" || v.Folder == "" || v.Digest == "" || q.Worker != v.Digest || p.Applied[q.Step] != p.Required[q.Step] {
		return nil, c.ErrDenied
	}
	raw, err := s.engine.ReadStepFiles(v.Folder, v.Files, v.Digest)
	if err != nil {
		return nil, err
	}
	return s.host.ShareBranch(ctx, actor, raw)
}
