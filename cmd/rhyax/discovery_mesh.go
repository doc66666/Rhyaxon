//go:build mesh

package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const (
	relayFanout = 2
	relayDepth  = 3
	relayBudget = 3 * time.Second
)

// Wire types deliberately have no task, file, address or grant fields.
type relayQuery struct {
	ID          string
	Tags        []string
	Hops, Limit int
	Until       int64
}
type suggestion struct {
	via     string // set locally from the authenticated response, never decoded from the wire
	Node    string
	Expires int64
}
type relayAnswer struct {
	Status  string
	Matches []suggestion
}

func matchGrant(peer localPeer, q searchSpec) (bridge.Share, bool) {
	for _, g := range peer.Shares {
		if g.Kind == "intro" && q.Kind == "intro" && bridge.HasLabels(g.Tags, q.Tags) {
			return g, true
		}
		want := q.Kind
		if want == "project" {
			want = "plan"
		}
		if (g.Kind == want || (want == "profile" || want == "intro") && g.Kind == "plan" && g.Automatic) && g.Project == (q.Kind == "project") && g.ID != "" && g.BoundTask == "" && g.Profile != nil && (g.Profile.Slots > 0 || g.Profile.Queueable && !g.Project) && bridge.HasCapabilities(*g.Profile, q.Tags) {
			return g, true
		}
	}
	return bridge.Share{}, false
}

// Prefer neighbors with a matching local observation, then explore a bounded
// number of unobserved peers. No dialing just to score or sort neighbors.
func (l *meshLink) priority(q searchSpec) []localPeer {
	peers := l.localPeers().Peers
	if q.Kind == "intro" {
		l.preferHints(peers, routeKey(q.Tags), time.Now())
		l.pool.mu.Lock()
		preferRoutes(peers, l.pool.history, routeKey(q.Tags), time.Now())
		l.pool.mu.Unlock()
	}
	var first, warm, other []localPeer
	for _, peer := range peers {
		if peer.Tier == "cooldown" || q.automatic && peer.Subject != l.station.host.Owner {
			continue
		}
		if _, ok := matchGrant(peer, q); ok {
			first = append(first, peer)
		} else if q.Kind == "intro" && (peer.Online || peer.Connected) {
			warm = append(warm, peer)
		} else {
			other = append(other, peer)
		}
	}
	return append(append(first, warm...), other...)
}

