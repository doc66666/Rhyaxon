//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/mesh"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func memberLight(t *testing.T) (*strictHub, string, string) {
	t.Helper()
	h := newStrictHub(t)
	addr := mesh.LighthouseAddress(h.file)
	code, _, err := mesh.IssueLighthouseEntry(filepath.Dir(h.file))
	mustPlan(t, err)
	return h, addr, code
}
func memberWizard(t *testing.T, addr, ticket string) *networkWizard {
	t.Helper()
	return memberWithModel(t, addr, ticket, offline{})
}
func memberWithModel(t *testing.T, addr, ticket string, model rhyax.Model) *networkWizard {
	t.Helper()
	root := t.TempDir()
	engine, err := rhyax.New("", model)
	mustPlan(t, err)
	t.Cleanup(engine.Close)
	b := &stationBoot{dir: root}
	a := &networkWizard{root: root, b: b, path: filepath.Join(root, "setup.json"), file: filepath.Join(root, "desktop-network"), hub: &mobileHub{}, provider: &localProvider{active: providerConfig{Name: "offline"}}, engine: engine}
	b.open = func(id string, _ json.RawMessage) (http.Handler, any, func(), error) {
		s := localStation(engine, id)
		s.networkSetup = true
		s.lighthouseFile = a.file
		if e := s.connect(b.dir, "127.0.0.1:0"); e != nil {
			return nil, nil, nil, e
		}
		a.hub.station.Store(s)
		return http.NotFoundHandler(), nil, func() { _ = s.link.Close() }, nil
	}
	t.Cleanup(b.close)
	_, err = a.do(t.Context(), setupRequest{Op: "register", Address: addr, Code: ticket})
	mustPlan(t, err)
	return a
}
func memberJoin(t *testing.T, a *networkWizard, name, code string) *station {
	t.Helper()
	q := setupRequest{Op: "create", Name: "实验室" + name}
	if code != "" {
		q.Op = "join"
		q.Code = code
	}
	_, err := a.do(t.Context(), q)
	mustPlan(t, err)
	_, err = a.do(t.Context(), setupRequest{Op: "finish", Draft: profileDraft{Name: name, Role: "审核", Description: "核对结果", Tags: []string{"文本"}}})
	mustPlan(t, err)
	if !a.state.Done {
		t.Fatal("did not enroll", name)
	}
	return a.hub.station.Load()
}
func TestMembershipSwitch(t *testing.T) {
	_, addr, code := memberLight(t)
	a, b, z := memberWizard(t, addr, code), memberWizard(t, addr, code), memberWizard(t, addr, code)
	first := memberJoin(t, a, "甲", "")
	old := memberJoin(t, b, "乙", a.state.Offer)
	other := memberJoin(t, z, "丙", "")
	q := setupRequest{Op: "switch", Code: "bad", Device: old.host.Node}
	for _, bad := range []string{"bad", a.state.Offer} {
		q.Code = bad
		if _, err := b.do(t.Context(), q); err == nil || b.hub.station.Load() != old || old.link.Pin(first.host.Node) == "" {
			t.Fatal("invalid switch lost current profile")
		}
	}
	q.Code = z.state.Offer
	before := b.b.dir
	_, err := b.do(t.Context(), q)
	mustPlan(t, err)
	current := b.hub.station.Load()
	if current == nil || !b.state.Done || current.host.Owner != other.host.Owner || current.link.Pin(first.host.Node) != "" || current.link.Pin(other.host.Node) == "" || current.reviewCard().Draft.Name != "乙" || before == b.b.dir {
		t.Fatal("identity or profile leak")
	}
	if _, err = b.do(t.Context(), q); err == nil {
		t.Fatal("stale tab")
	}
	t.Log("invalid + same subnet preserved old session; valid switch changed identity, kept device profile, no old trust")
	_, addr2, code2 := memberLight(t)
	q = setupRequest{Op: "replaceLight", Device: current.host.Node, Address: addr2, Code: code}
	if _, err = b.do(t.Context(), q); err == nil || mesh.LighthouseAddress(b.file) != addr {
		t.Fatal("wrong ticket committed")
	}
	q.Code = code2
	_, err = b.do(t.Context(), q)
	mustPlan(t, err)
	if mesh.LighthouseAddress(b.file) != addr2 || b.hub.station.Load() != current || current.link.Pin(other.host.Node) == "" {
		t.Fatal("failed live swap")
	}
	t.Log("wrong lighthouse key rejected, alternate reservation validated, station and pairing preserved")
	_, err = b.do(t.Context(), setupRequest{Op: "leave", Device: current.host.Node})
	mustPlan(t, err)
	if b.state.Done || b.b.running != nil || b.hub.station.Load() != nil || !b.configured() {
		t.Fatal("not detached")
	}
	b.b.dir = b.root
	_, err = setupNetwork(b.b, b.engine, b.provider, b.hub, b.addr, b.file)
	mustPlan(t, err)
	if b.b.running != nil {
		t.Fatal("returned after restart")
	}
	t.Log("restart after withdrawal stayed at subnet selector")
}
func TestMembershipOffline(t *testing.T) {
	h, addr, code := memberLight(t)
	a, b := memberWizard(t, addr, code), memberWizard(t, addr, code)
	sa := memberJoin(t, a, "主机", "")
	sb := memberJoin(t, b, "终端", a.state.Offer)
	old := sb.host.Node
	h.stop()
	// No direct or relay delivery is possible. Retain only a signed outbox.
	sa.link.Close()
	a.b.stop = nil
	a.b.running = nil
	_, err := b.do(t.Context(), setupRequest{Op: "leave", Device: old})
	mustPlan(t, err)
	if b.b.running != nil || b.state.Done || len(b.state.Outboxes) != 1 {
		t.Fatal("offline leave")
	}
	files, err := filepath.Glob(filepath.Join(b.mailDir(), b.state.Outboxes[0], "*.json"))
	mustPlan(t, err)
	if len(files) != 1 {
		t.Fatal("missing durable notice", len(files))
	}
	raw, err := os.ReadFile(files[0])
	mustPlan(t, err)
	if strings.Contains(string(raw), "PrivateKey") || strings.Contains(string(raw), old) {
		t.Fatal("sensitive outbox")
	}
	if _, err = mesh.FlushWithdrawal(t.Context(), files[0]); err == nil {
		t.Fatal("false offline success")
	}
	t.Log("disconnected both peers and stopped relay; old identity inactive, notice retained")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- mesh.ServeLighthouse(ctx, filepath.Dir(h.file), addr, true) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	limit, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	waitStrict(t, limit, func() bool { return mesh.CheckLighthouse(limit, a.file) == nil })
	_, err = mesh.FlushWithdrawal(limit, files[0])
	mustPlan(t, err)
	mustPlan(t, a.b.start(sa.host.Node))
	la := a.hub.station.Load().link.(*meshLink)
	m, ok := la.ReadWithdrawal(limit, a.file, old)
	if !ok || m.Remove {
		t.Fatal("cannot read self departure")
	}
	tampered := m
	tampered.Remove = true
	if la.VerifyWithdrawal(old, tampered) {
		t.Fatal("changed signed action")
	}
	mustPlan(t, la.acceptWithdrawal(old, m))
	mustPlan(t, la.StageWithdrawal(a.mailDir(), a.file, m, true))
	ack, _ := filepath.Glob(filepath.Join(a.mailDir(), "*.ack.json"))
	if len(ack) != 1 {
		t.Fatal("ack absent")
	}
	_, err = mesh.FlushWithdrawal(limit, ack[0])
	mustPlan(t, err)
	ok, err = mesh.FlushWithdrawal(limit, files[0])
	mustPlan(t, err)
	if !ok || la.Pin(old) != "" || la.VerifyWithdrawal(old, m) {
		t.Fatal("receipt not collected or replay")
	}
	t.Log("relay + peer restart, notification verified, action tamper and replay rejected, signed receipt collected")
}
func TestMembershipRemove(t *testing.T) {
	_, addr, code := memberLight(t)
	a, b, c := memberWizard(t, addr, code), memberWizard(t, addr, code), memberWizard(t, addr, code)
	sa := memberJoin(t, a, "甲", "")
	sb := memberJoin(t, b, "乙", a.state.Offer)
	sc := memberJoin(t, c, "丙", a.state.Offer)
	la, lb, lc := sa.link.(*meshLink), sb.link.(*meshLink), sc.link.(*meshLink)
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	mustPlan(t, lc.introduceOwn(ctx, sa.host.Node, sb.host.Node))
	sc.desk.mu.Lock()
	ver := sc.desk.state.Choice.Version
	sc.desk.mu.Unlock()
	mustPlan(t, sc.chooseLeader(sb.host.Node, ver))
	id := sb.host.Node
	q := setupRequest{Op: "remove", Peer: id, Device: sa.host.Node, Pin: "bad"}
	if _, err := a.do(ctx, q); err == nil {
		t.Fatal("stale pin accepted")
	}
	_, err := sc.host.Share(ctx, id, "file", "", false, []byte("keep local bytes"))
	mustPlan(t, err)
	active := sc.transfers.start("sending", id, "文件", "发送", 20)
	active.advance(7)
	kept := sc.transfers.start("keep", id, "历史", "接收", 8)
	kept.finish(nil)
	sc.desk.mu.Lock()
	err = sc.desk.update(func(st *deskState) {
		st.Methods.Records = map[string]methodRecord{"method": {Body: "本机已保存内容", Grants: map[string]string{id: st.Allow[id], sa.host.Node: st.Allow[sa.host.Node]}}}
		st.Remote["held"] = planProgress{ID: "held", Phase: "running", planBinding: planBinding{Coordinator: id}, State: map[string]string{"writing": "running", "later": "queued"}}
	})
	sc.desk.mu.Unlock()
	mustPlan(t, err)
	q.Pin = la.Pin(id)
	_, err = a.do(ctx, q)
	mustPlan(t, err)
	waitStrict(t, ctx, func() bool { la.syncDepartures(ctx); return lc.Pin(id) == "" && sb.leaving.Load() })
	waitStrict(t, ctx, func() bool { return len(sc.host.List(id)) == 0 && sc.transfers.list()[1].Status == "共享已撤销" })
	active.finish(nil)
	if rows := sc.transfers.list(); rows[0].Status != "已完成" || rows[1].Status != "共享已撤销" || rows[1].Bytes != 7 {
		t.Fatal("stale transfer status")
	}
	sc.desk.mu.Lock()
	held := sc.desk.state.Interrupted["held"]
	r := sc.desk.state.Methods.Records["method"]
	clean := r.Body == "本机已保存内容" && r.Grants[id] == "" && r.Grants[sa.host.Node] != ""
	sc.desk.mu.Unlock()
	if !clean || held.Phase != "blocked" || held.State["writing"] != "uncertain" || held.State["later"] != "blocked" || held.Resumable {
		t.Fatal("lost state or stale grant", clean, held.Phase)
	}
	if err = lc.introduceOwn(ctx, sa.host.Node, id); err == nil {
		t.Fatal("resurrected peer")
	}
	t.Log("running + queued snapshots preserved, late success ignored, received copy retained, method grant revoked only for removed device")
	if lb.Pin(sa.host.Node) == "" {
		t.Fatal("test requires a stale endpoint")
	}
	if la.Pin(id) != "" || len(sc.host.List(id)) != 0 || sc.deskIndex().Choice.Node == id || len(lc.RevokedPeers()) != 1 {
		t.Fatal("stale grant/leader")
	}
	if _, err = a.do(ctx, q); err == nil {
		t.Fatal("stale remove accepted")
	}
	if _, err = lc.memberRPC(ctx, sa.host.Node, deskRequest{Action: "member.left", Worker: sc.host.Node, ID: sc.fingerprint}); err == nil {
		t.Fatal("indirect self eviction")
	}
	t.Log("three nodes: selected old leader removed, member tombstone converged, file grant dropped; replay, stale pin and indirect self-eviction rejected")
}

