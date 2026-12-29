package mesh

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func policySocket(t *testing.T) *net.UDPConn {
	t.Helper()
	s, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func policyAddress(n *Node) netip.AddrPort {
	port := n.publicNet().socket.LocalAddr().(*net.UDPAddr).Port
	return netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(port))
}

func policyPrivate(cfg *Config) {
	cfg.UDPAddr = "0.0.0.0:0"
	cfg.MuxHandler = soakMuxHandler
}

func TestPublicAdvertisedPortDefaultsToFixedBind(t *testing.T) {
	sock := policySocket(t)
	endpoint := sock.LocalAddr().String()
	dir := t.TempDir()
	if err := InitLighthouse(dir, endpoint); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Dir: t.TempDir(), Node: "A/home", Subject: "A", ListenAddr: "127.0.0.1:0", LighthouseFile: filepath.Join(dir, "lighthouse.json"), UDPAdvertise: endpoint}
	n, err := NewNode(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	if n.cfg.UDPAddr != endpoint {
		t.Fatal(n.cfg.UDPAddr)
	}
	// Production must never silently pick a random port on a conflict.
	if err = n.Start(); err == nil {
		t.Fatal("occupied UDP port silently replaced")
	}
	_ = sock.Close()
	if err = n.Start(); err != nil {
		t.Fatal(err)
	}
	if policyAddress(n).String() != endpoint {
		t.Fatal("advertised endpoint and listener differ")
	}
	cfg.STUNServer = endpoint
	if _, err = NewNode(cfg); !errors.Is(err, c.ErrInvalid) {
		t.Fatal("mixed static mapping and STUN")
	}
	cfg.STUNServer = ""
	cfg.UDPAdvertise = "192.0.2.3:49286"
	public, err := NewNode(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer public.Close()
	if public.cfg.UDPAddr != "0.0.0.0:49286" {
		t.Fatal("static endpoint bound to random port")
	}
	cfg.UDPAddr = "127.0.0.1:33333"
	other, err := NewNode(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if other.cfg.UDPAddr != cfg.UDPAddr {
		t.Fatal("overrode explicit port forwarding")
	}
}

func TestPublicStaleDialCanBeWonByNewAddressOrReverse(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		name := "fresh_address"
		if reverse {
			name = "incoming"
		}
		t.Run(name, func(t *testing.T) {
			a, b, _, _ := pairedEnv(t, policyPrivate, policyPrivate)
			wa, wb := a.publicNet(), b.publicNet()
			pa, pb := a.TrustedPeers()[0], b.TrustedPeers()[0]
			sink := policySocket(t)
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			stale := make(chan error, 1)
			go func() { _, err := wa.dial(ctx, pa, sink.LocalAddr().(*net.UDPAddr).AddrPort()); stale <- err }()
			_ = sink.SetReadDeadline(time.Now().Add(2 * time.Second))
			if _, _, err := sink.ReadFromUDP(make([]byte, 1500)); err != nil {
				t.Fatal(err)
			}
			fast, stop := context.WithTimeout(ctx, 1200*time.Millisecond)
			defer stop()
			var err error
			if reverse {
				_, err = wb.dial(fast, pb, policyAddress(a))
			} else {
				_, err = wa.dial(fast, pa, policyAddress(b))
			}
			if err != nil {
				t.Fatalf("fresh path blocked: %v", err)
			}
			select {
			case err := <-stale:
				if err != nil {
					t.Fatal(err)
				}
			case <-fast.Done():
				t.Fatal("old attempt did not wake up")
			}
			if s := a.WANStatus(); s.Connections != 1 || s.DialTimeouts != 0 || (s.ReverseWins == 1) != reverse {
				t.Fatalf("%+v", s)
			}
			if !a.probe(ctx, pa) || !b.probe(ctx, pb) {
				t.Fatal("return path unusable")
			}
		})
	}
}

func TestPublicPolicyCooldownAndFreshAddress(t *testing.T) {
	a, b, _, _ := pairedEnv(t, policyPrivate, policyPrivate)
	sink := policySocket(t)
	p := a.TrustedPeers()[0]
	p.Addresses = []string{quicPrefix + sink.LocalAddr().String(), b.Addr()}
	ctx, stop := context.WithTimeout(t.Context(), 1300*time.Millisecond)
	defer stop()
	if !a.probe(ctx, p) {
		t.Fatal("TCP fallback")
	}
	if status := a.WANStatus(); status.Fallbacks != 1 || status.DialTimeouts != 1 {
		t.Fatalf("unexpected fallback %+v", status)
	}
	if !a.probe(t.Context(), p) {
		t.Fatal("warm TCP failed")
	}
	if status := a.WANStatus(); status.BackoffHits != 1 || status.DialTimeouts != 1 {
		t.Fatalf("paid for another timeout %+v", status)
	}
	w := a.publicNet()
	if w.choices(p, true, time.Now().Add(3*time.Second))[0].kind != directUDP {
		t.Fatal("never retries")
	}
	p.Addresses[0] = quicPrefix + policyAddress(b).String()
	if !a.probe(t.Context(), p) || !a.HasDirectPath(p.Node) {
		t.Fatal("new candidate held back by previous failure")
	}
}

func TestPublicPolicyMemoryAndConcurrentReuse(t *testing.T) {
	a, b, _, _ := pairedEnv(t, policyPrivate, policyPrivate)
	p := a.TrustedPeers()[0]
	w := a.publicNet()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if _, err := w.dial(ctx, p, policyAddress(b)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if a.WANStatus().Dialed != 1 {
		t.Fatal("concurrent dials not shared")
	}
	w.mu.Lock()
	path := w.existingLocked(p)
	w.mu.Unlock()
	if path == nil {
		t.Fatal("missing authenticated path")
	}
	_ = path.conn.CloseWithError(0, "idle")
	lightAwait(t, func() bool { return !a.HasDirectPath(p.Node) })
	if opts := w.choices(p, false, time.Now().Add(6*time.Minute)); len(opts) != 0 {
		t.Fatal("stale hint survived")
	}
	updated := p
	updated.AddressSeq++
	if opts := w.choices(updated, false, time.Now()); len(opts) != 0 {
		t.Fatal("superseded hint survived")
	}
	if !a.probe(ctx, p) || !a.HasDirectPath(p.Node) {
		t.Fatal("verified endpoint was not reused")
	}
	if err := a.RevokePeer(p.Node); err != nil {
		t.Fatal(err)
	}
	if len(w.choices(p, false, time.Now())) != 0 {
		t.Fatal("revoked hint survived")
	}
}

func TestLighthousePolicyNoFallbackOnBadPin(t *testing.T) {
	_, file, _ := startLight(t, false)
	a, b := lightNode(t, "A/a", file), lightNode(t, "A/b", file)
	pairTestNodes(t, a, b)
	lightAwait(t, func() bool { return a.WANStatus().Reserved && b.WANStatus().Reserved })
	stranger := newTestNode(t, t.TempDir(), "C/other", "C", nil, policyPrivate)
	// The stranger trusts a, but a pinned b. Neither TCP nor QUIC may
	// fall through to a working relay after this mismatch.
	if err := stranger.trust.put(b.TrustedPeers()[0]); err != nil {
		t.Fatal(err)
	}
	p := a.TrustedPeers()[0]
	for _, addr := range []string{stranger.Addr(), quicPrefix + policyAddress(stranger).String()} {
		p.Addresses = []string{addr}
		for _, kind := range []byte{streamRPC, streamMux} {
			if _, err := a.openPeerStream(t.Context(), p, kind); !errors.Is(err, c.ErrDenied) {
				t.Fatalf("expected denial, got %v", err)
			}
		}
	}
	if a.WANStatus().RelayStreams != 0 {
		t.Fatal("tried relay after pin failure")
	}
}

func TestLighthousePolicyBlockedDirectAndRelayLoss(t *testing.T) {
	_, file, stop := startLight(t, false)
	a, b := lightNode(t, "A/a", file), lightNode(t, "A/b", file)
	pairTestNodes(t, a, b)
	lightAwait(t, func() bool { return a.WANStatus().Reserved && b.WANStatus().Reserved })
	sink := policySocket(t)
	p := a.TrustedPeers()[0]
	p.Addresses = []string{quicPrefix + sink.LocalAddr().String()}
	if !a.probe(t.Context(), p) || !a.relayRoute(p) {
		t.Fatal("did not reach relay")
	}
	if !a.probe(t.Context(), p) || a.WANStatus().BackoffHits != 1 {
		t.Fatal("relay not preferred when blocked")
	}
	stop()
	lightAwait(t, func() bool { return !a.WANStatus().Reserved })
	if a.publicNet().choices(p, false, time.Now())[0].kind != directUDP {
		t.Fatal("preferred disconnected relay")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.openPeerStream(ctx, p, streamRPC); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled operation not stopped")
	}
}

// Drop both directions, or only replies after a remote write was delivered.
func policyProxy(t *testing.T, a, b *Node, repliesOnly bool) *atomic.Bool {
	return policyProxyWithTail(t, a, b, repliesOnly, 0)
}

// A single reply at the start of a stream open can advance the transport
// counter even though all subsequent packets are lost.
func policyProxyWithTail(t *testing.T, a, b *Node, repliesOnly bool, tail time.Duration) *atomic.Bool {
	t.Helper()
	proxy := policySocket(t)
	var drop atomic.Bool
	from, to := policyAddress(a), policyAddress(b)
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 2048)
		allowOne := tail > 0
		for {
			n, src, err := proxy.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			if drop.Load() && (!repliesOnly || src == to) {
				if allowOne {
					if src == from {
						_, _ = proxy.WriteToUDPAddrPort(buf[:n], to)
					}
					if src == to {
						time.Sleep(tail)
						_, _ = proxy.WriteToUDPAddrPort(buf[:n], from)
						allowOne = false
					}
				}
				continue
			}
			switch src {
			case from:
				_, _ = proxy.WriteToUDPAddrPort(buf[:n], to)
			case to:

				_, _ = proxy.WriteToUDPAddrPort(buf[:n], from)
			}
		}
	}()
	t.Cleanup(func() { _ = proxy.Close(); <-done })
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, err := a.publicNet().dial(ctx, a.TrustedPeers()[0], proxy.LocalAddr().(*net.UDPAddr).AddrPort()); err != nil {
		t.Fatal(err)
	}
	return &drop
}