func (l *meshLink) lookup(ctx context.Context, q searchSpec) (discoveryResult, error) {
	out := discoveryResult{Hints: []discoveryHint{}, Status: "not_found"}
	tags, err := bridge.Labels(q.Tags)
	if err != nil || !slices.Contains([]string{"profile", "plan", "project", "swarm"}, q.Kind) || q.Limit < 0 || q.Limit > maxHints || !q.localOnly && (len(tags) == 0 || len(tags) > 8) {
		return out, c.ErrInvalid
	}
	tags = bridge.SearchLabels(tags)
	q.Tags = tags
	if q.Limit == 0 {
		q.Limit = 1
	}
	local, cancel := context.WithTimeout(ctx, relayBudget)
	defer cancel()
	direct := l.priority(q)
	budget := min(maxHints, l.pool.policy.low+1)
	for _, peer := range direct {
		if _, ok := matchGrant(peer, q); !ok {
			if q.automatic && !q.localOnly {
				break // Ask neighbors before probing unobserved paired devices.
			}
			// A limit is a ceiling, not a reason to probe unrelated devices.
			if len(out.Hints) > 0 && !q.localOnly {
				break
			}
			if peer.Online && len(peer.Shares) > 0 && !q.localOnly {
				continue
			}
		}
		if q.automatic && !q.localOnly {
			// Only a hint. The coordinator checks the issuer before planning.
			out.Hints = append(out.Hints, discoveryHint{peer.Node, "observed", time.Now().Add(directoryTTL).UnixMilli()})
			if len(out.Hints) == q.Limit {
				break
			}
			continue
		}
		if budget == 0 {
			break
		}
		budget--
		if err := l.refresh(local, peer.Node); err != nil {
			out.Status = "unreachable"
			if errors.Is(err, c.ErrDenied) {
				out.Status = "denied"
			}
			if local.Err() != nil {
				break
			}
			continue
		}
		for _, current := range l.localPeers().Peers {
			if current.Node != peer.Node {
				continue
			}
			if g, ok := matchGrant(current, q); ok {
				out.Hints = append(out.Hints, discoveryHint{current.Node, "ready", min(g.Expires.UnixMilli(), time.Now().Add(directoryTTL).UnixMilli())})
			}
			break
		}
		if len(out.Hints) == q.Limit {
			break
		}
	}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if len(out.Hints) == 0 && !q.localOnly {
		// Only explicit searches send labels beyond a directly paired device.
		// Search the usual two hops first. Expand only an unresolved
		// frontier, with the same deadline. Do not walk past a valid hit.
		reply := l.findRoutes(ctx, q)
		if reply.Status != "not_found" && reply.Status != "found" {
			out.Status = reply.Status
		}
		for _, v := range reply.Matches {
			if v.Expires <= time.Now().UnixMilli() {
				continue
			}
			status := "needs_pairing"
			if q.automatic && l.Pin(v.Node) == "" && v.via != "" {
				_ = l.introduceOwn(ctx, v.via, v.Node)
			}
			if _, ok := l.Identity(v.Node); ok {
				status = "needs_grant"
			}
			out.Hints = append(out.Hints, discoveryHint{Node: v.Node, Status: status, Expires: v.Expires})
			if len(out.Hints) >= q.Limit {
				break
			}
		}
	}
	if len(out.Hints) > 0 {
		out.Status = "found"
	} else if len(direct) == 0 && len(l.TrustedPeers()) != 0 {
		out.Status = "unreachable"
	}
	return out, ctx.Err()
}

func (l *meshLink) introduce(ctx context.Context, from string, q relayQuery) (relayAnswer, error) {
	now := time.Now()
	expiry := time.UnixMilli(q.Until)
	tags, err := bridge.Labels(q.Tags)
	if err != nil || len(tags) == 0 || len(tags) > 8 || !slices.Equal(tags, q.Tags) || len(q.ID) < 16 || len(q.ID) > 64 || q.Hops < 1 || q.Hops > relayDepth || q.Limit < 1 || q.Limit > maxHints || expiry.After(now.Add(relayBudget+time.Second)) {
		return relayAnswer{}, c.ErrInvalid
	}
	if !expiry.After(now) {
		return relayAnswer{Status: "expired"}, nil
	}
	h := l.station.host
	var allowedUntil time.Time
	if l.ownerEpochs()[from] != "" && bridge.HasCapabilities(l.station.localResources(), q.Tags) {
		allowedUntil = now.Add(directoryTTL)
	}
	for _, g := range h.List(from) {
		if g.Kind == "intro" && g.Expires.After(now) && bridge.HasLabels(g.Tags, q.Tags) {
			allowedUntil = g.Expires
			break
		}
	}
	// An earlier request through a different, unauthorized neighbor must
	// not suppress the owner's response to the authorized neighbor. Forward
	// a query at most once per node, independent of the incoming edge.
	key := q.ID
	if !allowedUntil.IsZero() {
		key += "\x00" + from
	}
	p := l.pool
	p.mu.Lock()
	for id, t := range p.seen {
		if !now.Before(t) {
			delete(p.seen, id)
		}
	}
	if _, seen := p.seen[key]; seen || len(p.seen) >= 256 {
		p.mu.Unlock()
		return relayAnswer{Status: "not_found"}, nil
	}
	p.seen[key] = expiry
	if !allowedUntil.IsZero() {
		p.stats.Introductions++
		p.mu.Unlock()
		return relayAnswer{Status: "found", Matches: []suggestion{{Node: h.Node, Expires: min(allowedUntil.UnixMilli(), now.Add(directoryTTL).UnixMilli())}}}, nil
	}
	p.mu.Unlock()
	if q.Hops == 1 {
		for _, peer := range l.TrustedPeers() {
			if peer.Subject == h.Owner && peer.Node != from {
				return relayAnswer{Status: "deeper"}, nil
			}
		}
		return relayAnswer{Status: "denied"}, nil
	}
	q.Hops--
	answer := l.forward(ctx, from, q)
	if answer.Status == "not_found" {
		answer.Status = "denied"
	}
	return answer, nil
}

