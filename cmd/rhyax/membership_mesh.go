//go:build mesh

package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"maps"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
)

type memberChanges struct {
	mu      sync.Mutex
	hidden  atomic.Pointer[map[string]bool]
	pending map[string]bool
	ack     map[string]string
	next    map[string]time.Time
}

// A signed self-departure and a local removal are separate actions. Only an
// authenticated paired device belonging to this owner may relay a tombstone.
// Forwarded records can never evict the receiver itself.
func (l *meshLink) memberRPC(ctx context.Context, from string, q deskRequest) (any, error) {
	s := l.station
	if l.ownerEpochs()[from] == "" || s.leaving.Load() {
		return nil, c.ErrDenied
	}
	switch q.Action {
	case "member.return":
		// Accept only an exact, previously submitted job from its original issuer.
		in := planInput{Goal: q.Step, Discover: true}
		d := &s.desk
		d.mu.Lock()
		entry, found := d.state.Submitted[q.ID]
		previous := d.state.Remote[q.ID]
		d.mu.Unlock()
		if previous.ID != "" && (previous.Paused || len(previous.Steps) > 0 || previous.Phase != "planning" && previous.Phase != "cancelled") {
			return nil, c.ErrDenied
		}
		if !validDeskPlanID(q.ID) || !found || entry.Digest != stampDesk(in) || entry.Choice.Node != from || entry.Choice.Pin != l.Pin(from) || entry.Until != 0 && time.Now().UnixMilli() >= entry.Until {
			return nil, c.ErrDenied
		}
		in.id = "S-" + stampDesk([]string{"handoff", q.ID})
		in.binding = planBinding{Creator: s.host.Node, Coordinator: s.host.Node, CoordinatorPin: s.fingerprint, Previous: q.ID, Issuer: s.host.Node, Generation: entry.Choice.Version + 1}
		_, err := s.issueDeskPlan(in)
		return err == nil, err
	case "member.bridge":
		if l.ownerEpochs()[q.Worker] != "" {
			return true, nil
		}
		return true, l.introduceOwn(ctx, from, q.Worker)
	case "member.notice":
		var m mesh.Withdrawal
		if json.Unmarshal(q.Data, &m) != nil || !l.VerifyWithdrawal(from, m) {
			return nil, c.ErrDenied
		}
		if m.Remove {
			l.bridgeSurvivors(ctx, l.survivingPeers(""))
		}
		if err := l.acceptWithdrawal(from, m); err != nil {
			return nil, err
		}
		// Revoking a peer may also close the stream carrying this reply.
		if s.networkSetup && s.lighthouseFile != "" {
			_ = l.StageWithdrawal(filepath.Join(filepath.Dir(s.lighthouseFile), "withdrawals"), s.lighthouseFile, m, true)
		}
		return true, nil
	case "member.left":
		if _, err := hex.DecodeString(q.ID); err != nil {
			return nil, c.ErrDenied
		}
		if q.Worker == from || q.Worker == s.host.Node || !validManagedNode(q.Worker, s.host.Owner) || len(q.ID) != 16 {
			return nil, c.ErrDenied
		}
		return true, l.retireMember(q.Worker, q.ID)
	}
	return nil, c.ErrDenied
}

func (l *meshLink) acceptWithdrawal(from string, m mesh.Withdrawal) error {
	if !l.VerifyWithdrawal(from, m) {
		return c.ErrDenied
	}
	s := l.station
	if m.Remove {
		if !s.networkSetup {
			return c.ErrDisabled
		}
		d := &s.desk
		d.mu.Lock()
		err := d.update(func(st *deskState) { st.RemovedBy = from })
		d.mu.Unlock()
		if err == nil {
			s.leaving.Store(true)
		}
		return err
	}
	return l.retireMember(from, l.Pin(from))
}

func (l *meshLink) restoreDepartures() error {
	s := l.station
	if s.desk.state.RemovedBy != "" {
		s.leaving.Store(true)
	}
	for id, pin := range s.desk.state.Departed {
		if pin == l.Pin(id) && pin != "" && l.ownerEpochs()[id] != "" {
			if err := l.RevokePeer(id); err != nil {
				return err
			}
		}
	}
	l.hideDepartures(s.desk.state.Departed)
	return nil
}
func (l *meshLink) hideDepartures(dead map[string]string) {
	hidden := map[string]bool{}
	for id := range dead {
		hidden[mapKey(id)] = true
	}
	if len(hidden) > 0 {
		l.membership.hidden.Store(&hidden)
	}
}

func (l *meshLink) retired(id string) bool {
	h := l.membership.hidden.Load()
	return h != nil && (*h)[mapKey(id)]
}

