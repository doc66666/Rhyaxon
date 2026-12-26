package mesh

import (
	"context"
	"errors"
	"fmt"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	yamux "github.com/libp2p/go-yamux/v5"
)

// Index is the one-based position in the local configuration. Never expose
// addresses, identities, admission secrets or filesystem paths to peers.
type LighthouseStatus struct {
	Index        int    `json:"index"`
	Reserved     bool   `json:"reserved"`
	Observed     bool   `json:"observed"`
	RelayStreams uint64 `json:"relayStreams"`
}

func (w *publicNet) configureLights(files []string) error {
	w.ready = make(chan struct{})
	w.preferred = make(map[string]*lightClient)
	seen := make(map[string]bool)
	for i, path := range files {
		cfg, err := readLight(path)
		if err != nil {
			return fmt.Errorf("lighthouse %d: %w", i+1, err)
		}
		// A second reservation for the same device at one server evicts the
		// first. Validate the entire list before starting any connections.
		if seen[cfg.Address] {
			return fmt.Errorf("%w: duplicate lighthouse endpoint at position %d", c.ErrInvalid, i+1)
		}
		seen[cfg.Address] = true
		l := &lightClient{w: w, config: cfg, routes: make(map[string]pathObservation),
			retry: make(map[string]punchGate), inbound: make(map[string]punchGate), hints: make(map[string]punchGate)}
		w.lights = append(w.lights, l)
	}
	return nil
}

func (w *publicNet) hasRelayLocked() bool {
	for _, l := range w.lights {
		if l.currentLocked() != nil {
			return true
		}
	}
	return false
}
func (w *publicNet) hasRelay() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.hasRelayLocked()
}

// Both ends keep independent control channels. Prefer the last working
// service for this peer, even if an earlier entry has come back online.
func (w *publicNet) nextRelay(p TrustedPeer, tried map[*lightClient]bool) (*lightClient, *yamux.Session, int, <-chan struct{}) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var best *lightClient
	var session *yamux.Session
	count := 0
	for _, l := range w.lights {
		if tried[l] {
			continue
		}
		if s := l.currentLocked(); s != nil {
			count++
			if best == nil || w.preferred[p.Node] == l {
				best, session = l, s
			}
		}
	}
	return best, session, count, w.ready
}

// Retry only stream setup. No task payload has been sent at this point.
// All services share one deadline, including the bounded registration wait.
func (w *publicNet) openRelay(ctx context.Context, p TrustedPeer, kind byte) (meshStream, error) {
	ctx, cancel := context.WithTimeout(ctx, lightHandshake)
	defer cancel()
	wait := time.NewTimer(1200 * time.Millisecond)
	defer wait.Stop()
	tried := make(map[*lightClient]bool)
	for len(tried) < len(w.lights) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if kind == streamProject {
			if p.Audience != "project-read" || p.Subject != w.node.cfg.Subject || !w.node.AllowsProjectEdge(p.Node, p.PublicKey) {
				return nil, c.ErrDenied
			}
		} else if current, ok := w.node.trust.get(p.Node); !ok || !samePair(p, current) {
			return nil, c.ErrDenied
		}
		l, s, n, ready := w.nextRelay(p, tried)
		if l == nil {
			select {
			case <-ready:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-w.ctx.Done():
				return nil, c.ErrOffline
			case <-wait.C:
				return nil, c.ErrOffline
			}
		}
		tried[l] = true
		call, stop := setupBudget(ctx, lightHandshake, n)
		link, err := l.open(call, s, p, kind)
		stop()
		if err == nil {
			return link, nil
		}
		if errors.Is(err, c.ErrDenied) {
			return nil, c.ErrDenied
		}
	}
	return nil, c.ErrOffline
}

func (w *publicNet) lastRelayLocked(id string) pathObservation {
	var latest pathObservation
	for _, l := range w.lights {
		if path := l.routes[id]; l.currentLocked() != nil && path.at.After(latest.at) {
			latest = path
		}
	}
	return latest
}
