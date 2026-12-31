//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func memoryModel() rhyax.Model {
	var n atomic.Int32
	return modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		var w bridge.TextWork
		if json.Unmarshal([]byte(in.Goal), &w) != nil || w.Swarm == nil {
			return "", c.ErrInvalid
		}
		switch n.Add(1) {
		case 1:
			return `{"action":"find","text":"找测温","needs":["sensor.temperature"]}`, nil
		case 2:
			// The roster also includes the coordinator and other execution peers.
			var node string
			for _, peer := range w.Swarm.Peers {
				if slices.Contains(peer.Samples, "lab07.S5") {
					if node != "" {
						return "", c.ErrInvalid
					}
					node = peer.Node
				}
			}
			if node == "" {
				return "", c.ErrInvalid
			}
			return fmt.Sprintf(`{"action":"gather","text":"取值","requests":[{"kind":"consult","node":"%s","question":"S5","requires":{"sample":"lab07.S5"}}]}`, node), nil
		default:
			if !strings.Contains(in.Goal, "31.4") {
				return "", c.ErrInvalid
			}
			return `{"action":"complete","text":"模拟 31.4，差 1.6"}`, nil
		}
	})
}

func TestRouteMemoryJourney(t *testing.T)    { runMemoryJourney(t, memoryModel(), false) }
func TestRouteMemoryWithdrawal(t *testing.T) { runMemoryJourney(t, memoryModel(), true) }
func runMemoryJourney(t *testing.T, model rhyax.Model, withdraw bool) {
	owner := freshID("u-")
	makeNode := func(tag string, m rhyax.Model) *station {
		n := enrolledStation(t, owner+"/"+freshID("d-"), m)
		survey := n.reviewCard()
		mustPlan(t, n.saveCard(profileDraft{Name: tag, Role: tag, Tags: []string{tag}, Tools: survey.Found}, survey.Scan))
		return n
	}
	a, r := makeNode("调度台", offline{}), makeNode("中转台", offline{})
	b, prior := makeNode("值班记录", model), makeNode("历史记录", memoryModel())
	source := makeNode("测温", offline{})
	for _, edge := range [][2]*station{{a, r}, {a, b}, {r, prior}, {r, source}, {prior, source}, {a, source}, {b, source}} {
		pairForProfile(t, edge[0], edge[1])
	}
	allow := func(n, issuer *station, refs ...string) bridge.Share {
		var g bridge.Share
		deskDo(t, n, request{Op: "allowSwarm", Peer: issuer.host.Node, Devices: refs}, &g)
		return g
	}
	probe, err := source.registerPoint(t.Context(), "S5")
	mustPlan(t, err)
	go source.peripherals.watch(t.Context())
	allow(prior, r)
	allow(source, r, probe.Ref)
	mustPlan(t, r.link.refresh(t.Context(), source.host.Node))
	run := func(n, entry *station, goal string) planProgress {
		return awaitSwarm(t, swarmStart(t, n, planInput{Swarm: true, Discover: true, Entry: entry.host.Node, Peers: []string{entry.host.Node}, Goal: goal}))
	}
	if p := run(r, prior, "记录 S5 模拟温度与 33 度的差值。"); p.Phase != "completed" {
		t.Fatal("history", p.Answer)
	}
	deskWait(t, "typed memory", func() bool { return slices.Contains(r.deskIndex().Experience, "温度测量") })
	deskDo(t, source, request{Op: "allowIntro", Peer: r.host.Node, Tags: []string{"测温"}}, nil)
	mustPlan(t, r.link.refresh(t.Context(), source.host.Node))
	grant := allow(source, a, probe.Ref)
	allow(b, a)
	mustPlan(t, a.link.refresh(t.Context(), b.host.Node))
	deskDo(t, a, request{Op: "routes.allow", Peer: r.host.Node}, nil)
	deskDo(t, r, request{Op: "routes.allow", Peer: a.host.Node}, nil)
	mustPlan(t, a.link.refresh(t.Context(), r.host.Node))
	order := a.link.(*meshLink).priority(searchSpec{Kind: "intro", Tags: []string{"sensor.temperature"}})
	if len(order) == 0 || order[0].Node != r.host.Node {
		t.Fatal("did not prioritize experience")
	}
	expected := source.host.Node
	if withdraw {
		source.host.Revoke(grant.ID)
		spare := makeNode("测温", offline{})
		pairForProfile(t, a, spare)
		pairForProfile(t, b, spare)
		sensor, err := spare.registerPoint(t.Context(), "S5")
		mustPlan(t, err)
		go spare.peripherals.watch(t.Context())
		allow(spare, a, sensor.Ref)
		expected = spare.host.Node
	}
	start := time.Now()
	p := run(a, b, "帮我核实 S5 最新模拟温度，距离 33°C 还有多少？给出读数和差值。")
	fmt.Printf("memory elapsed=%v withdrawn=%t steps=%d queries=%d intros=%d\n", time.Since(start), withdraw, len(p.Steps), a.link.localPeers().Stats.FindQueries, source.link.localPeers().Stats.Introductions)
	if p.Phase != "completed" || !strings.Contains(p.Answer, "31.4") || !strings.Contains(p.Answer, "1.6") || !strings.Contains(p.Answer, "模拟") || source.link.localPeers().Stats.Introductions == 0 {
		t.Fatal("journey", p.Answer)
	}
	reads := 0
	for _, st := range p.Steps {
		if st.Node != b.host.Node {
			reads++
			if st.Node != expected {
				t.Fatal("wrong provider")
			}
		}
	}
	if reads != 1 {
		t.Fatal("unexpected read count", reads)
	}
}

