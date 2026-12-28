//go:build mesh

package main

import (
	"context"
	"errors"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func (l *meshLink) TransferEpoch(peer string) string { return l.coopPin(peer) }

// Wait for a new authenticated observation of this particular peer. Pairing
// or an unrelated routing event is not evidence that the sender came back.
// The fallback probe also works when both ends are waiting for each other.
func (l *meshLink) WaitForPeer(ctx context.Context, id, epoch string) error {
	p := l.pool
	delay := 300 * time.Millisecond
	for {
		pin := l.Pin(id)
		if pin == "" || epoch == "" || l.coopPin(id) != epoch {
			return c.ErrDenied
		}
		p.mu.Lock()
		r := p.recordFor(id, pin)
		if r.recovered == nil {
			r.recovered = make(chan struct{})
		}
		signal := r.recovered
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.ctx.Done():
			return c.ErrOffline
		case <-signal:
			if l.coopPin(id) != epoch {
				return c.ErrDenied
			}
			return nil
		case <-time.After(delay):
		}
		if l.coopPin(id) != epoch {
			return c.ErrDenied
		}
		probe, done := context.WithTimeout(ctx, 1800*time.Millisecond)
		err := l.control(probe, id, "share.list", bridge.DirectoryFilter{Kind: "heartbeat"}, nil)
		done()
		if l.coopPin(id) != epoch {
			return c.ErrDenied
		}
		if err == nil || !(errors.Is(err, c.ErrOffline) || errors.Is(err, context.DeadlineExceeded)) {
			return err
		}
		delay = min(4*time.Second, delay*2)
	}
}
