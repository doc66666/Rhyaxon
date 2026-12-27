package mesh

import (
	"context"
	"net"
	"net/netip"
	"time"

	"github.com/quic-go/quic-go"
)

// The server learns rebinding from authenticated traffic. The dialing end
// owns explicit migrations. Its remote address never changes on Switch.
func (p *udpPath) endpoint() netip.AddrPort {
	if !p.inbound && p.destination.IsValid() {
		return p.destination
	}
	return p.conn.RemoteAddr().(*net.UDPAddr).AddrPort()
}

// Ask the kernel which local address it would select. No packet is sent.
func routeSource(dst netip.AddrPort) netip.Addr {
	c, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(dst))
	if err != nil {
		return netip.Addr{}
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
}

// Reuse at most one spare wildcard socket per migrated connection. A
// quic.Transport may own connection IDs even after a failed probe; closing
// it early would destroy the original connection as well.
func (w *publicNet) watchSource(p *udpPath, source netip.Addr) {
	main := w.transport
	family := "udp4"
	if p.destination.Addr().Is6() {
		if w.v6 == nil {
			return
		}
		main = w.v6.transport
		family = "udp6"
	}
	var spare *quic.Transport
	var selected *quic.Path
	defer func() {
		if spare != nil {
			_ = spare.Close()
			_ = spare.Conn.Close()
		}
	}()
	ctx := p.conn.Context()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	usingSpare := false
	var attempted netip.Addr
	var retry time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.ctx.Done():
			return
		case now := <-tick.C:
			next := routeSource(p.destination)
			if !next.IsValid() || next.IsUnspecified() {
				continue
			}
			if next == source || !source.IsValid() {
				source = next
				attempted = netip.Addr{}
				continue
			}
			if attempted == next && now.Before(retry) {
				continue
			}
			attempted, retry = next, now.Add(10*time.Second)
			w.mu.Lock()
			// Retirement stops new leases. A transfer already using this
			// connection can still migrate without readmitting the path.
			live := w.migratableLocked(p)
			w.mu.Unlock()
			if !live {
				continue
			}
			if spare == nil {
				sock, err := net.ListenUDP(family, nil)
				if err != nil {
					continue
				}
				spare = &quic.Transport{Conn: sock}
			}
			dst := spare
			if usingSpare {
				dst = main
			}
			path, err := p.conn.AddPath(dst)
			if err != nil {
				w.mu.Lock()
				w.stats.MigrationMisses++
				w.mu.Unlock()
				continue
			}
			probe, cancel := context.WithTimeout(ctx, 950*time.Millisecond)
			err = path.Probe(probe)
			cancel()
			current, paired := w.node.trust.get(p.peer.Node)
			stable := err == nil && paired && samePair(current, p.peer) && routeSource(p.destination) == next
			w.mu.Lock()
			switched := stable && w.migratableLocked(p) && path.Switch() == nil
			if switched {
				w.stats.Migrations++
				p.migrations++
				p.seen = time.Now()
			} else {
				w.stats.MigrationMisses++
			}
			w.mu.Unlock()
			if !switched {
				_ = path.Close()
				continue
			}
			if selected != nil {
				_ = selected.Close()
			}
			selected = path
			source = next
			usingSpare = !usingSpare
			attempted = netip.Addr{}
		}
	}
}

func (w *publicNet) migratableLocked(p *udpPath) bool {
	return w.ctx.Err() == nil && w.paths[p.conn] == p && (!p.draining || p.active > 0)
}

// PathChanges counts successful client switches on this exact QUIC connection.
func (s *Session) PathChanges() uint64 {
	link, ok := s.conn.(*udpStream)
	if !ok {
		return 0
	}
	link.owner.mu.Lock()
	defer link.owner.mu.Unlock()
	return link.path.migrations
}
