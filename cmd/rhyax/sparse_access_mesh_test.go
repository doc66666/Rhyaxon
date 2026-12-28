//go:build mesh

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Only adjacent peers know one another. Exercise the actual station actions,
// signed pairing, authenticated discovery, checkpoint, grant and task runner.
func TestSparseThreeHopAccess(t *testing.T) {
	ctx := t.Context()
	var searches, jobs atomic.Int32
	boss := modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		switch in.Role {
		case "discovery":
			if searches.Add(1) != 1 || strings.Contains(in.Goal, "lab/") {
				return "", errors.New("repeated discovery or leaked roster")
			}
			return `{"needs":["quality.incoming"]}`, nil
		case "navigator":
			var job struct{ Devices []c.Resources }
			if json.Unmarshal([]byte(in.Goal), &job) != nil || len(job.Devices) != 1 {
				return "", errors.New("wrong candidate set")
			}
			b, _ := json.Marshal(map[string]any{"steps": []map[string]string{{"id": "inspect", "node": job.Devices[0].Node, "check": "判定到货 17 箱，外箱破损 2 箱，按破损隔离"}}})
			return string(b), nil
		case "reconcile":
			if strings.Contains(in.Goal, "15 箱放行") {
				return `{"answer":"15 箱放行，2 箱隔离"}`, nil
			}
		}
		return "", errors.New("unexpected inference")
	})
	home := t.TempDir()
	s := planNodeAt(t, "sinan", boss, home)
	a, b := planNode(t, "a", offline{}), planNode(t, "b", offline{})
	c1, d, e := planNode(t, "c", offline{}), planNode(t, "d", offline{}), planNode(t, "e", offline{})
	f := planNode(t, "f", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		jobs.Add(1)
		if !strings.Contains(in.Goal, "破损") {
			return "", errors.New("missing instruction")
		}
		return "15 箱放行，2 箱隔离", nil
	}))
	for _, edge := range [][2]*station{{s, a}, {s, b}, {a, c1}, {a, d}, {b, e}, {d, f}} {
		pairPlan(t, edge[0], edge[1])
	}
	if len(s.link.localPeers().Peers) != 2 || s.link.Pin(f.host.Node) != "" {
		t.Fatal("invalid initial trust graph")
	}
	_, err := f.action(ctx, request{Op: "allowIntro", Peer: d.host.Node, Tags: []string{"值班质检"}})
	mustPlan(t, err)
	raw, _ := json.Marshal(planInput{Discover: true, Goal: "请进货把关的同事判定到货 17 箱，外箱破损 2 箱，破损隔离"})
	key, err := s.action(ctx, request{Op: "plan", Payload: raw})
	mustPlan(t, err)
	id := key.(string)
	wait := func() planProgress {
		t.Helper()
		v := s.plans.get(id)
		if v == nil {
			t.Fatal("missing original plan")
		}
		select {
		case <-v.done:
		case <-time.After(15 * time.Second):
			t.Fatal("plan stalled", v.snapshot())
		}
		return v.snapshot()
	}
	pending := wait()
	if !pending.AwaitingAccess || !pending.Resumable || strings.Contains(pending.Answer, f.host.Node) ||
		s.plans.get(id).recovery.Search == nil || len(s.plans.get(id).recovery.Search.Targets[f.host.Node]) == 0 ||
		s.link.Pin(f.host.Node) != "" || len(s.link.localPeers().Peers) != 2 || jobs.Load() != 0 || s.link.localPeers().Stats.Dials != 0 {
		t.Fatal("untrusted hint granted access or was discarded", pending)
	}
	t.Logf("before approval paired=2 firstHop=%d forwarded=%d targetIntroductions=%d jobs=%d",
		s.link.localPeers().Stats.FindQueries, a.link.localPeers().Stats.RelayedQueries+b.link.localPeers().Stats.RelayedQueries+d.link.localPeers().Stats.RelayedQueries, f.link.localPeers().Stats.Introductions, jobs.Load())
	// The coordinator can restart while waiting. No intent inference or
	// automatic grant is triggered by loading the record.
	mustPlan(t, s.link.Close())
	s = planNodeAt(t, "sinan", boss, home)
	if !wait().AwaitingAccess {
		t.Fatal("missing waiting state after restart")
	}
	pairPlan(t, s, f)
	retry := func() planProgress {
		t.Helper()
		_, err := s.action(ctx, request{Op: "resumePlan", ID: id})
		mustPlan(t, err)
		return wait()
	}
	if p := retry(); !p.AwaitingAccess || jobs.Load() != 0 {
		t.Fatal("pairing implied permission", p)
	}
	grant := func() bridge.Share {
		t.Helper()
		g, err := f.action(ctx, request{Op: "allowPlan", Peer: s.host.Node, Tags: []string{"进货检验"}})
		mustPlan(t, err)
		return g.(bridge.Share)
	}
	revoked := grant()
	mustPlan(t, s.link.refresh(ctx, f.host.Node))
	f.host.Revoke(revoked.ID)
	if p := retry(); !p.AwaitingAccess || jobs.Load() != 0 {
		t.Fatal("revoked access used", p)
	}
	valid := grant()
	done := retry()
	if done.Phase != "completed" || done.ID != id || done.Answer != "15 箱放行，2 箱隔离" || len(done.Steps) != 1 ||
		done.Steps[0].Node != f.host.Node || jobs.Load() != 1 || searches.Load() != 1 || s.plans.get(id).recovery.Grants[f.host.Node] != valid.ID {
		t.Fatal(done)
	}
	if err := s.resumePlan(id); !errors.Is(err, c.ErrConflict) {
		t.Fatal("completed plan resumed", err)
	}
	for _, relay := range []*station{a, b, c1, d, e} {
		st := relay.link.localPeers().Stats
		if st.WorkBytes != 0 || st.FileBytes != 0 || st.Dials != 0 {
			t.Fatalf("relay carried work: %s %+v", relay.host.Node, st)
		}
	}
	stats := s.link.localPeers().Stats
	if stats.FindQueries != 0 || stats.Dials != 1 || stats.WorkBytes == 0 {
		t.Fatal("did not continue directly", stats)
	}
	advanceSparseIdle(s.link.(*meshLink), time.Hour)
	if s.link.localPeers().Stats.Evictions != 1 || s.link.Pin(f.host.Node) == "" {
		t.Fatal("idle connection or lost identity")
	}
	t.Logf("continued same plan, direct=%d businessBytes=%d relayBusinessBytes=0 jobs=%d intentCalls=%d idleEvictions=1", stats.Dials, stats.WorkBytes, jobs.Load(), searches.Load())
}

