//go:build mesh

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestDirectoryGrantPeripheralChanges(t *testing.T) {
	devices := []c.Peripheral{{Ref: "a", Online: true, CheckedAt: 7}, {Ref: "b"}}
	grant := bridge.Share{ID: "one", Profile: &c.Resources{Devices: devices}}
	initial := directoryGrantKey(grant)
	if devices[0].CheckedAt != 7 {
		t.Fatal("directory modified the grant")
	}
	devices[0].CheckedAt, devices[0].LastValidAt = 8, 8
	if directoryGrantKey(grant) != initial {
		t.Fatal("sampling timestamps must not trigger announcements")
	}
	devices[0].Busy = true
	if directoryGrantKey(grant) == initial {
		t.Fatal("missed busy state")
	}
	devices[0].Busy, devices[0].Online = false, false
	if directoryGrantKey(grant) == initial {
		t.Fatal("missed offline state")
	}
	devices[0].Online = true
	grant.Profile.Devices = devices[:1]
	if directoryGrantKey(grant) == initial {
		t.Fatal("missed withdrawal of a single peripheral")
	}
}

func findSparse(t *testing.T, s *station, tag string) discoveryResult {
	t.Helper()
	body, _ := json.Marshal(searchSpec{Kind: "plan", Tags: []string{tag}})
	r, err := s.action(t.Context(), request{Op: "discover", Payload: body})
	mustPlan(t, err)
	return r.(discoveryResult)
}
func TestSparseIntroduction(t *testing.T) {
	var calls atomic.Int32
	m := modelFunc(func(context.Context, rhyax.Input) (string, error) { calls.Add(1); return "unexpected", nil })
	a, b, d := planNode(t, "a", m), planNode(t, "b", m), planNode(t, "c", m)
	pairPlan(t, a, b)
	pairPlan(t, b, d)
	ctx := t.Context()
	if got := findSparse(t, a, "finance"); got.Status != "denied" || len(got.Hints) != 0 {
		t.Fatal(got)
	}
	grant, err := d.action(ctx, request{Op: "allowIntro", Peer: "lab/b", Tags: []string{"finance"}})
	mustPlan(t, err)
	if got := findSparse(t, a, "finance"); len(got.Hints) != 1 || got.Hints[0].Node != "lab/c" || got.Hints[0].Status != "needs_pairing" {
		t.Fatal(got)
	}
	if a.link.Pin("lab/c") != "" {
		t.Fatal("introduction paired a peer")
	}
	var elapsed []time.Duration
	for range 20 {
		start := time.Now()
		got := findSparse(t, a, "finance")
		elapsed = append(elapsed, time.Since(start))
		if len(got.Hints) != 1 || got.Hints[0].Node != "lab/c" {
			t.Fatal("miss", got)
		}
	}
	slices.Sort(elapsed)
	t.Logf("two-hop 20/20 p50=%v p95=%v", elapsed[9], elapsed[18])
	if _, err := a.startPlan(planInput{Goal: settlement, Peers: []string{"lab/c"}}); err == nil {
		t.Fatal("unpaired execution")
	}
	l := a.link.(*meshLink)
	q := relayQuery{rand.Text(), []string{"finance"}, 2, 1, time.Now().Add(time.Second).UnixMilli()}
	for i := 1; i >= 0; i-- {
		var x relayAnswer
		mustPlan(t, l.control(ctx, "lab/b", "directory.find", q, &x))
		if len(x.Matches) != i {
			t.Fatal("duplicate request forwarded", x)
		}
	}
	q.Until = time.Now().Add(-time.Second).UnixMilli()
	var x relayAnswer
	mustPlan(t, l.control(ctx, "lab/b", "directory.find", q, &x))
	if x.Status != "expired" {
		t.Fatal(x)
	}
	d.host.Revoke(grant.(bridge.Share).ID)
	if got := findSparse(t, a, "finance"); len(got.Hints) > 0 {
		t.Fatal("revoked introduction", got)
	}
	pairPlan(t, a, d)
	if got := a.available(ctx, "test", map[string]string{"lab/c": a.link.Pin("lab/c")}); len(got) > 0 || calls.Load() != 0 {
		t.Fatal("execution without a grant")
	}
	g, err := d.host.AllowPlan(ctx, "lab/a", []string{"finance"})
	mustPlan(t, err)
	d.link.maintain(ctx)
	a.link.maintain(ctx)
	if got := findSparse(t, a, "finance"); len(got.Hints) != 1 || got.Hints[0].Status != "ready" {
		t.Fatal(got)
	}
	d.host.Revoke(g.ID)
	d.link.maintain(ctx)
	a.link.maintain(ctx)
	for _, p := range a.link.localPeers().Peers {
		if len(p.Shares) > 0 {
			t.Fatal("stale offer after revoke")
		}
	}
	if got := a.available(ctx, "test", map[string]string{"lab/c": a.link.Pin("lab/c")}); len(got) > 0 || calls.Load() != 0 {
		t.Fatal("execution after revocation")
	}
}

