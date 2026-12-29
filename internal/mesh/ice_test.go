package mesh

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/pion/stun/v4"
)

func TestICEPeerReflexiveAdmission(t *testing.T) {
	wire := iceWire{local: netip.MustParseAddrPort("10.0.0.1:22222"), username: "local:peer", password: "random-per-round-password"}
	src := netip.MustParseAddrPort("192.0.2.4:55555")
	packet := func(name, pass string) []byte {
		return stun.MustBuild(stun.TransactionID, stun.BindingRequest, stun.NewUsername(name), stun.NewShortTermIntegrity(pass), stun.Fingerprint).Raw
	}
	valid := packet(wire.username, wire.password)
	if wire.admits(packet("local:old", wire.password), src) || wire.admits(packet(wire.username, "wrong"), src) ||
		wire.admits(valid, netip.MustParseAddrPort("192.168.1.2:2222")) || wire.admits(valid, netip.MustParseAddrPort("192.0.2.4:80")) || len(wire.learned) != 0 {
		t.Fatal("accepted invalid checks or unsafe destinations")
	}
	if !wire.admits(valid, src) || len(wire.learned) != 1 || wire.admits(nil, netip.MustParseAddrPort("192.0.2.4:55556")) || len(wire.remote) != 0 {
		t.Fatal("did not confine an authenticated observation to the exact tuple")
	}
}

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
func TestPionNoPairAcrossDisjointFamilies(t *testing.T) {
	for _, addresses := range [][2]string{{"192.0.2.12:23908", "[2606:4700:4700::1111]:3456"}, {"[2606:4700:4700::1111]:3456", "192.0.2.12:23908"}} {
		agent := iceAgent{offer: ICEOffer{Host: []netip.AddrPort{netip.MustParseAddrPort(addresses[0])}}}
		remote := ICEOffer{Ufrag: "test", Password: "test-credentials-not-used", Host: []netip.AddrPort{netip.MustParseAddrPort(addresses[1])}}
		result, dst := agent.check(t.Context(), remote, true, netip.AddrPort{})
		if result.State != "no-pair" || dst.IsValid() || result.Candidates4+result.Candidates6 != 0 {
			t.Fatalf("incompatible local and remote transports: %+v", result)
		}
	}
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
			ls, rs := a.WANStatus().ICE.Recent, b.WANStatus().ICE.Recent
			if len(ls) != 1 || len(rs) != 1 || ls[0].Round != rs[0].Round || ls[0].Peer == rs[0].Peer || ls[0].Stage != "checked" || ls[0].QUIC != "authenticated" || ls[0].Main.Pairs < 1 {
				t.Fatalf("invalid round evidence: %+v %+v", ls, rs)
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

// Both peers may start the relay-to-IPv6 upgrade in the same maintenance tick.
// Do not let two in-flight requests mistake each other for cooldown.
func TestContactSimultaneousIPv6(t *testing.T) {
	a, b := pairedICENodes(t)
	if len(a.IPv6Candidates()) == 0 || len(b.IPv6Candidates()) == 0 {
		t.Skip("no loopback IPv6")
	}
	ready := make(chan struct{}, 2)
	syncStart := make(chan struct{})
	answers := make(chan bool, 2)
	start := func(x, y *Node) {
		if !x.BeginIPv6(y.cfg.Node, y.IPv6Candidates(), func(ctx context.Context, local []netip.AddrPort) error {
			ready <- struct{}{}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-syncStart:
			}
			ok := y.BeginIPv6(x.cfg.Node, local, nil)
			answers <- ok
			if !ok {
				return x.IPv6Declined()
			}
			return nil
		}) {
			t.Fatal("initial coordination declined")
		}
	}
	start(a, b)
	start(b, a)
	for range 2 {
		select {
		case <-ready:
		case <-time.After(time.Second):
			t.Fatal("missing coordinator")
		}
	}
	close(syncStart)
	for range 2 {
		select {
		case ok := <-answers:
			if !ok {
				t.Fatal("crossed request denied")
			}
		case <-time.After(time.Second):
			t.Fatal("missing reply")
		}
	}
	lightAwait(t, func() bool { return a.HasDirectPath(b.cfg.Node) && b.HasDirectPath(a.cfg.Node) })
	if a.WANStatus().IPv6Attempts != 1 || b.WANStatus().IPv6Attempts != 1 {
		t.Fatal("duplicate dial round")
	}
}