func TestSparseNativeReservation(t *testing.T) {
	a, b := planNode(t, "a", offline{}), planNode(t, "b", offline{})
	pairPlan(t, a, b)
	l := a.link.(*meshLink)
	session, release, err := l.acquire(t.Context(), b.host.Node)
	mustPlan(t, err)
	if session.State().ActiveOps == 0 {
		t.Fatal("missing transport reservation")
	}
	pin, err := session.Reserve()
	mustPlan(t, err)
	release()
	release()
	l.pool.reap(time.Now().Add(time.Hour))
	if session.State().Closed || session.State().ActiveOps != 1 || l.localPeers().Stats.Evictions != 0 {
		t.Fatal("closed reserved transport")
	}
	pin()
	l.pool.reap(time.Now().Add(time.Hour))
	if !session.State().Closed || l.localPeers().Stats.Evictions != 1 {
		t.Fatal("idle session not reclaimed")
	}
}

func TestSparseTwoPathsOneAuthorized(t *testing.T) {
	a, b, f := planNode(t, "a", offline{}), planNode(t, "b", offline{}), planNode(t, "f", offline{})
	pairPlan(t, a, f)
	pairPlan(t, b, f)
	_, err := f.action(t.Context(), request{Op: "allowIntro", Peer: b.host.Node, Tags: []string{"值班质检"}})
	mustPlan(t, err)
	q := relayQuery{rand.Text(), []string{"quality.incoming"}, 1, 1, time.Now().Add(relayBudget).UnixMilli()}
	for i, caller := range []*station{a, b, b, a} {
		var ans relayAnswer
		mustPlan(t, caller.link.(*meshLink).control(t.Context(), f.host.Node, "directory.find", q, &ans))
		if (len(ans.Matches) > 0) != (i == 1) {
			t.Fatalf("round %d: unauthorized path blocked the permitted edge or a duplicate escaped: %+v", i, ans)
		}
	}
	if f.link.localPeers().Stats.Introductions != 1 {
		t.Fatal("unexpected number of authorized replies")
	}
}

