//go:build mesh

package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
)

func validProfileDir(name string) bool {
	_, err := hex.DecodeString(name)
	return len(name) == 32 && err == nil
}
func (a *networkWizard) mailDir() string { return filepath.Join(a.root, "withdrawals") }
func (a *networkWizard) manageStatus(s *station, result map[string]any) {
	type member struct {
		Node, Name, Pin string
		Online, Leader  bool
	}
	var peers []member
	s.desk.mu.Lock()
	leader := s.desk.state.Choice.Node
	s.desk.mu.Unlock()
	for _, p := range s.deviceNetwork().Peers {
		if p.ownerEpoch != "" {
			peers = append(peers, member{p.Node, p.DisplayName, s.link.Pin(p.Node), p.Connected || p.Online, leader == p.Node})
		}
	}
	count := 0
	for _, p := range s.plans.list() {
		if livePlan(p) {
			count++
		}
	}
	result["active"] = count
	result["members"] = peers
	result["node"] = s.host.Node
	result["leader"] = leader == s.host.Node
	items := userShares(s.host.List(""))
	result["shares"] = len(slices.DeleteFunc(items, func(g bridge.Share) bool { return g.Automatic }))
}

func (a *networkWizard) changeNetwork(ctx context.Context, q setupRequest) error {
	s := a.hub.station.Load()
	if q.Op == "replaceLight" && a.b.running == nil && q.Device == a.state.Profile {
		if a.state.Done {
			return errors.New("请先应用模型设置，再更换当前子网的灯塔")
		}
		return mesh.RegisterLighthouse(ctx, a.file, q.Address, q.Code)
	}
	if s == nil || s.leaving.Load() || a.b.running == nil || q.Device != s.host.Node {
		return errors.New("本机网络已变化，请刷新后再操作")
	}
	l := s.link.(*meshLink)
	switch q.Op {
	case "replaceLight":
		staged := a.file + ".next"
		defer os.Remove(staged)
		if err := mesh.RegisterLighthouse(ctx, staged, q.Address, q.Code); err != nil {
			return err
		}
		st := a.state
		if err := l.ReplaceLighthouse(ctx, a.file, staged); err != nil {
			return errors.New("新灯塔未通过中继验证，原连接已保留")
		}
		if st.OfferID != "" {
			l.CancelOwnInvitation(st.OfferID)
		}
		st.Offer, st.OfferID, st.Expires = "", "", time.Time{}
		return a.save(st)
	case "remove":
		if !a.state.Done || s.leaving.Load() || q.Peer == s.host.Node || l.ownerEpochs()[q.Peer] == "" || q.Pin == "" || l.Pin(q.Peer) != q.Pin {
			return c.ErrDenied
		}
		m, err := l.Withdrawal(q.Peer, true)
		if err != nil {
			return err
		}
		if err = l.StageWithdrawal(a.mailDir(), a.file, m, false); err != nil {
			return err
		}
		// Retire the pairing locally even if the other device is unreachable.
		noticeCtx, cancel := context.WithTimeout(ctx, l.controlBudget(q.Peer, "directory.desk", 2500*time.Millisecond))
		sent := l.notify(noticeCtx, q.Peer, m)
		cancel()
		if err = l.retireMember(q.Peer, q.Pin); err != nil {
			return err
		}
		if sent {
			_ = m.ClearDelivery(a.mailDir())
		}
		l.syncDepartures(l.pool.ctx)
		return nil
	case "leave", "switch":
		return a.depart(ctx, s, q.Code, q.Op == "switch", false)
	}
	return c.ErrInvalid
}

func (l *meshLink) notify(ctx context.Context, id string, m mesh.Withdrawal) bool {
	var ok bool
	raw, _ := json.Marshal(m)
	return l.control(ctx, id, "directory.desk", deskRequest{Action: "member.notice", Data: raw}, &ok) == nil && ok
}