type busySampleLink struct {
	link
	provider      string
	offers, works atomic.Int32
}

func (l *busySampleLink) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if r.To == l.provider {
		if r.Capability == "swarm.offer" && l.offers.Add(1) == 1 {
			return c.Receipt{}, c.ErrConflict
		}
		if r.Capability == bridge.PlanCapability {
			l.works.Add(1)
		}
	}
	return l.link.Send(ctx, p, r)
}
func TestSwarmRetryUnaccepted(t *testing.T) {
	var turns atomic.Int32
	a := planNode(t, "origin", offline{})
	n := planNode(t, "north", offline{})
	b := planNode(t, "reader", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		switch turns.Add(1) {
		case 2:
			if !strings.Contains(in.Goal, "未接单") {
				return "", c.ErrInvalid
			}
		case 3:
			if !strings.Contains(in.Goal, "29.9") {
				return "", c.ErrInvalid
			}
			return `{"action":"complete","text":"模拟 29.9"}`, nil
		}
		return `{"action":"gather","text":"测温","requests":[{"kind":"consult","node":"lab/north","question":"S3","requires":{"sample":"lab07.S3"}}]}`, nil
	}))
	pairPlan(t, a, n)
	pairPlan(t, a, b)
	pairPlan(t, n, b)
	d, err := n.registerPoint(t.Context(), "S3")
	mustPlan(t, err)
	deskDo(t, n, request{Op: "allowSwarm", Peer: a.host.Node, Devices: []string{d.Ref}}, nil)
	deskDo(t, b, request{Op: "allowSwarm", Peer: a.host.Node}, nil)
	fault := &busySampleLink{link: a.link, provider: n.host.Node}
	a.link = fault
	p := awaitSwarm(t, swarmStart(t, a, planInput{Goal: "S3 最新温度", Swarm: true, Entry: b.host.Node, Peers: []string{b.host.Node, n.host.Node}}))
	if p.Phase != "completed" || fault.offers.Load() != 2 || fault.works.Load() != 1 || p.Answer != "模拟 29.9" {
		t.Fatal("retry did not converge", p.Phase)
	}
}

