//go:build mesh

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"hash/maphash"
	"math"
	"slices"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
)

// Directional hints, not grants. Bound the vocabulary and retain neither
// free-form queries nor the identities of remote resources behind a relay.
type routeExperience struct {
	value float64
	at    time.Time
}

// On the wider pass keep the first route, and sample a different direction
// for the remaining slot when there are more relays than the fanout. Do not
// displace an explicit introduction. Randomness is stable within a request.
func exploreRoute(peers []localPeer, tags []string, draw uint64) {
	if len(peers) <= relayFanout || routeKey(tags) == "" {
		return
	}
	i := relayFanout - 1
	if _, ok := matchGrant(peers[i], searchSpec{Kind: "intro", Tags: tags}); ok {
		return
	}
	// A newly dialed leaf becomes warm for the next capability lookup.
	// Explore within the same tier so it cannot displace a known relay.
	end := len(peers)
	if peers[i].Online || peers[i].Connected {
		end = relayFanout
		for end < len(peers) && (peers[end].Online || peers[end].Connected) {
			end++
		}
	}
	if end == relayFanout {
		return
	}
	j := relayFanout + int(draw%uint64(end-relayFanout))
	peers[i], peers[j] = peers[j], peers[i]
}

func (l *meshLink) relayOrder(q relayQuery, from string) []localPeer {
	peers := l.priority(searchSpec{Kind: "intro", Tags: q.Tags})
	peers = slices.DeleteFunc(peers, func(p localPeer) bool { return p.Node == from || p.Subject != l.station.host.Owner })
	if q.Hops == relayDepth {
		exploreRoute(peers, q.Tags, maphash.String(l.pool.policy.seed, q.ID))
	}
	return peers
}

func routeKey(tags []string) string {
	if len(tags) != 1 {
		return ""
	}
	return bridge.CapabilityID(tags[0])
}

func (r routeExperience) score(now time.Time) float64 {
	if r.at.IsZero() || now.Sub(r.at) >= 30*time.Minute {
		return 0
	}
	return r.value * math.Exp2(-now.Sub(r.at).Minutes()/5)
}

func (r *peerRecord) learnRoute(id string, hit bool, now time.Time) {
	if id == "" {
		return
	}
	if r.routes == nil {
		r.routes = map[string]routeExperience{}
	}
	score := r.routes[id].score(now)
	if hit {
		score = min(3, 1+max(0, score))
	} else {
		// A stale route should lose priority on the first confirmed miss.
		score = max(-1, min(0, score)-0.5)
	}
	r.routes[id] = routeExperience{score, now}
}

// Start from the existing connection ranking (including its rotating
// exploration slot). Preserve this order for equal and expired observations.
func preferRoutes(peers []localPeer, records map[string]*peerRecord, id string, now time.Time) {
	if id == "" {
		return
	}
	score := func(p localPeer) float64 {
		if r := records[p.Node]; r != nil {
			return r.routes[id].score(now)
		}
		return 0
	}
	slices.SortStableFunc(peers, func(a, b localPeer) int {
		x, y := score(a), score(b)
		if x > y {
			return -1
		}
		if x < y {
			return 1
		}
		return 0
	})
}

func (l *meshLink) rememberRoute(node string, tags []string, hit bool) {
	p := l.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if r := p.history[node]; r != nil {
		r.learnRoute(routeKey(tags), hit, time.Now())
	}
}

type routeFlight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	reply   relayAnswer
}

// Only coalesce identical outgoing directory searches on this local host.
// Inbound introductions must still check the caller's own grant. Each waiter
// has its own lifetime; do not let the first cancellation abort a shared RPC.
func (l *meshLink) findRoutes(ctx context.Context, q searchSpec) relayAnswer {
	keyBytes, _ := json.Marshal(q)
	key := string(keyBytes)
	p := l.pool
	p.mu.Lock()
	if p.queries == nil {
		p.queries = make(map[string]*routeFlight)
	}
	f := p.queries[key]
	if f == nil {
		if p.ctx.Err() != nil || len(p.queries) >= 256 {
			p.mu.Unlock()
			return relayAnswer{Status: "unreachable"}
		}
		call, cancel := context.WithTimeout(p.ctx, relayBudget)
		f = &routeFlight{done: make(chan struct{}), cancel: cancel}
		p.queries[key] = f
		p.wg.Go(func() {
			defer cancel()
			until, _ := call.Deadline()
			ask := relayQuery{rand.Text(), q.Tags, 2, q.Limit, until.UnixMilli()}
			reply := l.forward(call, "", ask)
			if reply.Status == "deeper" && call.Err() == nil {
				ask.ID, ask.Hops = rand.Text(), relayDepth
				reply = l.forward(call, "", ask)
				if reply.Status == "deeper" {
					reply.Status = "not_found"
				}
			}
			p.mu.Lock()
			f.reply = reply
			if p.queries[key] == f {
				delete(p.queries, key)
			}
			close(f.done)
			p.mu.Unlock()
		})
	} else {
		p.stats.JoinedQueries++
	}
	f.waiters++
	p.mu.Unlock()
	select {
	case <-f.done:
		return f.reply
	case <-ctx.Done():
		p.mu.Lock()
		f.waiters--
		if f.waiters == 0 && p.queries[key] == f {
			delete(p.queries, key)
			f.cancel()
		}
		p.mu.Unlock()
		return relayAnswer{Status: "expired"}
	}
}
