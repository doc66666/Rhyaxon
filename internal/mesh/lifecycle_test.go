package mesh

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func waitNodeEvent(t *testing.T, ch <-chan NodeEvent, kind NodeEventKind) NodeEvent {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("event channel closed before %s", kind)
			}
			if ev.Kind == kind {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out waiting for event %s", kind)
		}
	}
}

func TestNodeSnapshotEventsAndCloseIdleGuard(t *testing.T) {
	accepted := make(chan *Stream, 8)
	a := newTestNode(t, t.TempDir(), "A/laptop", "A", nil, nil)
	var b *Node
	b = newTestNode(t, t.TempDir(), "A/workstation", "A", nil, func(cfg *Config) {
		cfg.MuxHandler = func(sess *Session) {
			ctx := context.Background()
			for {
				st, err := sess.Accept(ctx)
				if err != nil {
					return
				}
				accepted <- st
				for {
					if _, err := st.Recv(ctx); err != nil {
						break
					}
				}
				_ = st.Close()
			}
		}
	})
	pairTestNodes(t, a, b)
	events, cancelEvents := a.Subscribe(64)
	defer cancelEvents()

	snap := a.Snapshot()
	if snap.Node != a.identity.Node || len(snap.TrustedPeers) != 1 || len(snap.RevokedPeers) != 0 || len(snap.Sessions) != 0 || snap.At.IsZero() {
		t.Fatalf("initial snapshot = %+v", snap)
	}
	if len(a.TrustedPeers()) != 1 || len(b.TrustedPeers()) != 1 {
		t.Fatal("pairing did not pin both identities")
	}

	sess := dialMuxTest(t, a, b)
	opened := waitNodeEvent(t, events, EventSessionOpened)
	if opened.Peer != b.identity.Node || opened.Session == nil || opened.Session.Inbound || !opened.Session.Idle || opened.Session.OpenStreams != 0 {
		t.Fatalf("opened event = %+v session=%+v", opened, opened.Session)
	}
	if snap := a.Snapshot(); len(snap.Sessions) != 1 || !snap.Sessions[0].Idle || snap.Sessions[0].Peer != b.identity.Node {
		t.Fatalf("outbound session snapshot = %+v", snap)
	}
	waitFor(t, 2*time.Second, "inbound server session snapshot", func() bool {
		s := b.Snapshot()
		return len(s.Sessions) == 1 && s.Sessions[0].Inbound && s.Sessions[0].Peer == a.identity.Node && s.Sessions[0].Idle
	})

	// A reservation closes the "just about to start a call" race.
	release, err := sess.Reserve()
	if err != nil {
		t.Fatal(err)
	}
	if state := sess.State(); state.ActiveOps != 1 || state.Idle {
		t.Fatalf("reserved state = %+v", state)
	}
	if closed, err := sess.CloseIfIdle(); err != nil || closed {
		t.Fatalf("CloseIfIdle with reservation = %v, %v", closed, err)
	}

	exp := time.Now().Add(time.Minute).UTC()
	control, err := sess.OpenStream(context.Background(), muxControlOpen("lifecycle-control", a.identity.Node, b.identity.Node, "T-lifecycle", exp))
	if err != nil {
		t.Fatal(err)
	}
	release()
	if closed, err := sess.CloseIfIdle(); err != nil || closed {
		t.Fatalf("CloseIfIdle with active stream = %v, %v", closed, err)
	}
	select {
	case serverStream := <-accepted:
		if err := control.Send(context.Background(), []byte("keep-alive-stream")); err != nil {
			t.Fatal(err)
		}
		// The server handler actively drains Recv; send another payload and
		// confirm the session stays healthy while CloseIfIdle is refused.
		if err := control.Send(context.Background(), []byte("still-active")); err != nil {
			t.Fatal(err)
		}
		_ = serverStream
	case <-time.After(2 * time.Second):
		t.Fatal("server did not accept the control stream")
	}
	waitFor(t, 2*time.Second, "server session busy state", func() bool {
		s := b.Snapshot()
		return len(s.Sessions) == 1 && s.Sessions[0].OpenStreams == 1 && !s.Sessions[0].Idle
	})
	select {
	case <-sess.Done():
		t.Fatal("CloseIfIdle closed a busy session")
	default:
	}

	// Address updates notify subscribers and update the local snapshot without
	// dialing the peer.
	rec, err := b.AddressRecord(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ApplyAddressRecord(rec); err != nil {
		t.Fatal(err)
	}
	addrEvent := waitNodeEvent(t, events, EventPeerAddressUpdated)
	if addrEvent.Peer != b.identity.Node || addrEvent.AddressSeq != rec.Seq || len(addrEvent.Addresses) != len(rec.Addresses) || addrEvent.Addresses[0] != rec.Addresses[0] {
		t.Fatalf("address event = %+v", addrEvent)
	}
	if peers := a.Snapshot().TrustedPeers; len(peers) != 1 || peers[0].AddressSeq != rec.Seq {
		t.Fatalf("snapshot after address update = %+v", peers)
	}

	// Consumer Close sends Reset; the server removes the stream from its
	// session. Now CloseIfIdle succeeds and emits SessionClosed.
	if err := control.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, "server session idle after reset", func() bool {
		s := b.Snapshot()
		return len(s.Sessions) == 1 && s.Sessions[0].OpenStreams == 0 && s.Sessions[0].Idle
	})
	waitFor(t, 2*time.Second, "client session idle after reset", func() bool {
		state := sess.State()
		return state.OpenStreams == 0 && state.ActiveOps == 0 && state.Idle
	})
	closed, err := sess.CloseIfIdle()
	if err != nil || !closed {
		t.Fatalf("CloseIfIdle idle = %v, %v", closed, err)
	}
	closedEvent := waitNodeEvent(t, events, EventSessionClosed)
	if closedEvent.Peer != b.identity.Node || closedEvent.Session == nil || !closedEvent.Session.Closed || closedEvent.Session.Idle {
		t.Fatalf("session closed event = %+v session=%+v", closedEvent, closedEvent.Session)
	}
	if again, err := sess.CloseIfIdle(); err != nil || !again {
		t.Fatalf("second CloseIfIdle = %v, %v", again, err)
	}
	if _, err := sess.Reserve(); !errors.Is(err, errSessionClosed) {
		t.Fatalf("Reserve after close = %v, want session closed", err)
	}

	if err := a.RevokePeer(b.identity.Node); err != nil {
		t.Fatal(err)
	}
	revokedEvent := waitNodeEvent(t, events, EventPeerRevoked)
	if revokedEvent.Peer != b.identity.Node {
		t.Fatalf("revoked event = %+v", revokedEvent)
	}
	if snap := a.Snapshot(); len(snap.TrustedPeers) != 0 || len(snap.RevokedPeers) != 1 || len(snap.Sessions) != 0 {
		t.Fatalf("snapshot after revoke = %+v", snap)
	}
	if err := a.ClearRevocation(b.identity.Node); err != nil {
		t.Fatal(err)
	}
	clearedEvent := waitNodeEvent(t, events, EventPeerRevocationCleared)
	if clearedEvent.Peer != b.identity.Node {
		t.Fatalf("cleared event = %+v", clearedEvent)
	}
	if snap := a.Snapshot(); len(snap.RevokedPeers) != 0 || len(snap.TrustedPeers) != 0 {
		t.Fatalf("snapshot after clear = %+v", snap)
	}
	cancelEvents()
	if _, ok := <-events; ok {
		t.Fatal("unsubscribe did not close event channel")
	}
}

