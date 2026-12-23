//go:build mesh

package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Advance the elapsed idle time of real, quiescent connections. The actual
// pool decides heat, expiry, retirement and redial. Never age credentials,
// RPC deadlines, the operating system clock or a running request.
func advanceSparseIdle(l *meshLink, delta time.Duration) {
	p := l.pool
	p.mu.Lock()
	for _, v := range p.peers {
		v.opened = v.opened.Add(-delta)
		v.last = v.last.Add(-delta)
	}
	for _, r := range p.history {
		for _, ts := range []*time.Time{&r.previousTouch, &r.lastTouch, &r.lastWork, &r.seen} {
			if !ts.IsZero() {
				*ts = ts.Add(-delta)
			}
		}
	}
	p.mu.Unlock()
	p.reap(time.Now())
}

type sparseSamples struct {
	reused []time.Duration
	cold   []time.Duration
}

func (s *sparseSamples) log(t *testing.T, label string) {
	t.Helper()
	quantile := func(v []time.Duration, p int) time.Duration {
		if len(v) == 0 {
			return 0
		}
		slices.Sort(v)
		return v[(len(v)*p-1)/100].Round(time.Microsecond)
	}
	t.Logf("%s reads=%d openBefore=%d cold=%d open_p50=%v open_p95=%v cold_p50=%v cold_p95=%v", label, len(s.reused)+len(s.cold), len(s.reused), len(s.cold), quantile(s.reused, 50), quantile(s.reused, 95), quantile(s.cold, 50), quantile(s.cold, 95))
}

// Exercise the actual transport, including concurrent hot and occasional
// reads. Per-call latency includes authentication on a cold connection.
func sampleSparseBatch(t *testing.T, ctx context.Context, edges []sparseRead, nHot int, hot, rare *sparseSamples) {
	t.Helper()
	type outcome struct {
		before  *peerConn
		elapsed time.Duration
		err     error
	}
	out := make([]outcome, len(edges))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, e := range edges {
		out[i].before = e.conn()
		wg.Go(func() {
			<-start
			at := time.Now()
			out[i].err = e.read(ctx)
			out[i].elapsed = time.Since(at)
		})
	}
	close(start)
	wg.Wait()
	for i, r := range out {
		e := edges[i]
		if r.err != nil {
			t.Fatalf("%s -> %s: %v", e.from.station.host.Node, e.to, r.err)
		}
		current := e.conn()
		if current == nil || r.before != nil && current != r.before {
			t.Fatalf("lost connection to %s during read", e.to)
		}
		stats := hot
		if i >= nHot {
			stats = rare
		}
		if r.before == nil {
			stats.cold = append(stats.cold, r.elapsed)
		} else {
			stats.reused = append(stats.reused, r.elapsed)
		}
	}
}