func TestSwarmHealthCheckDuringOffer(t *testing.T) {
	n := planNode(t, "north", offline{})
	dev, err := n.registerPoint(t.Context(), "S3")
	mustPlan(t, err)
	d := &n.peripherals
	check, err := d.acquire(dev.Ref, true)
	mustPlan(t, err)
	if d.snapshot()[0].Busy {
		t.Fatal("maintenance falsely advertised a busy worker")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if _, err = d.acquireRead(ctx, dev.Ref); err != context.DeadlineExceeded {
		t.Fatal("concurrent driver access", err)
	}
	mustPlan(t, d.release(check, nil, false))
	sample, err := n.sampleDevice(t.Context(), dev.Ref)
	mustPlan(t, err)
	if sample.Value == nil || *sample.Value != 29.9 {
		t.Fatal("sample lost", sample)
	}
	check, err = d.acquire(dev.Ref, true)
	mustPlan(t, err)
	_ = d.release(check, c.ErrOffline, false)
	if _, err = d.acquireRead(t.Context(), dev.Ref); err != c.ErrOffline {
		t.Fatal("stale health data", err)
	}
}

func TestRouteMemorySearchCost(t *testing.T) {
	// Same topology, degree, identity, and link ranking in both passes.
	// Only one of two neighbors can introduce the unpaired source.
	owner := freshID("u-")
	makeNode := func() *station { return enrolledStation(t, owner+"/"+freshID("d-"), offline{}) }
	a, leaf, relay, source := makeNode(), makeNode(), makeNode(), makeNode()
	pairForProfile(t, a, leaf)
	pairForProfile(t, a, relay)
	pairForProfile(t, relay, source)
	survey := source.reviewCard()
	mustPlan(t, source.saveCard(profileDraft{Name: "测温", Role: "测温", Tags: []string{"测温"}}, survey.Scan))
	deskDo(t, source, request{Op: "allowIntro", Peer: relay.host.Node, Tags: []string{"测温"}}, nil)
	mustPlan(t, relay.link.refresh(t.Context(), source.host.Node))
	mustPlan(t, relay.rememberCapabilities([]string{"sensor.temperature"}))
	// Own-device pairing enables sharing. Isolate the cold pass explicitly.
	deskDo(t, a, request{Op: "routes.revoke", Peer: relay.host.Node}, nil)
	l := a.link.(*meshLink)
	for _, p := range []*station{leaf, relay} {
		mustPlan(t, l.refresh(t.Context(), p.host.Node))
	}
	probe := func() int {
		// Clear first-hand routing experience between passes, and give
		// the irrelevant leaf the faster observed round-trip time.
		p := l.pool
		p.mu.Lock()
		for i, id := range []string{leaf.host.Node, relay.host.Node} {
			r := p.history[id]
			r.latency = time.Duration(1+i*20) * time.Millisecond
			r.routes = nil
		}
		p.mu.Unlock()
		before := l.localPeers().Stats.FindQueries
		// A manual lookup leaves the target unpaired for both measurements.
		res, err := l.lookup(t.Context(), searchSpec{Kind: "swarm", Tags: []string{"温度传感器"}, Limit: 1})
		mustPlan(t, err)
		if len(res.Hints) != 1 || res.Hints[0].Node != source.host.Node || res.Hints[0].Status != "needs_pairing" || l.Pin(source.host.Node) != "" {
			t.Fatal("wrong authority", res)
		}
		return int(l.localPeers().Stats.FindQueries - before)
	}
	cold := probe()
	deskDo(t, a, request{Op: "routes.allow", Peer: relay.host.Node}, nil)
	deskDo(t, relay, request{Op: "routes.allow", Peer: a.host.Node}, nil)
	mustPlan(t, l.refresh(t.Context(), relay.host.Node))
	warm := probe()
	l.rememberRoute(relay.host.Node, []string{"sensor.temperature"}, false)
	order := l.priority(searchSpec{Kind: "intro", Tags: []string{"sensor.temperature"}})
	t.Logf("first-hop queries cold=%d shared=%d", cold, warm)
	if cold != 2 || warm != 1 || len(order) != 2 || order[0].Node != leaf.host.Node {
		t.Fatal("unexpected routing order")
	}
}

func TestRouteMemoryConsent(t *testing.T) {
	owner := freshID("u-")
	a := enrolledStation(t, owner+"/"+freshID("d-"), offline{})
	b := enrolledStation(t, owner+"/"+freshID("d-"), offline{})
	pairForProfile(t, a, b)
	l := a.link.(*meshLink)
	peer := b.host.Node
	enabled := func(now time.Time) bool {
		choices := make([]localPeer, 2)
		choices[0].Node, choices[1].Node = "other", peer
		l.preferHints(choices, "sensor.temperature", now)
		return choices[0].Node == peer
	}
	mustPlan(t, b.rememberCapabilities([]string{"sensor.temperature", "warehouse.intake.rules", "private information"}))
	deskDo(t, b, request{Op: "routes.revoke", Peer: a.host.Node}, nil)
	deskDo(t, a, request{Op: "routes.allow", Peer: peer}, nil)
	if _, err := b.link.(*meshLink).capabilitySnapshot(a.host.Node); err == nil {
		t.Fatal("unilateral disclosure")
	}
	mustPlan(t, l.refresh(t.Context(), peer))
	if enabled(time.Now()) {
		t.Fatal("unilateral sync")
	}
	deskDo(t, b, request{Op: "routes.allow", Peer: a.host.Node}, nil)
	snap, err := b.link.(*meshLink).capabilitySnapshot(a.host.Node)
	mustPlan(t, err)
	if len(snap.Index.Entries) != 2 || strings.Contains(string(deskJSON(snap)), "private information") {
		t.Fatal("unscoped hint")
	}
	epoch := a.ownerEpochs()[peer]
	times, err := l.verifyHints(t.Context(), peer, epoch, snap)
	mustPlan(t, err)
	if len(times) != 2 {
		t.Fatal("missing ranked memories", times)
	}
	deskDo(t, b, request{Op: "routes.forget", ID: "warehouse.intake.rules"}, nil)
	reduced, err := b.link.(*meshLink).capabilitySnapshot(a.host.Node)
	mustPlan(t, err)
	verified, err := l.verifyHints(t.Context(), peer, epoch, reduced)
	mustPlan(t, err)
	if len(verified) != 1 || verified["sensor.temperature"].IsZero() || len(reduced.Revocation.Revoked) != 1 || len(b.deskIndex().Knowledge) != 1 {
		t.Fatal("forget changed unrelated hints", verified)
	}
	mustPlan(t, b.rememberCapabilities([]string{"warehouse.intake.rules"}))
	snap.Index.Entries[0].Entry.Title = "edited"
	if _, err = l.verifyHints(t.Context(), peer, epoch, snap); err == nil {
		t.Fatal("forged route")
	}
	mustPlan(t, l.refresh(t.Context(), peer))
	if !enabled(time.Now()) || enabled(time.Now().Add(31*time.Second)) {
		t.Fatal("hint not scoped by freshness", a.deskIndex().Peers)
	}
	if len(a.deskIndex().Experience) != 0 {
		t.Fatal("learned from unverified remote hint")
	}
	hits, err := a.searchExperience(t.Context(), "查温度测量经验")
	if err != nil || len(hits) != 1 || hits[0].Capability != "sensor.temperature" || !hits[0].Shared || hits[0].Local {
		t.Fatal(hits, err)
	}
	if len(a.experiences(time.Now().Add(time.Minute))) != 0 {
		t.Fatal("stale agreement")
	}
	deskDo(t, b, request{Op: "routes.clear"}, nil)
	mustPlan(t, l.refresh(t.Context(), peer))
	if enabled(time.Now()) {
		t.Fatal("cleared route remained")
	}
	if hits, err = a.searchExperience(t.Context(), "测温"); err != nil || len(hits) != 0 {
		t.Fatal("withdrawn experience", hits, err)
	}
	l.invalidateHints(peer)
	l.syncHints(t.Context(), peer, snap.Index.RevokeEpoch)
	a.desk.mu.Lock()
	version := a.desk.hints[peer].version
	a.desk.mu.Unlock()
	if version <= snap.Index.RevokeEpoch || enabled(time.Now()) {
		t.Fatal("forgot clear watermark")
	}
	mustPlan(t, b.rememberCapabilities([]string{"sensor.temperature"}))
	mustPlan(t, l.refresh(t.Context(), peer))
	if !enabled(time.Now()) {
		t.Fatal("did not relearn after clear")
	}
	deskDo(t, a, request{Op: "routes.revoke", Peer: peer}, nil)
	if enabled(time.Now()) {
		t.Fatal("revoked route remained")
	}
}

type slowSampleLink struct {
	link
	loseJoin         bool
	slow             string
	started, stopped atomic.Bool
}

func (l *slowSampleLink) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if r.To == l.slow && r.Capability == bridge.PlanCapability {
		l.started.Store(true)
		select {
		case <-ctx.Done():
			l.stopped.Store(true)
			return c.Receipt{}, ctx.Err()
		case <-time.After(12 * time.Second):
		}
	}
	rec, err := l.link.Send(ctx, p, r)
	if l.loseJoin && r.StepID == "1.r" && r.Capability == bridge.PlanCapability {
		return c.Receipt{}, c.ErrOffline
	}
	return rec, err
}

