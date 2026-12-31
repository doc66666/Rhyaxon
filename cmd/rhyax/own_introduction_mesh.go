//go:build mesh

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
)

// Explicit discovery or an alternate path trial. The common device checks both pinned keys.
// No task text, execution permissions or user credentials travel this path.
func (l *meshLink) introduceOwn(ctx context.Context, via, target string) error {
	return l.introducePinned(ctx, via, target, "")
}

func (l *meshLink) introduceLeader(ctx context.Context, via string, x deskChoice) error {
	return l.introducePinned(ctx, via, x.Node, x.Pin)
}

func (l *meshLink) introducePinned(ctx context.Context, via, target, pin string) error {
	owner := l.station.host.Owner
	epoch := l.ownerEpochs()[via]
	if l.retired(target) || l.station.leaving.Load() || !managedOwner(owner) || !validManagedNode(target, owner) || target == l.station.host.Node || epoch == "" || l.Pin(target) != "" {
		return c.ErrDenied
	}
	inv, err := l.CreateInvitation(5*time.Minute, "own-device")
	if err != nil {
		return err
	}
	data, err := json.Marshal(inv)
	if err != nil {
		return err
	}
	var acc mesh.Acceptance
	req := deskRequest{Action: "own.refer", Worker: target, ID: pin, Data: data}
	if err = l.control(ctx, via, "directory.desk", req, &acc); err != nil {
		return err
	}
	if acc.InvitationID != inv.ID || acc.Accepter.Node != target || acc.Accepter.Subject != owner || l.ownerEpochs()[via] != epoch || pin != "" && mesh.Fingerprint(acc.Accepter.PublicKey) != pin {
		return c.ErrDenied
	}
	_, err = l.CompletePair(&acc, func(aud, node, subject string) bool {
		return !l.retired(node) && aud == "own-device" && node == target && subject == owner
	})
	if err != nil {
		return err
	}
	return l.station.syncOwnDevices()
}

func (l *meshLink) serveIntroduction(ctx context.Context, actor string, q deskRequest) (any, error) {
	owner := l.station.host.Owner
	var inv mesh.Invitation
	if l.retired(q.Worker) || !managedOwner(owner) || l.ownerEpochs()[actor] == "" || json.Unmarshal(q.Data, &inv) != nil || inv.JoinerAudience != "own-device" || inv.Inviter.Subject != owner || !validManagedNode(inv.Inviter.Node, owner) || inv.Inviter.Node == l.station.host.Node {
		return nil, c.ErrDenied
	}
	if q.Action == "own.accept" {
		if inv.Inviter.Node != q.Worker || actor == q.Worker {
			return nil, c.ErrDenied
		}
		acc, err := l.Pair("accept", q.Data)
		if err != nil {
			return nil, err
		}
		return acc, l.station.syncOwnDevices()
	}
	if q.Action != "own.refer" || inv.Inviter.Node != actor || actor == q.Worker || l.ownerEpochs()[q.Worker] == "" {
		return nil, c.ErrDenied
	}
	src, dst := l.projectRoute(actor), l.projectRoute(q.Worker)
	if len(src.Key) == 0 || len(dst.Key) == 0 || q.ID != "" && mesh.Fingerprint(dst.Key) != q.ID || !bytes.Equal(src.Key, inv.Inviter.PublicKey) {
		return nil, c.ErrDenied
	}
	var acc mesh.Acceptance
	req := deskRequest{Action: "own.accept", Worker: actor, Data: q.Data}
	if err := l.control(ctx, q.Worker, "directory.desk", req, &acc); err != nil {
		return nil, err
	}
	if acc.InvitationID != inv.ID || acc.Accepter.Node != q.Worker || acc.Accepter.Subject != owner || !bytes.Equal(dst.Key, acc.Accepter.PublicKey) || !bytes.Equal(dst.Key, l.projectRoute(q.Worker).Key) {
		return nil, c.ErrDenied
	}
	return acc, nil
}

// Resolve a single named two-hop hint. Only the authenticated common neighbour
// may introduce us. The topology is never used as a grant or a dial address.
func (l *meshLink) resolvePlanPeer(ctx context.Context, net localNetwork, key string) (string, error) {
	if !validMapKey(key) {
		return "", c.ErrInvalid
	}
	epochs := l.ownerEpochs()
	for _, via := range net.Peers {
		if epochs[via.Node] == "" || !via.Online {
			continue
		}
		linked := false
		for _, row := range net.Topology {
			if row.ID != mapKey(via.Node) || row.Hops != 1 {
				continue
			}
			for _, edge := range row.Links {
				if edge.To == key {
					linked = true
					break
				}
			}
		}
		if !linked {
			continue
		}
		var target string
		probe, cancel := context.WithTimeout(ctx, l.controlBudget(via.Node, "directory.resolve", 2500*time.Millisecond))
		err := l.control(probe, via.Node, "directory.resolve", key, &target)
		cancel()
		if err != nil || mapKey(target) != key || l.ownerEpochs()[via.Node] != epochs[via.Node] {
			continue
		}
		if l.Pin(target) == "" {
			if err = l.introduceOwn(ctx, via.Node, target); err != nil {
				continue
			}
		}
		if l.ownerEpochs()[target] != "" {
			return target, nil
		}
	}
	return "", c.ErrNotFound
}

