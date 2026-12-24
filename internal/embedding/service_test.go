package embedding

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// Blocking test double exercises backpressure and cancellation without
// requiring a second model implementation in the runtime.
type stalledDevice struct{ entered, closed chan struct{} }

func (*stalledDevice) Info() Description {
	return Description{Space: Space, GPU: "fixture", FreeMiB: 4096}
}
func (d *stalledDevice) Close() { close(d.closed) }
func (d *stalledDevice) Infer(ctx context.Context, texts []string) ([]Vector, error) {
	close(d.entered)
	<-ctx.Done()
	return nil, ctx.Err()
}
func TestPeerBoundAndShutdown(t *testing.T) {
	d := &stalledDevice{make(chan struct{}), make(chan struct{})}
	s := NewServer(d)
	defer s.Close()
	q := Request{Space: Space, Texts: []string{"example"}}
	var wg sync.WaitGroup
	submit := func(peer string) {
		wg.Go(func() {
			if _, err := s.Submit(t.Context(), peer, q); err == nil || errors.Is(err, ErrBusy) {
				t.Errorf("unexpected error %v", err)
			}
		})
	}
	submit("a")
	select {
	case <-d.entered:
	case <-time.After(time.Second):
		t.Fatal("backend did not start")
	}
	for range 3 {
		submit("a")
	}
	submit("b")
	deadline := time.Now().Add(time.Second)
	for s.Info().Queue != 4 {
		if time.Now().After(deadline) {
			t.Fatal("peer b starved")
		}
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := s.Submit(ctx, "a", q); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	s.Close()
	wg.Wait()
	select {
	case <-d.closed:
	default:
		t.Fatal("GPU not released")
	}
	if s.Info().Ready() {
		t.Fatal("provider advertised after close")
	}
}
