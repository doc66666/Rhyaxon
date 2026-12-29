//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func testCard(s *station, name string) {
	s.card.mu.Lock()
	s.card.approved.Name = name
	s.card.approved.Version = 1
	s.card.mu.Unlock()
}
func wait33(t *testing.T, a *station, id string) planProgress {
	t.Helper()
	v := a.plans.get(id)
	v.mu.Lock()
	done := v.done
	v.mu.Unlock()
	select {
	case <-done:
	case <-time.After(22 * time.Second):
		v.cancel()
		t.Fatal("stalled", v.snapshot())
	}
	p := v.snapshot()
	t.Logf("phase=%s steps=%v results=%v answer=%s", p.Phase, p.Steps, p.Partial, p.Answer)
	return p
}
func TestIssue33Routing(t *testing.T) {
	for _, mode := range []string{"three", "two", "busy", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			var local, remote, server, drafts atomic.Int32
			a := planNode(t, "a", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
				switch in.Role {
				case "navigator":
					drafts.Add(1)
					if !strings.Contains(in.Goal, "assignments") {
						return "", errors.New("missing bindings")
					}
					if mode == "invalid" || drafts.Load() == 1 {
						return `{"steps":[{"id":"all","node":"lab/c","check":"everything"}]}`, nil
					}
					if mode == "three" {
						return `{"steps":[{"id":"write","node":"lab/a","check":"本机完成"},{"id":"check","node":"lab/b","check":"云电脑验收","depends":["write"]},{"id":"publish","node":"lab/c","check":"云服务器完成代码部署","depends":["check"]}]}`, nil
					}
					return `{"steps":[{"id":"write","node":"lab/b","check":"云电脑完成博客代码"},{"id":"publish","node":"lab/c","check":"云服务器部署","depends":["write"]}]}`, nil
				case "reconcile":
					return `{"answer":"done"}`, nil
				default:
					local.Add(1)
					return "local", nil
				}
			}))
			b := planNode(t, "b", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
				if in.Goal == "hold" {
					return hold(ctx, in)
				}
				remote.Add(1)
				return "remote", nil
			}))
			d := planNode(t, "c", modelFunc(func(context.Context, rhyax.Input) (string, error) { server.Add(1); return "published", nil }))
			testCard(a, "4060笔记本")
			testCard(b, "云电脑-验收")
			testCard(d, "Ubuntu 云服务器")
			grantPlan(t, a, b, "work")
			grantPlan(t, a, d, "work")
			for _, id := range []string{"lab/b", "lab/c"} {
				mustPlan(t, a.link.refresh(t.Context(), id))
			}
			l := a.link.(*meshLink)
			l.pool.mu.Lock()
			l.pool.history["lab/b"].retry = time.Now().Add(15 * time.Second)
			l.pool.mu.Unlock()
			goal := "让云电脑完成博客代码，云服务器部署！是两台机器，别搞错了！"
			if mode == "three" {
				goal = "完成一个博客demo，本机完成，云电脑验收，云服务器完成代码部署"
			}
			var release context.CancelFunc
			if mode == "busy" {
				ctx, cancel := context.WithCancel(t.Context())
				release = cancel
				defer cancel()
				limit := 2
				_, err := b.engine.Send(rhyax.Command{Op: "axonLimit", AxonLimit: &limit})
				mustPlan(t, err)
				for b.engine.FreeSlots() > 0 {
					_, err := b.engine.NewPlanLane().Start(ctx, "delegate", "test", "hold")
					mustPlan(t, err)
				}
			}
			id, err := a.startPlan(planInput{Goal: goal, Discover: true})
			mustPlan(t, err)
			if mode == "busy" {
				v := a.plans.get(id)
				for until := time.Now().Add(8 * time.Second); ; {
					p := v.snapshot()
					if p.State["write"] == "queued" && strings.Contains(strings.Join(p.Events, " "), "等待空闲 Axon") {
						break
					}
					if time.Now().After(until) || p.Phase == "blocked" {
						t.Fatalf("expected live queue: %+v", p)
					}
					time.Sleep(20 * time.Millisecond)
				}
				// Hold longer than the old missing-peer timeout.
				time.Sleep(6 * time.Second)
				if p := v.snapshot(); p.State["write"] != "queued" || p.Phase == "blocked" {
					t.Fatal(p)
				}
				if remote.Load()+local.Load()+server.Load() != 0 {
					t.Fatal("executed without capacity")
				}
				release()
			}
			p := wait33(t, a, id)
			if mode == "invalid" {
				if !p.Resumable || p.Phase != "blocked" || remote.Load()+local.Load()+server.Load() != 0 {
					t.Fatalf("unexpected dispatch %+v", p)
				}
				return
			}
			want := int32(0)
			if mode == "three" {
				want = 1
			}
			if p.Phase != "completed" || remote.Load() != 1 || server.Load() != 1 || local.Load() != want || drafts.Load() != 2 {
				t.Fatalf("wrong owners local=%d remote=%d server=%d drafts=%d events=%v", local.Load(), remote.Load(), server.Load(), drafts.Load(), p.Events)
			}
			if len(a.host.List(a.host.Node)) != 0 {
				t.Fatal("local executor exposed to discovery")
			}
			for _, st := range p.Steps {
				if !st.Pinned {
					t.Fatal("lost assignment")
				}
			}
		})
	}
}
func TestIssue33Timing(t *testing.T) {
	p := newPeerPool()
	defer p.close()
	k := controlKey{op: "directory.pulse", relay: true}
	now := time.Now()
	p.observeControlLocked("B", "pin", k, now.Add(-1400*time.Millisecond), nil)
	r := p.history["B"]
	if r.budget(k, time.Second, now) < 4*time.Second {
		t.Fatal("sample ignored")
	}
	// Launch both probes after the successful observation. A failure
	// started before r.seen is deliberately ignored, even on a slow host.
	parallel := time.Now()
	p.observeControlLocked("B", "pin", k, parallel, context.DeadlineExceeded)
	p.observeControlLocked("B", "pin", k, parallel, context.DeadlineExceeded)
	if !r.connected || r.suspectSince.IsZero() {
		t.Fatal("parallel misses counted twice")
	}
	p.observeControlLocked("B", "pin", k, time.Now(), nil)
	if !r.suspectSince.IsZero() {
		t.Fatal("success did not clear suspicion")
	}
	p.observeControlLocked("B", "pin", k, time.Now(), c.ErrOffline)
	r.suspectSince = time.Now().Add(-time.Second)
	p.observeControlLocked("B", "pin", k, time.Now(), c.ErrOffline)
	if r.connected || r.failures != 1 {
		t.Fatal("actual loss hidden")
	}
	if len(p.recordFor("B", "new pin").estimates) > 0 {
		t.Fatal("pairing epoch leak")
	}
	t.Log("two simultaneous timeouts -> suspect; success -> online; repeated independent failures -> offline")
}
func TestIssue33OptionalMiss(t *testing.T) {
	a := planNode(t, "a", offline{})
	v := &voyage{view: planProgress{ID: "probe"}, recovery: continuation{Pins: map[string]string{"lab/a": "test"}}}
	tool := a.planLookup(v, true, nil, func(found []candidate, err error) ([]c.Resources, error) { return nil, err })
	out, err := tool.Run(t.Context(), json.RawMessage(`{"needs":["sensor.temperature"]}`))
	if err != nil || !strings.Contains(out, "unmatched") {
		t.Fatal(out, err)
	}
	t.Log(out)
}

