//go:build mesh

package main

import (
	"cmp"
	"context"
	"errors"
	"hash/maphash"
	"math"
	"math/bits"
	"runtime"
	"slices"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Selection is local to a host. Recomputing it does not dial any peer.
type linkPolicy struct {
	low, high                        int
	grace, transient, warm, backbone time.Duration
	seed                             maphash.Seed
}

func defaultPolicy() linkPolicy {
	low := min(6, 1+bits.Len(uint(runtime.GOMAXPROCS(0))))
	return linkPolicy{low: low, high: low * 2, grace: 10 * time.Second, transient: 45 * time.Second, warm: 4 * time.Minute, backbone: 10 * time.Minute, seed: maphash.MakeSeed()}
}

type peerRecord struct {
	routes                           map[string]routeExperience // standard capability -> recently successful direction
	pin                              string
	seen, retry, lastWork, lastTouch time.Time
	previousTouch                    time.Time
	failures                         int
	latency                          time.Duration
	heat                             float64
	connected                        bool // last successful observation, independent of an open socket
	shares                           []bridge.Share
	digest                           string
	synced                           time.Time
	leaseLag                         time.Duration
	dirty                            uint64
	advertised                       string
	lastPlan                         <-chan struct{}
	announceAfter                    time.Time
	announcing                       bool
	syncing                          chan struct{}
	syncErr                          error
}

func (p *peerPool) recordFor(id, pin string) *peerRecord {
	r := p.history[id]
	if r == nil || r.pin != pin {
		r = &peerRecord{pin: pin}
		p.history[id] = r
	}
	return r
}
func (p *peerPool) connectedLocked() int {
	n := 0
	for _, v := range p.peers {
		if v.session != nil {
			n++
		}
	}
	return n
}
func (p *peerPool) observeLocked(id, pin string, err error, latency time.Duration) {
	if errors.Is(err, context.Canceled) {
		return
	}
	r := p.recordFor(id, pin)
	now := time.Now()
	r.seen = now
	r.connected = err == nil
	if err != nil {
		r.failures = min(7, r.failures+1)
		wait := time.Second << r.failures
		r.retry = now.Add(wait + time.Duration(maphash.String(p.policy.seed, id)%uint64(wait/3)))
		r.shares = nil
		r.digest = ""
		return
	}
	r.failures = 0
	r.retry = time.Time{}
	if latency > 0 {
		if r.latency == 0 {
			r.latency = latency
		} else {
			r.latency = (3*r.latency + latency) / 4
		}
	}
}
func (r *peerRecord) value(now time.Time) float64 {
	return r.heat * math.Exp2(-now.Sub(r.lastTouch).Minutes()/10)
}

// Retain just the last two independent observations. A large transfer
// or a receipt poll must not look like repeated demand.
func (r *peerRecord) countUse(now time.Time) {
	r.heat = min(12, r.value(now)+1)
	r.previousTouch, r.lastTouch = r.lastTouch, now
}
func (p *peerPool) touchLocked(peer string, v *peerConn, now time.Time) {
	r := p.recordFor(peer, v.pin)
	// A burst of receipt checks or chunks counts as one use.
	if now.Sub(r.lastTouch) >= 15*time.Second {
		r.countUse(now)
	}
	r.lastWork = now
	v.last = now
}
func (p *peerPool) record(ctx context.Context, peer string, passive bool, size int, out c.Receipt, err error) {
	if out.Result != nil {
		size += len(out.Result.Data) + len(out.Result.Summary)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if passive {
		p.stats.DirectoryBytes += int64(size)
	} else {
		p.stats.WorkBytes += int64(size)
	}
	v := p.peers[peer]
	if v == nil || err != nil {
		return
	}
	p.observeLocked(peer, v.pin, nil, 0)
	if passive {
		return
	}
	now := time.Now()
	if done, ok := ctx.Value(planLifetime{}).(<-chan struct{}); ok && done != nil {
		if v.tasks == nil {
			v.tasks = map[<-chan struct{}]struct{}{}
		}
		// Count a plan once, irrespective of duration or receipt polling rate.
		r := p.recordFor(peer, v.pin)
		if _, seen := v.tasks[done]; !seen && r.lastPlan != done {
			r.countUse(now)
			r.lastPlan = done
		}
		r.lastWork, v.last = now, now
		v.tasks[done] = struct{}{}
		return
	}
	p.touchLocked(peer, v, now)
}
func (p *peerPool) transfer(peer string, n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stats.FileBytes += int64(n)
	if v := p.peers[peer]; v != nil {
		p.touchLocked(peer, v, time.Now())
	}
}
func (v *peerConn) active() bool {
	for done := range v.tasks {
		select {
		case <-done:
			delete(v.tasks, done)
		default:
		}
	}
	return v.users > 0 || len(v.tasks) > 0
}

type rankedPeer struct {
	id     string
	score  float64
	random uint64
}

// Reserve one position for a stable randomized edge. Rotate it periodically
// so an established cluster cannot monopolize every future lookup.
func (p *peerPool) rankLocked(ids []string, now time.Time) []rankedPeer {
	order := make([]rankedPeer, 0, len(ids))
	epoch := now.Unix() / 300
	for _, id := range ids {
		r := p.history[id]
		var score float64
		if r != nil {
			if now.Before(r.retry) {
				continue
			}
			score = 4*r.value(now) - float64(r.failures) - min(2, r.latency.Seconds())
			if now.Sub(r.lastWork) < time.Minute {
				score += 2
			}
		}
		if v := p.peers[id]; v != nil && v.session != nil {
			score++
		}
		order = append(order, rankedPeer{id, score, maphash.String(p.policy.seed, id) ^ uint64(epoch)*0x9e3779b97f4a7c15})
	}
	slices.SortFunc(order, func(a, b rankedPeer) int {
		if n := cmp.Compare(b.score, a.score); n != 0 {
			return n
		}
		return cmp.Compare(b.random, a.random)
	})
	k := p.policy.low - 1
	if len(order) > k+1 {
		best := k
		for i := k + 1; i < len(order); i++ {
			if order[i].random > order[best].random {
				best = i
			}
		}
		order[k], order[best] = order[best], order[k]
	}
	return order
}
func (p *peerPool) reap(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, victim := range p.idleCandidatesLocked(now) {
		v := p.peers[victim.id]
		if v != victim.conn || v.reaping != nil || v.active() || v.last != victim.last {
			continue
		}
		// Session.CloseIfIdle atomically checks pending inbound streams and
		// reservations. Never hold the pool mutex across TLS shutdown.
		v.reaping = make(chan struct{})
		p.mu.Unlock()
		closed, err := v.session.CloseIfIdle()
		p.mu.Lock()
		if err == nil && closed {
			p.retireLocked(victim.id, v)
		}
		close(v.reaping)
		v.reaping = nil
	}
}

type idleCandidate struct {
	id   string
	conn *peerConn
	last time.Time
}

func (p *peerPool) idleCandidatesLocked(now time.Time) []idleCandidate {
	var victims []idleCandidate
	selectPeer := func(id string) {
		v := p.peers[id]
		victims = append(victims, idleCandidate{id, v, v.last})
	}
	var ids []string
	// A new dial gets a grace period. Counting it as pressure before
	// it becomes eligible would evict established neighbours instead.
	n := 0
	for id, v := range p.peers {
		if v.session == nil || now.Sub(v.opened) < p.policy.grace {
			continue
		}
		n++
		if v.reaping == nil && !v.active() && v.session.State().Idle {
			ids = append(ids, id)
		}
	}
	order := p.rankLocked(ids, now)
	keep := map[string]bool{}
	for i, e := range order {
		v, r := p.peers[e.id], p.history[e.id]
		ttl := p.policy.transient
		if r != nil && r.value(now) > 1.2 {
			ttl = p.policy.warm
			if i < p.policy.low {
				ttl = p.policy.backbone
			}
		}
		// A proactive refill is not new work. Bound its lifetime by the
		// most recent actual business use of this peer.
		if now.Sub(v.last) < ttl && (r == nil || r.lastWork.IsZero() || now.Sub(r.lastWork) < p.policy.backbone) {
			keep[e.id] = true
		}
	}
	for _, id := range ids {
		if !keep[id] {
			selectPeer(id)
			n--
		}
	}
	if n <= p.policy.high {
		return victims
	}
	// Under pressure allow the working set to span low..high. Give
	// recurring peers spare capacity below high, leaving room for a
	// new dial. A scan of one-off peers still drains to low.
	type candidate struct {
		id       string
		limit    int
		previous time.Time
		score    float64
	}
	var idle []candidate
	for _, e := range order {
		if !keep[e.id] {
			continue
		}
		c := candidate{id: e.id, limit: p.policy.low, score: e.score}
		if r := p.history[e.id]; r != nil {
			age := now.Sub(r.lastWork)
			switch {
			case age < p.policy.grace:
				c.limit = p.policy.high
			case age < p.policy.warm && r.value(now) > 1.2:
				c.limit = max(c.limit, p.policy.high-1)
				c.previous = r.previousTouch
			}
		}
		idle = append(idle, c)
	}
	// Within the spare capacity use LRU-2 so a scan cannot promote
	// every peer equally or let a former hotspot keep its place forever.
	slices.SortFunc(idle, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(a.limit, b.limit), a.previous.Compare(b.previous), cmp.Compare(a.score, b.score))
	})
	for _, c := range idle {
		if n <= c.limit {
			break
		}
		selectPeer(c.id)
		n--
	}
	return victims
}