func TestSparseBusyStreamThenColdRedial(t *testing.T) {
	a, b := planNode(t, "sender", modelFunc(hold)), planNode(t, "reader", modelFunc(hold))
	pairPlan(t, a, b)
	l := b.link.(*meshLink)
	ctx := t.Context()
	body := bytes.Repeat([]byte("data"), bridge.ChunkSize)
	file, err := a.host.Share(ctx, b.host.Node, "file", "", false, body)
	mustPlan(t, err)
	a.link.maintain(ctx)
	l.maintain(ctx)
	// A live file offer alone should never create a business connection.
	if got := l.localPeers(); got.Stats.Dials != 0 || len(got.Peers[0].Shares) != 1 {
		t.Fatal(got)
	}
	o := c.StreamOpen{StreamID: rand.Text(), Kind: c.StreamArtifact, From: a.host.Node, To: b.host.Node, TaskID: file.Task, OperationID: file.ID, AttemptID: file.ID, GrantRef: file.ID, ViewVersion: file.ViewVersion, ExpiresAt: file.Expires, Artifact: file.Artifact, ChunkSize: bridge.ChunkSize}
	reader, err := l.OpenArtifact(ctx, o, 0)
	mustPlan(t, err)
	var got []byte
	for {
		l.pool.reap(time.Now().Add(time.Hour))
		part, err := reader.Next(ctx)
		mustPlan(t, err)
		got = append(got, part.Data...)
		if part.Final {
			break
		}
	}
	_ = reader.Close()
	if !bytes.Equal(got, body) || l.localPeers().Stats.FileBytes != int64(len(body)) {
		t.Fatal("stream corrupted or undercounted")
	}
	l.pool.reap(time.Now().Add(time.Minute))
	if l.localPeers().Stats.Evictions != 1 {
		t.Fatal("one-off transfer retained")
	}
	l.pool.mu.Lock()
	l.pool.history[a.host.Node].synced = time.Now().Add(-time.Minute)
	l.pool.mu.Unlock()
	if len(l.localPeers().Peers[0].Shares) != 0 {
		t.Fatal("expired snapshot visible")
	}
	mustPlan(t, l.refresh(ctx, a.host.Node))
	if len(l.localPeers().Peers[0].Shares) != 1 {
		t.Fatal("valid grant missing after revalidation")
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			_, release, err := l.acquire(ctx, a.host.Node)
			if err != nil {
				t.Error(err)
				return
			}
			release()
		})
	}
	wg.Wait()
	if l.localPeers().Stats.Dials != 2 {
		t.Fatal("concurrent redial not coalesced")
	}
}