func livePlan(p planProgress) bool {
	return p.Phase == "running" || p.Phase == "planning" || p.Phase == "review" || p.Resumable
}
func retiredPlan(p planProgress) planProgress {
	if livePlan(p) {
		p.State = maps.Clone(p.State)
		for id, state := range p.State {
			switch state {
			case "running", "recovering":
				p.State[id] = "uncertain"
			case "queued":
				p.State[id] = "blocked"
			}
		}
		p.Phase = "blocked"
		p.Paused = false
		p.Resumable = false
		p.Answer = "原司南已离开，已保留进度。请先核对未确认的步骤，避免重复执行。"
	}
	p.Editable = false
	return p
}
func (l *meshLink) retireMember(id, pin string) error {
	s := l.station
	d := &s.desk
	if id == s.host.Node || !validManagedNode(id, s.host.Owner) || pin == "" {
		return c.ErrDenied
	}
	l.membership.mu.Lock()
	defer l.membership.mu.Unlock()
	paired := l.Pin(id) != ""
	if paired && (l.Pin(id) != pin || l.ownerEpochs()[id] == "") {
		return c.ErrDenied
	}
	d.mu.Lock()
	old := d.state.Departed[id]
	if old != "" && old != pin {
		d.mu.Unlock()
		return c.ErrDenied
	}
	if old == pin && !paired {
		d.mu.Unlock()
		return s.syncOwnDevices()
	}
	// Prefer a live surviving neighbour, in the pool's existing rank order.
	// Each component has its own safe fallback until choice deltas converge.
	d.mu.Unlock()
	next, nextPin := s.host.Node, s.fingerprint
	for _, p := range l.localPeers().Peers {
		if p.Node != id && p.ownerEpoch != "" && (p.Connected || p.Online) {
			next, nextPin = p.Node, l.Pin(p.Node)
			break
		}
	}
	d.mu.Lock()
	err := d.update(func(st *deskState) {
		if st.Departed == nil {
			st.Departed = map[string]string{}
		}
		st.Departed[id] = pin
		if st.Choice.Node == id {
			st.Choice = deskChoice{next, nextPin, max(st.Choice.Version, 1) + 1, s.host.Node}
		}
		for key, p := range st.Remote {
			if p.Coordinator != id {
				continue
			}
			if st.Interrupted == nil {
				st.Interrupted = map[string]planProgress{}
			}
			st.Interrupted[key] = retiredPlan(p)
			delete(st.Remote, key)
			delete(st.Copies, key)
		}
	})
	if err == nil {
		l.hideDepartures(d.state.Departed)
	}
	d.mu.Unlock()
	if err != nil {
		return err
	}
	if paired {
		if err = l.RevokePeer(id); err != nil {
			return err
		}
		s.host.RetirePeer(id)
		s.transfers.retire(id)
		s.lesson.revokeAccess(id)
	}
	if err = s.syncOwnDevices(); err != nil {
		return err
	}
	// A missing receipt is never success. Mark only affected operations. The
	// normal assignment algorithm handles work that was not yet dispatched.
	if paired {
		s.departureTasks(id)
	}
	return nil
}
func (s *station) departureTasks(peer string) {
	for _, p := range s.plans.list() {
		if !livePlan(p) {
			continue
		}
		v := s.plans.get(p.ID)
		if v == nil {
			continue
		}
		v.mu.Lock()
		affected := v.recovery.WaitNode == peer
		for _, r := range v.recovery.Pending {
			if r.To == peer {
				affected = true
			}
		}
		if affected {
			v.view.Events = append(v.view.Events, "执行设备已退网，保留原操作回执，等待核对")
			if v.cancel != nil && v.view.Phase != "blocked" {
				v.departed = peer
				v.cancel()
			}
			if v.recovery.WaitNode == peer {
				v.recovery.WaitNode = ""
				v.recovery.WaitPin = ""
			}
		}
		v.mu.Unlock()
	}
	d := &s.desk
	var ids []string
	d.mu.Lock()
	for id, j := range d.state.Projects {
		if j.Owner.Node == peer && j.Record.View.Home == s.host.Node && !j.Record.View.Paused && livePlan(j.Record.View) {
			ids = append(ids, id)
		}
	}
	d.mu.Unlock()
	for _, id := range ids {
		go func() { _, _ = s.takeProject(context.Background(), id) }()
	}
}

func (l *meshLink) syncDepartures(ctx context.Context) {
	b := &l.membership
	if b.hidden.Load() == nil {
		return
	}
	d := &l.station.desk
	d.mu.Lock()
	dead := maps.Clone(d.state.Departed)
	d.mu.Unlock()
	epochs := l.ownerEpochs()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ack == nil {
		b.ack = map[string]string{}
		b.pending = map[string]bool{}
		b.next = map[string]time.Time{}
	}
	for to, epoch := range epochs {
		if b.pending[to] || time.Now().Before(b.next[to]) {
			continue
		}
		for id, pin := range dead {
			key := to + "|" + id
			if id == to || b.ack[key] == epoch {
				continue
			}
			b.pending[to] = true
			go func() {
				defer func() { b.mu.Lock(); delete(b.pending, to); b.mu.Unlock() }()
				var ok bool
				call, cancel := context.WithTimeout(ctx, l.controlBudget(to, "directory.desk", 2500*time.Millisecond))
				defer cancel()
				err := l.control(call, to, "directory.desk", deskRequest{Action: "member.left", Worker: id, ID: pin}, &ok)
				b.mu.Lock()
				defer b.mu.Unlock()
				if err == nil && ok {
					b.ack[key] = epoch
				} else {
					b.next[to] = time.Now().Add(directoryTTL)
				}
			}()
			break
		}
	}
}

// A retiring bridge introduces its neighbours in a chain, never a full mesh.
func (l *meshLink) bridgeSurvivors(ctx context.Context, peers []string) {
	if len(peers) < 2 {
		return
	}
	var wg sync.WaitGroup
	for i := 1; i < len(peers); i++ {
		to, target := peers[i], peers[i-1]
		wg.Go(func() {
			var ok bool
			call, cancel := context.WithTimeout(ctx, 4*l.controlBudget(to, "directory.desk", 2500*time.Millisecond))
			defer cancel()
			_ = l.control(call, to, "directory.desk", deskRequest{Action: "member.bridge", Worker: target}, &ok)
		})
	}
	wg.Wait()
}

func (l *meshLink) survivingPeers(skip string) []string {
	var ids []string
	for _, p := range l.localPeers().Peers {
		if p.ownerEpoch != "" && p.Node != skip && (p.Online || p.Connected) {
			ids = append(ids, p.Node)
		}
	}
	return ids
}