// Keep the socket open but drop datagrams in both directions, as with
// a lost NAT mapping. Local QUIC writes can still report success.
func TestLighthouseSilentLossAndRecovery(t *testing.T) {
	_, file, _ := startLight(t, false)
	a, b := lightNode(t, "A/left", file), lightNode(t, "A/right", file)
	pairTestNodes(t, a, b)
	lightAwait(t, func() bool { return a.WANStatus().Reserved && b.WANStatus().Reserved })
	drop := policyProxy(t, a, b, false)
	w := a.publicNet()
	peer := a.TrustedPeers()[0]
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	if !a.probe(ctx, peer) || a.relayRoute(peer) {
		t.Fatal("probe missed initial direct path")
	}
	drop.Store(true)
	blocked, stop := context.WithTimeout(ctx, 2200*time.Millisecond)
	defer stop()
	if !a.probe(blocked, peer) || !a.relayRoute(peer) || a.WANStatus().Retired == 0 {
		t.Fatal("silent loss failed to fall back", a.WANStatus())
	}
	drop.Store(false)
	lightAwait(t, func() bool {
		w.mu.Lock()
		ready := time.Now().After(w.routes[peer.Node].retry)
		w.mu.Unlock()
		return ready
	})
	if !a.probe(ctx, peer) || a.relayRoute(peer) || !a.HasDirectPath(peer.Node) {
		t.Fatal("recovered path ignored")
	}
}

