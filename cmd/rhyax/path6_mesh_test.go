//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"net"
	"strings"
	"testing"
	"time"
)

// Both IPv4 mappings are endpoint-dependent. Only IPv6 loopback is allowed
// as an alternate route. Neither direct addresses nor grants are preloaded.
func TestStrictIPv4UpgradeOverIPv6(t *testing.T) {
	test, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback})
	if err != nil {
		t.Skip("IPv6 unavailable")
	}
	test.Close()
	h := newStrictHub(t)
	owner := freshID("u-") + "/"
	makePeer := func() *station {
		e, err := rhyax.New("", offline{})
		mustPlan(t, err)
		t.Cleanup(e.Close)
		s := localStation(e, owner+freshID("d-"))
		s.lighthouseFile = h.file
		s.udp6Addr = "[::1]:0"
		mustPlan(t, s.connect(t.TempDir(), "127.0.0.1:0"))
		t.Cleanup(func() { s.link.Close() })
		return s
	}
	a, b := makePeer(), makePeer()
	left, right := a.link.(*meshLink), b.link.(*meshLink)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	waitStrict(t, ctx, func() bool { return left.WANStatus().Observed && right.WANStatus().Observed })
	pairForProfile(t, a, b)
	mustPlan(t, left.refresh(ctx, b.host.Node))
	waitStrict(t, ctx, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.dropped) == 2
	})
	prev := left.WANStatus()
	if prev.RelayStreams == 0 || prev.Connections != 0 || !prev.IPv6Ready {
		t.Fatalf("expected relay before negotiation: %+v", prev)
	}
	t.Log("strict IPv4 discarded probes from both peers, initial relay streams", prev.RelayStreams)
	left.maintainMap(ctx)
	waitStrict(t, ctx, func() bool {
		return left.WANStatus().IPv6Connections > 0 && right.WANStatus().IPv6Connections > 0
	})
	h.stop()
	waitStrict(t, ctx, func() bool { return !left.WANStatus().Reserved && !right.WANStatus().Reserved })
	for _, link := range []*meshLink{left, right} {
		n := link.localPeers()
		link.projectMap(&n)
		if len(n.Peers) != 1 || n.Peers[0].Route != "direct" || n.Peers[0].DirectFamily != "IPv6" || n.Peers[0].PunchAttempts == 0 {
			t.Fatal("missing direct peer")
		}
		meta, _ := json.Marshal(n)
		if strings.Contains(string(meta), "::1") {
			t.Fatal("candidate leaked through local projection")
		}
		before := link.WANStatus().RelayStreams
		mustPlan(t, link.refresh(ctx, n.Peers[0].Node))
		if before != link.WANStatus().RelayStreams {
			t.Fatal("RPC depended on relay")
		}
	}
	t.Log("both peers completed authenticated direct RPC with the lighthouse stopped")
}
