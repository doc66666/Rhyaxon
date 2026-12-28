package mesh

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"slices"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/pion/stun/v4"
)

func TestPublicQUICReverseAndRevocation(t *testing.T) {
	private := newTestNode(t, filepath.Join(t.TempDir(), "private"), "A/laptop", "A", nil, func(cfg *Config) {
		cfg.UDPAddr = "0.0.0.0:0"
		cfg.MuxHandler = soakMuxHandler
	})
	public := newTestNode(t, filepath.Join(t.TempDir(), "public"), "A/server", "A", nil, func(cfg *Config) {
		cfg.UDPAddr = "127.0.0.1:0"
		cfg.MuxHandler = soakMuxHandler
	})
	pairTestNodes(t, public, private)
	if !slices.Equal(private.Addresses(), []string{returnOnly}) {
		t.Fatal("private address should not be dialed", private.Addresses())
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if !private.probe(ctx, private.TrustedPeers()[0]) || !public.probe(ctx, public.TrustedPeers()[0]) {
		t.Fatal("bidirectional RPC was not available")
	}
	s := dialMuxTest(t, public, private)
	if err := soakHeartbeat(ctx, s, public.identity.Node, private.identity.Node, 1); err != nil {
		t.Fatal(err)
	}
	if a, b := private.WANStatus(), public.WANStatus(); a.Dialed != 1 || b.Accepted != 1 || a.Fallbacks != 0 || b.Fallbacks != 0 || b.Reused < 2 {
		t.Fatalf("unexpected paths %+v %+v", a, b)
	}
	if err := public.RevokePeer(private.identity.Node); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-ctx.Done():
		t.Fatal("revocation kept mux")
	}
	if public.WANStatus().Connections != 0 || private.probe(ctx, private.TrustedPeers()[0]) {
		t.Fatal("revoked peer reached host")
	}
}

func TestPublicQUICFallback(t *testing.T) {
	a, b, _, _ := pairedEnv(t, func(cfg *Config) { cfg.UDPAddr = "127.0.0.1:0"; cfg.RPCTimeout = time.Second }, nil)
	target := a.TrustedPeers()[0]
	sock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer sock.Close()
	target.Addresses = []string{quicPrefix + sock.LocalAddr().String(), b.Addr()}
	if !a.probe(t.Context(), target) || a.WANStatus().Fallbacks != 1 {
		t.Fatal("TCP not used after UDP timeout")
	}
	for _, bad := range []string{"quic://0.0.0.0:1", "quic://224.0.0.1:9", "quic://1.2.3.4:0", "quic://return:33", "quic://host:80"} {
		if _, err := normalizeAddresses([]string{bad}); !errors.Is(err, c.ErrInvalid) {
			t.Fatal("accepted", bad)
		}
	}
}

func TestPublicSTUNBinding(t *testing.T) {
	sock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer sock.Close()
	seen := make(chan int, 1)
	go func() {
		var b [1300]byte
		size, from, err := sock.ReadFromUDP(b[:])
		if err != nil {
			return
		}
		var request stun.Message
		if stun.Decode(b[:size], &request) != nil || request.Type != stun.BindingRequest {
			return
		}
		// Unsolicited replies cannot replace the candidate.
		wrong := stun.MustBuild(stun.TransactionID, stun.BindingSuccess, &stun.XORMappedAddress{IP: net.IPv4(192, 0, 2, 1), Port: 9999})
		_, _ = sock.WriteToUDP(wrong.Raw, from)
		reply := stun.MustBuild(&request, stun.BindingSuccess, &stun.XORMappedAddress{IP: net.IPv4(192, 0, 2, 2), Port: 3456})
		_, _ = sock.WriteToUDP(reply.Raw, from)
		seen <- from.Port
	}()
	n := newTestNode(t, t.TempDir(), "A/phone", "A", nil, func(cfg *Config) { cfg.UDPAddr = "127.0.0.1:0"; cfg.STUNServer = sock.LocalAddr().String() })
	if !n.WANStatus().Mapped || !slices.Equal(n.Addresses(), []string{"quic://192.0.2.2:3456"}) {
		t.Fatal(n.Addresses())
	}
	if (<-seen) != n.publicNet().socket.LocalAddr().(*net.UDPAddr).Port {
		t.Fatal("socket changed after binding")
	}
}

func TestPublicSTUNUnavailable(t *testing.T) {
	sock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer sock.Close()
	n := newTestNode(t, t.TempDir(), "A/phone", "A", nil, func(cfg *Config) { cfg.UDPAddr = "0.0.0.0:0"; cfg.STUNServer = sock.LocalAddr().String() })
	if !n.WANStatus().OutboundOnly || !slices.Equal(n.Addresses(), []string{returnOnly}) {
		t.Fatal(n.Addresses())
	}
}

// Restart without an updated announcement or another invitation. A public
// peer cannot dial the private address; it must learn the new return path.
func TestPublicReturnAfterRestart(t *testing.T) {
	dir := t.TempDir()
	start := func() *Node {
		return newTestNode(t, dir, "A/laptop", "A", nil, func(cfg *Config) { cfg.UDPAddr = "0.0.0.0:0" })
	}
	a := start()
	b := newTestNode(t, t.TempDir(), "A/home", "A", nil, func(cfg *Config) { cfg.UDPAddr = "127.0.0.1:0" })
	inv, err := b.CreateInvitation(time.Minute, "own-device")
	if err != nil {
		t.Fatal(err)
	}
	acc, err := a.AcceptInvitation(inv, AcceptOptions{InviterAudience: "own-device"})
	if err != nil {
		t.Fatal(err)
	}
	peer, err := b.CompleteInvitation(acc)
	if err != nil {
		t.Fatal(err)
	}
	await := func(since time.Time) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			status := b.WANStatus()
			if status.Connections == 1 && status.LastAuthenticated(peer).After(since) {
				if !b.probe(t.Context(), peer) {
					t.Fatal("authenticated return path failed")
				}
				old := peer
				old.PairedAt = old.PairedAt.Add(-time.Hour)
				if !status.LastAuthenticated(old).IsZero() {
					t.Fatal("stale pairing became visible")
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("missing return path")
	}
	await(time.Time{})
	pin := a.LocalFingerprint()
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	since := time.Now()
	restarted := start()
	await(since)
	if pin != restarted.LocalFingerprint() || restarted.WANStatus().Fallbacks != 0 || b.WANStatus().Fallbacks != 0 {
		t.Fatal("not the original paired QUIC path")
	}
}
