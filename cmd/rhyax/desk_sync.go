package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Protocol frame sizes, not retention or concurrency limits.
const (
	deskPlanBatch   = 16
	deskNoticeBatch = 256
)

type deskDelta struct {
	Choice  *deskChoice    `json:",omitempty"`
	Notices []deskNotice   `json:",omitempty"`
	Removed []string       `json:",omitempty"`
	Plans   []planProgress `json:",omitempty"`
}

func newer(a, b deskChoice) bool {
	return a.Version > b.Version || a.Version == b.Version && a.Writer > b.Writer
}

// A new member initially knows its inviter, which need not be the leader.
// Resolve just the selected coordinator through a trusted common neighbour.
// Never turn a gossiped name, a contact or a stale choice into a grant.
func (s *station) receiveDeskSync(ctx context.Context, peer string, m *deskDelta) error {
	if err := s.acceptDelta(peer, m); err != nil {
		return err
	}
	x := m.Choice
	if x == nil || !s.networkSetup || x.Version == 0 || x.Version >= 1<<53 ||
		x.Pin == "" || !validManagedNode(x.Node, s.host.Owner) || !validManagedNode(x.Writer, s.host.Owner) {
		return nil
	}
	link, ok := s.link.(interface {
		introduceLeader(context.Context, string, deskChoice) error
	})
	if !ok {
		return nil
	}
	d := &s.desk
	d.mu.Lock()
	needed := newer(*x, d.state.Choice) && x.Node != s.host.Node && s.grantedLocked(peer) && d.state.Retired[x.Node] == ""
	d.mu.Unlock()
	if !needed {
		return nil
	}
	// Concurrent offers share the ordinary unacknowledged-delta retry.
	if !d.introducing.TryLock() {
		return c.ErrConflict
	}
	defer d.introducing.Unlock()
	d.mu.Lock()
	needed = newer(*x, d.state.Choice) && s.grantedLocked(peer) && d.state.Retired[x.Node] == ""
	d.mu.Unlock()
	if !needed {
		return nil
	}
	if s.link.Pin(x.Node) == "" {
		if err := link.introduceLeader(ctx, peer, *x); err != nil {
			return err
		}
	}
	if s.link.Pin(x.Node) != x.Pin {
		return c.ErrDenied
	}
	// Recheck the sender, version, current pairing and fingerprint at commit.
	return s.acceptDelta(peer, &deskDelta{Choice: x})
}

func (s *station) acceptDelta(peer string, m *deskDelta) error {
	if m == nil || len(m.Plans) > deskPlanBatch || len(m.Notices) > deskNoticeBatch || len(m.Removed) > deskNoticeBatch {
		return c.ErrInvalid
	}
	// Never take the plan book lock under the journal lock. A checkpoint
	// may be waiting for the latter while it holds the individual task.
	local := map[string]planBinding{}
	for _, p := range m.Plans {
		if v := s.plans.get(p.ID); v != nil {
			local[p.ID] = v.snapshot().planBinding
		}
	}
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	if !s.grantedLocked(peer) {
		return c.ErrDenied
	}
	for _, n := range m.Notices {
		if n.Source != peer || n.ID == "" || len(n.Title) > 512 {
			return c.ErrInvalid
		}
	}
	for _, p := range m.Plans {
		if p.Coordinator != peer || p.ID == "" || len(p.ID) > 128 || p.Creator == "" || p.CoordinatorPin != s.link.Pin(peer) {
			return c.ErrInvalid
		}
		if current, ok := local[p.ID]; ok && (current.Term == 0 || !p.Project || current.Home != p.Home || current.Creator != p.Creator) {
			return c.ErrConflict
		}
		if old, ok := d.state.Remote[p.ID]; ok && old.Coordinator != peer && (old.Home == "" || old.Home != p.Home || old.Term == p.Term) {
			return c.ErrConflict
		}
	}
	return d.update(func(st *deskState) {
		if x := m.Choice; x != nil && x.Version > 0 && x.Version < 1<<53 && newer(*x, st.Choice) && s.leaderPin(x.Node) == x.Pin && x.Pin != "" {
			st.Choice = *x
		}
		list := slices.DeleteFunc(st.Inbox[peer], func(n deskNotice) bool { return slices.Contains(m.Removed, n.ID) })
		for _, n := range m.Notices {
			i := slices.IndexFunc(list, func(v deskNotice) bool { return v.ID == n.ID })
			if i < 0 {
				list = append(list, n)
			} else if n.Read {
				list[i].Read = true
			}
		}
		st.Inbox[peer] = list
		for _, p := range m.Plans {
			if current, ok := local[p.ID]; ok && current.Term >= p.Term {
				continue
			}
			if j, ok := st.Projects[p.ID]; ok && (j.Owner.Node != peer || j.Term != p.Term) {
				continue
			}
			st.remember(portablePlan(p))
		}
	})
}

// A clock correction must not hide a newer edit. Wall time is comparable
// only within one term and revision, as in the conversation projection.
func olderPlan(p, old planProgress) bool {
	if old.Term != p.Term {
		return p.Term < old.Term
	}
	if old.Revision != p.Revision {
		return p.Revision < old.Revision
	}
	if old.Updated != p.Updated {
		return p.Updated < old.Updated
	}
	return (old.Phase == "completed" || old.Phase == "cancelled") && p.Phase != old.Phase
}

