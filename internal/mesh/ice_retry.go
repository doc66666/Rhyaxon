package mesh

import (
	"crypto/tls"
	"net"
	"net/netip"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// A failed tuple can remain filtered after a network switch even though a
// clean ICE socket reaches the same peer. Try a single ephemeral source on
// the next round. Leave all live sessions and the primary listeners intact.
func (r *iceRound) openAlternate() bool {
	w := r.w
	for i, ap := range r.local {
		if !ap.Addr().Is6() {
			continue
		}
		server := w.v6.server.Clone()
		peer := r.peer
		server.VerifyConnection = func(state tls.ConnectionState) error {
			actual, err := w.node.quicPeer(state)
			if err != nil || !samePair(actual, peer) {
				return c.ErrDenied
			}
			return nil
		}
		v := openIPv6(netip.AddrPortFrom(ap.Addr(), 0).String(), server)
		if v == nil {
			return false
		}
		r.alternate = v
		r.local[i] = v.bound
		w.mu.Lock()
		w.stats.ICE.FreshAttempts++
		w.stats.ICE.FreshRound = r.offer.Round
		w.mu.Unlock()
		w.node.wg.Go(func() { w.readChecks(v.transport, true) })
		w.node.wg.Go(func() {
			defer v.close()
			// Accept in parallel with our outgoing handshake, then stop admitting
			// connections at the end of the round. A successful path owns its socket.
			for {
				conn, err := v.listener.Accept(r.ctx)
				if err != nil {
					break
				}
				_, _ = w.register(conn, nil)
			}
			_ = v.listener.Close()
			<-r.ctx.Done()
			w.mu.Lock()
			var done []<-chan struct{}
			for conn, path := range w.paths {
				if samePair(peer, path.peer) && conn.LocalAddr().(*net.UDPAddr).AddrPort() == v.bound {
					done = append(done, conn.Context().Done())
				}
			}
			w.mu.Unlock()
			for _, ch := range done {
				select {
				case <-w.ctx.Done():
					return
				case <-ch:
				}
			}
		})
		return true
	}
	return false
}
