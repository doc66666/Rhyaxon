package mesh

import (
	"context"
	"errors"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestCanceledSendPreservesCreditAndSequence(t *testing.T) {
	s := &Session{localNode: "A/source"}
	st := newStream(s, muxControlOpen("control", s.localNode, "A/sink", "task", time.Now().Add(time.Minute)))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Pause just before enqueue. A caller can cancel after acquiring a credit.
	s.mu.Lock()
	done := make(chan error, 1)
	go func() { done <- st.Send(ctx, []byte("obsolete")) }()
	deadline := time.Now().Add(2 * time.Second)
	for len(st.credit) == cap(st.credit) {
		if time.Now().After(deadline) {
			s.mu.Unlock()
			t.Fatal("send did not acquire credit")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	s.mu.Unlock()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel while sending: %v", err)
	}
	for range 64 {
		if err := st.Send(ctx, []byte("obsolete")); !errors.Is(err, context.Canceled) {
			t.Fatalf("pre-canceled send: %v", err)
		}
	}
	if len(st.credit) != cap(st.credit) || len(st.outstanding) != 0 {
		t.Fatal("canceled send leaked credit or advanced the window")
	}
	if err := st.Send(t.Context(), []byte("new")); err != nil {
		t.Fatal(err)
	}
	got, ok := s.popFrame()
	if !ok || got.frame.Seq != 1 || string(got.frame.Payload) != "new" {
		t.Fatalf("unexpected first frame: %+v", got)
	}
}

func TestCanceledResumeCanRetryOnce(t *testing.T) {
	s := &Session{localNode: "A/sink"}
	st := newStream(s, muxArtifactOpen("file", "A/source", s.localNode, "task", "op", []byte("data"), time.Now().Add(time.Minute)))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := st.SendResume(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, ok := s.popFrame(); ok || st.resumeSent {
		t.Fatal("canceled resume was committed")
	}
	if err := st.SendResume(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	if err := st.SendResume(t.Context(), 0); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("duplicate resume: %v", err)
	}
	got, ok := s.popFrame()
	if !ok || got.frame.Type != frameResume {
		t.Fatalf("expected a resume: %+v", got)
	}
	if _, ok := s.popFrame(); ok {
		t.Fatal("extra resume queued")
	}
}
