package mesh

import (
	"bytes"
	"context"
	"math/rand/v2"
	"net"
	"net/netip"
	"path/filepath"
	"testing"
	"time"
)

func startLight(t *testing.T, udp bool) (*lighthouse, string, func()) {
	t.Helper()
	return startLightWithTrial(t, udp, nil)
}

func startLightWithTrial(t *testing.T, udp bool, trial *TrialEnrollment) (*lighthouse, string, func()) {
	t.Helper()
	dir := t.TempDir()
	var ln net.Listener
	var err error
	for range 24 {
		// Avoid long Windows UDP exclusion ranges inside the TCP ephemeral pool.
		ln, err = net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 20000 + rand.IntN(27000)})
		if err != nil {
			continue
		}
		if !udp {
			break
		}
		var check *net.UDPConn
		check, err = net.ListenUDP("udp4", net.UDPAddrFromAddrPort(ln.Addr().(*net.TCPAddr).AddrPort()))
		if err == nil {
			_ = check.Close()
			break
		}
		_ = ln.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	if err = InitLighthouse(dir, ln.Addr().String()); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "lighthouse.json")
	cfg, err := readLight(file)
	if err != nil {
		t.Fatal(err)
	}
	id, err := loadOrCreateIdentity(dir, "lighthouse", "service")
	if err != nil {
		t.Fatal(err)
	}
	h := &lighthouse{entryDir: dir, members: make(map[string]*reservation), id: id, access: cfg, trial: trial}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.serve(ctx, ln, udp) }()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(6 * time.Second):
			t.Error("service shutdown stalled")
		}
	})
	return h, file, stop
}
func lightAwait(t *testing.T, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatal("path transition timed out")
		}
		time.Sleep(15 * time.Millisecond)
	}
}
func lightNode(t *testing.T, name, file string) *Node {
	t.Helper()
	return newTestNode(t, t.TempDir(), name, "A", nil, func(cfg *Config) {
		cfg.LighthouseFile = file
		cfg.MuxHandler = soakMuxHandler
		cfg.RPCTimeout = 4 * time.Second
		cfg.ProbeTimeout = 2 * time.Second
	})
}
func TestLighthouseOwnObservation(t *testing.T) {
	_, file, _ := startLight(t, true)
	a, b := lightNode(t, "A/first", file), lightNode(t, "A/second", file)
	for _, n := range []*Node{a, b} {
		lightAwait(t, func() bool { return n.WANStatus().Observed })
		w := n.publicNet()
		got, host := w.observedSelf(t.Context())
		if !got.Addr().IsLoopback() || int(got.Port()) != w.socket.LocalAddr().(*net.UDPAddr).Port || host.String() != w.lights[0].config.Address {
			t.Fatal("wrong observation for caller", got, host)
		}
	}
}
func TestMappingDelta(t *testing.T) {
	base := netip.MustParseAddrPort("192.0.2.3:1234")
	for other, want := range map[string]string{"192.0.2.3:1234": "same-endpoint", "192.0.2.3:1235": "different-port", "192.0.2.4:1234": "different-ip", "10.0.0.1:1234": "unknown", "0.0.0.0:0": "unknown"} {
		if got := mappingDelta(base, netip.MustParseAddrPort(other)); got != want {
			t.Errorf("%s got %s", other, got)
		}
	}
}
func TestLighthouseRelayAndRevoke(t *testing.T) {
	_, file, _ := startLight(t, false)
	a, b := lightNode(t, "A/a", file), lightNode(t, "A/b", file)
	pairTestNodes(t, a, b)
	lightAwait(t, func() bool { return a.WANStatus().Reserved && b.WANStatus().Reserved })
	peer := a.TrustedPeers()[0]
	if !a.probe(t.Context(), peer) || !b.probe(t.Context(), b.TrustedPeers()[0]) || !a.WANStatus().Relayed(peer) {
		t.Fatal("relay probe")
	}
	s := dialMuxTest(t, a, b)
	if !s.Relayed() || s.DeliveryPath() != "relay" {
		t.Fatal("unexpected direct connection")
	}
	if err := soakHeartbeat(t.Context(), s, a.identity.Node, b.identity.Node, 1); err != nil {
		t.Fatal(err)
	}
	if err := b.RevokePeer(a.identity.Node); err != nil {
		t.Fatal(err)
	}
	lightAwait(t, func() bool { return s.State().Closed })
	if a.probe(t.Context(), peer) {
		t.Fatal("relay bypassed revocation")
	}
}
func TestLighthouseUpgradeAndServiceLoss(t *testing.T) {
	_, file, stop := startLight(t, true)
	a, b := lightNode(t, "A/a", file), lightNode(t, "A/b", file)
	pairTestNodes(t, a, b)
	lightAwait(t, func() bool { return a.WANStatus().Observed && b.WANStatus().Observed })
	peer := a.TrustedPeers()[0]
	s := dialMuxTest(t, a, b)
	if !s.Relayed() {
		t.Fatal("expected initially relayed path")
	}
	if err := soakHeartbeat(t.Context(), s, a.identity.Node, b.identity.Node, 1); err != nil {
		t.Fatal(err)
	}
	lightAwait(t, func() bool { return a.HasDirectPath(peer.Node) && b.HasDirectPath(a.identity.Node) })
	if a.WANStatus().SyncAttempts == 0 || b.WANStatus().SyncAttempts == 0 {
		t.Fatal("no synchronization")
	}
	if err := soakHeartbeat(t.Context(), s, a.identity.Node, b.identity.Node, 2); err != nil {
		t.Fatal("upgrade interrupted original stream", err)
	}
	direct := dialMuxTest(t, a, b)
	if direct.Relayed() || direct.DeliveryPath() != "quic4" || s.DeliveryPath() != "relay" {
		t.Fatal("no direct upgrade")
	}
	stop()
	lightAwait(t, func() bool { return !a.WANStatus().Reserved && !b.WANStatus().Reserved })
	if err := soakHeartbeat(t.Context(), direct, a.identity.Node, b.identity.Node, 3); err != nil {
		t.Fatal("direct depended on lighthouse", err)
	}
	if !a.probe(t.Context(), peer) {
		t.Fatal("probe after service stop")
	}
}
func TestLighthouseAdmission(t *testing.T) {
	h, file, _ := startLight(t, true)
	a := lightNode(t, "A/a", file)
	lightAwait(t, func() bool { return a.WANStatus().Reserved })
	for _, badKey := range []bool{true, false} {
		cfg, err := readLight(file)
		if err != nil {
			t.Fatal(err)
		}
		if badKey {
			cfg.PublicKey = bytes.Repeat([]byte{32}, 32)
		} else {
			cfg.Access[0] ^= 1
		}
		bad := &lightClient{w: a.publicNet(), config: cfg}
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		session, err := bad.reserve(ctx)
		cancel()
		if err == nil {
			_ = session.Close()
			t.Fatal("admission bypass")
		}
	}
	h.mu.Lock()
	count := len(h.members)
	h.mu.Unlock()
	if count != 1 {
		t.Fatal(count)
	}
}

