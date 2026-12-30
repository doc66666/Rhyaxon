package mesh

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Completing an invitation independently schedules a direct QUIC attempt.
// Reopen the same trusted identities on the same UDP addresses so this test
// observes only connections created by the relay operation and its two legs.
func reopenRelayFixture(t *testing.T, nodes ...*Node) []*Node {
	t.Helper()
	cfg := make([]Config, len(nodes))
	for i, n := range nodes {
		cfg[i] = n.cfg
		cfg[i].UDPAddr = n.publicNet().candidate.String()
	}
	for _, n := range nodes {
		if err := n.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range cfg {
		n, err := NewNode(c)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = n.Close() })
		if err := n.Start(); err != nil {
			t.Fatal(err)
		}
		nodes[i] = n
	}
	return nodes
}

// Control: demonstrate that a pairing alone, without any peer relay call,
// can build the direct edge which the isolated relay tests forbid.
func TestPairingBuildsIndependentDirectEdge(t *testing.T) {
	tune := func(cfg *Config) { cfg.UDPAddr = "127.0.0.1:0"; cfg.MuxHandler = soakMuxHandler }
	a := newTestNode(t, t.TempDir(), "A/reader", "A", nil, tune)
	b := newTestNode(t, t.TempDir(), "A/owner", "A", nil, tune)
	inv, err := a.CreateInvitation(time.Minute, "own-device")
	if err != nil {
		t.Fatal(err)
	}
	acc, err := b.AcceptInvitation(inv, AcceptOptions{InviterAudience: "own-device"})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if _, err = a.CompleteInvitation(acc); err != nil {
		t.Fatal(err)
	}
	lightAwait(t, func() bool { return a.HasDirectPath(b.cfg.Node) })
	t.Logf("paired direct, no relay requested, elapsed %s", time.Since(started))
}