func TestIssue33SelectiveTwoHop(t *testing.T) {
	ctx := t.Context()
	owner := freshID("u-")
	node := func(name string) *station {
		s := enrolledStation(t, owner+"/"+freshID("d-"), modelFunc(func(context.Context, rhyax.Input) (string, error) { return "ok", nil }))
		mustPlan(t, s.defaultCard())
		testCard(s, name)
		return s
	}
	hub, leader, dst, idle := node("4060笔记本"), node("云电脑-验收"), node("Ubuntu 云服务器"), node("移动设备")
	for _, peer := range []*station{leader, dst, idle} {
		inv, err := hub.action(ctx, request{Op: "inviteOwn"})
		mustPlan(t, err)
		raw, _ := json.Marshal(inv)
		receipt, err := peer.action(ctx, request{Op: "accept", Payload: raw})
		mustPlan(t, err)
		data, _ := json.Marshal(receipt)
		_, err = hub.action(ctx, request{Op: "complete", Payload: data})
		mustPlan(t, err)
		mustPlan(t, hub.link.refresh(ctx, peer.host.Node))
	}
	for _, p := range []*station{dst, idle, leader} {
		l := p.link.(*meshLink)
		mustPlan(t, l.refresh(ctx, hub.host.Node))
		l.maintainMap(ctx)
	}
	link := leader.link.(*meshLink)
	deadline := time.Now().Add(12 * time.Second)
	for {
		net := leader.deviceNetwork()
		link.projectMap(&net)
		found := false
		for _, row := range net.Topology {
			if row.ID == mapKey(dst.host.Node) && row.Hops == 2 && row.Name == "Ubuntu 云服务器" {
				found = true
			}
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no two-hop row", net.Topology)
		}
		link.maintainMap(ctx)
		time.Sleep(180 * time.Millisecond)
	}
	if len(leader.ownerEpochs()) != 1 {
		t.Fatal("preconnected all nodes")
	}
	v := &voyage{view: planProgress{ID: "two-hop", Goal: "让笔记本完成代码开发，服务器完成部署"}}
	mustPlan(t, leader.resolveTargets(ctx, v))
	if len(v.targets) != 2 || v.targets[dst.host.Node] == "" || v.targets[hub.host.Node] == "" || leader.planPin(idle.host.Node) != "" {
		t.Fatal("wrong scope", v.targets)
	}
	roster := leader.knownPlan(ctx, v)
	mustPlan(t, leader.checkTargets(v, roster))
	if len(leader.ownerEpochs()) != 2 {
		t.Fatal("unexpected full mesh")
	}
	t.Log("4 stations, 1 intermediary, 2 named workers verified, unrelated fourth node remains unpaired")
}