func TestLighthouseRefreshPublicEndpoint(t *testing.T) {
	_, file, _ := startLight(t, false)
	a := lightNode(t, "A/private", file)
	dir := t.TempDir()
	b := newTestNode(t, dir, "A/public", "A", nil, func(cfg *Config) { cfg.LighthouseFile = file })
	pairTestNodes(t, a, b)
	lightAwait(t, func() bool { return a.WANStatus().Reserved && b.WANStatus().Reserved })
	peer := a.TrustedPeers()[0]
	if !a.probe(t.Context(), peer) || !a.relayRoute(peer) {
		t.Fatal("relay required")
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	sock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	endpoint := sock.LocalAddr().String()
	_ = sock.Close()
	next := newTestNode(t, dir, "A/public", "A", nil, func(cfg *Config) {
		cfg.LighthouseFile = file
		cfg.UDPAddr = endpoint
		cfg.UDPAdvertise = endpoint
	})
	lightAwait(t, func() bool { return next.WANStatus().Reserved })
	if !next.probe(t.Context(), next.TrustedPeers()[0]) {
		t.Fatal("reverse relay failed")
	}
	lightAwait(t, func() bool { return a.HasDirectPath(peer.Node) })
	if a.TrustedPeers()[0].Addresses[0] != returnOnly {
		t.Fatal("transient endpoint overwrote signed addresses")
	}
}