func TestSparseThreeHopLimit(t *testing.T) {
	s := planNode(t, "origin", offline{})
	last := s
	var trail []*station
	for _, name := range []string{"a", "b", "c", "d"} {
		next := planNode(t, name, offline{})
		pairPlan(t, last, next)
		_, err := next.action(t.Context(), request{Op: "allowIntro", Peer: last.host.Node, Tags: []string{name}})
		mustPlan(t, err)
		trail = append(trail, next)
		last = next
	}
	if got := findSparse(t, s, "b"); len(got.Hints) != 1 || got.Hints[0].Node != "lab/b" || trail[1].link.localPeers().Stats.FindQueries != 0 {
		t.Fatal("walked past the two-hop hit", got)
	}
	if got := findSparse(t, s, "d"); len(got.Hints) != 0 || last.link.localPeers().Stats.Introductions != 0 || trail[2].link.localPeers().Stats.FindQueries != 0 {
		t.Fatal("exceeded three hops", got)
	}
}

func TestSparseReapConcurrentLease(t *testing.T) {
	a, b := planNode(t, "writer", offline{}), planNode(t, "peer", offline{})
	pairPlan(t, a, b)
	l := a.link.(*meshLink)
	ctx, stop := context.WithTimeout(t.Context(), 15*time.Second)
	defer stop()
	for range 12 {
		_, err := l.session(ctx, b.host.Node)
		mustPlan(t, err)
		start := make(chan struct{})
		var group sync.WaitGroup
		group.Go(func() { <-start; l.pool.reap(time.Now().Add(time.Hour)) })
		for range 4 {
			group.Go(func() {
				<-start
				session, release, err := l.acquire(ctx, b.host.Node)
				if err != nil {
					t.Error(err)
					return
				}
				defer release()
				if state := session.State(); state.Closed || state.ActiveOps == 0 {
					t.Error("lease not protected", state)
				}
			})
		}
		close(start)
		group.Wait()
	}
	l.pool.reap(time.Now().Add(time.Hour))
	if got := l.localPeers(); got.Peers[0].Tier == "cooldown" || got.Peers[0].Connected || got.Stats.Evictions != got.Stats.Dials {
		t.Fatal(got)
	}
}

func TestSparseSnapshotChangedRoute(t *testing.T) {
	a := planNode(t, "a", offline{})
	home := t.TempDir()
	b := planNodeAt(t, "b", offline{}, home)
	pairPlan(t, a, b)
	l := a.link.(*meshLink)
	changes := l.networkChanges(t.Context())
	l.localPeers()
	l.pool.mu.Lock()
	l.pool.observeLocked(b.host.Node, l.Pin(b.host.Node), c.ErrOffline, 0)
	l.pool.mu.Unlock()
	update := func(peer *station) {
		t.Helper()
		rec, err := peer.link.(*meshLink).AddressRecord(time.Minute)
		mustPlan(t, err)
		_, err = l.ApplyAddressRecord(rec)
		mustPlan(t, err)
		select {
		case <-changes:
		case <-time.After(2 * time.Second):
			t.Fatal("no address update event")
		}
	}
	update(b)
	if got := l.localPeers().Peers[0].Tier; got != "cooldown" {
		t.Fatal("unchanged beacon reset backoff", got)
	}
	mustPlan(t, b.link.Close())
	other := planNodeAt(t, "b", offline{}, home)
	update(other)
	got := l.localPeers()
	if got.Peers[0].Tier == "cooldown" || got.Stats.Dials+got.Stats.DirectChecks != 0 {
		t.Fatal("stale cooldown or snapshot probed network", got)
	}
	incoming := other.link.(*meshLink).networkChanges(t.Context())
	_, err := l.session(t.Context(), b.host.Node)
	mustPlan(t, err)
	select {
	case <-incoming:
	case <-time.After(2 * time.Second):
		t.Fatal("no inbound session notification")
	}
	in := other.link.(*meshLink)
	fresh := in.localPeers().Peers[0]
	if !fresh.Connected || !fresh.Online || fresh.ObservedAt == 0 {
		t.Fatal("missing inbound connection", fresh)
	}
	in.pool.mu.Lock()
	in.pool.observeLocked(fresh.Node, in.Pin(fresh.Node), c.ErrOffline, 0)
	in.pool.mu.Unlock()
	if old := in.localPeers().Peers[0]; old.Online || old.Connected || old.Tier != "cooldown" {
		t.Fatal("stale handshake masked a newer outage", old)
	}
	mustPlan(t, l.RevokePeer(b.host.Node))
	if len(l.localPeers().Peers) != 0 {
		t.Fatal("revoked identity visible")
	}
}
