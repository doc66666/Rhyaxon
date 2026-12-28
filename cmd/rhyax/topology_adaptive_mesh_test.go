//go:build mesh

package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestAdaptiveCoverage(t *testing.T) {
	now := time.Now()
	var db mapLedger
	peers := make([]localPeer, mapHub)
	epochs := map[string]string{}
	reports := map[string]mapReport{}
	for i := range peers {
		id := fmt.Sprint(i)
		peers[i].Node, peers[i].Online = id, true
		epochs[id] = "epoch"
		reports[id] = mapReport{"epoch", now, nil}
		db.cursor(id, "epoch").session = "current"
		db.index++
		db.origins[mapKey(id)] = originRecord{mapRow{ID: mapKey(id), Rev: 1, Hops: 1}, id, "epoch", now, db.index}
	}
	set := func(id, other, route string) {
		o := db.origins[mapKey(id)]
		o.row.Links = []mapEdge{{mapKey(other), route}}
		db.origins[mapKey(id)] = o
	}
	a, b := "0", "1"
	balance := func() { db.balance(peers, epochs, reports, now) }
	neither := func() {
		t.Helper()
		balance()
		if db.peers[a].covered || db.peers[b].covered {
			t.Fatal("delegated without a verified path")
		}
	}
	set(a, b, "direct")
	neither()
	set(b, a, "pending")
	neither()
	set(b, a, "relay")
	balance()
	if db.peers[a].covered {
		a, b = b, a
	}
	s := db.peers[b]
	slices.Reverse(peers)
	balance()
	if !s.covered || db.peers[a].covered {
		t.Fatal("unstable forwarder")
	}
	own := mapRow{ID: mapKey("self")}
	if d := db.packet(b, "epoch", own, now); len(d.Rows) != 1 || d.Through != 0 {
		t.Fatal("skipped page advanced acknowledgement")
	}
	s.want = map[string]bool{mapKey("2"): true}
	if d := db.packet(b, "epoch", own, now); len(d.Rows) != 2 || d.Rows[1].ID != mapKey("2") || d.Through != 0 {
		t.Fatal("repair lost or replayed the backlog")
	}
	reports[a] = mapReport{"epoch", now.Add(-directoryTTL), nil}
	neither()
	if d := db.packet(b, "epoch", own, now); len(d.Rows) != mapHub || d.Through != db.index {
		t.Fatal("missing backlog after path loss")
	}
	reports[a] = mapReport{"other", now, nil}
	neither()
	reports[a] = mapReport{"epoch", now, nil}
	db.peers[a].session = ""
	neither()
	db.peers[a].session = "current"
	set(a, b, "offline")
	neither()
	set(a, b, "direct")
	o := db.origins[mapKey(a)]
	o.row.Links = append(o.row.Links, make([]mapEdge, mapHub-1)...)
	db.origins[o.row.ID] = o
	neither()
}

func largeTestRow(id string) mapRow {
	r := mapRow{ID: mapKey(id), Name: "Hub"}
	for i := range mapHub {
		r.Links = append(r.Links, mapEdge{mapKey(fmt.Sprint(i)), "direct"})
	}
	return r
}

func TestAdaptiveHubReference(t *testing.T) {
	now := time.Now()
	var src, dst subnetMap
	own := largeTestRow("A")
	q := src.ledger.packet("B", "epoch", own, now)
	dst.ledger.merge("A", "epoch", mapKey("B"), map[string]string{"A": "epoch"}, q, now)
	base := q.Rows[0].Rev
	pulse := src.ledger.packet("B", "epoch", own, now.Add(66*time.Second))
	f, err := src.packHub(pulse, 0, base)
	mustPlan(t, err)
	if f.Ref != base || len(pulse.Rows[0].Links) != mapHub || pulse.Rows[0].Rev <= base {
		t.Fatal("pulse failed to reuse the prior body")
	}
	d, err := dst.unpackHub("A", "epoch", f)
	mustPlan(t, err)
	if !slices.Equal(own.Links, d.Rows[0].Links) || d.Rows[0].Name != own.Name || d.Rows[0].Rev != pulse.Rows[0].Rev {
		t.Fatal("incomplete row")
	}
	if _, err := dst.unpackHub("A", "changed", f); !errors.Is(err, c.ErrConflict) {
		t.Fatal("reused reference after re-pairing", err)
	}
	if _, err := dst.unpackHub("other", "epoch", f); !errors.Is(err, c.ErrInvalid) {
		t.Fatal("wrong sender", err)
	}
	own.Links = slices.Clone(own.Links)
	own.Links[0].Route = "relay"
	for range 2 {
		changed := src.ledger.packet("B", "epoch", own, now.Add(70*time.Second))
		f, err = src.packHub(changed, 0, base)
		mustPlan(t, err)
		if f.Ref != 0 {
			t.Fatal("referenced stale contents")
		}
		base = changed.Rows[0].Rev
		own.Name = "renamed"
	}
}

func TestAdaptiveNegotiation(t *testing.T) {
	owner := freshID("u-") + "/"
	a, b := enrolledStation(t, owner+freshID("d-"), offline{}), enrolledStation(t, owner+freshID("d-"), offline{})
	pairForProfile(t, a, b)
	al, bl := a.link.(*meshLink), b.link.(*meshLink)
	id := b.host.Node
	ep := al.coopPin(id)
	own := largeTestRow(a.host.Node)
	original := b.host.DirectoryRPC
	var mu sync.Mutex
	var unsupported bool
	var calls []string
	const v5, v4 = "directory.topology.v5", "directory.topology.v4"
	b.host.DirectoryRPC = func(ctx context.Context, p c.Principal, r c.Request) (any, error) {
		mu.Lock()
		calls = append(calls, r.Capability)
		reject := unsupported && r.Capability == v5
		mu.Unlock()
		if reject {
			return nil, c.ErrUnsupported
		}
		return original(ctx, p, r)
	}
	request := func(expected ...string) {
		t.Helper()
		q := al.outbound(id, ep, own)
		reply, err := al.transferMap(t.Context(), id, ep, q)
		mustPlan(t, err)
		mustPlan(t, al.acceptDelta(id, ep, reply))
		mu.Lock()
		defer mu.Unlock()
		if !slices.Equal(expected, calls) {
			t.Fatalf("calls %v want %v", calls, expected)
		}
		calls = nil
	}
	request(v5)
	bl.view.mu.Lock()
	delete(bl.view.ledger.origins, own.ID)
	bl.view.mu.Unlock()
	request(v5, v4)
	mu.Lock()
	unsupported = true
	mu.Unlock()
	request(v5, v4)
	request(v4)
}