func TestLighthouseSilentRPCRecovery(t *testing.T) {
	for _, mode := range []string{"control", "mux", "mux-late-packet", "mux-after-first-sample"} {
		t.Run(mode, func(t *testing.T) {
			_, file, _ := startLight(t, false)
			tune := func(cfg *Config) {
				cfg.LighthouseFile = file
				cfg.MuxHandler = func(s *Session) { s.ServeHost(t.Context(), nil) }
				cfg.RPCTimeout = 750 * time.Millisecond
			}
			a, b, fake, lab := pairedEnv(t, tune, tune)
			if err := fake.Allow(lab.Owner, lab.Request); err != nil {
				t.Fatal(err)
			}
			lightAwait(t, func() bool { return a.WANStatus().Reserved && b.WANStatus().Reserved })
			lag := map[string]time.Duration{"mux-late-packet": 30 * time.Millisecond, "mux-after-first-sample": 150 * time.Millisecond}
			drop := policyProxyWithTail(t, a, b, mode == "control", lag[mode])
			p := a.TrustedPeers()[0]
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if !a.probe(ctx, p) || !a.HasDirectPath(p.Node) {
				t.Fatal("no initial direct path")
			}
			session := dialMuxTest(t, a, b)
			release, err := session.Reserve()
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			stats := session.conn.(*udpStream).path.conn.ConnectionStats()
			drop.Store(true)
			if mode == "control" {
				// Only replies are lost. Do not retry this potentially mutating
				// request on a second path, even with Attempts == 2.
				if _, err = a.Send(ctx, lab.Owner, lab.Request); !errors.Is(err, errSilentDelivery) {
					t.Fatal("unexpected resend or successful reply", err)
				}
			} else {
				if _, err = session.Send(ctx, lab.Owner, lab.Request); !errors.Is(err, context.DeadlineExceeded) {
					t.Fatal("mux did not report loss", err)
				}
			}
			if a.HasDirectPath(p.Node) || !session.Draining() || session.State().Closed {
				end := session.conn.(*udpStream).path.conn.ConnectionStats()
				t.Fatalf("dead path reused or outstanding lease interrupted: direct=%v draining=%v closed=%v rx_delta=%d tx_delta=%d srtt=%v", a.HasDirectPath(p.Node), session.Draining(), session.State().Closed, end.PacketsReceived-stats.PacketsReceived, end.PacketsSent-stats.PacketsSent, end.SmoothedRTT)
			}
			dial := dialMuxTest(t, a, b)
			if !dial.Relayed() {
				t.Fatal("missing relay replacement")
			}
			if mode == "control" {
				receipt, err := dial.Query(ctx, lab.Owner, lab.Request.Operation())
				if err != nil || receipt.Status != c.Committed {
					t.Fatal("could not recover receipt", err)
				}
			} else if _, err = dial.Send(ctx, lab.Owner, lab.Request); err != nil {
				t.Fatal("replacement cannot send", err)
			}
			if writes, receipts := fake.Counts(); writes != 1 || receipts != 1 {
				t.Fatal("unexpected effect count", writes, receipts)
			}
		})
	}
}

