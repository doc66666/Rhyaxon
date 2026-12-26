package mesh

import (
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"
)

func TestSourcePreferredBeforeTruncation(t *testing.T) {
	a := netip.MustParseAddrPort("[2400::a]:50010")
	b := netip.MustParseAddrPort("[2400::b]:50010")
	c := netip.MustParseAddrPort("[2400::c]:50010")
	for _, order := range [][]netip.AddrPort{{a, b, c}, {b, c, a}, {c, b, a}} {
		got := prioritize6(slices.Clone(order), c.Addr())
		if len(got) != 2 || got[0] != c || got[1] == c {
			t.Fatalf("route-selected address missing or duplicated: %v", got)
		}
	}
}

func TestLateCheckIsEvidenceOnly(t *testing.T) {
	now := time.Now()
	p := TrustedPeer{Node: "A/b"}
	hint := netip.MustParseAddrPort("127.0.0.1:31001")
	src := netip.MustParseAddrPort("127.0.0.1:31002")
	tok := checkToken{1, 2, 3}
	c := &pathCheck{peer: p, expires: now.Add(time.Minute)}
	c.receive[0] = tok
	w := publicNet{checks: map[string][]*pathCheck{p.Node: {c}}, tokens: map[checkToken]*pathCheck{}}
	w.armChecks(p, []netip.AddrPort{hint})
	w.finishChecks(p.Node, now)
	if _, dial := w.checkSource(tok, src, now.Add(time.Millisecond)); dial || w.stats.IPv4CheckSeen != 1 || w.stats.PeerReflexive != 0 {
		t.Fatal("late datagram must count exactly once without dialing")
	}
	if raw := w.armChecks(p, []netip.AddrPort{hint}); raw != nil {
		t.Fatal("rearmed a completed exchange")
	}
	w.clearChecks(p.Node)
	if len(w.tokens) != 0 || len(w.checks) != 0 {
		t.Fatal("retained a retired hint")
	}
}

// A TCP-only relay gives us pinned TLS but cannot itself schedule a punch.
// Only B sees A's actual source port. No address for A is preconfigured.
func TestPairedCheckLearnsRemappedPort(t *testing.T) {
	_, file, stop := startLight(t, false)
	a, b := lightNode(t, "A/a", file), lightNode(t, "A/b", file)
	pairTestNodes(t, a, b)
	lightAwait(t, func() bool { return a.WANStatus().Reserved && b.WANStatus().Reserved })
	s := dialMuxTest(t, a, b)
	if !s.Relayed() {
		t.Fatal("expected relay")
	}
	aw, bw := a.publicNet(), b.publicNet()
	peerA, peerB := b.TrustedPeers()[0], a.TrustedPeers()[0]
	loop := netip.MustParseAddr("127.0.0.1")
	realA := netip.AddrPortFrom(loop, aw.socket.LocalAddr().(*net.UDPAddr).AddrPort().Port())
	realB := netip.AddrPortFrom(loop, bw.socket.LocalAddr().(*net.UDPAddr).AddrPort().Port())
	observed := netip.AddrPortFrom(loop, realA.Port()^1)
	bw.armChecks(peerA, []netip.AddrPort{observed})
	raw := aw.armChecks(peerB, []netip.AddrPort{realB})
	if len(raw) != 32 {
		t.Fatal("missing TLS path hint")
	}
	tok := checkToken(raw)
	for _, bad := range []netip.AddrPort{netip.MustParseAddrPort("127.0.0.2:23456"), netip.MustParseAddrPort("127.0.0.1:53")} {
		if _, ok := bw.checkSource(tok, bad, time.Now()); ok {
			t.Fatal("accepted unadvertised address")
		}
	}
	if _, ok := bw.checkSource(tok, realA, time.Now().Add(7*time.Second)); ok {
		t.Fatal("accepted expired check")
	}
	bad := tok
	bad[12] ^= 1
	if _, ok := bw.checkSource(bad, realA, time.Now()); ok {
		t.Fatal("accepted wrong token")
	}
	if _, ok := aw.checkSource(tok, realB, time.Now()); ok {
		t.Fatal("accepted reflected token")
	}
	aw.sendCheck(realB, raw)
	lightAwait(t, func() bool { return b.WANStatus().ReflexiveWins == 1 && a.HasDirectPath(peerB.Node) })
	if _, ok := bw.checkSource(tok, realA, time.Now()); ok {
		t.Fatal("replayed check")
	}
	stats := b.WANStatus()
	if stats.IPv4CheckSeen != 1 || stats.PeerReflexive != 1 || stats.Connections != 1 {
		t.Fatalf("unexpected path: %+v", stats)
	}
	stop()
	lightAwait(t, func() bool { return !a.WANStatus().Reserved && !b.WANStatus().Reserved })
	if !a.probe(t.Context(), peerB) || !b.probe(t.Context(), peerA) {
		t.Fatal("direct exchange failed after relay stopped")
	}
}

func TestIPv6CandidateScope(t *testing.T) {
	v := &ipv6PathService{bound: netip.MustParseAddrPort("[::]:50501")}
	local := []netip.AddrPort{netip.MustParseAddrPort("[2400::a]:50501")}
	for _, raw := range []string{"[::]:40000", "[::1]:40000", "[fe80::1]:40000", "[fc00::1]:40000", "[ff02::1]:40000", "[2001:db8::1]:40000", "[2002::1]:40000", "[2400::b]:53", "[2400::a]:50501", "127.0.0.1:40000", "[::ffff:127.0.0.1]:40000"} {
		if v.valid([]netip.AddrPort{netip.MustParseAddrPort(raw)}, local) {
			t.Error("unexpected route", raw)
		}
	}
	if !v.valid([]netip.AddrPort{netip.MustParseAddrPort("[2400::b]:50502")}, local) {
		t.Error("valid address blocked")
	}
}
func TestPunchFailureBackoff(t *testing.T) {
	var g punchGate
	now := time.Now()
	for _, d := range []int{4, 8, 16, 32, 60, 60, 60} {
		g = g.failed(now)
		if g.until.Sub(now) != time.Duration(d)*time.Second {
			t.Fatal(g)
		}
	}
}
