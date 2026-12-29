package mesh

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/quic-go/quic-go"
)

// IPv6 is an additional route to an already paired device. A separate
// transport keeps the IPv4 socket (including its NAT mapping) unchanged.
type ipv6Attempt struct {
	gate punchGate
	peer TrustedPeer
}

type ipv6PathService struct {
	coordinating map[string]ipv6Attempt // protected by publicNet.mu
	server       *tls.Config
	socket       *net.UDPConn
	transport    *quic.Transport
	listener     *quic.Listener
	bound        netip.AddrPort
	gates        map[string]punchGate // protected by publicNet.mu
}

func openIPv6(bind string, server *tls.Config) *ipv6PathService {
	ap, err := netip.ParseAddrPort(bind)
	if err != nil {
		return nil
	}
	sock, err := net.ListenUDP("udp6", net.UDPAddrFromAddrPort(ap))
	if err != nil {
		return nil
	}
	t := &quic.Transport{Conn: sock}
	ln, err := t.Listen(server, udpConfig())
	if err != nil {
		_ = t.Close()
		_ = sock.Close()
		return nil
	}
	return &ipv6PathService{server: server, socket: sock, transport: t, listener: ln, bound: sock.LocalAddr().(*net.UDPAddr).AddrPort(), gates: map[string]punchGate{}}
}
func (v *ipv6PathService) close() {
	_ = v.listener.Close()
	_ = v.transport.Close()
	_ = v.socket.Close()
}

var global6 = netip.MustParsePrefix("2000::/3")
var doc6 = netip.MustParsePrefix("2001:db8::/32")
var transition6 = netip.MustParsePrefix("2002::/16")

func publicV6(ip netip.Addr) bool {
	return ip.Zone() == "" && global6.Contains(ip) && !doc6.Contains(ip) && !transition6.Contains(ip)
}

// A wildcard socket normally sends from the OS-selected address. Interface
// enumeration need not return that address first (especially on Windows).
// UDP connect consults the route table without sending a datagram.
func source6(dst netip.AddrPort) netip.Addr {
	c, err := net.DialUDP("udp6", nil, net.UDPAddrFromAddrPort(dst))
	if err != nil {
		return netip.Addr{}
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).AddrPort().Addr()
}

func prioritize6(addrs []netip.AddrPort, preferred netip.Addr) []netip.AddrPort {
	for i, a := range addrs {
		if a.Addr() == preferred {
			copy(addrs[1:i+1], addrs[:i])
			addrs[0] = a
			break
		}
	}
	return addrs[:min(len(addrs), 2)]
}

func (v *ipv6PathService) candidates() []netip.AddrPort {
	if !v.bound.Addr().IsUnspecified() {
		return []netip.AddrPort{v.bound}
	}
	addrs, _ := net.InterfaceAddrs()
	var out []netip.AddrPort
	for _, a := range addrs {
		prefix, err := netip.ParsePrefix(a.String())
		if err != nil || !publicV6(prefix.Addr()) {
			continue
		}
		ap := netip.AddrPortFrom(prefix.Addr(), v.bound.Port())
		if !slices.Contains(out, ap) {
			out = append(out, ap)
		}
	}
	// Lookup only, no datagram. Include the kernel's preferred source
	// when the interface enumeration is restricted or incomplete.
	preferred := source6(netip.MustParseAddrPort("[2001:db8::1]:443"))
	ap := netip.AddrPortFrom(preferred, v.bound.Port())
	if publicV6(preferred) && !slices.Contains(out, ap) {
		out = append(out, ap)
	}
	return prioritize6(out, preferred)
}

// Send over a pair-scoped encrypted exchange only. These observations
// never become trusted addresses or forwarded topology rows.
func (n *Node) IPv6Candidates() []netip.AddrPort {
	w := n.publicNet()
	if w == nil || w.v6 == nil {
		return nil
	}
	return w.v6.candidates()
}

