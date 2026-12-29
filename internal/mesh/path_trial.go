package mesh

import (
	"context"
	"net/netip"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Compare authenticated ping pairs only. Application work can trigger a
// measurement, but a slow model, disk or busy RPC cannot win an election.
type pathTrial struct {
	path                  *udpPath
	direct, relay         time.Duration
	pairs                 int
	busy, via             bool
	last, next            time.Time
	trend                 time.Duration // direct minus relay, positive favours relay
	wins, quiet, requests int
}

func (t *pathTrial) compare(direct, relayed time.Duration, now time.Time) {
	t.direct, t.relay = direct, relayed
	t.pairs++
	gap := direct - relayed
	if t.last.IsZero() || now.Sub(t.last) > 30*time.Second {
		t.trend = gap
		t.wins = 0
	} else {
		// Forget a stale advantage quickly when the sign changes.
		if (gap > 0) != (t.trend > 0) {
			t.trend = gap
		} else {
			t.trend = (2*gap + t.trend) / 3
		}
	}
	t.last = now
	// A paid relay must beat QUIC by a material margin. Near ties return
	// to direct transport. Both the latest pair and trend must agree.
	margin := max(6*time.Millisecond, direct/6)
	better := min(gap, t.trend) > margin
	if t.via {
		better = max(gap, t.trend) < margin/2
	}
	if better {
		t.wins++
		t.quiet = 0
		if t.wins >= 2 {
			t.via = !t.via
			t.wins = 0
		}
	} else {
		t.wins = 0
		t.quiet = min(4, t.quiet+1)
	}
}

func (w *publicNet) fasterRelay(p TrustedPeer) time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	t := w.trials[p.Node]
	if t != nil && t.via && time.Since(t.last) < 30*time.Second && t.path == w.existingLocked(p) && w.hasRelayLocked() {
		// This deadline covers a speculative handshake only. No application
		// frame has been sent. The caller still owns the original time budget.
		return max(25*time.Millisecond, min(t.direct, t.relay+t.relay/2))
	}
	return 0
}
func (w *publicNet) forgetPreference(p TrustedPeer) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if t := w.trials[p.Node]; t != nil && samePair(t.path.peer, p) {
		if t.via {
			w.stats.PathRollbacks++
		}
		delete(w.trials, p.Node)
	}
}
func (n *Node) observePath(p TrustedPeer, conn meshStream, elapsed time.Duration) {
	w := n.publicNet()
	if w == nil || len(w.lights) == 0 {
		return
	}
	direct, isUDP := conn.(*udpStream)
	_, via := conn.(*relayed)
	if !isUDP && !via {
		return
	}
	now := time.Now()
	w.mu.Lock()
	path := w.existingLocked(p)
	if path == nil || isUDP && direct.path != path || !w.hasRelayLocked() {
		w.mu.Unlock()
		return
	}
	if w.trials == nil {
		w.trials = map[string]*pathTrial{}
	}
	t := w.trials[p.Node]
	if t == nil || t.path != path {
		t = &pathTrial{path: path}
		w.trials[p.Node] = t
	}
	t.requests++
	if t.via && now.Sub(t.last) > 30*time.Second {
		t.via = false
		t.wins = 0
	}
	// Quiet fast links incur no probes. Slow direct paths and a relay in
	// service keep a sparse challenger alive. Limit work across all peers.
	interval := min(16, 4<<t.quiet)
	if t.via {
		interval = min(interval, 4)
	}
	base := t.direct
	if via {
		base = t.relay
	}
	if t.wins > 0 || elapsed > max(60*time.Millisecond, base+base/3) {
		interval = min(2, interval)
	}
	if t.busy || w.measuring >= 2 || now.Before(t.next) || t.requests < interval || (!via && elapsed < 22*time.Millisecond && t.wins == 0) {
		w.mu.Unlock()
		return
	}
	t.busy = true
	t.requests = 0
	w.measuring++
	w.stats.PathTrials++
	w.mu.Unlock()
	measure := func() {
		ctx, stop := context.WithTimeout(w.ctx, min(n.cfg.RPCTimeout, max(time.Second, 4*elapsed)))
		defer stop()
		ch := make(chan time.Duration, 1)
		go func() { ch <- w.pathPing(ctx, p, false) }()
		r := w.pathPing(ctx, p, true)
		d := <-ch
		w.mu.Lock()
		defer w.mu.Unlock()
		w.measuring--
		t.busy = false
		if w.trials[p.Node] != t || w.existingLocked(p) != path {
			return
		}
		end := time.Now()
		if r == 0 || d == 0 {
			if r == 0 {
				t.via = false
			}
			t.wins = 0
			t.quiet = min(4, t.quiet+1)
			t.next = end.Add(time.Second << t.quiet)
			return
		}
		old := t.via
		t.compare(d, r, end)
		if old != t.via {
			if t.via {
				w.stats.PathPromotions++
			} else {
				w.stats.PathRollbacks++
			}
		}
		t.next = end.Add(max(80*time.Millisecond, min(d, r)*2))
	}
	n.mu.Lock()
	if !n.closed && n.wan == w {
		n.wg.Go(measure)
	}
	n.mu.Unlock()
}

func (w *publicNet) pathPing(ctx context.Context, p TrustedPeer, via bool) time.Duration {
	id, err := newRPCID()
	if err != nil {
		return 0
	}
	start := time.Now()
	var conn meshStream
	if via {
		conn, err = w.openRelay(ctx, p, streamRPC)
	} else {
		conn, err = w.open(ctx, p, netip.AddrPort{}, streamRPC)
	}
	if err != nil {
		return 0
	}
	defer conn.Close()
	end, _ := ctx.Deadline()
	_ = conn.SetDeadline(end)
	if writeFrame(conn, wireFrame{Version: uint32(c.Version), RPCID: id, Kind: kindPing}) != nil {
		return 0
	}
	reply, err := readReply(conn)
	if err != nil || !reply.OK || reply.Version != uint32(c.Version) || reply.RPCID != id {
		return 0
	}
	return time.Since(start)
}

// RouteSample reports only observations tied to the current authenticated
// transport. It is local diagnostics, never a topology advertisement.
type RouteSample struct {
	DirectMS    int64 `json:"directMs"`
	RelayMS     int64 `json:"relayMs"`
	PreferRelay bool  `json:"preferRelay"`
	At          int64 `json:"at"`
}

func (n *Node) RouteSample(p TrustedPeer) *RouteSample {
	w := n.publicNet()
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	t := w.trials[p.Node]
	if t == nil || t.path != w.existingLocked(p) || t.last.IsZero() || time.Since(t.last) >= 30*time.Second || !w.hasRelayLocked() {
		return nil
	}
	return &RouteSample{max(1, t.direct.Round(time.Millisecond).Milliseconds()), max(1, t.relay.Round(time.Millisecond).Milliseconds()), t.via, t.last.UnixMilli()}
}