func (l *meshLink) forward(ctx context.Context, from string, q relayQuery) relayAnswer {
	out := relayAnswer{Status: "not_found"}
	h := l.station.host
	seen := map[string]bool{h.Node: true, from: true}
	n := 0
	deeper := false
	for _, peer := range l.relayOrder(q, from) {
		if peer.Subject != h.Owner || seen[peer.Node] {
			continue
		}
		// A fresh unrelated introduction cannot resolve this last hop.
		if q.Hops == 1 && peer.Online && slices.ContainsFunc(peer.Shares, func(g bridge.Share) bool { return g.Kind == "intro" || g.Kind == "plan" && g.Automatic && !g.Project }) {
			if _, ok := matchGrant(peer, searchSpec{Kind: "intro", Tags: q.Tags}); !ok {
				deeper = true
				continue
			}
		}
		if n == relayFanout {
			break
		}
		n++
		remain := time.Until(time.UnixMilli(q.Until))
		if remain <= 0 || ctx.Err() != nil {
			out.Status = "expired"
			break
		}
		call, cancel := context.WithTimeout(ctx, min(remain, time.Duration(q.Hops)*700*time.Millisecond))
		var ans relayAnswer
		l.pool.mu.Lock()
		l.pool.stats.FindQueries++
		if from != "" {
			l.pool.stats.RelayedQueries++
		}
		l.pool.mu.Unlock()
		err := l.control(call, peer.Node, "directory.find", q, &ans)
		cancel()
		if err != nil {
			out.Status = "unreachable"
			if errors.Is(err, c.ErrDenied) {
				out.Status = "denied"
			}
			continue
		}
		if ans.Status == "deeper" {
			deeper = true
		}
		if ans.Status == "denied" || ans.Status == "unreachable" || ans.Status == "expired" {
			out.Status = ans.Status
		}
		if ans.Status == "not_found" || ans.Status == "denied" {
			l.rememberRoute(peer.Node, q.Tags, false)
		}
		if ans.Status != "found" || len(ans.Matches) > q.Limit {
			continue
		}
		before := len(out.Matches)
		for _, item := range ans.Matches {
			owner, name, ok := strings.Cut(item.Node, "/")
			if seen[item.Node] || !ok || owner != h.Owner || name == "" || len(name) > 128 || strings.ContainsAny(name, "/\r\n\t") || q.Hops == 1 && item.Node != peer.Node || managedOwner(owner) && !validManagedNode(item.Node, owner) {
				continue
			}
			now := time.Now()
			if item.Expires <= now.UnixMilli() {
				out.Status = "expired"
				continue
			}
			item.Expires = min(item.Expires, now.Add(directoryTTL).UnixMilli())
			item.via = peer.Node
			seen[item.Node] = true
			out.Matches = append(out.Matches, item)
			if len(out.Matches) == q.Limit {
				break
			}
		}
		if len(out.Matches) > before {
			l.rememberRoute(peer.Node, q.Tags, true)
		}
		if len(out.Matches) == q.Limit {
			break
		}
	}
	if len(out.Matches) > 0 {
		out.Status = "found"
	} else if deeper {
		out.Status = "deeper"
	}
	return out
}