func TestMembershipOfflineRemoval(t *testing.T) {
	_, addr, code := memberLight(t)
	a, b := memberWizard(t, addr, code), memberWizard(t, addr, code)
	sa := memberJoin(t, a, "家里", "")
	sb := memberJoin(t, b, "外出", a.state.Offer)
	id := sb.host.Node
	b.b.stop()
	b.b.stop, b.b.running = nil, nil
	b.hub.station.Store(nil)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	_, err := a.do(ctx, setupRequest{Op: "remove", Device: sa.host.Node, Peer: id, Pin: sa.link.Pin(id)})
	mustPlan(t, err)
	go a.membershipLoop(ctx)
	mustPlan(t, b.b.start(id))
	go b.membershipLoop(ctx)
	waitStrict(t, ctx, func() bool { return b.hub.station.Load() == nil })
	b.b.mu.Lock()
	exited := !b.state.Done && b.b.running == nil && b.b.dir != b.root
	b.b.mu.Unlock()
	if !exited || sa.link.Pin(id) != "" {
		t.Fatal("offline removal ignored")
	}
	t.Log("offline target restarted, both automatic mailbox workers delivered eviction and returned target to network chooser")
}

func TestMembershipBridge(t *testing.T) {
	_, addr, code := memberLight(t)
	a := memberWizard(t, addr, code)
	sa := memberJoin(t, a, "桥接", "")
	la := sa.link.(*meshLink)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var rest []*station
	for _, name := range []string{"东", "南", "西", "北"} {
		peer := memberJoin(t, memberWizard(t, addr, code), name, a.state.Offer)
		rest = append(rest, peer)
		mustPlan(t, la.refresh(ctx, peer.host.Node))
	}
	if n := len(la.survivingPeers("")); n != len(rest) {
		t.Fatal("not all peers live", n)
	}
	_, err := a.do(ctx, setupRequest{Op: "leave", Device: sa.host.Node})
	mustPlan(t, err)
	waitStrict(t, ctx, func() bool {
		for _, p := range rest {
			if p.link.Pin(sa.host.Node) != "" {
				return false
			}
		}
		return true
	})
	edges := 0
	seen := map[string]bool{rest[0].host.Node: true}
	for range rest {
		edges = 0
		for _, p := range rest {
			for id := range p.ownerEpochs() {
				edges++
				if seen[p.host.Node] {
					seen[id] = true
				}
			}
		}
	}
	if len(seen) != len(rest) || edges != 2*(len(rest)-1) {
		t.Fatal("broken component", len(seen), edges)
	}
	t.Logf("star with %d leaves -> %d paired edges after bridge exit, 1 connected component", len(rest), edges/2)
}

