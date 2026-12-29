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
	lastHelper                       string
	viaAt                            time.Time
	viaRPC                           rpcEstimate
	lastTrial                        time.Time
	forward                          rpcEstimate
	samples                          int
	recent                           [3]time.Duration
	returned                         bool
	cold                             rpcEstimate
	estimates                        map[controlKey]rpcEstimate
	suspectSince                     time.Time
	lending                          bool
	relayFailure                     time.Time
	recovered                        chan struct{}
	verifyAfter                      time.Time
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

// Limit background dials even when a lost stream has not yet been
// confirmed as a device outage. Keep any longer backoff already in force.
func (p *peerPool) coolDownLocked(id string, r *peerRecord, now time.Time) {
	wait := time.Second << max(1, r.failures)
	until := now.Add(wait + time.Duration(maphash.String(p.policy.seed, id)%uint64(wait/3)))
	if until.After(r.retry) {
		r.retry = until
	}
}

func (p *peerPool) observeLocked(id, pin string, err error, latency time.Duration) {
	if errors.Is(err, context.Canceled) {
		return
	}
	r := p.recordFor(id, pin)
	now := time.Now()
	if err != nil {
		r.suspectSince = time.Time{}
		r.verifyAfter, r.seen, r.connected = time.Time{}, now, false
		r.failures = min(7, r.failures+1)
		p.coolDownLocked(id, r, now)
		r.shares = nil
		r.digest = ""
		return
	}
	r.confirmLocked(now)
	if latency > 0 {
		if r.latency == 0 {
			r.latency = latency
		} else {
			r.latency = (3*r.latency + latency) / 4
		}
	}
}

// Replaying a local snapshot must never refresh an old observation.
func (r *peerRecord) confirmLocked(at time.Time) {
	r.suspectSince = time.Time{}
	r.seen, r.connected = at, true
	r.verifyAfter, r.retry, r.failures = time.Time{}, time.Time{}, 0
	if r.recovered != nil {
		close(r.recovered)
		r.recovered = nil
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
		r.returned = !r.lastTouch.IsZero() && r.lastTouch.Before(v.opened) && now.Sub(r.lastTouch) < p.policy.warm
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
			r.returned = !r.lastTouch.IsZero() && r.lastTouch.Before(v.opened) && now.Sub(r.lastTouch) < p.policy.warm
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
		if r := p.history[id]; r != nil && now.Before(r.retry) {
			continue
		}
		score := p.benefitLocked(id, now)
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
		recent   bool
		midpoint time.Time
		score    float64
	}
	// A rapid return after a close is evidence that the spare slot would
	// avoid another dial. Use only the two independent business touches
	// across the session boundary. A scan or a maintenance refill cannot
	// buy more capacity on its own.
	recurringLimit := max(p.policy.low, p.policy.high-1)
	// Remember a recent repeated miss even after the losing session was
	// evicted. Retain one slot within the existing high watermark until
	// the evidence cools. No prefetch or increase in maximum degree.
	for id, r := range p.history {
		if r.returned && p.peers[id] == nil && now.Sub(r.lastTouch) < p.policy.warm {
			recurringLimit = p.policy.high
			break
		}
	}
	for _, e := range order {
		r, v := p.history[e.id], p.peers[e.id]
		if keep[e.id] && r != nil && !r.previousTouch.IsZero() && r.previousTouch.Before(v.opened) && !r.lastTouch.Before(v.opened) &&
			now.Sub(r.previousTouch) < p.policy.warm && now.Sub(r.lastTouch) < p.policy.transient {
			recurringLimit = p.policy.high
			break
		}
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
				c.recent = true
				c.limit = p.policy.high
			case age < p.policy.warm && r.value(now) > 1.2:
				c.limit = recurringLimit
				c.midpoint = r.previousTouch.Add(r.lastTouch.Sub(r.previousTouch) / 2).Add(r.reuseBias(now))
			}
		}
		idle = append(idle, c)
	}
	// Use the midpoint of two independent visits: a returning peer can
	// overtake a cooling hotspot, but a single scan has no second vote.
	slices.SortFunc(idle, func(a, b candidate) int {
		if a.recent != b.recent {
			if a.recent {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(a.limit, b.limit), a.midpoint.Compare(b.midpoint), cmp.Compare(a.score, b.score))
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

// Use the same decaying demand, latency and warm-session signal as the pool.
// A cooling transport can still serve a plan after fresh grant verification.
func (l *meshLink) planBenefit(id string) float64 {
	p := l.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.benefitLocked(id, time.Now())
}
func (p *peerPool) benefitLocked(id string, now time.Time) float64 {
	var score float64
	if r := p.history[id]; r != nil {
		score = r.utility(now)
		if now.Sub(r.lastWork) < time.Minute {
			score += 2
		}
	}
	if v := p.peers[id]; v != nil && v.session != nil {
		score++
	}
	return score
}

// Reuse value and forwarding value are different. A costly handshake makes
// reuse more valuable, but persistent delay should not win a routing contest.
func (r *peerRecord) utility(now time.Time) float64 {
	delay := r.forwardCost(now)
	if delay == 0 {
		delay = r.latency
	}
	ms := float64(delay) / float64(time.Millisecond)
	heat := r.value(now)
	return 4*math.Log2(1+heat) - 3*math.Log2(1+ms/40) - float64(r.failures)
}
func (r *peerRecord) forwardCost(now time.Time) time.Duration {
	if r.samples < 2 || now.Sub(r.forward.last) > directoryTTL {
		return 0
	}
	if r.samples < 3 {
		return r.forward.mean
	}
	a, b, c := r.recent[0], r.recent[1], r.recent[2]
	median := max(min(a, b), min(max(a, b), c))
	return (median*3 + r.forward.mean) / 4
}
func (r *peerRecord) reuseBias(now time.Time) time.Duration {
	if r.cold.mean == 0 || now.Sub(r.cold.last) > 10*time.Minute || r.previousTouch.IsZero() {
		return 0
	}
	// Compare avoided setup to the cost of one warm exchange, with a
	// bounded credit. Recency still wins when a hotspot moves.
	ratio := float64(r.cold.mean) / float64(max(time.Millisecond, r.forwardCost(now)))
	credit := min(3., math.Log2(1+ratio))
	return time.Duration(float64(4*time.Second) * credit)
}

func (r *peerRecord) observeForward(d time.Duration, now time.Time) {
	if now.Sub(r.forward.last) > directoryTTL {
		r.samples = 0
		r.forward = rpcEstimate{}
	}
	r.recent[r.samples%len(r.recent)] = d
	r.samples++
	r.forward.sample(d, now)
}
