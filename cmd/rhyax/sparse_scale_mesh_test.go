//go:build mesh

package main

import (
	"context"
	"fmt"
	"testing"
	"time"
)

type sparseDesk struct {
	link         *meshLink
	ring         sparseRead
	workers, aux []sparseRead
	gates        []*floodGate
	archive      string
	last         map[string]*peerConn
	seen         map[string]bool
	lost         sparseRead
	gate         *floodGate
}

// The three desks form a directed ring. They keep one, two and three
// additional hot readers respectively, straddling the pool's low watermark.
func sparseDistricts(t *testing.T) []sparseDesk {
	desks := make([]*station, 3)
	for i := range desks {
		desks[i] = planNode(t, fmt.Sprintf("desk%d", i), offline{})
	}
	groups := make([]sparseDesk, len(desks))
	for i, a := range desks {
		d := &groups[i]
		d.link = a.link.(*meshLink)
		p := d.link.pool
		p.mu.Lock()
		p.policy.low, p.policy.high = 3, 6
		p.mu.Unlock()
		d.seen = map[string]bool{}
		b := desks[(i+1)%len(desks)]
		pairPlan(t, a, b)
		d.ring = sparseEdge(t, a, b)
		for j := range 5 {
			gate := newFloodGate(t)
			b := projectStationAt(t, fmt.Sprintf("w%d-%d", i, j), offline{}, t.TempDir(), []string{gate.Addr().String()})
			gate.mu.Lock()
			gate.target = b.link.(*meshLink).Addr()
			gate.mu.Unlock()
			pairPlan(t, a, b)
			d.gates = append(d.gates, gate)
			d.workers = append(d.workers, sparseEdge(t, a, b))
		}
		for j := range 9 {
			b := planNode(t, fmt.Sprintf("aux%d-%d", i, j), offline{})
			pairPlan(t, a, b)
			d.aux = append(d.aux, sparseEdge(t, a, b))
		}
		archive := planNode(t, fmt.Sprintf("archive%d", i), offline{})
		pairPlan(t, a, archive)
		d.archive = archive.host.Node
	}
	return groups
}

func (d *sparseDesk) disconnect(t *testing.T, k int) {
	t.Helper()
	d.lost, d.gate = d.workers[k], d.gates[k]
	if d.lost.conn() == nil {
		t.Fatal("missing worker before outage")
	}
	d.gate.cut(true)
	deadline := time.Now().Add(3 * time.Second)
	for d.lost.conn() != nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	p := d.link.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.peers[d.lost.to] != nil || !time.Now().Before(p.history[d.lost.to].retry) {
		t.Fatal("no disconnect or cooldown", d.lost.to)
	}
}