func TestMembershipHandoff(t *testing.T) {
	owner := freshID("u-") + "/"
	wait := modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) { <-ctx.Done(); return "", ctx.Err() })
	boss := enrolledStation(t, owner+freshID("d-"), wait)
	client := enrolledStation(t, owner+freshID("d-"), wait)
	deskPair(t, boss, client)
	drainDesk(t, boss)
	if client.deskIndex().Choice.Node != boss.host.Node {
		mustPlan(t, client.chooseLeader(boss.host.Node, client.deskIndex().Choice.Version))
		drainDesk(t, client)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	text := "整理三次试验中各项目的差异"
	id, err := client.routePlan(ctx, planInput{Goal: text, Discover: true}, "untouched")
	mustPlan(t, err)
	defer func() {
		for _, s := range []*station{boss, client} {
			for _, p := range s.plans.list() {
				_ = s.plans.stop(p.ID)
			}
		}
	}()
	req := deskRequest{Action: "member.return", ID: id, Step: "换成另一项任务"}
	if _, err = client.link.(*meshLink).memberRPC(ctx, boss.host.Node, req); err == nil {
		t.Fatal("forged return accepted")
	}
	boss.leaving.Store(true)
	boss.retireWork(ctx, []string{client.host.Node})
	newID := "S-" + stampDesk([]string{"handoff", id})
	v := client.plans.get(newID)
	if v == nil {
		t.Fatal("missing return", boss.plans.get(id).snapshot().Phase)
	}
	req.Step = text
	_, err = client.link.(*meshLink).memberRPC(ctx, boss.host.Node, req)
	mustPlan(t, err)
	if len(client.plans.list()) != 1 || v.snapshot().Previous != id || v.snapshot().Goal != text {
		t.Fatal("wrong continuation")
	}
	t.Log("before-dispatch plan returned over mesh exactly once, modified goal rejected, duplicate deduplicated")
}

