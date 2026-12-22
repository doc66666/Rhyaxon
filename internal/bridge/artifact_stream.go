package bridge

import (
	"context"
	"errors"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// ArtifactTransport is optional. Only an explicit negotiation failure before
// accepting a stream allows the original RPC reader to be selected.
type ArtifactTransport interface {
	OpenArtifact(context.Context, c.StreamOpen, int64) (ArtifactReader, error)
}
type ArtifactReader interface {
	Next(context.Context) (c.ArtifactChunk, error)
	Close() error
}

// WatchArtifact also wakes a sender blocked on flow-control credit. No
// network operation runs while holding the host lock.
func (h *Host) WatchArtifact(peer string, o c.StreamOpen, onRevoke func()) (func() bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v := h.live[o.GrantRef]
	if v == nil || v.Kind != "file" || v.Peer != peer || !v.Expires.After(time.Now()) {
		return nil, c.ErrDenied
	}
	if v.fileLife == nil {
		v.fileLife, v.revokeFile = context.WithCancel(context.Background())
	}
	return context.AfterFunc(v.fileLife, onRevoke), nil
}

// ArtifactPart checks live authority against the authenticated consumer on
// each read, including the first chunk following a reconnect. The grant owns
// immutable bytes; the transport copies them before putting them on the wire.
func (h *Host) ArtifactPart(peer string, o c.StreamOpen, offset int64) (c.ArtifactChunk, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v := h.live[o.GrantRef]
	if v == nil || v.Kind != "file" || o.Kind != c.StreamArtifact || v.Peer != peer || o.To != peer || o.From != h.Node ||
		o.TaskID != v.Task || o.OperationID != v.ID || o.AttemptID != v.ID || o.ViewVersion != v.ViewVersion ||
		!v.Expires.Equal(o.ExpiresAt) || !v.Expires.After(time.Now()) || v.Artifact == nil || o.Artifact == nil ||
		*v.Artifact != *o.Artifact || int64(len(v.data)) != v.Artifact.Bytes || o.ChunkSize != ChunkSize {
		return c.ArtifactChunk{}, c.ErrDenied
	}
	if offset < 0 || offset >= int64(len(v.data)) || offset%ChunkSize != 0 {
		return c.ArtifactChunk{}, c.ErrInvalid
	}
	end := min(offset+ChunkSize, int64(len(v.data)))
	return c.ArtifactChunk{StreamID: o.StreamID, Offset: offset, Data: v.data[offset:end], Final: end == int64(len(v.data))}, nil
}

type artifactPull struct {
	tr      ArtifactTransport
	open    c.StreamOpen
	reader  ArtifactReader
	started bool
}

func (p *artifactPull) close() {
	if p.reader != nil {
		_ = p.reader.Close()
		p.reader = nil
	}
}
func (p *artifactPull) next(ctx context.Context, cur c.ArtifactCursor) (c.ArtifactChunk, error) {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return c.ArtifactChunk{}, err
		}
		var err error
		if p.reader == nil {
			p.reader, err = p.tr.OpenArtifact(ctx, p.open, cur.NextOffset)
			if errors.Is(err, c.ErrUnsupported) && p.started {
				return c.ArtifactChunk{}, c.ErrOffline
			}
			if err == nil {
				p.started = true
			}
		}
		if err == nil {
			part, readErr := p.reader.Next(ctx)
			if readErr == nil {
				return part, nil
			}
			err = readErr
			if errors.Is(err, c.ErrUnsupported) {
				return c.ArtifactChunk{}, c.ErrDenied
			}
		}
		p.close()
		if attempt >= 2 || !errors.Is(err, c.ErrOffline) {
			return c.ArtifactChunk{}, err
		}
		select {
		case <-ctx.Done():
			return c.ArtifactChunk{}, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 150 * time.Millisecond):
		}
	}
}
