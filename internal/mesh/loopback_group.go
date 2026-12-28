package mesh

import (
	"net"
	"sync"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// LoopbackGroup is an in-process discovery group for same-host simulations.
// Only packet fan-out is substituted. Each member has its own real UDP socket,
// and the ordinary signed beacon, peer validation and address update paths run.
// No multicast group or wildcard socket is opened. The zero value is ready.
type LoopbackGroup struct {
	members sync.Map // *net.UDPConn -> *net.UDPAddr
}

func (g *LoopbackGroup) Join(n *Node) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed || n.listener == nil || n.cfg.DiscoveryAddr != "" {
		return c.ErrConflict
	}
	n.discMu.Lock()
	active := n.disc != nil
	n.discMu.Unlock()
	if active {
		return c.ErrConflict
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	g.members.Store(conn, conn.LocalAddr().(*net.UDPAddr))
	n.runDiscovery(&discoveryRuntime{conn: conn, send: conn, local: g})
	return nil
}

func (g *LoopbackGroup) broadcast(from *net.UDPConn, packet []byte) {
	g.members.Range(func(key, addr any) bool {
		if key != from {
			_, _ = from.WriteToUDP(packet, addr.(*net.UDPAddr))
		}
		return true
	})
}
