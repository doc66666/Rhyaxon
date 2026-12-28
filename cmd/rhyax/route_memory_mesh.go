//go:build mesh

package main

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	"github.com/doc66666/Rhyaxon/internal/bridge/synapse"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/learning"
	"github.com/doc66666/Rhyaxon/internal/mesh"
	ms "github.com/doc66666/Rhyaxon/internal/mesh/memorysync"
)

// Return a change token only to an explicitly enabled, still-paired owner.
func (l *meshLink) routeVersions() map[string]uint64 {
	d := &l.station.desk
	d.mu.Lock()
	share := maps.Clone(d.state.Routes.Share)
	updated := d.state.Routes.Updated
	d.mu.Unlock()
	if len(share) == 0 {
		return nil
	}
	epochs := l.ownerEpochs()
	versions := map[string]uint64{}
	for id, e := range share {
		if e != "" && epochs[id] == e {
			versions[id] = uint64(updated.UnixNano())
		}
	}
	return versions
}

func (l *meshLink) capabilitySnapshot(peer string) (ms.ResyncResponse, error) {
	epoch := l.ownerEpochs()[peer]
	d := &l.station.desk
	d.mu.Lock()
	r := d.state.Routes
	if epoch == "" || epoch != r.Share[peer] {
		d.mu.Unlock()
		return ms.ResyncResponse{}, c.ErrDenied
	}
	seen := maps.Clone(r.Seen)
	removed := maps.Clone(r.Removed)
	d.mu.Unlock()
	return l.CapabilityMemoryWithRemovals(peer, bridge.CapabilityCatalog(), seen, r.Updated, r.Cleared, removed)
}

// Verify the entire signed, revocation-first view before using the local
// metadata ranker. Retain only exact vocabulary hits, never remote prose.
func (l *meshLink) verifyHints(ctx context.Context, id, epoch string, snap ms.ResyncResponse) (map[string]time.Time, error) {
	owner := l.station.host.OwnerFor("directory")
	var peer mesh.TrustedPeer
	for _, p := range l.TrustedPeers() {
		if p.Node == id {
			peer = p
			break
		}
	}
	if epoch == "" || epoch != l.ownerEpochs()[id] || peer.Subject != owner.Subject {
		return nil, c.ErrDenied
	}
	view, err := synapse.New(id, peer.Subject, peer.PublicKey, owner, nil)
	if err != nil {
		return nil, err
	}
	defer view.Disconnect()
	catalog := bridge.CapabilityCatalog()
	if len(snap.Index.Entries) > len(catalog) || view.Apply(snap) != nil {
		return nil, c.ErrDenied
	}
	use := synapse.Use{Principal: owner, Scope: ms.Scope{Kind: ms.ScopeUser, ID: owner.Subject}, Purpose: "capability-discovery"}
	handles := map[string]string{}
	times := map[string]time.Time{}
	for _, signed := range snap.Index.Entries {
		e := signed.Entry
		if len(e.Tags) != 1 {
			return nil, c.ErrInvalid
		}
		key := e.Tags[0]
		if catalog[key] == "" || catalog[key] != e.Title || e.MemoryID != "route-"+key || e.Version != uint64(e.IssuedAt.UnixNano()) || e.Version > snap.Index.RevokeEpoch || !e.ExpiresAt.Equal(e.IssuedAt.Add(routeRetention)) || handles[key] != "" {
			return nil, c.ErrInvalid
		}
		if !time.Now().Before(e.ExpiresAt) {
			continue
		}
		h, err := view.Allow(synapse.Grant{Use: use, MemoryID: e.MemoryID, Version: e.Version, ExpiresAt: e.ExpiresAt, Reference: epoch})
		if err != nil {
			return nil, err
		}
		handles[key], times[key] = h, e.IssuedAt
	}
	ranker := learning.NewMemoryRanker()
	for key, h := range handles {
		ranked, err := view.Rank(ctx, use, catalog[key], 1, ranker)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(ranked, h) {
			delete(times, key)
		}
	}
	return times, nil
}

// Forget the projection on errors/changes. Keep the last verified epoch
// for the current pairing so an older index cannot replace a clear.
func (d *deskBook) invalidateHintsLocked(id string) {
	if h, ok := d.hints[id]; ok {
		d.hints[id] = routeHints{epoch: h.epoch, version: h.version}
	}
}
func (l *meshLink) invalidateHints(id string) {
	d := &l.station.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	d.invalidateHintsLocked(id)
}
func (l *meshLink) syncHints(ctx context.Context, id string, version uint64) {
	d := &l.station.desk
	if version == 0 {
		l.invalidateHints(id)
		return
	}
	epoch := l.ownerEpochs()[id]
	d.mu.Lock()
	prev := d.hints[id]
	if epoch == "" || epoch != d.state.Routes.Share[id] || prev.epoch == epoch && version < prev.version {
		d.invalidateHintsLocked(id)
		d.mu.Unlock()
		return
	}
	if prev.epoch == epoch && prev.version == version && prev.seen != nil {
		prev.until = time.Now().Add(directoryTTL)
		d.hints[id] = prev
		d.mu.Unlock()
		return
	}
	d.invalidateHintsLocked(id)
	d.mu.Unlock()
	var snap ms.ResyncResponse
	if l.control(ctx, id, "directory.experience", nil, &snap) != nil || snap.Index.RevokeEpoch != version {
		return
	}
	times, err := l.verifyHints(ctx, id, epoch, snap)
	if err != nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.state.Routes.Share[id] != epoch || l.ownerEpochs()[id] != epoch {
		return
	}
	if d.hints == nil {
		d.hints = map[string]routeHints{}
	}
	d.hints[id] = routeHints{epoch: epoch, until: time.Now().Add(directoryTTL), version: version, seen: times}
}

// Sort only peers that would already have been considered. Stable tie
// breaking keeps direct grants and the local hit/miss history authoritative.
func (l *meshLink) preferHints(peers []localPeer, key string, now time.Time) {
	if key == "" || len(peers) < 2 {
		return
	}
	d := &l.station.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.hints) == 0 {
		return
	}
	epochs := l.ownerEpochs()
	hit := func(p localPeer) bool {
		h, ok := d.hints[p.Node]
		return ok && h.epoch != "" && h.epoch == epochs[p.Node] && h.epoch == d.state.Routes.Share[p.Node] && now.Before(h.until) && now.Before(h.seen[key].Add(routeRetention))
	}
	slices.SortStableFunc(peers, func(a, b localPeer) int {
		x, y := hit(a), hit(b)
		if x == y {
			return 0
		}
		if x {
			return -1
		}
		return 1
	})
}
