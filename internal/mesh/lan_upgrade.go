package mesh

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"time"
)

// Private QUIC candidates are exchanged only on a mutually authenticated
// own-device channel. They are never forwarded as part of the shared map.
func privateInterfaces() []netip.Prefix {
	var out []netip.Prefix
	interfaces, _ := net.Interfaces()
	for _, i := range interfaces {
		if i.Flags&net.FlagUp == 0 || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err == nil && p.Addr().Is4() && p.Addr().IsPrivate() && p.Bits() >= 8 && p.Bits() < 31 {
				out = append(out, p)
			}
		}
	}
	return out
}
func (n *Node) LocalQUICCandidates() []netip.AddrPort {
	w := n.publicNet()
	if w == nil {
		return nil
	}
	bound := w.socket.LocalAddr().(*net.UDPAddr).AddrPort()
	var out []netip.AddrPort
	for _, prefix := range privateInterfaces() {
		if !bound.Addr().IsUnspecified() && prefix.Addr() != bound.Addr().Unmap() {
			continue
		}
		out = append(out, netip.AddrPortFrom(prefix.Addr(), bound.Port()))
		if len(out) == 4 {
			break
		}
	}
	return out
}
func sameLAN(dst netip.AddrPort, local []netip.Prefix) bool {
	ip := dst.Addr()
	if !ip.Is4() || !ip.IsPrivate() || dst.Port() < 1024 {
		return false
	}
	for _, prefix := range local {
		if ip == prefix.Addr() {
			return false
		}
	}
	for _, prefix := range local {
		if !prefix.Contains(ip) || prefix.Masked().Addr() == ip {
			continue
		}
		if !prefix.Contains(ip.Next()) {
			continue
		}
		return true
	}
	return false
}

// Only the peer initiating a periodic control exchange can trigger a local
// attempt. An endpoint hint never updates trust or closes a working relay.
func (n *Node) TryLocalQUIC(ctx context.Context, id string, candidates []netip.AddrPort) bool {
	if len(candidates) == 0 || len(candidates) > 4 {
		return false
	}
	w := n.publicNet()
	peer, ok := n.trust.get(id)
	if w == nil || !ok || peer.Audience != "own-device" || peer.Subject != n.cfg.Subject || n.HasDirectPath(id) {
		return false
	}
	local := privateInterfaces()
	// Prefer the most specific network. Bound total time spent on stale LAN hints.
	candidates = slices.Clone(candidates)
	score := func(dst netip.AddrPort) int {
		n := 0
		for _, p := range local {
			if p.Contains(dst.Addr()) {
				n = max(n, p.Bits())
			}
		}
		return n
	}
	slices.SortStableFunc(candidates, func(a, b netip.AddrPort) int { return score(b) - score(a) })
	lan, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	for _, dst := range candidates {
		if !sameLAN(dst, local) {
			continue
		}
		probe, stop := context.WithTimeout(lan, 600*time.Millisecond)
		_, err := w.dial(probe, peer, dst)
		stop()
		if err == nil {
			return true
		}
		if lan.Err() != nil {
			break
		}
	}
	return false
}
