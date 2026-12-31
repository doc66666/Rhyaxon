//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"net"
	"net/netip"
	"os"
	"sync"
	"testing"
	"time"
)

// A NAT at the observation socket alone cannot isolate host ICE candidates
// on one OS. Drop actual packets between private sockets too, including QUIC.
type isolatedLAN struct {
	net.PacketConn
	private *sync.Map
}

func (l isolatedLAN) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		n, addr, err := l.PacketConn.ReadFrom(p)
		if err != nil {
			return n, addr, err
		}
		if _, blocked := l.private.Load(addr.(*net.UDPAddr).Port); !blocked {
			return n, addr, nil
		}
	}
}
func TestFourObserverPaths(t *testing.T) {
	h := newStrictHub(t)
	owner := freshID("u-") + "/"
	ctx, stop := context.WithTimeout(t.Context(), 65*time.Second)
	defer stop()
	var private sync.Map
	spawn := func(public bool) *meshLink {
		e, err := rhyax.New("", offline{})
		mustPlan(t, err)
		t.Cleanup(e.Close)
		s := localStation(e, owner+freshID("d-"))
		s.lighthouseFile = h.file
		s.advertise = testLightAddress(t)
		if !public {
			s.packetAdapter = func(c net.PacketConn) net.PacketConn {
				private.Store(c.LocalAddr().(*net.UDPAddr).Port, true)
				return isolatedLAN{c, &private}
			}
		}
		mustPlan(t, s.connect(t.TempDir(), "127.0.0.1:0"))
		t.Cleanup(func() { s.link.Close() })
		l := s.link.(*meshLink)
		waitStrict(t, ctx, func() bool { return l.WANStatus().Observed })
		return l
	}
	hub := spawn(true)
	// Permit unsolicited UDP only on the first node's mapped port. The other
	// mappings still reject all inbound traffic except from the lighthouse.
	h.mu.Lock()
	for id := range h.mappings {
		h.public = id
	}
	h.mu.Unlock()
	a, b, d := spawn(false), spawn(false), spawn(false)
	id := func(l *meshLink) string { return l.station.host.Node }
	group := []*meshLink{a, b, d, hub}
	for _, v := range []*meshLink{hub, b, d} {
		pairForProfile(t, a.station, v.station)
		mustPlan(t, a.refresh(ctx, id(v)))
	}
	snap := func(l *meshLink) localNetwork { n := l.localPeers(); l.projectMap(&n); return n }
	tick := func(check func() bool) {
		for until := time.Now().Add(22 * time.Second); !check(); {
			if ctx.Err() != nil || time.Now().After(until) {
				for i, l := range group {
					n := snap(l)
					for _, p := range n.Peers {
						t.Logf("observer=%d route=%s family=%s direct=%v %d", i, p.Route, p.DirectFamily, l.HasDirectPath(p.Node), p.PunchAttempts)
					}
					t.Logf("observer=%d peers=%d map=%v", i, len(l.ownerEpochs()), n.Topology)
				}
				t.Fatal("topology failed to converge")
			}
			for _, l := range group {
				l.maintain(ctx)
			}
			time.Sleep(240 * time.Millisecond)
		}
	}
	tick(func() bool { return a.HasDirectPath(id(hub)) && b.HasDirectPath(id(hub)) && d.HasDirectPath(id(hub)) })
	t.Log("both relay leaves acquired a direct hub path without search")
	tick(func() bool {
		for _, l := range group {
			ids := map[string]bool{}
			for _, r := range snap(l).Topology {
				ids[r.ID] = true
				for _, e := range r.Links {
					ids[e.To] = true
				}
			}
			direct := 0
			for _, e := range snap(l).Topology[0].Links {
				if e.Route == "direct" {
					direct++
				}
			}
			if direct < 1 || l == hub && direct != 3 {
				return false
			}
			directHub := map[string]bool{}
			hubID := mapKey(id(hub))
			for _, r := range snap(l).Topology {
				for _, e := range r.Links {
					if e.Route == "direct" {
						if r.ID == hubID {
							directHub[e.To] = true
						}
						if e.To == hubID {
							directHub[r.ID] = true
						}
					}
				}
			}
			if len(directHub) != 3 {
				return false
			}
			if len(ids) != 4 {
				return false
			}
		}
		return true
	})
	for i, l := range group {
		t.Logf("observer=%d own=%d map=%v", i, len(l.ownerEpochs()), snap(l).Topology)
	}
	if path := os.Getenv("RHY_OBSERVERS_FILE"); path != "" {
		var views []localNetwork
		for _, l := range group {
			n := snap(l)
			n.WAN = nil
			n.Mirrors = nil
			for i := range n.Peers {
				p := &n.Peers[i]
				p.Shares = nil
				p.ChatEpoch = ""
				p.Subject = "lab"
				p.Node = "lab/" + p.MapID
			}
			views = append(views, n)
		}
		raw, err := json.MarshalIndent(views, "", "  ")
		mustPlan(t, err)
		mustPlan(t, os.WriteFile(path, raw, 0600))
	}
	if len(b.ownerEpochs()) != 2 || len(d.ownerEpochs()) != 2 || b.Pin(id(d)) != "" {
		t.Fatal("unnecessary pairing")
	}
	tick(func() bool {
		helper, release := b.fileHelper(id(a))
		if release != nil {
			release(false)
		}
		return helper == id(hub)
	})
	before := hub.WANStatus().PeerCircuits
	_, err := b.station.callDesk(ctx, id(a), deskRequest{Action: "schedule"})
	mustPlan(t, err)
	if hub.WANStatus().PeerCircuits <= before {
		t.Fatal("client did not borrow known path")
	}
	t.Log("authenticated desk RPC through a common node", hub.WANStatus().PeerBytes)
	if os.Getenv("RHY_HELPER_REJOIN") != "" {
		// Occupy the only forwarding slot, without changing trust or NAT.
		helper, release := b.fileHelper(id(a))
		if helper != id(hub) || release == nil {
			t.Fatal("missing forwarding slot")
		}
		prior := b.WANStatus().RelayStreams
		circuits := hub.WANStatus().PeerCircuits
		_, err = b.station.callDesk(ctx, id(a), deskRequest{Action: "schedule"})
		release(false)
		mustPlan(t, err)
		fallback := b.WANStatus().RelayStreams
		t.Logf("busy helper relay_streams=%d->%d circuits=%d", prior, fallback, hub.WANStatus().PeerCircuits)
		if fallback <= prior || hub.WANStatus().PeerCircuits != circuits || b.HasDirectPath(id(a)) {
			t.Fatal("missing relay fallback")
		}
		resumed := hub.WANStatus()
		_, err = b.station.callDesk(ctx, id(a), deskRequest{Action: "schedule"})
		mustPlan(t, err)
		after := hub.WANStatus()
		t.Logf("available helper circuits=%d->%d bytes=%d->%d", resumed.PeerCircuits, after.PeerCircuits, resumed.PeerBytes, after.PeerBytes)
		if after.PeerCircuits <= resumed.PeerCircuits || after.PeerBytes <= resumed.PeerBytes {
			t.Fatal("helper circuit did not recover")
		}
	}
	h.mu.Lock()
	h.public = netip.AddrPort{}
	h.mu.Unlock()
	mustPlan(t, b.RevokePeer(id(hub)))
	prior := b.WANStatus().RelayStreams
	_, err = b.station.callDesk(ctx, id(a), deskRequest{Action: "schedule"})
	mustPlan(t, err)
	t.Log("same desk API reachable after helper removal")
	if os.Getenv("RHY_HELPER_REJOIN") != "" {
		// A directory read can release an idle relay. Check the stream
		// during the operation, not the presence of a permanent edge.
		fallback := b.WANStatus().RelayStreams
		t.Logf("fallback relay_streams=%d->%d circuits=%d", prior, fallback, hub.WANStatus().PeerCircuits)
		if fallback <= prior || b.HasDirectPath(id(a)) {
			t.Fatal("no relay fallback after revocation")
		}
	}
}
