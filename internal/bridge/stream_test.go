package bridge

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func TestStageStreamRejectsGapsAndRecoversPrefix(t *testing.T) {
	ctx := t.Context()
	b, err := OpenInbox(t.TempDir(), "B")
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte("x"), 2*ChunkSize+3)
	p := c.Principal{Subject: "owner", Node: "A", TaskID: "T", Audience: "team"}
	r := c.Request{From: p.Node, To: b.node, TaskID: p.TaskID, OperationID: "publish", MessageID: "M", AttemptID: "attempt", StepID: "receive", ProtocolVersion: 1, PlanVersion: 1, Provider: "receiver", Capability: "artifact.import", CapabilityVersion: 1, ExpiresAt: time.Now().UTC().Add(time.Minute), Artifact: &c.Artifact{Ref: "ref", Bytes: int64(len(data)), SHA256: hash(data)}}
	s := c.StreamOpen{StreamID: "stream", Kind: c.StreamArtifact, From: p.Node, To: r.To, TaskID: r.TaskID, OperationID: r.OperationID, AttemptID: r.AttemptID, GrantRef: "source", ExpiresAt: r.ExpiresAt, Artifact: r.Artifact, ViewVersion: 1, ChunkSize: ChunkSize}
	allow := func(context.Context) error { return nil }
	fetch := func(_ context.Context, cur c.ArtifactCursor) (c.ArtifactChunk, error) {
		off := int(cur.NextOffset)
		end := min(len(data), off+ChunkSize)
		return c.ArtifactChunk{StreamID: cur.StreamID, Offset: cur.NextOffset, Data: data[off:end], Final: end == len(data)}, nil
	}
	for _, change := range []func(*c.ArtifactChunk){
		func(d *c.ArtifactChunk) { d.Offset++ }, func(d *c.ArtifactChunk) { d.Final = true },
		func(d *c.ArtifactChunk) { d.StreamID = "other" }, func(d *c.ArtifactChunk) { d.Data = d.Data[:1] },
	} {
		_, err = b.StageStream(ctx, p, r, s, allow, func(ctx context.Context, cur c.ArtifactCursor) (c.ArtifactChunk, error) {
			d, _ := fetch(ctx, cur)
			change(&d)
			return d, nil
		})
		if !errors.Is(err, c.ErrInvalid) {
			t.Fatal("accepted invalid chunk", err)
		}
	}
	_, err = b.StageStream(ctx, p, r, s, allow, func(ctx context.Context, cur c.ArtifactCursor) (c.ArtifactChunk, error) {
		if cur.NextOffset == 2*ChunkSize {
			return c.ArtifactChunk{}, c.ErrOffline
		}
		return fetch(ctx, cur)
	})
	if !errors.Is(err, c.ErrOffline) {
		t.Fatal(err)
	}
	if _, err = b.StageApproved(ctx, p, r, bytes.NewReader(data)); !errors.Is(err, c.ErrConflict) {
		t.Fatal("full body bypassed stream")
	}
	changed := s
	changed.StreamID = "substitution"
	if _, err = b.StageStream(ctx, p, r, changed, allow, fetch); !errors.Is(err, c.ErrConflict) {
		t.Fatal("rebound stream", err)
	}
	path, _ := b.path(p, r.Operation())
	f, err := os.OpenFile(path+".stage", os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteAt([]byte("!"), ChunkSize); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	checks := 0
	_, err = b.StageStream(ctx, p, r, s, func(context.Context) error {
		checks++
		if checks > 1 {
			return c.ErrDenied
		}
		return nil
	}, func(ctx context.Context, cur c.ArtifactCursor) (c.ArtifactChunk, error) {
		if cur.NextOffset < ChunkSize {
			t.Fatal("valid prefix discarded")
		}
		return fetch(ctx, cur)
	})
	if !errors.Is(err, c.ErrDenied) || checks != 2 {
		t.Fatalf("revocation at final check: %v", err)
	}
	if v, err := b.Lookup(ctx, p, r.Operation()); err != nil || v.Status != c.Received {
		t.Fatal("published after revoke", err, v)
	}
	r.GrantRef, err = b.StageStream(ctx, p, r, s, allow, func(context.Context, c.ArtifactCursor) (c.ArtifactChunk, error) {
		t.Fatal("re-downloaded complete stage")
		return c.ArtifactChunk{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if v, err := b.Accept(ctx, p, r); err != nil || v.Status != c.Committed {
		t.Fatal(err, v)
	}
}

func TestStreamCancelDuringReadAndDigestMismatch(t *testing.T) {
	ctx := t.Context()
	b, err := OpenInbox(t.TempDir(), "B")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Principal{Node: "A", TaskID: "T", Subject: "u", Audience: "team"}
	a := &c.Artifact{Ref: "file", Bytes: 1, SHA256: hash([]byte("a"))}
	r := c.Request{TaskID: "T", From: "A", To: "B", AttemptID: "try", OperationID: "receive", ExpiresAt: time.Now().Add(time.Minute), Artifact: a}
	s := c.StreamOpen{StreamID: "flow", TaskID: "T", From: "A", To: "B", OperationID: r.OperationID, AttemptID: r.AttemptID, GrantRef: "share", ViewVersion: 1, ExpiresAt: r.ExpiresAt, Kind: c.StreamArtifact, ChunkSize: ChunkSize, Artifact: a}
	check := func(context.Context) error { return nil }
	_, err = b.StageStream(ctx, p, r, s, check, func(context.Context, c.ArtifactCursor) (c.ArtifactChunk, error) {
		return c.ArtifactChunk{StreamID: "flow", Data: []byte("b"), Final: true}, nil
	})
	if !errors.Is(err, c.ErrConflict) {
		t.Fatal("digest mismatch", err)
	}
	_, err = b.StageStream(ctx, p, r, s, check, func(context.Context, c.ArtifactCursor) (c.ArtifactChunk, error) {
		if v, err := b.Cancel(ctx, p, r.Operation()); err != nil || v.Status != c.Cancelled {
			t.Fatal("cancellation", err)
		}
		return c.ArtifactChunk{StreamID: "flow", Data: []byte("a"), Final: true}, nil
	})
	if !errors.Is(err, c.ErrConflict) {
		t.Fatal("cancelled transfer resumed", err)
	}
	path, _ := b.path(p, r.Operation())
	if _, err = os.Stat(path + ".stage"); !os.IsNotExist(err) {
		t.Fatal("residual bytes", err)
	}
}
