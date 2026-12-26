//go:build mesh

package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestSubnetMapPairedOnly(t *testing.T) {
	owner := freshID("u-") + "/"
	makeOne := func() *station { return enrolledStation(t, owner+freshID("d-"), offline{}) }
	a, b, d, e := makeOne(), makeOne(), makeOne(), makeOne()
	other := enrolledStation(t, freshID("u-")+"/"+freshID("d-"), offline{})
	for _, leaf := range []*station{b, d, e} {
		pairForProfile(t, a, leaf)
	}
	pairPlan(t, a, other)
	center := a.link.(*meshLink)
	viewer := b.link.(*meshLink)
	for _, leaf := range []*station{b, d, e, other} {
		mustPlan(t, center.refresh(t.Context(), leaf.host.Node))
	}
	var hidden []mapRow
	if err := other.link.(*meshLink).control(t.Context(), a.host.Node, "directory.topology", []mapRow{{ID: mapKey(other.host.Node)}}, &hidden); err == nil {
		t.Fatal("external user read map")
	}
	viewer.maintainMap(t.Context())
	// The first report must be issued without a UI lease.
	read := func() localNetwork {
		t.Helper()
		v, err := b.action(t.Context(), request{Op: "network", ID: "visible"})
		mustPlan(t, err)
		return v.(localNetwork)
	}
	read()
	viewer.maintainMap(t.Context())
	var view localNetwork
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		view = read()
		if len(view.Topology) > 1 {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if len(view.Peers) != 1 || len(view.Topology) != 2 || view.Topology[1].ID != mapKey(a.host.Node) || len(view.Topology[1].Links) != 3 {
		t.Fatalf("wrong one-hop view: %d peers, map %+v", len(view.Peers), view.Topology)
	}
	data, _ := json.Marshal(view.Topology)
	if !strings.Contains(string(data), mapKey(d.host.Node)) || strings.Contains(string(data), mapKey(other.host.Node)) || strings.Contains(string(data), owner) {
		t.Fatal("visibility or identifier leak")
	}
	if viewer.Pin(e.host.Node) != "" || len(b.deskIndex().Peers) != 1 {
		t.Fatal("map changed authority")
	}
	if _, err := viewer.topologyRPC(c.Principal{Subject: b.host.Owner, Node: a.host.Node, Audience: "own-device"}, []byte("[]")); err == nil {
		t.Fatal("accepted empty reports")
	}
}

func TestSubnetMapExpiryAndEpoch(t *testing.T) {
	var view subnetMap
	now := time.Now()
	from := mapKey("a")
	other := mapKey("c")
	own := mapRow{ID: mapKey("b"), Links: []mapEdge{{from, "relay"}}}
	rows := []mapRow{{ID: from, Links: []mapEdge{{other, "direct"}}}, {ID: other, Hops: 1, Age: 42000}}
	if !validateMap(rows, from) || validateMap(rows, other) {
		t.Fatal("origin check")
	}
	epochs := map[string]string{"a": "v1"}
	view.remember("a", "v1", rows, now)
	if s := view.snapshot(own, epochs, "", now.Add(4*time.Second)); len(s) != 3 || s[2].Age != 46000 || s[2].Hops != 2 {
		t.Fatal(s)
	}
	if n := len(view.snapshot(own, epochs, "", now.Add(14*time.Second))); n != 2 {
		t.Fatal("transitive age reset")
	}
	if n := len(view.snapshot(own, epochs, "a", now)); n != 1 {
		t.Fatal("echo")
	}
	epochs["a"] = "v2"
	if n := len(view.snapshot(own, epochs, "", now)); n != 1 {
		t.Fatal("re-pair inherited old hints")
	}
	view.remember("a", "v2", rows, now)
	if n := len(view.snapshot(own, epochs, "", now.Add(mapExpiry))); n != 1 {
		t.Fatal("expired map")
	}
}
