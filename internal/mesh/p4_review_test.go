package mesh

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Regression from P4 review of PR #19: cancelling a pending OpenStream must
// skip only that dead queued stream in Session.Accept. It must not abort the
// MuxHandler, close the session, or disturb already accepted/control streams.
func TestMuxCancelledPendingOpenDoesNotCloseOtherStreams(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	server := make(chan *Session, 1)
	existing := make(chan *Stream, 1)
	ready := make(chan struct{})
	result := make(chan error, 1)
	w := newTestNode(t, t.TempDir(), "A/worker", "A", nil, func(cfg *Config) {
		cfg.MuxHandler = func(s *Session) {
			first, err := s.Accept(ctx)
			if err != nil {
				result <- err
				return
			}
			existing <- first
			server <- s
			select {
			case <-ready:
			case <-ctx.Done():
				return
			}
			_, err = s.Accept(ctx)
			result <- err
			if err != nil {
				return
			}
			<-ctx.Done()
		}
	})
	c := newTestNode(t, t.TempDir(), "A/laptop", "A", nil, nil)
	pairTestNodes(t, c, w)
	cl := dialMuxTest(t, c, w)
	exp := time.Now().Add(time.Minute).UTC()
	first, err := cl.OpenStream(ctx, muxControlOpen("keep", "A/laptop", "A/worker", "A1", exp))
	if err != nil {
		t.Fatal(err)
	}
	s := <-server
	pending, cancel := context.WithCancel(ctx)
	defer cancel()
	opened := make(chan error, 1)
	go func() {
		_, e := cl.OpenStream(pending, muxArtifactOpen("cancel-me", "A/worker", "A/laptop", "A2", "op2", []byte("test"), exp))
		opened <- e
	}()
	for s.stream("cancel-me") == nil || len(s.incoming) == 0 {
		if ctx.Err() != nil {
			t.Fatal("open missing")
		}
		time.Sleep(time.Millisecond)
	}
	st := s.stream("cancel-me")
	cancel()
	if err := <-opened; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case <-st.done:
	case <-ctx.Done():
		t.Fatal("reset missing")
	}
	close(ready)
	// The third stream is accepted only after the handler's Accept skips the
	// dead pending stream; OpenStream waits for that acknowledgement.
	_, next := cl.OpenStream(ctx, muxControlOpen("third", "A/laptop", "A/worker", "A3", exp))
	var accept error
	select {
	case accept = <-result:
	case <-ctx.Done():
		t.Fatal("accept timeout")
	}

	if accept != nil || next != nil {
		t.Fatalf("Accept returned %v; new control stream returned %v", accept, next)
	}
	if e := first.Send(ctx, []byte("still-live")); e != nil {
		t.Fatal(e)
	}
	f, e := (<-existing).Recv(ctx)
	if e != nil || string(f.Payload) != "still-live" {
		t.Fatal("original control stream lost", e)
	}
}
