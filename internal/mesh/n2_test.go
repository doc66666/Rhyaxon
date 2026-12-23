package mesh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func keepSession(sess *Session) { <-sess.Done() }

func freeTCPAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestSignedAddressRecordMonotonicPersistenceAndReconnect(t *testing.T) {
	dirA := filepath.Join(t.TempDir(), "a")
	dirB := filepath.Join(t.TempDir(), "b")
	a := newTestNode(t, dirA, "A/laptop", "A", nil, nil)
	var b *Node
	b = newTestNode(t, dirB, "A/workstation", "A", nil, func(cfg *Config) {
		cfg.MuxHandler = keepSession
	})
	pairTestNodes(t, a, b)
	oldAddr := b.Addr()
	rec1, err := b.AddressRecord(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if rec1.Seq != 1 || rec1.Node != b.identity.Node || len(rec1.Addresses) != 1 || rec1.Addresses[0] != oldAddr {
		t.Fatalf("record1 = %+v", rec1)
	}
	updated, err := a.ApplyAddressRecord(rec1)
	if err != nil {
		t.Fatal(err)
	}
	if updated.AddressSeq != 1 || updated.Addresses[0] != oldAddr || !bytes.Equal(updated.PublicKey, b.identity.PublicKey) {
		t.Fatalf("updated = %+v", updated)
	}
	if _, err := a.ApplyAddressRecord(rec1); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("stale replay error = %v, want ErrConflict", err)
	}
	tampered := rec1
	tampered.Addresses = []string{"127.0.0.1:1"}
	if _, err := a.ApplyAddressRecord(tampered); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("tampered address error = %v, want ErrDenied", err)
	}

	// Restart the same device with a new listening port. Its persisted sequence
	// increments, and the peer follows the signed address record.
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	newAddr := freeTCPAddr(t)
	b2 := newTestNode(t, dirB, "A/workstation", "A", nil, func(cfg *Config) {
		cfg.ListenAddr = newAddr
		cfg.MuxHandler = keepSession
	})
	if b2.Addr() == oldAddr || b2.Addr() != newAddr {
		t.Fatalf("restart addr = %s, old = %s, want %s", b2.Addr(), oldAddr, newAddr)
	}
	rec2, err := b2.AddressRecord(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if rec2.Seq != 2 || len(rec2.Addresses) != 1 || rec2.Addresses[0] != newAddr {
		t.Fatalf("record2 = %+v", rec2)
	}
	updated, err = a.ApplyAddressRecord(rec2)
	if err != nil {
		t.Fatal(err)
	}
	if updated.AddressSeq != 2 || len(updated.Addresses) != 1 || updated.Addresses[0] != newAddr {
		t.Fatalf("updated2 = %+v", updated)
	}
	if updated.Subject != "A" || updated.Audience != "owner" || !bytes.Equal(updated.PublicKey, rec1.PublicKey) {
		t.Fatalf("identity attributes changed: %+v", updated)
	}

	// Trust and sequence survive local restart; old record remains stale.
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a2 := newTestNode(t, dirA, "A/laptop", "A", nil, nil)
	peers := a2.TrustedPeers()
	if len(peers) != 1 || peers[0].AddressSeq != 2 || len(peers[0].Addresses) != 1 || peers[0].Addresses[0] != newAddr {
		t.Fatalf("persisted trust = %+v", peers)
	}
	if _, err := a2.ApplyAddressRecord(rec1); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("stale record after restart = %v, want ErrConflict", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	sess, err := a2.DialMux(ctx, b2.identity.Node)
	if err != nil {
		t.Fatalf("DialMux after signed address update: %v", err)
	}
	if sess.PeerNode() != b2.identity.Node {
		t.Fatalf("connected peer = %s", sess.PeerNode())
	}
	_ = sess.Close()
}

func TestAddressRecordRejectsTamperExpiryFutureAndStrangers(t *testing.T) {
	a := newTestNode(t, filepath.Join(t.TempDir(), "a"), "A/laptop", "A", nil, nil)
	b := newTestNode(t, filepath.Join(t.TempDir(), "b"), "A/workstation", "A", nil, nil)
	stranger := newTestNode(t, filepath.Join(t.TempDir(), "c"), "C/other", "C", nil, nil)
	pairTestNodes(t, a, b)
	base, err := b.AddressRecord(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ApplyAddressRecord(base); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	mk := func(seq uint64, issued, expires time.Time, addrs []string) AddressRecord {
		rec := AddressRecord{
			Version: addressRecordVersion, Node: b.identity.Node,
			PublicKey: clonePublic(b.identity.PublicKey), Seq: seq,
			IssuedAt: issued, ExpiresAt: expires, Addresses: addrs,
		}
		return signAddressRecord(rec, b.identity.PrivateKey)
	}
	cases := []struct {
		name string
		rec  AddressRecord
		want error
	}{
		{"expired", mk(2, now.Add(-2*time.Hour), now.Add(-time.Hour), []string{"127.0.0.1:2"}), c.ErrInvalid},
		{"future", mk(2, now.Add(2*time.Minute), now.Add(5*time.Minute), []string{"127.0.0.1:2"}), c.ErrInvalid},
		{"too long", mk(2, now, now.Add(25*time.Hour), []string{"127.0.0.1:2"}), c.ErrInvalid},
		{"empty addresses", mk(2, now, now.Add(time.Minute), nil), c.ErrInvalid},
		{"stale sequence", mk(1, now, now.Add(time.Minute), []string{"127.0.0.1:2"}), c.ErrConflict},
		{"zero sequence", mk(0, now, now.Add(time.Minute), []string{"127.0.0.1:2"}), c.ErrInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := a.ApplyAddressRecord(tc.rec); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
	wrongKey := mk(2, now, now.Add(time.Minute), []string{"127.0.0.1:2"})
	wrongKey.PublicKey = clonePublic(stranger.identity.PublicKey)
	if _, err := a.ApplyAddressRecord(wrongKey); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("wrong key error = %v, want ErrDenied", err)
	}
	wrongNode := mk(2, now, now.Add(time.Minute), []string{"127.0.0.1:2"})
	wrongNode.Node = stranger.identity.Node
	if _, err := a.ApplyAddressRecord(wrongNode); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("wrong node error = %v, want ErrDenied", err)
	}
	strangerRecord, err := stranger.AddressRecord(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ApplyAddressRecord(strangerRecord); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("stranger address record error = %v, want ErrDenied", err)
	}
	if len(a.TrustedPeers()) != 1 {
		t.Fatalf("stranger changed trust: %+v", a.TrustedPeers())
	}
}

func TestRevokePeerClosesMuxSessionsAndBlocksStaleRepair(t *testing.T) {
	dirA := filepath.Join(t.TempDir(), "a")
	dirB := filepath.Join(t.TempDir(), "b")
	a := newTestNode(t, dirA, "A/laptop", "A", nil, nil)
	streamDone := make(chan error, 2)
	b := newTestNode(t, dirB, "A/workstation", "A", nil, func(cfg *Config) {
		cfg.MuxHandler = func(sess *Session) {
			ctx := context.Background()
			for {
				st, err := sess.Accept(ctx)
				if err != nil {
					streamDone <- err
					return
				}
				go func(st *Stream) {
					_, err := st.Recv(ctx)
					streamDone <- err
				}(st)
			}
		}
	})
	pairTestNodes(t, a, b)
	staleRecord, err := b.AddressRecord(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	sess := dialMuxTest(t, a, b)
	exp := time.Now().Add(time.Minute).UTC()
	control, err := sess.OpenStream(ctx, muxControlOpen("keep", a.identity.Node, b.identity.Node, "T-revoke", exp))
	if err != nil {
		t.Fatal(err)
	}

	if err := a.RevokePeer(b.identity.Node); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sess.done:
	case <-time.After(time.Second):
		t.Fatal("revocation did not close active mux session")
	}
	if _, err := control.Recv(ctx); err == nil {
		t.Fatal("active stream still readable after revocation")
	}
	select {
	case <-streamDone:
	case <-time.After(time.Second):
		t.Fatal("remote stream was not notified of session close")
	}
	if len(a.TrustedPeers()) != 0 {
		t.Fatalf("revoked peer still trusted: %+v", a.TrustedPeers())
	}
	revoked := a.RevokedPeers()
	if len(revoked) != 1 || revoked[0].Node != b.identity.Node || !bytes.Equal(revoked[0].PublicKey, b.identity.PublicKey) {
		t.Fatalf("revocation tombstones = %+v", revoked)
	}
	if _, err := a.DialMux(ctx, b.identity.Node); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("DialMux revoked peer error = %v, want ErrDenied", err)
	}
	if err := a.RevokePeer(b.identity.Node); err != nil {
		t.Fatalf("idempotent revoke: %v", err)
	}
	if _, err := a.ApplyAddressRecord(staleRecord); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("address record after revoke error = %v, want ErrDenied", err)
	}
	// The revoked device still has the old pin, but the revoking node rejects
	// its new TLS connection before any RPC dispatch.
	p := c.Principal{Subject: b.identity.Subject, Node: b.identity.Node, Audience: "owner"}
	if _, err := b.Offer(ctx, p, c.Offer{To: a.identity.Node, Capability: "mesh.test", Scope: "revoked", ExpiresAt: time.Now().Add(time.Minute)}); err == nil || !errors.Is(err, c.ErrOffline) {
		t.Fatalf("revoked peer Offer error = %v, want ErrOffline", err)
	}

	// Tombstone persists. Old invitation/acceptance cannot resurrect trust.
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a2 := newTestNode(t, dirA, "A/laptop", "A", nil, nil)
	if len(a2.TrustedPeers()) != 0 || len(a2.RevokedPeers()) != 1 {
		t.Fatalf("restarted trust=%+v revoked=%+v", a2.TrustedPeers(), a2.RevokedPeers())
	}
	inv, err := a2.CreateInvitation(5*time.Minute, "owner")
	if err != nil {
		t.Fatal(err)
	}
	acc, err := b.AcceptInvitation(inv, AcceptOptions{InviterAudience: "owner"})
	if err != nil {
		t.Fatalf("peer AcceptInvitation: %v", err)
	}
	if _, err := a2.CompleteInvitation(acc); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("stale acceptance re-paired revoked peer: %v", err)
	}
	if len(a2.TrustedPeers()) != 0 {
		t.Fatalf("revoked peer resurrected: %+v", a2.TrustedPeers())
	}
	// Clearing a tombstone is an explicit local action and does not restore
	// trust by itself; the fresh acceptance still has to be completed.
	if err := a2.ClearRevocation(b.identity.Node); err != nil {
		t.Fatal(err)
	}
	if len(a2.TrustedPeers()) != 0 {
		t.Fatal("clearing revocation restored trust without pairing")
	}
	if _, err := a2.CompleteInvitation(acc); err != nil {
		t.Fatalf("fresh re-pair after ClearRevocation: %v", err)
	}
	if len(a2.TrustedPeers()) != 1 {
		t.Fatalf("trust after explicit re-pair = %+v", a2.TrustedPeers())
	}
}