func (st *deskState) remember(p planProgress) {
	old := st.Remote[p.ID]
	// An older start RPC or journal write may race the signed snapshot.
	if m, ok := st.Copies[p.ID]; ok && m.View.Term == p.Term && m.View.Revision == p.Revision && m.View.Updated == p.Updated {
		return
	}
	if olderPlan(p, old) {
		return
	}
	if old.Coordinator == p.Coordinator && old.Term == p.Term {
		for id, d := range p.Deliveries {
			if prev := old.Deliveries[id]; prev.Digest != "" && prev.Digest == d.Digest {
				d.Folder = prev.Folder
				p.Deliveries[id] = d
			}
		}
	}
	localDeliveryPaths(&p)
	delete(st.Interrupted, p.ID)
	delete(st.Copies, p.ID)
	st.Remote[p.ID] = p
}

func stampDesk(v any) string {
	b, _ := json.Marshal(v)
	id := sha256.Sum256(b)
	return hex.EncodeToString(id[:12])
}
func compactPlan(p planProgress) planProgress {
	// Keep ordinary plans intact. Large snapshots travel on the verified
	// artifact channel so desk control messages stay small.
	if raw, err := json.Marshal(p); err == nil && len(raw) <= 24<<10 {
		return portablePlan(p)
	}
	p.Detail = stampDesk(p)
	p.Deliveries = nil
	p.Partial = nil
	p.Events = nil
	p.Checks = nil
	p.Folder = ""
	p.Answer = deskClip(p.Answer, 800)
	p.Goal = deskClip(p.Goal, 240)
	return p
}
func (s *station) deltaLocked(peer string, runs []rhyax.TimerRun, plans []planProgress) (deskDelta, map[string]string, bool) {
	st := &s.desk.state
	m := deskDelta{}
	cursor := map[string]string{}
	changed := func(id string, v any) bool {
		cursor[id] = stampDesk(v)
		return st.Ack[peer][id] != cursor[id]
	}
	if st.Choice.Version != 0 && changed("choice.pinned", st.Choice) {
		x := st.Choice
		m.Choice = &x
	}
	// An ACK covers only this frame. Carry forward the previous stamps for
	// items not sent, including pending removals. Prefer unseen tasks over
	// frequent updates to the same few running tasks.
	ack := st.Ack[peer]
	for _, r := range runs {
		k := "run:" + r.ID
		n := deskNotice{r, s.host.Node}
		if changed(k, n) {
			if len(m.Notices) < deskNoticeBatch {
				m.Notices = append(m.Notices, n)
			} else if ack[k] != "" {
				cursor[k] = ack[k]
			} else {
				delete(cursor, k)
			}
		}
	}
	for k := range ack {
		if id, ok := strings.CutPrefix(k, "run:"); ok && cursor[k] == "" {
			if len(m.Removed) < deskNoticeBatch {
				m.Removed = append(m.Removed, id)
			} else {
				cursor[k] = ack[k]
			}
		}
	}
	for _, seen := range []bool{false, true} {
		for _, p := range plans {
			k := "plan:" + p.ID
			if p.Coordinator != s.host.Node || p.CoordinatorPin == "" || (ack[k] != "") != seen {
				continue
			}
			if len(m.Plans) == deskPlanBatch {
				if seen {
					cursor[k] = ack[k]
				}
				continue
			}
			p = compactPlan(p)
			if changed(k, p) {
				m.Plans = append(m.Plans, p)
			}
		}
	}
	return m, cursor, m.Choice != nil || len(m.Notices)+len(m.Plans)+len(m.Removed) > 0
}

// No directory sweep or idle heartbeat. One outstanding, acknowledged delta
// per authorized recipient. A lost ack is safe to resend after restart.
func (s *station) wakeDesk(ctx context.Context) {
	d := &s.desk
	d.mu.Lock()
	ready := len(d.state.Allow) > 0
	d.mu.Unlock()
	if !ready {
		return
	}
	runs, plans := s.engine.TimerRuns(), s.plans.list()
	// Gossip must not warm up a full mesh. The routing algorithm chooses
	// the live neighbours; publication only consumes existing sessions.
	var live map[string]bool
	if s.networkSetup {
		live = map[string]bool{}
		for _, p := range s.link.localPeers().Peers {
			if p.Connected {
				live[p.Node] = true
			}
		}
	}
	epochs := s.ownerEpochs()
	d.mu.Lock()
	defer d.mu.Unlock()
	s.watchProjectsLocked(ctx, live)
	plans = s.handoffViewsLocked(plans)
	legacy, copies := s.planCopiesLocked(plans, epochs)
	for peer, epoch := range d.state.Allow {
		if epochs[peer] != epoch {
			continue
		}
		if live == nil || live[peer] {
			s.sendPlanCopiesLocked(ctx, peer, epoch, copies)
		}
		if d.sending[peer] || time.Now().Before(d.retry[peer]) {
			continue
		}
		s.fetchPending(ctx, peer, epoch)
		m, cursor, dirty := s.deltaLocked(peer, runs, legacy)
		if !dirty {
			continue
		}
		d.sending[peer] = true
		go func() {
			_, err := s.callDesk(ctx, peer, deskRequest{Action: "sync", Delta: &m})
			d.mu.Lock()
			defer d.mu.Unlock()
			delete(d.sending, peer)
			if d.state.Allow[peer] != epoch {
				return
			}
			if err == nil {
				err = d.update(func(st *deskState) { st.Ack[peer] = cursor })
			}
			if err != nil {
				d.retry[peer] = time.Now().Add(4 * time.Second)
			}
		}()
	}
}