func TestSparseTopologyShift(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	var sources []*meshLink
	node := func(name string) *station {
		s := planNode(t, name, offline{})
		l := s.link.(*meshLink)
		// Fix the normal three-CPU watermarks even on larger test machines.
		l.pool.mu.Lock()
		l.pool.policy.low, l.pool.policy.high = 3, 6
		l.pool.mu.Unlock()
		return s
	}
	desk, build, store, render := node("desk"), node("build"), node("store"), node("render")
	for _, n := range []*station{desk, build, store, render} {
		sources = append(sources, n.link.(*meshLink))
		if n != desk {
			pairPlan(t, desk, n)
		}
	}
	pairPlan(t, build, store)
	pairPlan(t, render, store)
	before := []sparseRead{sparseEdge(t, desk, build), sparseEdge(t, build, store)}
	after := []sparseRead{sparseEdge(t, desk, render), sparseEdge(t, render, store)}
	stable := []sparseRead{sparseEdge(t, desk, store), sparseEdge(t, store, desk)}
	var occasional []sparseRead
	for i := 1; i <= 7; i++ {
		s := node(fmt.Sprintf("aux%d", i))
		pairPlan(t, desk, s)
		occasional = append(occasional, sparseEdge(t, desk, s))
	}
	archive := node("archive")
	pairPlan(t, desk, archive)
	var normal, burst, rare sparseSamples
	// Optional trace records observed open sessions, current reads and
	// replacements on each directed edge, in a stable bit order.
	trace := os.Getenv("RHYAX_SPARSE_TRACE") == "1"
	routes := []sparseRead{before[0], stable[0], after[0]}
	routes = append(routes, occasional...)
	routes = append(routes, before[1], stable[1], after[1])
	previous := make([]*peerConn, len(routes))
	var old *peerConn
	var redials []int
	var overTen, refills, lastLive int
	var postBurst sparseSamples
	retired, peak, burstCount := -1, 0, 0
	// For 30 minutes one request per hot edge every 5 s. The work shifts
	// from build to render at minute 15. Then allow 21 minutes of silence, long enough to observe automatic refills.
	for sec := 0; sec <= 51*60; sec += 5 {
		if sec > 0 {
			for _, l := range sources {
				advanceSparseIdle(l, 5*time.Second)
				p := l.pool
				p.mu.Lock()
				dials := p.stats.Dials
				p.mu.Unlock()
				l.maintain(ctx)
				p.mu.Lock()
				refills += p.stats.Dials - dials
				if p.connectedLocked() > 0 {
					lastLive = sec
				}
				if sec == 2400 {
					overTen += p.connectedLocked()
				}
				p.mu.Unlock()
			}
		}
		if old != nil && retired < 0 && before[0].conn() != old {
			retired = sec
		}
		var batch []sparseRead
		if sec < 1800 {
			hot := before
			if sec >= 900 {
				hot = after
			}
			batch = append(slices.Clone(stable), hot...)
			traffic := &normal
			switch {
			case sec == 180 || sec == 720 || sec == 1320 || sec == 1680:
				batch = append(batch, occasional...)
				burstCount++
				traffic = &burst
			case sec == 185 || sec == 725 || sec == 1325 || sec == 1685:
				traffic = &postBurst
			case sec%75 == 25:
				batch = append(batch, occasional[(sec/75)%len(occasional)])
				traffic = &burst
			}
			misses := len(traffic.cold)
			sampleSparseBatch(t, ctx, batch, 4, traffic, &rare)
			if sec == 895 {
				old = before[0].conn()
			}
			if sec != 0 && sec != 900 {
				for n := misses; n < len(traffic.cold); n++ {
					redials = append(redials, sec)
				}
			}
		}
		if trace {
			open, reads, redial := 0, 0, 0
			for i, e := range routes {
				current := e.conn()
				if current != nil {
					open |= 1 << i
					if previous[i] != nil && current != previous[i] {
						redial |= 1 << i
					}
				}
				if slices.ContainsFunc(batch, func(r sparseRead) bool { return e.from == r.from && e.to == r.to }) {
					reads |= 1 << i
				}
				previous[i] = current
			}
			t.Logf("frame %d %d %d %d", sec, open, reads, redial)
		}
		var live []string
		for _, p := range sources[0].localPeers().Peers {
			if p.Node == archive.host.Node && (p.Connected || p.ObservedAt != 0) {
				t.Fatal("idle archive contacted")
			}
			if p.Connected {
				live = append(live, strings.TrimPrefix(p.Node, "lab/"))
			}
		}
		peak = max(peak, len(live))
		if sec%300 == 0 || sec == 180 || sec == 195 || sec == 895 || sec == 1320 || sec == 1335 || sec == 2460 {
			slices.Sort(live)
			t.Logf("t=%ds desk=%v", sec, live)
		}
	}
	normal.log(t, "steady")
	burst.log(t, "hot_during_aux")
	postBurst.log(t, "hot_5s_after_burst")
	rare.log(t, "aux")
	t.Logf("hot_redials=%d times=%v refills=%d over_10min=%d drained_s=%d", len(redials), redials, refills, overTen, lastLive+5-1795)
	var dials, reused, evictions int
	for _, l := range sources {
		snap := l.localPeers()
		for _, p := range snap.Peers {
			if p.Connected {
				t.Fatal("idle connection retained", p.Node)
			}
		}
		dials += snap.Stats.Dials
		reused += snap.Stats.Reused
		evictions += snap.Stats.Evictions
	}
	t.Logf("nodes=12 pairs=13 hot=%d hot_cold=%d aux=%d bursts=%d peak_desk=%d dials=%d reused=%d evictions=%d old_idle_s=%d", len(normal.reused)+len(normal.cold)+len(burst.reused)+len(burst.cold)+len(postBurst.cold)+len(postBurst.reused), len(normal.cold)+len(burst.cold)+len(postBurst.cold), len(rare.cold)+len(rare.reused), burstCount, peak, dials, reused, evictions, retired-895)
	if len(redials) != 0 || overTen != 0 {
		t.Fatal("hot sessions interrupted or stale sessions retained")
	}
	if retired < 900 || retired > 1495 || peak < 9 || len(rare.cold)+len(rare.reused) != 52 || dials != evictions || dials+reused != 1440+52+refills {
		t.Fatal("unexpected churn or unreclaimed connections")
	}
}

// Repeat the pressure boundary without moving timestamps. One real-time
// burst after the original pair is out of grace; the default reaper ticks
// every five seconds.
func TestSparseWallBurst(t *testing.T) {
	if os.Getenv("RHYAX_SPARSE_WALL") != "1" {
		t.Skip("set RHYAX_SPARSE_WALL=1 for real-time burst")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	a := planNode(t, "desk", offline{})
	l := a.link.(*meshLink)
	l.pool.mu.Lock()
	l.pool.policy.low, l.pool.policy.high = 3, 6
	l.pool.mu.Unlock()
	var edges []sparseRead
	for i := 0; i < 9; i++ {
		s := planNode(t, fmt.Sprintf("edge%d", i), offline{})
		pairPlan(t, a, s)
		edges = append(edges, sparseEdge(t, a, s))
	}
	var hot, rare sparseSamples
	start := time.Now()
	for sec := 0; sec <= 32; sec++ {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Until(start.Add(time.Duration(sec) * time.Second))):
		}
		l.maintain(ctx)
		n := 2
		if sec == 16 {
			n = len(edges)
		}
		previous := len(hot.cold)
		sampleSparseBatch(t, ctx, edges[:n], 2, &hot, &rare)
		if previous != len(hot.cold) || sec == 16 || sec == 32 {
			snap := l.localPeers()
			t.Logf("real t=%ds hot_dials=%d n=%d dials=%d evictions=%d", sec, len(hot.cold)-previous, len(slices.DeleteFunc(snap.Peers, func(p localPeer) bool { return !p.Connected })), snap.Stats.Dials, snap.Stats.Evictions)
		}
	}
	hot.log(t, "real_hot")
	rare.log(t, "real_aux")
	if len(hot.cold) != 2 || len(rare.cold) != 7 || len(hot.cold)+len(hot.reused) != 66 {
		t.Fatal("missing reads")
	}
}