func TestIssue33Scope(t *testing.T) {
	a := map[string]string{"a": "4060笔记本", "b": "云电脑-验收", "c": "Ubuntu 云服务器"}
	got, err := namedRoles("本机完成，云电脑验收，云服务器部署", "a", a)
	if err != nil || len(got) != 3 || got["a"] != "本机完成" {
		t.Fatal(got, err)
	}
	got, err = namedRoles("不要让云电脑验收，服务器部署", "a", a)
	if err != nil || len(got) != 1 || got["c"] == "" {
		t.Fatal(got, err)
	}
	a["d"] = "另一个 服务器"
	if _, err := namedRoles("让服务器部署", "a", a); !errors.Is(err, errAwaitPeer) {
		t.Fatal("ambiguous role dispatched")
	}
	if len(eligible(nil, c.PlanStep{Node: "a", Pinned: true}, time.Now())) != 0 {
		t.Fatal("no eligible candidates")
	}
}

func TestIssue33RealDisconnect(t *testing.T) {
	a := planNode(t, "left", offline{})
	b := planNode(t, "right", offline{})
	grantPlan(t, a, b, "work")
	mustPlan(t, a.link.refresh(t.Context(), b.host.Node))
	if !a.link.localPeers().Peers[0].Online {
		t.Fatal("no initial authentication")
	}
	l := a.link.(*meshLink)
	pin := l.Pin(b.host.Node)
	mustPlan(t, b.link.Close())
	start := time.Now()
	if l.probeOffline(t.Context(), b.host.Node, pin) {
		t.Fatal("single missed response marked offline")
	}
	if peer := l.localPeers().Peers[0]; !peer.Online || len(peer.Shares) == 0 {
		t.Fatal("early loss", peer.Route)
	}
	time.Sleep(550 * time.Millisecond)
	if !l.probeOffline(t.Context(), b.host.Node, pin) {
		t.Fatal("repeated failure hidden")
	}
	if peer := l.localPeers().Peers[0]; peer.Online || len(peer.Shares) > 0 {
		t.Fatal("stale presence", peer.Route)
	}
	t.Logf("listener closed, first failure kept fresh grant, second confirmed offline after %v", time.Since(start))
}
func TestIssue33Benefit(t *testing.T) {
	now := time.Now()
	worker := func(id, route string) candidate {
		return candidate{Resources: c.Resources{Node: id, Route: route, Slots: 1, CPU: 2, Online: true, Subject: "lab", Fingerprint: "pin", Expires: now.Add(time.Minute)}}
	}
	peers := []candidate{worker("a", "relay"), worker("b", "direct")}
	if picks := eligible(peers, c.PlanStep{}, now); len(picks) != 2 || picks[0].Node != "b" {
		t.Fatal("no direct tie break", picks)
	}
	peers[0].linkBenefit = 5
	if picks := eligible(peers, c.PlanStep{}, now); len(picks) != 2 || picks[0].Node != "a" {
		t.Fatal("no warm-state tie break")
	}
	if picks := eligible(peers, c.PlanStep{Node: "b", Pinned: true}, now); len(picks) != 1 || picks[0].Node != "b" {
		t.Fatal("benefit overrode binding")
	}
}
