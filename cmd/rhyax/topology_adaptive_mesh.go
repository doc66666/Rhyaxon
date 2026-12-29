//go:build mesh

package main

import (
	"cmp"
	"slices"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Only change the forwarding graph. Never turn a displayed path into a
// pairing, a business socket, or a new source of work permissions.
const mapHub = 12

// A busy vertex can skip transit pages to a neighbour already covered by
// a selected low-degree forwarder. Require recent, independent reports of
// both directions and one hop of coverage. A forwarder must never itself
// delegate, even during competing elections at adjacent hubs.
func (db *mapLedger) balance(peers []localPeer, epochs map[string]string, reports map[string]mapReport, now time.Time) {
	was := make(map[string]bool)
	for id, cur := range db.peers {
		was[id] = cur.covered
		cur.covered = false
	}
	if len(epochs) < mapHub {
		return
	}
	byKey := make(map[string]string, len(epochs))
	cost := make(map[string]time.Duration, len(epochs))
	for _, p := range peers {
		if p.Online && epochs[p.Node] != "" {
			byKey[mapKey(p.Node)] = p.Node
			// Smoothed observations from independent authenticated heartbeats.
			// Use coarse bands and an incumbent margin to avoid chasing jitter.
			cost[mapKey(p.Node)] = p.measuredCost
		}
	}
	links := make(map[string][]string)
	for key, id := range byKey {
		o, cur := db.origins[key], db.peers[id]
		if cur == nil || cur.session == "" || o.via != id || o.epoch != epochs[id] ||
			now.Sub(o.at) >= rosterLife || o.row.Hops != 1 || len(o.row.Links) >= mapHub || reports[id].epoch != epochs[id] || now.Sub(reports[id].at) >= directoryTTL {
			continue
		}
		for _, edge := range o.row.Links {
			if byKey[edge.To] != "" && (edge.Route == "direct" || edge.Route == "relay") {
				links[key] = append(links[key], edge.To)
			}
		}
	}
	order := make([]string, 0, len(links))
	for key := range links {
		order = append(order, key)
	}
	// Prefer the widest local coverage. A stable tie break avoids election
	// churn when map iteration order or packet arrival order changes.
	slices.SortFunc(order, func(a, b string) int {
		if d := len(links[b]) - len(links[a]); d != 0 {
			return d
		}
		return cmp.Or(cmp.Compare(forwardBand(cost[a], was[byKey[a]]), forwardBand(cost[b], was[byKey[b]])), cmp.Compare(a, b))
	})
	chosen := make(map[string]bool)
	for _, key := range order {
		if db.peers[byKey[key]].covered {
			continue
		}
		chosen[key] = true
		for _, other := range links[key] {
			if !chosen[other] && slices.Contains(links[other], key) {
				db.peers[byKey[other]].covered = true
			}
		}
	}
}

// A v5 reference can replace only the authenticated sender's own unchanged
// fan-out. Never reconstruct other rows or a path from a different pairing.
type hubFrame struct {
	topologyFrame
	Known uint64 `json:"known,omitempty"`
	Ref   uint64 `json:"ref,omitempty"`
}

func (v *subnetMap) packHub(d mapDelta, known, remoteHas uint64) (hubFrame, error) {
	self := d.Rows[0]
	// Pulse-only revisions can reuse the same body. Any actual change
	// (including a route or label) starts a new reference interval.
	v.mu.Lock()
	first := v.ledger.unchangedSince
	v.mu.Unlock()
	var ref uint64
	if len(self.Links) >= mapHub && first != 0 && remoteHas >= first && remoteHas <= self.Rev {
		ref = remoteHas
		d.Rows = slices.Clone(d.Rows)
		d.Rows[0] = mapRow{ID: self.ID, Rev: self.Rev}
	}
	f, err := packTopology(d)
	return hubFrame{f, known, ref}, err
}

func (v *subnetMap) knownRow(id, epoch string) mapRow {
	v.mu.Lock()
	defer v.mu.Unlock()
	o := v.ledger.origins[mapKey(id)]
	if epoch == "" || o.epoch != epoch || o.via != id || o.row.Hops != 1 || time.Since(o.at) >= rosterLife {
		return mapRow{}
	}
	return o.row
}

func (v *subnetMap) unpackHub(id, epoch string, f hubFrame) (mapDelta, error) {
	d, err := f.unpack()
	if err != nil {
		return mapDelta{}, err
	}
	d.ackBody = f.Known
	if f.Ref == 0 {
		return d, nil
	}
	r := &d.Rows[0]
	prev := v.knownRow(id, epoch)
	if r.Name != "" || len(r.Links) > 0 || r.Hops != 0 || r.Age != 0 || r.ID != mapKey(id) {
		return mapDelta{}, c.ErrInvalid
	}
	if r.Rev == 0 || f.Ref > r.Rev || prev.Rev != f.Ref || len(prev.Links) < mapHub {
		return mapDelta{}, c.ErrConflict
	}
	r.Name, r.Links = prev.Name, prev.Links
	return d, nil
}

// Break equal-coverage ties only. A missing sample is neutral, not zero RTT.
func forwardBand(d time.Duration, challenger bool) int {
	if d <= 0 {
		d = 60 * time.Millisecond
		challenger = false
	}
	if challenger {
		d += max(8*time.Millisecond, d/5)
	}
	return int(d / (10 * time.Millisecond))
}
