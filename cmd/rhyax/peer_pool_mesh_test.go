//go:build mesh

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
)

// Stop the consumer just after the inbox has checkpointed a full block.
// The producer exhausts its four credits. The actual TLS session is then
// closed, rather than returning an artificial failure from the transfer.
type pausePull struct {
	*meshLink
	paused  chan struct{}
	proceed chan struct{}
	offsets []int64
	reads   int
}
type pausedReader struct {
	bridge.ArtifactReader
	tap *pausePull
}

func (p *pausePull) OpenArtifact(ctx context.Context, o c.StreamOpen, offset int64) (bridge.ArtifactReader, error) {
	p.offsets = append(p.offsets, offset)
	r, err := p.meshLink.OpenArtifact(ctx, o, offset)
	if err != nil {
		return nil, err
	}
	return &pausedReader{r, p}, nil
}
func (r *pausedReader) Next(ctx context.Context) (c.ArtifactChunk, error) {
	r.tap.reads++
	if r.tap.reads == 2 {
		close(r.tap.paused)
		select {
		case <-ctx.Done():
			return c.ArtifactChunk{}, ctx.Err()
		case <-r.tap.proceed:
		}
	}
	return r.ArtifactReader.Next(ctx)
}

func TestHostMuxResumeAndGuide(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		name := "resume"
		if revoked {
			name = "revoke"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			a, b := planNode(t, "source", offline{}), planNode(t, "reader", offline{})
			pairPlan(t, a, b)
			applied := atomic.Int32{}
			a.host.PlanGraph = func(string) (json.RawMessage, error) { return json.RawMessage(`{"id":"T"}`), nil }
			a.host.ChangePlan = func(_ context.Context, id, peer string, e bridge.PlanEdit, check func() bool) error {
				if !check() || id != "T" || peer != b.host.Node || e.Text != "adjust" {
					return c.ErrDenied
				}
				applied.Add(1)
				return nil
			}
			watch, err := a.host.Share(ctx, b.host.Node, bridge.PlanWatch, "T", true, nil)
			mustPlan(t, err)
			data := bytes.Repeat([]byte("abc"), bridge.ChunkSize*3+37)
			file, err := a.host.Share(ctx, b.host.Node, "file", "", false, data)
			mustPlan(t, err)
			base := b.link.(*meshLink)
			tap := &pausePull{meshLink: base, paused: make(chan struct{}), proceed: make(chan struct{})}
			peer, _ := base.Identity(a.host.Node)
			peer.TaskID = file.ID
			done := make(chan error, 1)
			go func() { _, err := b.host.Receive(ctx, tap, peer, file); done <- err }()
			select {
			case <-tap.paused:
			case err := <-done:
				t.Fatal("did not pause", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			first, err := base.session(ctx, a.host.Node)
			mustPlan(t, err)
			guide, stop := context.WithTimeout(ctx, 2*time.Second)
			defer stop()
			op := c.Operation{To: b.host.Node, OperationID: file.ID}
			if _, err = b.host.Inbox.OpenCommitted(ctx, peer, op); !errors.Is(err, c.ErrConflict) {
				t.Fatal("premature publication", err)
			}
			mustPlan(t, b.host.Call(guide, base, a.host.Node, watch, "sinan.change", bridge.PlanEdit{ID: "edit", Step: "stock", Revision: 1, Text: "adjust", Kind: "guide"}, nil))
			same, err := base.session(ctx, a.host.Node)
			mustPlan(t, err)
			if same != first || applied.Load() != 1 {
				t.Fatal("control used another connection or edit lost")
			}
			if revoked {
				a.host.Revoke(file.ID)
			}
			mustPlan(t, first.Close())
			close(tap.proceed)
			err = <-done
			if !slices.Equal(tap.offsets, []int64{0, bridge.ChunkSize}) {
				t.Fatal("wrong resume offset", tap.offsets, err)
			}
			if revoked {
				if !errors.Is(err, c.ErrDenied) {
					t.Fatal("revocation not enforced", err)
				}
				if _, err = b.host.Inbox.OpenCommitted(ctx, peer, op); !errors.Is(err, c.ErrConflict) {
					t.Fatal("revoked partial published", err)
				}
				return
			}
			mustPlan(t, err)
			f, err := b.host.Inbox.OpenCommitted(ctx, peer, op)
			mustPlan(t, err)
			defer f.Close()
			got, err := io.ReadAll(f)
			mustPlan(t, err)
			if !bytes.Equal(got, data) {
				t.Fatal("wrong delivery")
			}
			again, err := b.host.Receive(ctx, tap, peer, file)
			mustPlan(t, err)
			if again.Operation != op || len(tap.offsets) != 2 {
				t.Fatal("retransmitted on duplicate accept")
			}
		})
	}
}

func TestHostMuxRevokeWhileStalled(t *testing.T) {
	a, b := planNode(t, "source", offline{}), planNode(t, "reader", offline{})
	pairPlan(t, a, b)
	ctx, stop := context.WithTimeout(t.Context(), 6*time.Second)
	defer stop()
	file, err := a.host.Share(ctx, b.host.Node, "file", "", false, make([]byte, bridge.ChunkSize*10))
	mustPlan(t, err)
	o := c.StreamOpen{StreamID: "stalled", Kind: c.StreamArtifact, From: a.host.Node, To: b.host.Node, TaskID: file.Task, AttemptID: file.ID, OperationID: file.ID, GrantRef: file.ID, ViewVersion: file.ViewVersion, ExpiresAt: file.Expires, Artifact: file.Artifact, ChunkSize: bridge.ChunkSize}
	reader, err := b.link.(*meshLink).OpenArtifact(ctx, o, 0)
	mustPlan(t, err)
	defer reader.Close()
	_, err = reader.Next(ctx)
	mustPlan(t, err)
	// No further Recv/credit from the consumer until the reset arrives.
	a.host.Revoke(file.ID)
	select {
	case <-reader.(*meshReader).Done():
	case <-ctx.Done():
		t.Fatal("revoke waited for a credit")
	}
	if _, err = reader.Next(ctx); !errors.Is(err, c.ErrDenied) {
		t.Fatal("expected denied reset", err)
	}
	var remaining []bridge.Share
	mustPlan(t, b.host.Call(ctx, b.link, a.host.Node, bridge.Share{Task: "directory"}, "share.list", nil, &remaining))
	if len(remaining) != 0 {
		t.Fatal(remaining)
	}
}

func TestHostMuxPoolClose(t *testing.T) {
	a, b := planNode(t, "alpha", offline{}), planNode(t, "beta", offline{})
	pairPlan(t, a, b)
	l := a.link.(*meshLink)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	sessions := make(chan *mesh.Session, 12)
	for range cap(sessions) {
		wg.Go(func() {
			s, err := l.session(ctx, b.host.Node)
			if err != nil {
				t.Error(err)
				return
			}
			sessions <- s
			var shares []bridge.Share
			if err := a.host.Call(ctx, l, b.host.Node, bridge.Share{Task: "directory"}, "share.list", nil, &shares); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	close(sessions)
	first := <-sessions
	if first == nil {
		t.Fatal("no session")
	}
	for s := range sessions {
		if s != first {
			t.Fatal("parallel cold dials")
		}
	}
	mustPlan(t, l.Close())
	select {
	case <-first.Done():
	default:
		t.Fatal("outbound session survived shutdown")
	}
	if _, err := l.session(ctx, b.host.Node); !errors.Is(err, c.ErrOffline) {
		t.Fatal("redial after close", err)
	}
}