func TestMembershipAbandon(t *testing.T) {
	_, addr, code := memberLight(t)
	a, b, c := memberWizard(t, addr, code), memberWizard(t, addr, code), memberWizard(t, addr, code)
	sa := memberJoin(t, a, "甲", "")
	sc := memberJoin(t, c, "丙", "")
	_, err := b.do(t.Context(), setupRequest{Op: "join", Code: a.state.Offer})
	mustPlan(t, err)
	before := b.b.dir
	_, err = b.do(t.Context(), setupRequest{Op: "back"})
	mustPlan(t, err)
	sb := memberJoin(t, b, "乙", c.state.Offer)
	if before == b.b.dir || sb.host.Owner != sc.host.Owner || sb.host.Owner == sa.host.Owner || sb.link.Pin(sa.host.Node) != "" {
		t.Fatal("stale partial enrollment")
	}
	t.Log("abandoned join A before profile, joined C without reconfiguration or A pairing")
}

func TestMembershipExecuting(t *testing.T) {
	for _, op := range []string{"replaceLight", "remove"} {
		t.Run(op, func(t *testing.T) {
			_, addr, code := memberLight(t)
			_, newAddr, newCode := memberLight(t)
			ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
			defer cancel()
			var worker string
			started := make(chan struct{}, 1)
			release := make(chan struct{})
			var calls atomic.Int32
			a := memberWithModel(t, addr, code, modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
				if in.Role == "navigator" {
					return `{"steps":[{"id":"ledger","node":"` + worker + `","check":"核算"}]}`, nil
				}
				return `{"answer":"核对通过"}`, nil
			}))
			b := memberWithModel(t, addr, code, modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
				if calls.Add(1) == 1 {
					started <- struct{}{}
				}
				select {
				case <-ctx.Done():
					return "", ctx.Err()
				case <-release:
					return "核对通过", nil
				}
			}))
			sa := memberJoin(t, a, "司南", "")
			sb := memberJoin(t, b, "执行端", a.state.Offer)
			worker = sb.host.Node
			mustPlan(t, sa.link.refresh(ctx, worker))
			id, err := sa.startPlan(planInput{Goal: "核算展会账单", Peers: []string{worker}})
			mustPlan(t, err)
			defer sa.plans.stop(id)
			v := sa.plans.get(id)
			select {
			case <-started:
			case <-v.done:
				t.Fatal("worker never received step", v.snapshot().Answer)
			case <-ctx.Done():
				t.Fatal("admission")
			}
			req := setupRequest{Op: op, Device: sa.host.Node, Peer: worker, Pin: sb.fingerprint, Address: newAddr, Code: newCode}
			_, err = a.do(ctx, req)
			mustPlan(t, err)
			if op == "replaceLight" {
				req.Device = worker
				_, err = b.do(ctx, req)
				mustPlan(t, err)
			}
			close(release)
			select {
			case <-v.done:
			case <-ctx.Done():
				t.Fatal("stuck", v.snapshot().Phase)
			}
			p := v.snapshot()
			t.Logf("op=%s worker_calls=%d phase=%s resumable=%t", op, calls.Load(), p.Phase, p.Resumable)
			if calls.Load() != 1 || op == "replaceLight" && p.Phase != "completed" || op == "remove" && p.Phase != "blocked" {
				t.Fatal("lost or replayed work", p.Answer)
			}
		})
	}
}