func TestCloseIdleRacesStartingOpenWithoutClosingAcceptedStream(t *testing.T) {
	for i := 0; i < 12; i++ {
		a := newTestNode(t, t.TempDir(), "A/laptop", "A", nil, nil)
		b := newTestNode(t, t.TempDir(), "A/workstation", "A", nil, func(cfg *Config) {
			cfg.MuxHandler = func(sess *Session) {
				ctx := context.Background()
				for {
					st, err := sess.Accept(ctx)
					if err != nil {
						return
					}
					go func(st *Stream) {
						_, _ = st.Recv(ctx)
					}(st)
				}
			}
		})
		pairTestNodes(t, a, b)
		sess := dialMuxTest(t, a, b)
		exp := time.Now().Add(time.Minute).UTC()
		start := make(chan struct{})
		type opened struct {
			st  *Stream
			err error
		}
		result := make(chan opened, 1)
		go func() {
			<-start
			st, err := sess.OpenStream(context.Background(), muxControlOpen("race-open", a.identity.Node, b.identity.Node, "T-race", exp))
			result <- opened{st, err}
		}()
		close(start)
		closed, err := sess.CloseIfIdle()
		if err != nil {
			t.Fatal(err)
		}
		res := <-result
		if closed {
			if res.err == nil || res.st != nil {
				t.Fatalf("CloseIfIdle reported closed but OpenStream succeeded: %+v", res)
			}
			continue
		}
		if res.err != nil {
			t.Fatalf("CloseIfIdle kept session but OpenStream failed: %v", res.err)
		}
		select {
		case <-sess.Done():
			t.Fatal("idle close killed an already accepted stream")
		default:
		}
		if err := res.st.Send(context.Background(), []byte("ok")); err != nil && !errors.Is(err, io.EOF) {
			t.Fatalf("accepted stream failed after idle check: %v", err)
		}
		_ = res.st.Close()
	}
}