func TestSparsePressureAndProtection(t *testing.T) {
	a := planNode(t, "owner", modelFunc(hold))
	l := a.link.(*meshLink)
	p := l.pool
	p.mu.Lock()
	p.policy.low = 2
	p.policy.high = 3
	p.mu.Unlock()
	for _, id := range []string{"one", "two", "three", "four", "five"} {
		pairPlan(t, a, planNode(t, id, modelFunc(hold)))
		_, err := l.session(t.Context(), "lab/"+id)
		mustPlan(t, err)
	}
	_, release, err := l.acquire(t.Context(), "lab/two")
	mustPlan(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p.record(context.WithValue(ctx, planLifetime{}, ctx.Done()), "lab/one", false, 1, c.Receipt{}, nil)
	p.reap(time.Now().Add(20 * time.Second))
	snap := l.localPeers()
	if snap.Stats.Evictions != 3 || snap.Stats.Reused == 0 {
		t.Fatalf("%+v", snap)
	}
	for _, v := range snap.Peers {
		if v.Connected != (v.Node == "lab/one" || v.Node == "lab/two") {
			t.Fatal(v)
		}
	}
	release()
	cancel()
	p.reap(time.Now().Add(time.Hour))
	snap = l.localPeers()
	if snap.Stats.Evictions != 5 || len(snap.Peers) != 5 {
		t.Fatal(snap)
	}
	_, err = l.session(t.Context(), "lab/one")
	mustPlan(t, err)
	if l.localPeers().Stats.Dials != 6 {
		t.Fatal("idle session not re-established")
	}
}

func TestSparseBackboneReplacement(t *testing.T) {
	a := planNode(t, "desk", modelFunc(hold))
	l := a.link.(*meshLink)
	p := l.pool
	p.mu.Lock()
	p.policy.low, p.policy.high = 2, 2
	p.mu.Unlock()
	peers := map[string]*station{}
	for _, name := range []string{"east", "west", "south", "archive"} {
		b := planNode(t, name, modelFunc(hold))
		pairPlan(t, a, b)
		id := b.host.Node
		peers[id] = b
		if name == "archive" {
			continue
		}
		_, err := l.session(t.Context(), id)
		mustPlan(t, err)
		// Two independent task lifetimes. Repeated receipt checks inside
		// either one must not turn a single task into a high-frequency peer.
		for range 2 {
			ctx, cancel := context.WithCancel(t.Context())
			ctx = context.WithValue(ctx, planLifetime{}, ctx.Done())
			for range 10 {
				p.record(ctx, id, false, 0, c.Receipt{}, nil)
			}
			cancel()
		}
	}
	p.reap(time.Now().Add(50 * time.Second))
	var lost, spare string
	for _, peer := range l.localPeers().Peers {
		if peer.Node == "lab/archive" {
			continue
		}
		if peer.Connected {
			lost = peer.Node
		} else {
			spare = peer.Node
		}
	}
	if lost == "" || spare == "" {
		t.Fatal("missing active or spare")
	}
	start := time.Now()
	mustPlan(t, peers[lost].link.(*meshLink).Node.Close())
	for {
		p.mu.Lock()
		down := p.peers[lost] == nil
		p.mu.Unlock()
		if down {
			break
		}
		if time.Since(start) > 3*time.Second {
			t.Fatal("disconnect not observed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	l.maintain(t.Context())
	for _, peer := range l.localPeers().Peers {
		switch peer.Node {
		case spare:
			if !peer.Connected {
				t.Fatal("no replacement", peer)
			}
		case lost:
			if peer.Tier != "cooldown" {
				t.Fatal("retry storm", peer)
			}
		case "lab/archive":
			if peer.Connected || peer.ObservedAt != 0 {
				t.Fatal("archive woken")
			}
		}
	}
	t.Logf("lost %s, restored via %s after %v", lost, spare, time.Since(start))
	mustPlan(t, l.RevokePeer(spare))
	l.maintain(t.Context())
	if l.Pin(spare) != "" || slices.ContainsFunc(l.localPeers().Peers, func(v localPeer) bool { return v.Node == spare }) {
		t.Fatal("revocation ignored")
	}
}

const sparseExtra = "补充一项，请财务按两店合计净收入的 3% 另算一次平台手续费，给出扣费后剩余毛利金额。原有结算和目标判断保留。"

func sparseTrial(t *testing.T, factory func(string) rhyax.Model, full, live bool) planProgress {
	t.Helper()
	ctx := t.Context()
	var nodes []*station
	for _, name := range []string{"sinan", "east", "west", "finance", "archive"} {
		nodes = append(nodes, planNode(t, name, factory(name)))
	}
	a, e, w, f, z := nodes[0], nodes[1], nodes[2], nodes[3], nodes[4]
	// A small graph. The archive has a single pairing in the sparse case.
	pairPlan(t, a, e)
	pairPlan(t, e, f)
	pairPlan(t, e, z)
	if full {
		for i, s := range nodes {
			for _, p := range nodes[i+1:] {
				if s.link.Pin(p.host.Node) == "" {
					pairPlan(t, s, p)
				}
			}
		}
	}
	for range 12 {
		for _, s := range nodes {
			s.link.maintain(ctx)
			_, err := s.action(ctx, request{Op: "network"})
			mustPlan(t, err)
			_ = s.promptDirectory(s.link.localPeers())
			if stats := s.link.localPeers().Stats; stats != (networkCounters{}) {
				t.Fatal("idle traffic", stats)
			}
		}
	}
	if !full {
		_, err := f.action(ctx, request{Op: "allowIntro", Peer: e.host.Node, Tags: []string{"财务"}})
		mustPlan(t, err)
		// The unpaired name alone has no execution authority.
		e.link.maintain(ctx)
		f.link.maintain(ctx)
		e.link.maintain(ctx)
		start := time.Now()
		found := findSparse(t, a, "财务")
		if len(found.Hints) != 1 || found.Hints[0].Node != f.host.Node || found.Hints[0].Status != "needs_pairing" {
			t.Fatal(found)
		}
		t.Logf("two-hop introduction=%v", time.Since(start))
		// Separate explicit owner-approved pairing, never automatic in production.
		pairPlan(t, a, f)
		pairPlan(t, a, w)
		pairPlan(t, w, f)
	}
	tags := []string{"东店", "西店", "财务"}
	for i, s := range nodes[1:4] {
		_, err := s.action(ctx, request{Op: "allowPlan", Peer: a.host.Node, PeerReads: true, Tags: []string{tags[i]}})
		mustPlan(t, err)
		s.link.maintain(ctx)
	}
	a.link.maintain(ctx)
	var ids []string
	for _, tag := range tags {
		start := time.Now()
		found := findSparse(t, a, tag)
		if len(found.Hints) != 1 || found.Hints[0].Status != "ready" {
			t.Fatal(tag, found)
		}
		ids = append(ids, found.Hints[0].Node)
		t.Logf("ready %s in %v", found.Hints[0].Node, time.Since(start))
	}
	metrics := &dockTrace{start: time.Now(), nodes: map[string]*station{}}
	for _, s := range nodes {
		metrics.nodes[s.host.Node] = s
		s.link = &dockWire{s.link, metrics}
	}
	life, stop := context.WithCancel(ctx)
	var watchers sync.WaitGroup
	for _, s := range nodes {
		watchers.Go(func() { s.watch(life) })
	}
	defer func() { stop(); watchers.Wait() }()
	start := time.Now()
	id, err := a.startPlan(planInput{Goal: settlement, Peers: ids})
	mustPlan(t, err)
	v := a.plans.get(id)
	defer v.cancel()
	clock := time.NewTicker(40 * time.Millisecond)
	defer clock.Stop()
	limit := time.After(5 * time.Minute)
	changed := false
	for {
		select {
		case <-limit:
			t.Fatal("timeout", v.snapshot().Events)
		case <-clock.C:
			if !live || changed {
				continue
			}
			snap := v.snapshot()
			if snap.Phase != "running" || len(snap.Steps) == 0 {
				continue
			}
			step := snap.Steps[len(snap.Steps)-1].ID
			for _, st := range snap.Steps {
				if st.Node == f.host.Node {
					step = st.ID
					break
				}
			}
			raw, _ := json.Marshal(bridge.PlanEdit{ID: "fee-update", Kind: "continue", Revision: snap.Revision, Step: step, Text: sparseExtra})
			_, err := a.action(ctx, request{Op: "editPlan", ID: id, Payload: raw})
			if err != nil && !errors.Is(err, c.ErrConflict) {
				t.Fatal(err)
			}
			changed = err == nil
			if changed {
				t.Logf("added at %v on %s", time.Since(start), step)
			}
		case <-v.done:
			snap := v.snapshot()
			t.Logf("full=%v elapsed=%v phase=%s revision=%d steps=%v answer=%s", full, time.Since(start), snap.Phase, snap.Revision, snap.Steps, snap.Answer)
			metrics.mu.Lock()
			t.Logf("direct reads=%d bytes=%d inline dependency bytes=%d", metrics.reads, metrics.bytes, metrics.inline)
			if metrics.reads == 0 || metrics.inline > 0 || metrics.bad {
				t.Error("no direct transfer or duplicate inline data")
			}
			metrics.mu.Unlock()
			for _, s := range nodes {
				net := s.link.localPeers()
				t.Logf("%s paired=%d stats=%+v", s.host.Node, len(net.Peers), net.Stats)
				if s == z && net.Stats != (networkCounters{}) {
					t.Error("archive active")
				}
				if slices.ContainsFunc(net.Peers, func(p localPeer) bool { return p.Node == z.host.Node && (p.Connected || p.ObservedAt != 0) }) {
					t.Error("archive contacted")
				}
			}
			if snap.Phase != "completed" || live && (!changed || snap.Revision < 2) {
				t.Fatal(snap.Events)
			}
			return snap
		}
	}
}
func TestSparseSettlement(t *testing.T) {
	for _, full := range []bool{false, true} {
		sparseTrial(t, func(name string) rhyax.Model {
			return modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
				switch in.Role {
				case "navigator":
					if strings.Contains(in.Goal, "平台手续费") {
						return `{"steps":[{"id":"fee","node":"lab/finance","check":"fee","depends":["fin"]}]}`, nil
					}
					return `{"steps":[{"id":"east","node":"lab/east","check":"E"},{"id":"west","node":"lab/west","check":"W"},{"id":"fin","node":"lab/finance","check":"combine","depends":["east","west"]}]}`, nil
				case "reconcile":
					return `{"answer":"ok"}`, nil
				}
				if name == "finance" && strings.Contains(in.Goal, strings.Repeat("f", 676)) {
					return "fee-total", nil
				}
				if name == "finance" && (!strings.Contains(in.Goal, "east-total") || !strings.Contains(in.Goal, "west-total")) {
					return "", errors.New("missing input")
				}
				if name == "finance" {
					return strings.Repeat("f", 676), nil
				}
				return name + "-total", nil
			})
		}, full, true)
	}
}