func loopbackInterface(t *testing.T) *net.Interface {
	t.Helper()
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for i := range ifaces {
		iface := &ifaces[i]
		if iface.Flags&net.FlagLoopback == 0 || iface.Flags&net.FlagUp == 0 {
			continue
		}
		if interfaceIPv4(iface) != nil {
			return iface
		}
	}
	t.Fatal("no IPv4 loopback interface for discovery test")
	return nil
}

func freeUDPPort(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	port := conn.LocalAddr().(*net.UDPAddr).Port
	_ = conn.Close()
	return port
}

func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestLANDiscoveryUpdatesOnlyPairedPeersAndReconnectAfterRestart(t *testing.T) {
	var local LoopbackGroup
	t.Cleanup(func() {
		local.members.Range(func(_, _ any) bool {
			t.Error("leaked loopback membership")
			return false
		})
	})
	group, iface := "", ""
	if runtime.GOOS == "windows" && os.Getenv("RHYAX_TEST_MULTICAST") == "1" {
		iface = loopbackInterface(t).Name
		group = "239.255.42.99:47900"
	} else if runtime.GOOS != "windows" {
		iface = loopbackInterface(t).Name
		group = fmt.Sprintf("239.255.42.99:%d", freeUDPPort(t))
	}
	join := func(n *Node) {
		if group != "" {
			return
		}
		if err := local.Join(n); err != nil {
			t.Fatal(err)
		}
		n.discMu.Lock()
		defer n.discMu.Unlock()
		if !n.disc.conn.LocalAddr().(*net.UDPAddr).IP.IsLoopback() {
			t.Fatal("unexpected non-local UDP listener")
		}
	}
	discovery := func(cfg *Config) {
		cfg.DiscoveryAddr = group
		cfg.DiscoveryInterface = iface
		cfg.DiscoveryInterval = 25 * time.Millisecond
		cfg.AddressTTL = 5 * time.Second
	}
	dirA := filepath.Join(t.TempDir(), "a")
	dirB := filepath.Join(t.TempDir(), "b")
	dirC := filepath.Join(t.TempDir(), "c")
	a := newTestNode(t, dirA, "A/laptop", "A", nil, discovery)
	b := newTestNode(t, dirB, "A/workstation", "A", nil, func(cfg *Config) {
		discovery(cfg)
		cfg.MuxHandler = keepSession
	})
	stranger := newTestNode(t, dirC, "C/other", "C", nil, discovery)
	join(a)
	join(b)
	join(stranger)
	pairTestNodes(t, a, b)
	bAddr := b.Addr()
	waitFor(t, 4*time.Second, "A to learn B address through discovery", func() bool {
		peers := a.TrustedPeers()
		return len(peers) == 1 && peers[0].AddressSeq > 0 && len(peers[0].Addresses) == 1 && peers[0].Addresses[0] == bAddr
	})
	waitFor(t, 4*time.Second, "B to learn A address through discovery", func() bool {
		peers := b.TrustedPeers()
		return len(peers) == 1 && peers[0].AddressSeq > 0 && len(peers[0].Addresses) > 0 && peers[0].Addresses[0] == a.Addr()
	})
	seqBefore := a.TrustedPeers()[0].AddressSeq
	if len(stranger.TrustedPeers()) != 0 {
		t.Fatalf("unpaired stranger learned trust: %+v", stranger.TrustedPeers())
	}
	if len(a.TrustedPeers()) != 1 || a.TrustedPeers()[0].Node != b.identity.Node {
		t.Fatalf("discovery changed trust membership: %+v", a.TrustedPeers())
	}

	// The paired worker restarts on a new port and announces a fresh signed
	// record. A updates its cached address and dials the new authenticated mux.
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	newAddr := freeTCPAddr(t)
	b2 := newTestNode(t, dirB, "A/workstation", "A", nil, func(cfg *Config) {
		discovery(cfg)
		cfg.ListenAddr = newAddr
		cfg.MuxHandler = keepSession
	})
	join(b2)
	waitFor(t, 4*time.Second, "A to follow B restart address", func() bool {
		peers := a.TrustedPeers()
		return len(peers) == 1 && peers[0].AddressSeq > seqBefore && len(peers[0].Addresses) == 1 && peers[0].Addresses[0] == newAddr
	})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	sess, err := a.DialMux(ctx, b2.identity.Node)
	if err != nil {
		t.Fatalf("DialMux after discovery address update: %v", err)
	}
	if sess.PeerNode() != b2.identity.Node {
		t.Fatalf("connected to %s", sess.PeerNode())
	}
	_ = sess.Close()
	// B2's own persisted discovery sequence must keep increasing across restart.
	rec, err := b2.AddressRecord(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Seq <= 2 {
		t.Fatalf("address sequence did not persist across restart: %d", rec.Seq)
	}
}
