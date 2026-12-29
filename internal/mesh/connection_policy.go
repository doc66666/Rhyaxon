package mesh

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Deduplicate attempts to the same endpoint, not all attempts to a
// device. A rendezvous can discover a new port during a stale dial.
type dialKey struct {
	localPort uint16
	node      string
	addr      netip.AddrPort
}
type dialFlight struct {
	peer   TrustedPeer
	done   chan struct{}
	cancel context.CancelFunc
	err    error
}

type transportKind uint8

const (
	directUDP transportKind = iota
	directTCP
	relay
)

type pathChoice struct {
	kind transportKind
	addr netip.AddrPort
}

// One volatile entry per paired peer. A successful outbound QUIC handshake
// can outlive the idle connection. An inbound NAT port is never a dial hint.
type routeMemory struct {
	outboundTCP time.Time // observation only, never an authorization or dial preference
	peer        TrustedPeer
	verified    netip.AddrPort
	until       time.Time
	preferred   transportKind
	retry       time.Time
	delay       time.Duration
}

func (r routeMemory) matches(p TrustedPeer) bool {
	return samePair(r.peer, p) && r.peer.AddressSeq == p.AddressSeq && slices.Equal(r.peer.Addresses, p.Addresses)
}

// A cooldown changes order only. If the last working route fails, all
// other eligible paths are still tried within the same setup budget.
func (w *publicNet) choices(p TrustedPeer, tcp bool, now time.Time) []pathChoice {
	w.mu.Lock()
	defer w.mu.Unlock()
	r := w.routes[p.Node]
	if !r.matches(p) {
		r = routeMemory{}
	}
	signed, ok := quicCandidate(p)
	var out []pathChoice
	live := w.existingLocked(p) != nil
	if live {
		out = append(out, pathChoice{kind: directUDP})
	} else {
		if r.verified.IsValid() && now.Before(r.until) {
			out = append(out, pathChoice{directUDP, r.verified})
		}
		if ok && (len(out) == 0 || signed != out[0].addr) {
			out = append(out, pathChoice{directUDP, signed})
		}
	}
	if tcp {
		out = append(out, pathChoice{kind: directTCP})
	}
	if len(w.lights) > 0 {
		out = append(out, pathChoice{kind: relay})
	}
	if !live && now.Before(r.retry) {
		for i, option := range out {
			if i == 0 || option.kind != r.preferred {
				continue
			}
			if option.kind == relay && !w.hasRelayLocked() {
				break
			}
			copy(out[1:i+1], out[:i])
			out[0] = option
			w.stats.BackoffHits++
			break
		}
	}
	return out
}

func (w *publicNet) rememberFallback(p TrustedPeer, used transportKind, failedDirect bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if used != relay {
		for _, l := range w.lights {
			delete(l.routes, p.Node)
		}
	}

	current, ok := w.node.trust.get(p.Node)
	if !ok || !samePair(current, p) || current.AddressSeq != p.AddressSeq {
		return
	}
	now := time.Now()
	r := w.routes[p.Node]
	if !r.matches(p) {
		r = routeMemory{peer: p.clone()}
	}
	// Incoming relay traffic may continue even when this direction
	// has a working TCP path. Track the last authenticated outbound winner
	// separately; only a new outbound path supersedes that observation.
	if used == directTCP {
		r.outboundTCP = now
		w.routes[p.Node] = r
	} else if !r.outboundTCP.IsZero() {
		r.outboundTCP = time.Time{}
		w.routes[p.Node] = r
	}
	if used == directUDP || !failedDirect || w.existingLocked(p) != nil {
		return
	}
	if r.preferred == used && now.Before(r.retry) {
		return
	}
	r.delay = min(30*time.Second, max(2*time.Second, 2*r.delay))
	r.retry = now.Add(r.delay)
	r.preferred = used
	w.routes[p.Node] = r
}

func (n *Node) openTCP(ctx context.Context, p TrustedPeer, kind byte) (meshStream, error) {
	if kind == streamMux {
		return n.dialPeerMux(ctx, p)
	}
	return n.dialPeer(ctx, p)
}

// Only set up a transport here. No RPC body or mux operation is sent
// until one authenticated path has won. A pin mismatch is terminal.
func (n *Node) openPeerStream(ctx context.Context, p TrustedPeer, kind byte) (meshStream, error) {
	w := n.publicNet()
	tcp := p
	tcp.Addresses = tcpCandidates(p.Addresses)
	if w == nil {
		return n.openTCP(ctx, tcp, kind)
	}
	opts := w.choices(p, len(tcp.Addresses) > 0, time.Now())
	var trial time.Duration
	if kind == streamRPC && len(opts) > 1 && opts[0].kind == directUDP && opts[len(opts)-1].kind == relay {
		trial = w.fasterRelay(p)
	}
	if trial > 0 {
		copy(opts[1:], opts[:len(opts)-1])
		opts[0] = pathChoice{kind: relay}
	}
	var last error
	failedDirect := false
	for i, o := range opts {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if w.ctx.Err() != nil {
			return nil, c.ErrOffline
		}
		var link meshStream
		if o.kind == relay {
			relayCtx := ctx
			if i+1 < len(opts) {
				var cancel context.CancelFunc
				limit := lightHandshake
				if trial > 0 {
					limit = min(limit, 2*trial)
				} // setupBudget divides this across the two paths.
				relayCtx, cancel = setupBudget(ctx, limit, 2)
				defer cancel()
			}
			link, last = w.openRelay(relayCtx, p, kind)
		} else {
			// Divide the remaining direct budget across candidates. Reserve
			// enough time for a working relay even when UDP silently drops.
			left := len(opts) - i
			budget := n.cfg.RPCTimeout
			if opts[len(opts)-1].kind == relay {
				left--
				if w.hasRelay() {
					budget = min(budget, 450*time.Millisecond)
					if deadline, ok := ctx.Deadline(); ok {
						budget = min(budget, time.Until(deadline)/3)
					}
				}
			}
			attempt, cancel := setupBudget(ctx, budget, left)
			if o.kind == directUDP {
				link, last = w.open(attempt, p, o.addr, kind)
			} else {
				if failedDirect {
					w.mu.Lock()
					w.stats.Fallbacks++
					w.mu.Unlock()
				}
				link, last = n.openTCP(attempt, tcp, kind)
			}
			cancel()
		}
		if last == nil {
			if trial > 0 && o.kind == relay {
				w.mu.Lock()
				w.stats.InteractiveRelays++
				w.mu.Unlock()
			}
			w.rememberFallback(p, o.kind, failedDirect)
			return link, nil
		}
		if o.kind == relay && kind == streamRPC {
			w.forgetPreference(p)
		}
		if errors.Is(last, c.ErrDenied) {
			return nil, c.ErrDenied
		}
		if o.kind != relay {
			failedDirect = true
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if last == nil {
		return nil, c.ErrOffline
	}
	if errors.Is(last, c.ErrUnsupported) {
		return nil, last
	}
	return nil, fmt.Errorf("%w: transport setup: %v", c.ErrOffline, last)
}

func setupBudget(ctx context.Context, limit time.Duration, remaining int) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok {
		limit = min(limit, time.Until(deadline))
	}
	return context.WithTimeout(ctx, limit/time.Duration(remaining))
}
