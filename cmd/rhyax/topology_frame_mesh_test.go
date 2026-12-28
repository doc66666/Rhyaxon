//go:build mesh

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestTopologyFrame(t *testing.T) {
	d := mapDelta{Session: "1234567890abcdef", Through: 37, Ack: 9, Chat: "unchanged"}
	for i := range 384 {
		row := mapRow{ID: mapKey(strconv.Itoa(i)), Rev: uint64(200 + i), Age: int64(i), Hops: i, Name: "工作站 🌊"}
		for j, route := range mapRoutes {
			row.Links = append(row.Links, mapEdge{mapKey(strconv.Itoa((i + j + 1) % 384)), route})
		}
		d.Rows = append(d.Rows, row)
	}
	pack, err := packTopology(d)
	mustPlan(t, err)
	data, err := json.Marshal(pack)
	mustPlan(t, err)
	var received topologyFrame
	mustPlan(t, decodeLocal(data, &received))
	got, err := received.unpack()
	mustPlan(t, err)
	if !reflect.DeepEqual(d, got) || !validateRows(got.Rows, d.Rows[0].ID, rosterLimit, rosterLimit, rosterEdges, rosterLimit, rosterLife) {
		t.Fatal("page changed after transfer")
	}
	raw, _ := json.Marshal(d)
	t.Logf("roster page old=%d compact=%d", len(raw), len(data))
	if len(data)*3 > len(raw) {
		t.Fatal("large topology did not shrink")
	}
}

func TestTopologyFrameBounds(t *testing.T) {
	d := mapDelta{Ack: 3}
	d.Rows = []mapRow{{ID: mapKey("A"), Rev: 4, Name: "海", Links: []mapEdge{{mapKey("B"), "direct"}}}}
	f, err := packTopology(d)
	mustPlan(t, err)
	bad := func(f topologyFrame) {
		t.Helper()
		if got, err := f.unpack(); err == nil || got.Ack != 0 || len(got.Rows) > 0 {
			t.Fatal("accepted partial or malformed page")
		}
	}
	for i := range len(f.Page) {
		bad(topologyFrame{Page: f.Page[:i]})
	}
	for _, b := range [][]byte{append(bytes.Clone(f.Page), 0), {1, 8}, {0xff, 0xff, 0xff, 0x7f}, bytes.Repeat([]byte{255}, 20), make([]byte, (288<<10)+1)} {
		bad(topologyFrame{Page: b})
	}
	f.Rows = d.Rows
	bad(f)
}

func TestTopologyNegotiation(t *testing.T) {
	owner := freshID("u-") + "/"
	a, b := enrolledStation(t, owner+freshID("d-"), offline{}), enrolledStation(t, owner+freshID("d-"), offline{})
	pairForProfile(t, a, b)
	al := a.link.(*meshLink)
	id := b.host.Node
	epoch := al.coopPin(id)
	original := b.host.DirectoryRPC
	var seen []string
	var mu sync.Mutex
	var upgraded bool
	b.host.DirectoryRPC = func(ctx context.Context, p c.Principal, r c.Request) (any, error) {
		mu.Lock()
		seen = append(seen, r.Capability)
		ready := upgraded
		mu.Unlock()
		if !ready && r.Capability == "directory.topology.v4" {
			return nil, c.ErrUnsupported
		}
		return original(ctx, p, r)
	}
	for range 2 {
		net := al.localPeers()
		q := al.outbound(id, epoch, al.localRow(&net, al.ownerEpochs(), true))
		answer, err := al.transferMap(t.Context(), id, epoch, q)
		mustPlan(t, err)
		mustPlan(t, al.acceptDelta(id, epoch, answer))
	}
	mu.Lock()
	upgraded = true
	calls := append([]string(nil), seen...)
	mu.Unlock()
	if !reflect.DeepEqual(calls, []string{"directory.topology.v4", "directory.topology.v3", "directory.topology.v3"}) {
		t.Fatal("downgrade", calls)
	}
	al.view.mu.Lock()
	al.view.ledger.peers[id].plainUntil = time.Time{}
	al.view.mu.Unlock()
	net := al.localPeers()
	q := al.outbound(id, epoch, al.localRow(&net, al.ownerEpochs(), true))
	resp, err := al.transferMap(t.Context(), id, epoch, q)
	mustPlan(t, err)
	mustPlan(t, al.acceptDelta(id, epoch, resp))
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 4 || seen[3] != "directory.topology.v4" {
		t.Fatal("upgrade", seen)
	}
}

func TestTopologyLostAcknowledgment(t *testing.T) {
	now := time.Now()
	var db mapLedger
	db.cursor("B", "epoch")
	r := mapRow{ID: mapKey("C"), Rev: 1, Hops: 1}
	db.index = 1
	db.origins[r.ID] = originRecord{r, "C", "epoch", now, 1}
	own := mapRow{ID: mapKey("A")}
	a := db.packet("B", "epoch", own, now)
	if db.dirty("B", now.Add(2*time.Second)) || !db.dirty("B", now.Add(5*time.Second)) {
		t.Fatal("reply must be retried only after coalescing")
	}
	b := db.packet("B", "epoch", own, now.Add(5*time.Second))
	if len(a.Rows) != 2 || len(b.Rows) != 2 || b.Rows[1].Age != 5000 || a.Through != b.Through {
		t.Fatal("unconfirmed row was lost or made newer")
	}
	r.Rev++
	db.index++
	db.origins[r.ID] = originRecord{r, "C", "epoch", now, 2}
	if !db.dirty("B", now.Add(6*time.Second)) {
		t.Fatal("fresh revision should not wait for old ack")
	}
	c := db.packet("B", "epoch", own, now.Add(6*time.Second))
	c.omitEcho(b)
	if len(c.Rows) != 2 {
		t.Fatal("discarded newer revision")
	}
	b.omitEcho(c)
	if len(b.Rows) != 1 || b.Rows[0].ID != own.ID || b.Through != 1 {
		t.Fatal("repeated echo or lost cursor")
	}
	c.omitEcho(mapDelta{Want: []string{r.ID}, mapExchange: mapExchange{Rows: c.Rows}})
	if len(c.Rows) != 2 {
		t.Fatal("repair must override suppression")
	}
}