func TestSilentWatchKeepsSlowButAcknowledgedPath(t *testing.T) {
	hold := make(chan struct{})
	defer close(hold)
	a, b, fake, lab := pairedEnv(t, policyPrivate, func(cfg *Config) {
		policyPrivate(cfg)
		cfg.ReplyFault = func(kind string) error {
			if kind == kindSend {
				<-hold
			}
			return nil
		}
	})
	if err := fake.Allow(lab.Owner, lab.Request); err != nil {
		t.Fatal(err)
	}
	policyProxy(t, a, b, false)
	p := a.TrustedPeers()[0]
	ctx, cancel := context.WithTimeout(t.Context(), 650*time.Millisecond)
	defer cancel()
	if _, err := a.Send(ctx, lab.Owner, lab.Request); err == nil {
		t.Fatal("expected late business reply")
	}
	if writes, _ := fake.Counts(); writes != 1 {
		t.Fatal("request did not reach the executor")
	}
	// No application bytes were returned, only QUIC acknowledgements.
	if !a.HasDirectPath(p.Node) || a.WANStatus().Retired != 0 || !a.probe(t.Context(), p) {
		t.Fatal("slow executor caused a false outage")
	}
}

func TestLighthouseRegistrationDuringFirstRequest(t *testing.T) {
	// Hold both TCP handshakes until after the first application call.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	dir := t.TempDir()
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
	h := &lighthouse{members: make(map[string]*reservation), id: id, access: cfg}
	a, b := lightNode(t, "A/left", file), lightNode(t, "A/right", file)
	pairTestNodes(t, a, b)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	done := make(chan error, 1)
	go func() { time.Sleep(150 * time.Millisecond); done <- h.serve(ctx, ln, false) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	if !a.probe(ctx, a.TrustedPeers()[0]) {
		t.Fatal("first request lost during registration")
	}
}

func TestPublicDrainingMuxKeepsOpenTransfer(t *testing.T) {
	a, b, _, _ := pairedEnv(t, policyPrivate, policyPrivate)
	p := a.TrustedPeers()[0]
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	w := a.publicNet()
	old, err := w.dial(ctx, p, policyAddress(b))
	if err != nil {
		t.Fatal(err)
	}
	s := dialMuxTest(t, a, b)
	st, err := s.OpenStream(ctx, muxControlOpen("lease", a.identity.Node, b.identity.Node, "task", time.Now().Add(time.Minute)))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	w.retireIdle(old, 0)
	if s.State().Closed || !s.Draining() || a.HasDirectPath(p.Node) {
		t.Fatal("retirement reset or reused the busy path")
	}
	if !a.probe(ctx, p) || !a.HasDirectPath(p.Node) {
		t.Fatal("no independent replacement")
	}
	// Simulate a changed source. Probe and switch on the real loopback
	// connection, while the replacement remains the only candidate for new work.
	a.wg.Go(func() { w.watchSource(old, netip.MustParseAddr("192.0.2.9")) })
	for s.PathChanges() == 0 && ctx.Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	w.mu.Lock()
	chosen := w.existingLocked(p)
	w.mu.Unlock()
	if s.PathChanges() != 1 || !s.Draining() || chosen == nil || chosen == old {
		t.Fatal("migration lost the lease or readmitted the old path")
	}
	if err = st.Send(ctx, []byte("finish-on-original")); err != nil {
		t.Fatal(err)
	}
}