func (l *slowSampleLink) Query(ctx context.Context, p c.Principal, o c.Operation) (c.Receipt, error) {
	if l.loseJoin && l.stopped.Load() && o.To == "lab/reader" {
		return c.Receipt{}, c.ErrOffline
	}
	return l.link.Query(ctx, p, o)
}
func runEquivalentSwarm(t *testing.T, model rhyax.Model) {
	runSampleRace(t, model, false)
}
func runSampleRace(t *testing.T, model rhyax.Model, restart bool) {
	a := planNode(t, "issuer", offline{})
	b := planNode(t, "reader", model)
	slow := planNode(t, "slow", offline{})
	fast := planNode(t, "fast", offline{})
	for _, n := range []*station{b, slow, fast} {
		pairPlan(t, a, n)
		grant := request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{"记录员"}}
		if n != b {
			pairPlan(t, b, n)
			sensor, err := n.registerPoint(t.Context(), "S5")
			mustPlan(t, err)
			go n.peripherals.watch(t.Context())
			grant.Devices = []string{sensor.Ref}
			grant.Tags = []string{"测温"}
		}
		deskDo(t, n, grant, nil)
		mustPlan(t, a.link.refresh(t.Context(), n.host.Node))
	}
	link := &slowSampleLink{link: a.link, slow: slow.host.Node, loseJoin: restart}
	a.link = link
	start := time.Now()
	v := swarmStart(t, a, planInput{Swarm: true, Entry: b.host.Node, Peers: []string{b.host.Node, slow.host.Node, fast.host.Node}, Goal: "两台独立探头同时查一下同一库位 S5 的模拟温度，哪台先拿到有效值就用哪台，不用等另一台。尽快告诉我读数和距离 32 度还差多少。"})
	p := awaitSwarm(t, v)
	if restart {
		if !p.Resumable || len(v.recovery.Pending) != 1 || v.recovery.Pending["1.r"].OperationID == "" {
			t.Fatal("missing join ticket", p.State)
		}
		mustPlan(t, a.link.Close())
		a = planNodeAt(t, "issuer", offline{}, filepath.Dir(a.plans.dir))
		mustPlan(t, a.resumePlan(p.ID))
		v = a.plans.get(p.ID)
		p = awaitSwarm(t, v)
	}
	v.mu.Lock()
	winner := v.recovery.Swarm.Winners["1"]
	pending := len(v.recovery.Pending)
	v.mu.Unlock()
	fmt.Printf("race elapsed=%v delayed=%t stopped=%t winner=%s pending=%d\n", time.Since(start), link.started.Load(), link.stopped.Load(), winner, pending)
	if p.Phase != "completed" || !strings.Contains(p.Answer, "31.4") || !strings.Contains(p.Answer, "0.6") || winner == "" || !link.started.Load() || !link.stopped.Load() || pending != 0 || !v.aligned() {
		t.Fatal("incomplete race", p.State)
	}
	for _, st := range p.Steps {
		if st.Node == slow.host.Node && (p.State[st.ID] != "cancelled" || p.Applied[st.ID] != 0 || p.Partial[st.ID] != "") {
			t.Fatal("loser was committed")
		}
		if st.ID == "1.r" && !slices.Equal(st.Depends, []string{winner}) {
			t.Fatal("joined the wrong branch")
		}
	}
}
func TestSwarmFirstValid(t *testing.T)    { verifyFirstSample(t, false) }
func TestSwarmFirstRecovery(t *testing.T) { verifyFirstSample(t, true) }
func verifyFirstSample(t *testing.T, restart bool) {
	var n atomic.Int32
	runSampleRace(t, modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if n.Add(1) == 1 {
			return `{"action":"gather","any":true,"text":"测温","requests":[{"kind":"consult","node":"lab/slow","question":"S5","requires":{"sample":"lab07.S5"}},{"kind":"consult","node":"lab/fast","question":"S5","requires":{"sample":"lab07.S5"}}]}`, nil
		}
		var w bridge.TextWork
		if json.Unmarshal([]byte(in.Goal), &w) != nil || len(w.Inputs) != 1 || !strings.Contains(in.Goal, "31.4") {
			return "", c.ErrInvalid
		}
		return `{"action":"complete","text":"模拟 31.4 差 0.6"}`, nil
	}), restart)
	if n.Load() != 2 {
		t.Fatal("duplicate execution", n.Load())
	}
}
func TestSwarmKeepComplementary(t *testing.T) {
	sample := probeSample("S5")
	valid := string(deskJSON(sample))
	if sampleProof("lab07.S5", valid) == "" || sampleProof("lab07.S3", valid) != "" {
		t.Fatal("sample identity")
	}
	sample.Quality = "invalid"
	if sampleProof("lab07.S5", string(deskJSON(sample))) != "" {
		t.Fatal("invalid sample accepted")
	}
	a := swarmRequest{Kind: "consult", Node: "1", Requires: c.Needs{Sample: "lab07.S3"}}
	b := a
	b.Node = "2"
	b.Requires.Sample = "lab07.S5"
	if equivalentSamples([]swarmRequest{a, b}) {
		t.Fatal("dropped a distinct point")
	}
	b.Requires = a.Requires
	b.Kind = "delegate"
	if equivalentSamples([]swarmRequest{a, b}) || equivalentSamples([]swarmRequest{a, a}) {
		t.Fatal("allowed non-equivalent requests")
	}
}
