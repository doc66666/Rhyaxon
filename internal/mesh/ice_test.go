package mesh

import (
	"context"
	"net/netip"
	"testing"
	"time"
)

func pairedICENodes(t *testing.T) (*Node, *Node) {
	t.Helper()
	_, file, _ := startLight(t, false)
	start := func(id string) *Node {
		return newTestNode(t, t.TempDir(), "A/"+id, "A", nil, func(cfg *Config) {
			// Suppress the legacy static-address dial so only ICE can win.
			cfg.UDPAddr = "0.0.0.0:0"
			cfg.UDP6Addr = "[::1]:0"
			cfg.LighthouseFile = file
		})
	}
	a, b := start("one"), start("two")
	inv, err := a.CreateInvitation(time.Minute, "own-device")
	if err != nil {
		t.Fatal(err)
	}
	acc, err := b.AcceptInvitation(inv, AcceptOptions{InviterAudience: "own-device"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.CompleteInvitation(acc); err != nil {
		t.Fatal(err)
	}
	return a, b
}
func TestPionSharedSocketPromotesQUIC(t *testing.T) {
	a, b := pairedICENodes(t)
	if !a.BeginICE("A/two", b.ICENetwork(), func(ctx context.Context, o ICEExchange) (ICEExchange, error) {
		return b.AnswerICE("A/one", o, nil)
	}, nil) {
		t.Fatal("did not start")
	}
	end := time.Now().Add(8 * time.Second)
	for time.Now().Before(end) {
		x, y := a.WANStatus().ICE.Last, b.WANStatus().ICE.Last
		if x != nil && y != nil {
			if x.Round != y.Round || x.Main.State != "selected" || y.Main.State != "selected" || x.QUIC != "authenticated" || y.QUIC != "authenticated" {
				t.Fatalf("selection: %+v %+v", x, y)
			}
			if !a.probe(t.Context(), a.TrustedPeers()[0]) || a.WANStatus().RelayStreams != 0 {
				t.Fatal("probe did not stay direct")
			}
			t.Logf("shared sockets: %+v %+v", x.Main, y.Main)
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("did not select: %+v / %+v", a.WANStatus().ICE, b.WANStatus().ICE)
}
func TestPionIPv6ChangedCandidate(t *testing.T) {
	a, _ := pairedICENodes(t)
	w := a.publicNet()
	if w.v6 == nil {
		t.Skip("no IPv6")
	}
	w.mu.Lock()
	w.v6.gates["A/two"] = punchGate{addr: netip.MustParseAddrPort("[::1]:12345"), until: time.Now().Add(time.Minute)}
	w.mu.Unlock()
	coords := make(chan bool, 1)
	request := func(context.Context, []netip.AddrPort) error { coords <- true; return a.IPv6Declined() }
	if a.BeginIPv6("A/two", []netip.AddrPort{netip.MustParseAddrPort("[::1]:12345")}, request) {
		t.Fatal("same address bypassed cooldown")
	}
	if !a.BeginIPv6("A/two", []netip.AddrPort{netip.MustParseAddrPort("[::1]:12346")}, request) {
		t.Fatal("new address stuck in cooldown")
	}
	select {
	case <-coords:
	case <-time.After(time.Second):
		t.Fatal("coordinate not called")
	}
	lightAwait(t, func() bool { return a.WANStatus().ICE.RejectedIPv6 == 1 })
	if a.WANStatus().IPv6CheckSent != 0 {
		t.Fatal("declined checks sent")
	}
}
func TestICEClassification(t *testing.T) {
	a := netip.MustParseAddrPort("1.1.1.1:12345")
	b := netip.MustParseAddrPort("1.1.1.1:12346")
	c := netip.MustParseAddrPort("1.1.1.1:12347")
	for _, tt := range []struct {
		ip, both, last netip.AddrPort
		want           string
	}{
		{a, a, a, "endpoint-independent"}, {b, b, a, "address-dependent"}, {b, c, a, "address-port-dependent"}, {b, c, b, "unstable"}, {b, netip.AddrPort{}, a, "unknown"},
	} {
		if got := classifyMapping(a, tt.ip, tt.both, tt.last); got != tt.want {
			t.Error(got, tt.want)
		}
	}
}
func TestPionRetryKeepsSelectedPort(t *testing.T) {
	a, b := pairedICENodes(t)
	if a.publicNet().v6 == nil || b.publicNet().v6 == nil {
		t.Skip("IPv6 unavailable")
	}
	// Stage a failed primary tuple without relying on packet loss in CI.
	for _, n := range []*Node{a, b} {
		w := n.publicNet()
		other := b
		if n == b {
			other = a
		}
		tag := other.ICENetwork()
		n.ICENetwork()
		w.mu.Lock()
		w.ice.rounds = map[string]*iceRound{other.cfg.Node: {retryFresh: true, remoteTag: tag, cancel: func() {}}}
		w.mu.Unlock()
	}
	v6only := func(o *ICEOffer) {
		for _, ap := range o.Host {
			if ap.Addr().Is6() {
				o.Host = []netip.AddrPort{ap}
				return
			}
		}
	}
	if !a.BeginICE("A/two", b.ICENetwork(), func(_ context.Context, o ICEExchange) (ICEExchange, error) {
		v6only(&o.Main)
		answer, err := b.AnswerICE("A/one", o, nil)
		v6only(&answer.Main)
		return answer, err
	}, nil) {
		t.Fatal("rejected retry")
	}
	lightAwait(t, func() bool { return a.WANStatus().ICE.FreshVerified == 1 && b.WANStatus().ICE.FreshVerified == 1 })
	for _, n := range []*Node{a, b} {
		w := n.publicNet()
		lightAwait(t, func() bool { w.mu.Lock(); defer w.mu.Unlock(); return len(w.ice.wires) == 0 })
		p := n.TrustedPeers()[0]
		if !n.probe(t.Context(), p) || n.WANStatus().RelayStreams != 0 {
			t.Fatalf("temporary listener lost the active authenticated connection on %s: %+v", n.cfg.Node, n.WANStatus())
		}
	}
}
