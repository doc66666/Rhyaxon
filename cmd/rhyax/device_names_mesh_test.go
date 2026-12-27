//go:build mesh

package main

import (
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestDeviceNamesAcrossRestart(t *testing.T) {
	owner := freshID("u-") + "/"
	id, dir := owner+freshID("d-"), t.TempDir()
	open := func() *station {
		e, err := rhyax.New("", offline{})
		mustPlan(t, err)
		t.Cleanup(e.Close)
		s := localStation(e, id)
		mustPlan(t, s.connect(dir, "127.0.0.1:0"))
		return s
	}
	a, b := open(), enrolledStation(t, owner+freshID("d-"), offline{})
	t.Cleanup(func() { a.link.Close() })
	pairForProfile(t, a, b)
	al, bl := a.link.(*meshLink), b.link.(*meshLink)
	peer := b.host.Node
	check := func(want string) {
		t.Helper()
		for _, id := range []string{"", "visible"} {
			var net localNetwork
			deskDo(t, a, request{Op: "network", ID: id}, &net)
			if len(net.Peers) != 1 || net.Peers[0].Node != peer || net.Peers[0].DisplayName != want {
				t.Fatalf("network %q: %+v, want %q", id, net.Peers, want)
			}
		}
		desk := a.deskIndex()
		if len(desk.Peers) != 1 || desk.Peers[0].Name != want {
			t.Fatalf("desk: %+v, want %q", desk.Peers, want)
		}
	}
	for _, name := range []string{"实验室电脑", "实验室 · 二号机"} {
		review := b.reviewCard()
		review.Draft.Name = name
		review.Draft.Tools = nil
		mustPlan(t, b.saveCard(review.Draft, review.Scan))
		net := bl.localPeers()
		row := bl.localRow(&net, bl.ownerEpochs(), true)
		msg := bl.outbound(id, bl.coopPin(id), row)
		mustPlan(t, al.acceptDelta(peer, al.coopPin(peer), msg))
		check(name)
	}
	var refreshed localNetwork
	deskDo(t, a, request{Op: "refreshPeer", Peer: peer}, &refreshed)
	if len(refreshed.Peers) != 1 || !refreshed.Peers[0].Online || refreshed.Peers[0].DisplayName != "实验室 · 二号机" {
		t.Fatalf("refresh: %+v", refreshed.Peers)
	}
	var list []localPeer
	deskDo(t, a, request{Op: "peers"}, &list)
	if len(list) != 1 || list[0].DisplayName != "实验室 · 二号机" {
		t.Fatalf("peers: %+v", list)
	}
	mustPlan(t, a.link.Close())
	a = open()
	check("实验室 · 二号机")
	if p := a.deviceNetwork().Peers[0]; p.Online || p.Connected || len(p.Shares) > 0 {
		t.Fatal("restored display label revived a connection or resource")
	}
	mustPlan(t, a.link.(*meshLink).RevokePeer(peer))
	mustPlan(t, a.syncOwnDevices())
	if len(a.desk.state.DeviceNames) != 0 || len(a.deviceNetwork().Peers) != 0 {
		t.Fatal("revoked peer kept a label")
	}
}

func TestDeviceNamesRespectScope(t *testing.T) {
	s := station{host: &bridge.Host{Node: "owner/self"}}
	s.desk.state.Allow = map[string]string{"owner/own": "old"}
	s.desk.state.DeviceNames = map[string]string{"owner/own": "prior pairing"}
	peers := []localPeer{{VisiblePeer: c.VisiblePeer{Node: "owner/own"}, ownerEpoch: "new"}}
	s.deviceNames(peers)
	if peers[0].DisplayName != "" {
		t.Fatal("name crossed a pairing epoch")
	}
	g := bridge.Share{Peer: s.host.Node, Expires: time.Now().Add(time.Hour), Profile: &c.Resources{DisplayName: "协作工作站"}}
	check := func(want string, grants ...bridge.Share) {
		t.Helper()
		s.link = projectDirectoryFixture{peers: []localPeer{{VisiblePeer: c.VisiblePeer{Node: "other/peer", Online: true}, Shares: grants}}}
		if got := s.deviceNetwork().Peers[0].DisplayName; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	bound, expired, wrong := g, g, g
	bound.BoundTask = "private"
	expired.Expires = time.Now().Add(-time.Hour)
	wrong.Peer = "another/recipient"
	check("", bound, expired, wrong)
	check(g.Profile.DisplayName, bound, g)
	newer := g
	newer.Profile = &c.Resources{DisplayName: "新设备名", ProfileVersion: 2}
	check(newer.Profile.DisplayName, g, newer, g)
	check("")
}