// Six four-minute phases. Move the hot set, combine scans with repeated
// occasional reads and physically interrupt one worker in each district.
// Only pool age and cooldown are accelerated. RPCs, sockets and authorization are real.
func TestSparseScale(t *testing.T) {
	runSparseScale(t, []int{30, 55, 85}, 65, 155)
}
func runSparseScale(t *testing.T, periods []int, scan1, scan2 int) {
	if testing.Short() {
		t.Skip("48-node loopback exercise")
	}
	// Building 48 isolated workspaces includes platform tool scans. Count
	// the same two minutes of actual traffic regardless of setup latency.
	setup := time.Now()
	groups := sparseDistricts(t)
	t.Logf("district setup=%s", time.Since(setup))
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	var hot, aux sparseSamples
	var resets [3]int
	var cuts, returns, refills, auxFirst, auxRepeat, auxRedial, bursts, peak, live, samples, drained, dials int
	const end = 6 * 240
	for sec := 0; sec <= end+600; sec += 5 {
		phase, offset := sec/240, sec%240
		var batch, rare []sparseRead
		for i := range groups {
			d := &groups[i]
			p := d.link.pool
			if sec > 0 {
				advanceSparseIdle(d.link, 5*time.Second)
			}
			if sec < end && offset == 65 {
				d.disconnect(t, (phase*2+i)%len(d.workers))
				cuts++
			}
			if sec < end && offset == 70 {
				d.gate.cut(false)
				// The cut followed the preceding tick, so age this retry once.
				p.mu.Lock()
				r := p.history[d.lost.to]
				r.retry = r.retry.Add(-5 * time.Second)
				p.mu.Unlock()
			}
			if sec > 0 {
				p.mu.Lock()
				n := p.stats.Dials
				p.mu.Unlock()
				d.link.maintain(ctx)
				p.mu.Lock()
				refills += p.stats.Dials - n
				p.mu.Unlock()
			}
			if sec >= end {
				continue
			}
			active := []sparseRead{d.ring}
			for j := 0; j <= i; j++ {
				r := d.workers[(phase*2+j)%len(d.workers)]
				if offset == 65 && r.to == d.lost.to {
					continue
				}
				active = append(active, r)
			}
			batch = append(batch, active...)
			// Distinct revisit intervals plus simultaneous nine-way scans.
			var extra []sparseRead
			if offset == scan1 || offset == scan2 {
				bursts++
				extra = d.aux
			} else {
				for j, interval := range periods {
					if sec%interval == 0 {
						extra = append(extra, d.aux[(phase+j)%len(d.aux)])
					}
				}
			}
			for _, r := range extra {
				if d.seen[r.to] {
					auxRepeat++
					if r.conn() == nil {
						auxRedial++
					}
				} else {
					d.seen[r.to] = true
					auxFirst++
				}
			}
			rare = append(rare, extra...)
		}
		if sec < end {
			sampleSparseBatch(t, ctx, append(batch, rare...), len(batch), &hot, &aux)
		}
		for i := range groups {
			d := &groups[i]
			p := d.link.pool
			p.mu.Lock()
			count := p.connectedLocked()
			if p.peers[d.archive] != nil || p.history[d.archive] != nil {
				t.Fatal("archive contacted")
			}
			p.mu.Unlock()
			if sec >= end {
				if count > 0 {
					drained = sec - end + 10
				}
				if sec >= end+595 && count != 0 {
					t.Fatal("idle pool not drained", count)
				}
				continue
			}
			live += count
			samples++
			peak = max(peak, count)
			next := map[string]*peerConn{}
			for _, r := range batch {
				if r.from != d.link {
					continue
				}
				v := r.conn()
				if old := d.last[r.to]; old != nil && old != v {
					resets[i]++
				}
				next[r.to] = v
			}
			d.last = next
			if offset == 65 {
				if d.lost.conn() != nil {
					t.Fatal("reconnected during outage")
				}
				d.gate.mu.Lock()
				dropped := d.gate.dropped
				d.gate.mu.Unlock()
				if dropped == 0 {
					t.Fatal("outage bypassed")
				}
			}
			if offset == 70 && next[d.lost.to] != nil {
				returns++
			}
		}
	}
	for _, d := range groups {
		dials += d.link.localPeers().Stats.Dials
	}
	hot.log(t, "hot")
	aux.log(t, "occasional")
	t.Logf("scale nodes=48 hot=%d reset2=%d reset3=%d reset4=%d bursts=%d cuts=%d recovered=%d first=%d repeat=%d redials=%d refills=%d dials=%d peak=%d avg=%.3f drained=%d", len(hot.reused)+len(hot.cold), resets[0], resets[1], resets[2], bursts, cuts, returns, auxFirst, auxRepeat, auxRedial, refills, dials, peak, float64(live)/float64(samples), drained)
	if resets != [3]int{} {
		t.Fatal("interrupted continuous hot sessions", resets)
	}
	if returns != 18 || cuts != returns || auxFirst != 27 || len(hot.cold)+len(hot.reused) != end/5*9-cuts || len(aux.cold) != auxRedial+auxFirst || dials != len(hot.cold)+len(aux.cold)+refills {
		t.Fatal("missed traffic or unaccounted dials")
	}
}
