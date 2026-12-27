//go:build mesh

package main

import (
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/mesh"
)

// Inert sessions isolate policy boundaries from transport jitter. They
// have no TLS writer or done channel, so only apply the policy selection.
func applyIdlePolicy(p *peerPool, now time.Time) {
	for _, victim := range p.idleCandidatesLocked(now) {
		p.retireLocked(victim.id, victim.conn)
	}
}

func TestSparseRetention(t *testing.T) {
	now := time.Now()
	p := &peerPool{peers: map[string]*peerConn{}, history: map[string]*peerRecord{}, policy: defaultPolicy()}
	p.policy.low, p.policy.high = 3, 6
	add := func(id string, age int, touches ...int) {
		p.peers[id] = &peerConn{session: &mesh.Session{}, retire: make(chan struct{}), opened: now.Add(-time.Duration(age) * time.Second)}
		for _, sec := range touches {
			p.touchLocked(id, p.peers[id], now.Add(-time.Duration(sec)*time.Second))
		}
	}
	for _, id := range []string{"a", "b", "c", "d"} {
		add(id, 60, 5)
	}
	// All new dials (including one in use) are still in grace.
	for _, id := range []string{"x", "y", "z", "w"} {
		add(id, 5, 5)
	}
	p.peers["w"].users = 1
	applyIdlePolicy(p, now)
	if len(p.peers) != 8 {
		t.Fatal("grace displaced established peers")
	}
	p.peers["w"].users = 0
	for _, id := range []string{"x", "y", "z", "w"} {
		p.peers[id].opened = now.Add(-10 * time.Second)
		p.history[id].lastWork = now.Add(-10 * time.Second)
	}
	add("old", 200, 190, 135, 105, 75, 15)
	add("periodic", 55, 50, 15, 14, 13)
	applyIdlePolicy(p, now)
	// The four hot peers survive despite low=3. LRU-2 picks periodic
	// over the higher-scoring old hotspot and a scan gets no spare slot.
	for _, id := range []string{"a", "b", "c", "d", "periodic"} {
		if p.peers[id] == nil {
			t.Fatal("evicted", id)
		}
	}
	if len(p.peers) != 5 || !p.history["periodic"].previousTouch.Equal(now.Add(-50*time.Second)) {
		t.Fatal("wrong retention or duplicate heat")
	}
	applyIdlePolicy(p, now.Add(10*time.Minute))
	if len(p.peers) != 0 {
		t.Fatal("did not drain")
	}
}

func TestSparseReturnedPeer(t *testing.T) {
	now := time.Now()
	for _, returned := range []bool{false, true} {
		p := &peerPool{peers: map[string]*peerConn{}, history: map[string]*peerRecord{}, policy: defaultPolicy()}
		p.policy.low, p.policy.high = 2, 4
		add := func(id string, age int, touches ...int) {
			v := &peerConn{session: &mesh.Session{}, retire: make(chan struct{}), opened: now.Add(-time.Duration(age) * time.Second)}
			p.peers[id] = v
			for _, sec := range touches {
				p.touchLocked(id, v, now.Add(-time.Duration(sec)*time.Second))
			}
		}
		add("hot", 90, 4)
		add("cooled", 120, 50, 30)
		if returned {
			add("periodic", 20, 55, 15)
		} else {
			add("periodic", 90, 55, 15)
		}
		add("regular", 90, 40, 20)
		add("scan", 18, 18)
		applyIdlePolicy(p, now)
		if p.peers["hot"] == nil || p.peers["regular"] == nil || p.peers["periodic"] == nil ||
			p.peers["scan"] != nil || (p.peers["cooled"] != nil) != returned {
			t.Fatal("spare slot must depend on a real return, never displacing recent traffic", returned)
		}
	}
}

func TestSparseRefillDeadline(t *testing.T) {
	now := time.Now()
	p := &peerPool{peers: map[string]*peerConn{}, history: map[string]*peerRecord{}, policy: defaultPolicy()}
	peer := mesh.TrustedPeer{Node: "lab/build", PublicKey: make([]byte, 32)}
	known := []mesh.TrustedPeer{peer}
	r := p.recordFor(peer.Node, mesh.Fingerprint(peer.PublicKey))
	r.heat, r.lastWork, r.lastTouch = 12, now, now
	cutoff := now.Add(p.policy.backbone - p.policy.grace)
	if p.replenish(known, cutoff.Add(-time.Second)) != peer.Node || p.replenish(known, cutoff) != "" {
		t.Fatal("late refill")
	}
	p.peers[peer.Node] = &peerConn{session: &mesh.Session{}, retire: make(chan struct{}), opened: cutoff, last: cutoff}
	applyIdlePolicy(p, now.Add(p.policy.backbone))
	if len(p.peers) != 0 {
		t.Fatal("refill bought another lifetime")
	}
}
