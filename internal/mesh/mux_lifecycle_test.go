package mesh

import (
	"context"
	"errors"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestMuxLifecycleDuringHandshake(t *testing.T) {
	for _, action := range []string{"close", "revoke"} {
		t.Run(action, func(t *testing.T) {
			a := newTestNode(t, t.TempDir(), "A/laptop", "A", nil, nil)
			b := newTestNode(t, t.TempDir(), "A/workstation", "A", nil, func(cfg *Config) {
				cfg.MuxHandler = keepSession
			})
			pairTestNodes(t, a, b)
			sess := dialMuxTest(t, a, b)
			peer := sess.peer
			want := c.ErrConflict
			var err error
			if action == "close" {
				err = a.Close()
			} else {
				err = a.RevokePeer(peer.Node)
				want = c.ErrDenied
			}
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-sess.Done():
			case <-time.After(time.Second):
				t.Fatal("registered outbound session survived shutdown or revocation")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			if next, err := a.DialMux(ctx, peer.Node); !errors.Is(err, want) {
				if next != nil {
					_ = next.Close()
				}
				t.Fatalf("new dial after %s = %v, want %v", action, err, want)
			}
			// The peer was pinned before the change. A handshake that just
			// finished cannot register any more, even on the accepting side.
			for _, server := range []bool{false, true} {
				late := newSession(a, nil, peer, server)
				if err := a.trackSession(late); !errors.Is(err, want) {
					t.Fatalf("late registration after %s = %v, want %v", action, err, want)
				}
				_ = late.Close()
			}
		})
	}
}
