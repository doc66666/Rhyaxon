//go:build mesh

package main

import (
	"context"
	"errors"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Estimate whole control RPCs, including setup. A warm stream must not teach
// a cold relay dial to use a LAN deadline. Samples belong to one pairing epoch.
type controlKey struct {
	op          string
	relay, cold bool
}
type rpcEstimate struct {
	mean, variation time.Duration
	last            time.Time
}

func (e *rpcEstimate) sample(d time.Duration, now time.Time) {
	if d <= 0 {
		return
	}
	if e.mean == 0 || now.Sub(e.last) > 2*time.Minute {
		e.mean = d
		e.variation = d / 2
	} else {
		delta := d - e.mean
		if delta < 0 {
			delta = -delta
		}
		e.variation = (3*e.variation + delta) / 4
		e.mean = (7*e.mean + d) / 8
	}
	e.last = now
}
func (p *peerPool) controlKeyLocked(id, op string, via bool) controlKey {
	v := p.peers[id]
	return controlKey{op, via, v == nil || v.session == nil}
}
func (r *peerRecord) budget(k controlKey, floor time.Duration, now time.Time) time.Duration {
	base := floor
	if k.relay {
		base = max(base, 2200*time.Millisecond)
	}
	if k.cold {
		base = max(base, 2500*time.Millisecond)
	}
	if r == nil {
		return base
	}
	e := r.estimates[k]
	if e.mean > 0 && now.Sub(e.last) < 2*time.Minute {
		base = max(base, e.mean+4*e.variation+250*time.Millisecond)
	} else if r.latency > 0 {
		base = max(base, 2*r.latency+350*time.Millisecond)
	}
	if !r.suspectSince.IsZero() {
		base += base / 2
	}
	return max(floor, min(6*time.Second, base))
}
func (l *meshLink) controlBudget(id, op string, floor time.Duration) time.Duration {
	via := !l.Node.RelayActivity(id).IsZero() && !l.Node.HasDirectPath(id)
	p := l.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	return max(floor, min(6500*time.Millisecond, p.history[id].budget(p.controlKeyLocked(id, op, via), floor, time.Now())+p.schedulerLag))
}
func (p *peerPool) observeControlLocked(id, pin string, k controlKey, started time.Time, err error) {
	r := p.recordFor(id, pin)
	now := time.Now()
	if err == nil {
		if r.estimates == nil {
			r.estimates = make(map[controlKey]rpcEstimate)
		}
		e := r.estimates[k]
		e.sample(now.Sub(started), now)
		if k.op == "dial" {
			r.cold.sample(now.Sub(started), now)
		}
		if strings.HasPrefix(k.op, "directory.topology") {
			r.observeForward(now.Sub(started), now)
		}
		r.estimates[k] = e
	} else if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, c.ErrOffline) {
		// Multiple calls already in flight count as one observation. Only a
		// subsequent independent failure can invalidate a recent authenticated peer.
		if r.connected && r.seen.After(started) {
			return
		}
		if r.connected && now.Sub(r.seen) < directoryTTL {
			if r.suspectSince.IsZero() {
				r.suspectSince = now
				r.verifyAfter = now.Add(500*time.Millisecond + p.schedulerLag)
				return
			}
			if started.Before(r.suspectSince.Add(400 * time.Millisecond)) {
				return
			}
		}
	}
	p.observeLocked(id, pin, err, now.Sub(started))
}
