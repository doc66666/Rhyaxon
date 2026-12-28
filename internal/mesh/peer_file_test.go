package mesh

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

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
