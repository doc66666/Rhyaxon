//go:build mesh

package main

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
)

// One in-flight dial per paired target. Waiters keep their own deadlines.
// This host owns outbound sessions even on versions where Node.Close only
// releases inbound connections.
type peerPool struct {
	ctx   context.Context
	stop  context.CancelFunc
	mu    sync.Mutex
	peers map[string]*peerConn
	wg    sync.WaitGroup
}
type peerConn struct {
	ready   chan struct{}
	session *mesh.Session
	err     error
}

func newPeerPool() *peerPool {
	ctx, cancel := context.WithCancel(context.Background())
	return &peerPool{ctx: ctx, stop: cancel, peers: map[string]*peerConn{}}
}
func (p *peerPool) close() {
	p.mu.Lock()
	p.stop()
	p.mu.Unlock()
	p.wg.Wait()
}
func (l *meshLink) session(ctx context.Context, peer string) (*mesh.Session, error) {
	p := l.pool
	p.mu.Lock()
	if p.ctx.Err() != nil {
		p.mu.Unlock()
		return nil, c.ErrOffline
	}
	v := p.peers[peer]
	if v != nil && v.session != nil {
		select {
		case <-v.session.Done():
			v = nil
		default:
		}
	}
	if v == nil {
		v = &peerConn{ready: make(chan struct{})}
		p.peers[peer] = v
		p.wg.Go(func() {
			dial, stop := context.WithTimeout(p.ctx, 5*time.Second)
			session, err := l.Node.DialMux(dial, peer)
			stop()
			p.mu.Lock()
			v.session, v.err = session, err
			if err != nil {
				delete(p.peers, peer)
			}
			close(v.ready)
			p.mu.Unlock()
			if session == nil {
				return
			}
			select {
			case <-session.Done():
			case <-p.ctx.Done():
			}
			_ = session.Close()
			p.mu.Lock()
			if p.peers[peer] == v {
				delete(p.peers, peer)
			}
			p.mu.Unlock()
		})
	}
	p.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.ctx.Done():
		return nil, c.ErrOffline
	case <-v.ready:
		if p.ctx.Err() != nil {
			return nil, c.ErrOffline
		}
		return v.session, v.err
	}
}

func (l *meshLink) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	sess, err := l.session(ctx, r.To)
	if errors.Is(err, c.ErrUnsupported) {
		return l.Node.Send(ctx, p, r)
	}
	if err != nil {
		return c.Receipt{}, err
	}
	receipt, err := sess.Send(ctx, p, r)
	if errors.Is(err, mesh.ErrNoMuxHandler) {
		return l.Node.Send(ctx, p, r)
	}
	return receipt, err
}
func (l *meshLink) Query(ctx context.Context, p c.Principal, op c.Operation) (c.Receipt, error) {
	sess, err := l.session(ctx, op.To)
	if errors.Is(err, c.ErrUnsupported) {
		return l.Node.Query(ctx, p, op)
	}
	if err != nil {
		return c.Receipt{}, err
	}
	receipt, err := sess.Query(ctx, p, op)
	if errors.Is(err, mesh.ErrNoMuxHandler) {
		return l.Node.Query(ctx, p, op)
	}
	return receipt, err
}

func serveArtifact(ctx context.Context, h *bridge.Host, peer string, st *mesh.Stream) {
	o := st.OpenInfo()
	ctx, cancel := context.WithDeadline(ctx, o.ExpiresAt)
	defer cancel()
	// Wake a stalled sender on revoke, without holding the host lock or
	// waiting for another credit. Only one reset may own this stream.
	var resetOnce sync.Once
	reset := func(code string) { resetOnce.Do(func() { st.Reset(code) }) }
	if _, err := h.ArtifactPart(peer, o, 0); err != nil {
		reset("denied")
		return
	}
	unwatch, err := h.WatchArtifact(peer, o, func() { reset("denied") })
	if err != nil {
		reset("denied")
		return
	}
	defer unwatch()
	start, stop := context.WithTimeout(ctx, 5*time.Second)
	offset, err := st.ReceiveResume(start)
	stop()
	if err != nil {
		reset("resume")
		return
	}
	for {
		part, err := h.ArtifactPart(peer, o, offset)
		if err != nil {
			reset("denied")
			return
		}
		if err = st.SendArtifactChunk(ctx, part); err != nil {
			reset("transfer")
			return
		}
		if part.Final {
			return
		}
		offset += int64(len(part.Data))
	}
}

type meshReader struct {
	*mesh.Stream
	session *mesh.Session
	id      string
}

func (l *meshLink) OpenArtifact(ctx context.Context, o c.StreamOpen, offset int64) (bridge.ArtifactReader, error) {
	if o.To != l.station.host.Node || o.Kind != c.StreamArtifact {
		return nil, c.ErrDenied
	}
	open, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	sess, err := l.session(open, o.From)
	if err != nil {
		return nil, err
	}
	// The durable cursor is bound to the logical operation. Each attempt has
	// a unique wire ID so a delayed reset cannot terminate its replacement.
	id := o.StreamID
	o.StreamID = rand.Text()
	st, err := sess.OpenStream(open, o)
	if errors.Is(err, c.ErrDisabled) {
		return nil, c.ErrUnsupported
	}
	if err != nil {
		return nil, artifactError(ctx, err)
	}
	if err = st.SendResume(open, offset); err != nil {
		st.Reset("resume")
		return nil, artifactError(ctx, err)
	}
	return &meshReader{st, sess, id}, nil
}

func (r *meshReader) Next(ctx context.Context) (c.ArtifactChunk, error) {
	read, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	f, err := r.Recv(read)
	if err != nil {
		select {
		case <-r.session.Done():
			if ctx.Err() == nil {
				return c.ArtifactChunk{}, c.ErrOffline
			}
		default:
		}
		return c.ArtifactChunk{}, artifactError(ctx, err)
	}
	return c.ArtifactChunk{StreamID: r.id, Offset: int64(f.Offset), Data: f.Payload, Final: f.Final}, nil
}
func artifactError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var reset *mesh.ResetError
	if errors.As(err, &reset) {
		if reset.Code == "denied" || reset.Code == "revoked" {
			return c.ErrDenied
		}
		return c.ErrInvalid
	}
	if errors.Is(err, io.EOF) || errors.Is(err, context.DeadlineExceeded) {
		return c.ErrOffline
	}
	return err
}