func TestMembershipRemoveBridgeAndRestart(t *testing.T) {
	_, addr, code := memberLight(t)
	a, b, c := memberWizard(t, addr, code), memberWizard(t, addr, code), memberWizard(t, addr, code)
	mid := memberJoin(t, b, "中间节点", "")
	sa := memberJoin(t, a, "终端", b.state.Offer)
	sc := memberJoin(t, c, "终端", b.state.Offer)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	mustPlan(t, mid.link.refresh(ctx, sa.host.Node))
	mustPlan(t, mid.link.refresh(ctx, sc.host.Node))
	if sa.link.Pin(sc.host.Node) != "" {
		t.Fatal("needs a sole bridge")
	}
	_, err := a.do(ctx, setupRequest{Op: "remove", Peer: mid.host.Node, Device: sa.host.Node, Pin: mid.fingerprint})
	mustPlan(t, err)
	go b.membershipLoop(ctx)
	waitStrict(t, ctx, func() bool {
		sa.link.(*meshLink).syncDepartures(ctx)
		return sc.link.Pin(mid.host.Node) == "" && b.hub.station.Load() == nil
	})
	if sa.link.Pin(sc.host.Node) != sc.fingerprint || sc.link.Pin(sa.host.Node) != sa.fingerprint {
		t.Fatal("disconnect after forced bridge retirement")
	}
	a.b.stop()
	a.b.stop, a.b.running = nil, nil
	mustPlan(t, a.b.start(sa.host.Node))
	fresh := a.hub.station.Load()
	if fresh.link.Pin(mid.host.Node) != "" || fresh.link.Pin(sc.host.Node) != sc.fingerprint || !fresh.link.(*meshLink).retired(mid.host.Node) || fresh.deskIndex().Choice.Node == mid.host.Node {
		t.Fatal("stale bridge after restart")
	}
	t.Log("same display names, sole bridge evicted, survivor fingerprints match after restart, old coordinator remains revoked")
}