func TestPeerCallExistingLegsOnly(t *testing.T) {
	newPeer := func(id string) *Node {
		return newTestNode(t, t.TempDir(), id, "A", echoMuxExecutor{}, func(cfg *Config) {
			cfg.UDPAddr = "127.0.0.1:0"
			cfg.FileRelayAvailable = func() bool { return true }
			cfg.MuxHandler = func(s *Session) { s.ServeHost(t.Context(), nil) }
		})
	}
	a, h, b := newPeer("A/one"), newPeer("A/helper"), newPeer("A/two")
	pair := func(x, y *Node) {
		inv, err := x.CreateInvitation(time.Minute, "own-device")
		if err != nil {
			t.Fatal(err)
		}
		acc, err := y.AcceptInvitation(inv, AcceptOptions{InviterAudience: "own-device"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = x.CompleteInvitation(acc); err != nil {
			t.Fatal(err)
		}
	}
	pair(a, h)
	pair(h, b)
	pair(a, b)
	reopened := reopenRelayFixture(t, a, h, b)
	a, h, b = reopened[0], reopened[1], reopened[2]
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, v := range [][2]*Node{{a, h}, {h, b}} {
		to, _ := v[0].trust.get(v[1].cfg.Node)
		if !v[0].probe(ctx, to) {
			t.Fatal("direct leg")
		}
	}
	s, err := a.DialPeerCall(ctx, b.cfg.Node, h.cfg.Node)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := c.Principal{Node: a.cfg.Node, Subject: "A", Audience: "owner", TaskID: "T"}
	r := peersRequest(p, time.Now().Add(time.Minute))
	r.To = b.cfg.Node
	r.Arguments = []byte(`{"value":42}`)
	got, err := s.Send(ctx, p, r)
	if err != nil || got.Result == nil || string(got.Result.Data) != string(r.Arguments) || a.HasDirectPath(b.cfg.Node) || s.DeliveryPath() != "peer" {
		t.Fatal("peer RPC", err)
	}
	o := muxArtifactOpen("pull", b.cfg.Node, a.cfg.Node, "task", "in", []byte("abc"), time.Now().Add(time.Minute))
	if _, err := s.OpenStream(ctx, o); !errors.Is(err, c.ErrDenied) {
		t.Fatal("file on RPC circuit", err)
	}
	if err = h.RevokePeer(a.cfg.Node); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-ctx.Done():
		t.Fatal("survived revoke")
	}
}

func TestPeerFileExistingLegsOnly(t *testing.T) {
	var available atomic.Bool
	makeNode := func(id string) *Node {
		return newTestNode(t, t.TempDir(), id, "A", nil, func(cfg *Config) {
			cfg.UDPAddr = "127.0.0.1:0"
			cfg.MuxHandler = soakMuxHandler
			cfg.FileRelayAvailable = available.Load
		})
	}
	reader, helper, owner := makeNode("A/reader"), makeNode("A/helper"), makeNode("A/owner")
	own := func(a, b *Node) {
		inv, err := a.CreateInvitation(time.Minute, "own-device")
		if err != nil {
			t.Fatal(err)
		}
		answer, err := b.AcceptInvitation(inv, AcceptOptions{InviterAudience: "own-device"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = a.CompleteInvitation(answer); err != nil {
			t.Fatal(err)
		}
	}
	own(reader, owner)
	own(reader, helper)
	own(helper, owner)
	reopened := reopenRelayFixture(t, reader, helper, owner)
	reader, helper, owner = reopened[0], reopened[1], reopened[2]
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	establish := func(a, b *Node) {
		target, ok := a.trust.get(b.cfg.Node)
		if !ok || !a.probe(ctx, target) {
			t.Fatal("missing direct path")
		}
	}
	dial := func() (*Session, error) { return reader.DialPeerFile(ctx, owner.cfg.Node, helper.cfg.Node) }
	establish(reader, helper)
	available.Store(true)
	if s, err := dial(); err == nil || s != nil || helper.HasDirectPath(owner.cfg.Node) {
		t.Fatal("created new connection to complete a circuit")
	}
	establish(helper, owner)
	available.Store(false)
	if s, err := dial(); err == nil || s != nil {
		t.Fatal("busy node accepted a circuit")
	}
	available.Store(true)
	var held []*Session
	for range maxForwardedFiles {
		s, err := dial()
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if s.DeliveryPath() != "peer" || s.PeerNode() != owner.cfg.Node || s.Relayed() {
			t.Fatal("wrong session identity or attribution")
		}
		held = append(held, s)
	}
	if s, err := dial(); err == nil || s != nil {
		t.Fatal("exceeded limit")
	}
	if w := helper.WANStatus(); w.PeerActive != maxForwardedFiles || w.PeerPeak != maxForwardedFiles || w.PeerBusy != 2 || w.PeerCircuits != maxForwardedFiles {
		t.Fatalf("unexpected peak=%d busy=%d count=%d", w.PeerPeak, w.PeerBusy, w.PeerCircuits)
	}
	s := held[0]
	expiry := time.Now().Add(time.Minute)
	for _, o := range []c.StreamOpen{
		muxControlOpen("control", reader.cfg.Node, owner.cfg.Node, "task", expiry),
		muxArtifactOpen("push", reader.cfg.Node, owner.cfg.Node, "task", "out", []byte("abc"), expiry),
	} {
		if _, err := s.OpenStream(ctx, o); !errors.Is(err, c.ErrDenied) {
			t.Fatalf("accepted wrong stream %v", err)
		}
	}
	o := muxArtifactOpen("pull", owner.cfg.Node, reader.cfg.Node, "task", "in", []byte("abc"), expiry)
	st, err := s.OpenStream(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SendResume(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := helper.RevokePeer(reader.cfg.Node); err != nil {
		t.Fatal(err)
	}
	for _, sess := range held {
		select {
		case <-sess.Done():
		case <-ctx.Done():
			t.Fatal("circuit survived revocation")
		}
	}
	if reader.HasDirectPath(owner.cfg.Node) {
		t.Fatal("side effect on sparse graph")
	}
	lightAwait(t, func() bool { return helper.WANStatus().PeerActive == 0 && helper.WANStatus().PeerBytes > 0 })
}

func TestPeerFileBlocksOtherAudience(t *testing.T) {
	n := newTestNode(t, t.TempDir(), "A/node", "A", nil, policyPrivate)
	external := newTestNode(t, t.TempDir(), "B/other", "B", nil, policyPrivate)
	target := newTestNode(t, t.TempDir(), "A/other", "A", nil, policyPrivate)
	pairTestNodes(t, n, external)
	pairTestNodes(t, n, target)
	if _, err := n.DialPeerFile(t.Context(), target.cfg.Node, external.cfg.Node); !errors.Is(err, c.ErrDenied) {
		t.Fatalf("wrong audience: %v", err)
	}
	if n.sibling(TrustedPeer{Audience: "own-device", Node: "B/other", Subject: "B"}) {
		t.Fatal("accepted another owner")
	}
}