// A leaf dependent on a single lighthouse path can afford one alternate.
// Only the authenticated first-hop row contributes candidates. A forwarded
// label is not a peer identity. Prefer a well-connected direct neighbour,
// spreading equal candidates between leaves by rendezvous hashing.
func alternativeLeaf(n localNetwork, owner string, epochs map[string]string) (string, string) {
	if len(epochs) != 1 || len(n.Topology) == 0 {
		return "", ""
	}
	var via string
	for _, p := range n.Peers {
		if epochs[p.Node] != "" && p.Subject == owner && p.Online && p.Route == "relay" {
			via = p.Node
		}
	}
	if via == "" {
		return "", ""
	}
	rows := map[string]mapRow{}
	for _, r := range n.Topology {
		rows[r.ID] = r
	}
	parent := rows[mapKey(via)]
	if parent.Hops != 1 || parent.Age >= mapExpiry.Milliseconds() {
		return "", ""
	}
	self := n.Topology[0].ID
	best, score, tie := "", -1, ""
	for _, e := range parent.Links {
		if e.To == self || e.Route != "direct" || !validMapKey(e.To) {
			continue
		}
		r := rows[e.To]
		rank := 0
		for _, back := range r.Links {
			if back.To == parent.ID {
				if back.Route == "direct" {
					rank = 1
				} else if r.Age <= parent.Age {
					rank = -1
				}
			}
		}
		if rank < 0 {
			continue
		}
		t := mapKey(self + "/" + e.To)
		if rank > score || rank == score && t > tie {
			best, score, tie = e.To, rank, t
		}
	}
	return via, best
}

type leafTrial struct {
	mu     sync.Mutex
	active bool
	after  time.Time
	last   []string
}

func (l *meshLink) tryAlternate(ctx context.Context) {
	if !managedOwner(l.station.host.Owner) || l.station.leaving.Load() {
		return
	}
	epochs := l.ownerEpochs()
	if len(epochs) == 0 {
		return
	}
	t := &l.leaf
	t.mu.Lock()
	if t.active || time.Now().Before(t.after) {
		t.mu.Unlock()
		return
	}
	t.active = true
	t.mu.Unlock()
	n := l.localPeers()
	l.projectMap(&n)
	if len(epochs) > 1 {
		picks := bridgeCandidates(n, epochs)
		t.mu.Lock()
		if len(picks) < 2 || !slices.Equal(picks, t.last) {
			t.last = picks
			t.active = false
			t.mu.Unlock()
			return
		}
		t.mu.Unlock()
		go func() {
			defer func() { t.mu.Lock(); t.active = false; t.after = time.Now().Add(mapInterval); t.mu.Unlock() }()
			// Close the ring when several islands rely on one node. A bare
			// chain would make every interior peer a new cut vertex on loss.
			if len(picks) > 2 {
				picks = append(slices.Clone(picks), picks[0])
			}
			l.bridgeSurvivors(ctx, picks)
		}()
		return
	}
	via, key := alternativeLeaf(n, l.station.host.Owner, epochs)
	if key == "" {
		t.mu.Lock()
		t.active = false
		t.mu.Unlock()
		return
	}
	go func() {
		defer func() { t.mu.Lock(); t.active = false; t.after = time.Now().Add(mapExpiry); t.mu.Unlock() }()
		probe, stop := context.WithTimeout(ctx, 4*l.controlBudget(via, "directory.desk", 2500*time.Millisecond))
		defer stop()
		target, err := l.resolvePlanPeer(probe, n, key)
		if err != nil || target == "" {
			return
		}
		// Exercise the actual transport including ICE. Only established, measured
		// sessions enter the normal neighbour ranking and eviction policy.
		if _, release, err := l.acquire(probe, target); err == nil {
			release()
		}
	}()
}

// Remove this vertex from the observed graph. Each remaining component
// contributes one low-degree authenticated neighbour. Connecting those in
// a ring uses at most k introductions, without turning every leaf into a hub.
// Available (paired) routes count as backups even when the session is cold.
func bridgeCandidates(n localNetwork, epochs map[string]string) []string {
	if len(n.Topology) == 0 {
		return nil
	}
	self := n.Topology[0].ID
	peers := map[string]string{}
	for _, p := range n.Peers {
		if p.Online && p.Connected && epochs[p.Node] != "" {
			peers[mapKey(p.Node)] = p.Node
		}
	}
	graph := map[string][]string{}
	var ids []string
	for _, r := range n.Topology[1:] {
		if r.ID == self || r.Age >= mapExpiry.Milliseconds() {
			continue
		}
		for _, e := range r.Links {
			if e.Route != "direct" && e.Route != "relay" && e.Route != "available" {
				continue
			}
			if e.To == self {
				if r.Hops == 1 && peers[r.ID] != "" {
					ids = append(ids, r.ID)
				}
				continue
			}
			graph[r.ID] = append(graph[r.ID], e.To)
			graph[e.To] = append(graph[e.To], r.ID)
		}
	}
	slices.Sort(ids)
	slices.SortStableFunc(ids, func(a, b string) int { return len(graph[a]) - len(graph[b]) })
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		if seen[id] {
			continue
		}
		out = append(out, peers[id])
		seen[id] = true
		q := []string{id}
		for i := 0; i < len(q); i++ {
			for _, adj := range graph[q[i]] {
				if !seen[adj] {
					seen[adj] = true
					q = append(q, adj)
				}
			}
		}
	}
	return out
}