// Commit a new profile pointer before dismantling the old service. A crash
// before the commit ignores staged mail. After the commit the old station
// can never be loaded automatically, even when it still has queued jobs.
func (a *networkWizard) depart(ctx context.Context, s *station, code string, swapping, forced bool) error {
	l := s.link.(*meshLink)
	old := a.state
	next := networkState{Profile: freshID(""), LastChange: "已退出子网，保留本机资料和模型设置。", Outboxes: slices.Clone(old.Outboxes)}
	dir := filepath.Join(a.root, "profiles", next.Profile)
	if forced {
		next.LastChange = "此设备已被移出子网。你可以创建或加入其他子网。"
	}
	if swapping {
		inv, err := mesh.ReadNetwork(ctx, a.file, code, false)
		if err != nil {
			return err
		}
		if inv.Invite.Inviter.Subject == s.host.Owner {
			return errors.New("这台设备已在该子网中")
		}
		if inv.Network == "" || !validCardText(inv.Network, "", "") {
			return c.ErrInvalid
		}
		raw, _ := json.Marshal(inv.Invite)
		if _, err = enrollIdentity(dir, "join", raw); err != nil {
			return err
		}
		next.Mode, next.Network, next.JoinCode, next.Expires = "join", inv.Network, code, inv.Invite.ExpiresAt
		next.Draft = s.reviewCard().Draft
		next.LastChange = "已验证新子网，正在沿用本机设备档案。"
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	d := &s.desk
	d.mu.Lock()
	removedBy := d.state.RemovedBy
	d.mu.Unlock()
	batch := filepath.Join(a.mailDir(), next.Profile)
	outgoing := map[string]mesh.Withdrawal{}
	for id := range l.ownerEpochs() {
		if id == removedBy {
			continue
		}
		m, err := l.Withdrawal(id, false)
		if err != nil {
			return err
		}
		if mesh.LighthouseAddress(a.file) != "" {
			if err = l.StageWithdrawal(batch, a.file, m, false); err != nil {
				return err
			}
		}
		outgoing[id] = m
	}
	if len(outgoing) > 0 {
		next.Outboxes = append(next.Outboxes, next.Profile)
	}
	if err := a.save(next); err != nil {
		return err
	}
	s.leaving.Store(true)
	// All waits below are best effort communications. The decision to exit
	// survives removal of the cable or shutdown in the middle of delivery.
	online := l.survivingPeers(removedBy)
	budget := time.Duration(0)
	for _, p := range online {
		budget = max(budget, l.controlBudget(p, "directory.desk", 2500*time.Millisecond))
	}
	hand, stop := context.WithTimeout(ctx, budget)
	if !forced {
		var prepare sync.WaitGroup
		prepare.Go(func() { l.bridgeSurvivors(hand, online) })
		s.retireWork(hand, online)
		prepare.Wait()
	} else {
		s.retireWork(hand, online)
	}
	stop()
	if old.OfferID != "" {
		l.CancelOwnInvitation(old.OfferID)
	}
	var wg sync.WaitGroup
	for _, id := range online {
		m, ok := outgoing[id]
		if !ok {
			continue
		}
		wg.Go(func() {
			call, cancel := context.WithTimeout(ctx, l.controlBudget(id, "directory.desk", 2500*time.Millisecond))
			defer cancel()
			if l.notify(call, id, m) {
				_ = m.ClearDelivery(batch)
			}
		})
	}
	wg.Wait()
	s.host.RetirePeer("")
	a.b.stop()
	a.b.stop, a.b.running = nil, nil
	a.hub.station.CompareAndSwap(s, nil)
	a.b.dir = dir
	a.engine.SetNetwork("")
	a.engine.SetWorkMethods(nil)
	a.engine.SetTaskDesk(nil)
	a.engine.SetCapabilities(nil)
	a.engine.SetExternalTools(nil)
	if swapping && next.Draft.Name != "" {
		_, err := a.do(ctx, setupRequest{Op: "retry"})
		if err != nil {
			return errors.New("原子网已退出，新子网尚未入网。可直接重试或返回选择子网。")
		}
	}
	return nil
}

// Only queued, untouched text work can be returned to its original creator.
// Other tasks are frozen with their last observable status. No output file,
// cross-user grant or memory body is silently copied to the next network.
func (s *station) retireWork(ctx context.Context, online []string) {
	l := s.link.(*meshLink)
	var wg sync.WaitGroup
	for _, p := range s.plans.list() {
		if !livePlan(p) {
			continue
		}
		v := s.plans.get(p.ID)
		if v == nil {
			continue
		}
		s.desk.mu.Lock()
		_ = s.desk.update(func(st *deskState) {
			if st.Interrupted == nil {
				st.Interrupted = map[string]planProgress{}
			}
			st.Interrupted[p.ID] = retiredPlan(p)
		})
		s.desk.mu.Unlock()
		v.mu.Lock()
		safe := !p.Project && !p.Swarm && !p.Paused && p.Parent == "" && v.autoText && len(v.recovery.Pending) == 0 && len(v.view.Steps) == 0 && len(p.Changes) == 0 && p.Phase == "planning"
		done := v.done
		if v.cancel != nil {
			v.cancel()
		}
		pending := slices.Collect(maps.Values(v.recovery.Pending))
		v.mu.Unlock()
		for _, r := range pending {
			if r.To != s.host.Node {
				wg.Go(func() { _, _ = s.controlTurn(ctx, r, bridge.StopCapability, 0) })
			}
		}
		if !safe || !slices.Contains(online, p.Creator) {
			continue
		}
		wg.Go(func() {
			select {
			case <-ctx.Done():
				return
			case <-done:
			}
			v.mu.Lock()
			ok := len(v.recovery.Pending) == 0 && len(v.view.Steps) == 0 && v.view.Phase == "cancelled"
			v.mu.Unlock()
			if !ok {
				return
			}
			var ack bool
			_ = l.control(ctx, p.Creator, "directory.desk", deskRequest{Action: "member.return", ID: p.ID, Step: p.Goal}, &ack)
		})
	}
	wg.Wait()
}
func (a *networkWizard) membershipLoop(ctx context.Context) {
	// Offline mail is independent of the current station. Continue even on
	// the choose-network page. Back off successful sends until acknowledgement.
	go a.checkRemoved(ctx)
	next := map[string]time.Time{}
	delay := map[string]time.Duration{}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		a.b.mu.Lock()
		if a.b.closed {
			a.b.mu.Unlock()
			return
		}
		s := a.hub.station.Load()
		dirs := []string{a.mailDir()}
		for _, id := range a.state.Outboxes {
			if validProfileDir(id) {
				dirs = append(dirs, filepath.Join(a.mailDir(), id))
			}
		}
		a.b.mu.Unlock()
		schedule := func(key string, success bool) {
			wait := delay[key]
			if success {
				wait = entryRefresh
			} else {
				wait = min(max(2*wait, time.Second), time.Minute)
			}
			delay[key] = wait
			next[key] = time.Now().Add(wait)
		}
		for _, dir := range dirs {
			if ctx.Err() != nil {
				return
			}
			files, readErr := os.ReadDir(dir)
			if dir != a.mailDir() && (os.IsNotExist(readErr) || readErr == nil && len(files) == 0) {
				a.b.mu.Lock()
				st := a.state
				st.Outboxes = slices.DeleteFunc(slices.Clone(st.Outboxes), func(id string) bool { return id == filepath.Base(dir) })
				if !a.b.closed && a.save(st) == nil {
					_ = os.Remove(dir)
				}
				a.b.mu.Unlock()
				continue
			}
			for _, f := range files {
				if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
					continue
				}
				path := filepath.Join(dir, f.Name())
				if time.Now().Before(next[path]) {
					continue
				}
				done, err := mesh.FlushWithdrawal(ctx, path)
				if done {
					delete(next, path)
					delete(delay, path)
				} else {
					schedule(path, err == nil)
				}
			}
		}
		if s == nil || s.leaving.Load() {
			continue
		}
		l := s.link.(*meshLink)
		for _, p := range l.localPeers().Peers {
			if p.ownerEpoch == "" || p.Connected || p.Online {
				continue
			}
			key := s.host.Node + "|" + p.Node
			if time.Now().Before(next[key]) {
				continue
			}
			schedule(key, false)
			if m, ok := l.ReadWithdrawal(ctx, a.file, p.Node); ok {
				a.b.mu.Lock()
				if s == a.hub.station.Load() && !a.b.closed && l.acceptWithdrawal(p.Node, m) == nil {
					_ = l.StageWithdrawal(a.mailDir(), a.file, m, true)
				}
				a.b.mu.Unlock()
			}
		}
	}
}

// A failed mailbox request to a previous lighthouse must not delay a
// direct removal on the current network.
func (a *networkWizard) checkRemoved(ctx context.Context) {
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		s := a.hub.station.Load()
		if s == nil || !s.leaving.Load() {
			continue
		}
		a.b.mu.Lock()
		if s == a.hub.station.Load() && a.b.running != nil && !a.b.closed {
			_ = a.depart(ctx, s, "", false, true)
		}
		a.b.mu.Unlock()
	}
}

const entryRefresh = 6 * time.Hour