func (v *ipv6PathService) valid(remote, local []netip.AddrPort) bool {
	if len(remote) == 0 || len(remote) > 2 || len(local) == 0 {
		return false
	}
	if len(remote) > 1 && remote[0] == remote[1] {
		return false
	}
	for _, ap := range remote {
		if !ap.IsValid() || ap.Port() < 1024 || slices.Contains(local, ap) {
			return false
		}
		if v.bound.Addr().IsLoopback() {
			if ap.Addr() != v.bound.Addr() {
				return false
			}
		} else if !publicV6(ap.Addr()) {
			return false
		}
	}
	return true
}

// BeginIPv6 runs beside a working relay. If provided, coordinate asks the
// other peer to open its outbound filter at approximately the same time.
func (n *Node) BeginIPv6(id string, remote []netip.AddrPort, coordinate func(context.Context, []netip.AddrPort) error) bool {
	w := n.publicNet()
	if w == nil || w.v6 == nil {
		return false
	}
	target, ok := n.trust.get(id)
	if !ok || !n.pathPeer(target) {
		return false
	}
	local := w.v6.candidates()
	if !w.v6.valid(remote, local) {
		return false
	}
	remote = slices.Clone(remote)
	if w.v6.bound.Addr().IsUnspecified() {
		preferred := source6(remote[0])
		if publicV6(preferred) {
			ap := netip.AddrPortFrom(preferred, w.v6.bound.Port())
			if !slices.Contains(local, ap) {
				local = append(local, ap)
			}
			local = prioritize6(local, preferred)
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed || n.wan != w {
		return false
	}
	w.mu.Lock()
	g := w.v6.gates[id]
	if w.existingLocked(target) != nil {
		w.mu.Unlock()
		return coordinate == nil
	}
	if g.addr == remote[0] && time.Now().Before(g.until) {
		// A simultaneous offer from this authenticated peer can join our
		// pending round. Never acknowledge an expired or replaced round.
		a, active := w.v6.coordinating[id]
		joined := coordinate == nil && active && a.gate == g && samePair(a.peer, target)
		w.mu.Unlock()
		return joined
	}
	if g.addr != remote[0] {
		g = punchGate{addr: remote[0]}
	}
	g.until = time.Now().Add(6 * time.Second)
	w.v6.gates[id] = g
	if coordinate != nil {
		if w.v6.coordinating == nil {
			w.v6.coordinating = make(map[string]ipv6Attempt)
		}
		w.v6.coordinating[id] = ipv6Attempt{g, target}
	}
	w.stats.IPv6Attempts++
	w.mu.Unlock()
	n.wg.Go(func() {
		if coordinate != nil {
			defer func() {
				w.mu.Lock()
				if w.v6.coordinating[id].gate == g {
					delete(w.v6.coordinating, id)
				}
				w.mu.Unlock()
			}()
		}
		ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
		defer cancel()
		eligible := func() bool {
			actual, ok := n.trust.get(id)
			return ctx.Err() == nil && ok && samePair(actual, target)
		}
		if !eligible() {
			return
		}
		token := w.armChecks(target, remote)
		if coordinate != nil {
			call, stop := context.WithTimeout(ctx, 1500*time.Millisecond)
			err := coordinate(call, local)
			stop()
			if err != nil {
				return
			}
		}
		if !eligible() || n.HasDirectPath(id) {
			return
		}
		// Open both filters before the handshake. Do not serialize the two
		// candidates: two hosts may order stable and temporary IPs oppositely.
		if token != nil {
			for _, ap := range remote {
				w.sendCheck(ap, token)
			}
		}
		call, stop := context.WithTimeout(ctx, 2800*time.Millisecond)
		defer stop()
		var group sync.WaitGroup
		for i, ap := range remote {
			group.Go(func() {
				if i > 0 && sleepContext(call, 150*time.Millisecond) != nil {
					return
				}
				if !eligible() || n.HasDirectPath(id) {
					return
				}
				_, err := w.dial(call, target, ap)
				if err == nil || errors.Is(err, c.ErrDenied) {
					stop()
				}
			})
		}
		group.Wait()
		w.mu.Lock()
		if w.existingLocked(target) == nil && w.v6.gates[id] == g {
			if errors.Is(call.Err(), context.DeadlineExceeded) {
				w.stats.IPv6Timeouts++
			}
			w.v6.gates[id] = g.failed(time.Now())
		}
		w.mu.Unlock()
	})
	return true
}
