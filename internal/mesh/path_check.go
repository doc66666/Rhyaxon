package mesh

import (
	"context"
	"crypto/tls"
	"net"
	"net/netip"
	"time"

	"github.com/quic-go/quic-go"
)

// Disposable hints for a single relay TLS session. Each direction and
// family gets a different opaque value. An old client simply ignores it.
// A check is never a credential, an echo request or a substitute for QUIC.
type checkToken [32]byte
type pathCheck struct {
	peer          TrustedPeer
	expires       time.Time
	send, receive [2]checkToken
	allowed       [2][]netip.AddrPort
	until         [2]time.Time
	finished      bool
}

func (w *publicNet) rememberChecks(state tls.ConnectionState, p TrustedPeer, initiator bool) {
	key, err := state.ExportKeyingMaterial("EXPORTER-Rhyaxon-path-check-v1", nil, 128)
	if err != nil {
		return
	}
	c := &pathCheck{peer: p, expires: time.Now().Add(2 * time.Minute)}
	for i := range 2 {
		copy(c.send[i][:], key[i*64:i*64+32])
		copy(c.receive[i][:], key[i*64+32:i*64+64])
		// quic-go routes packets with both high bits clear to ReadNonQUICPacket.
		c.send[i][0] &= 0x3f
		c.receive[i][0] &= 0x3f
		if !initiator {
			c.send[i], c.receive[i] = c.receive[i], c.send[i]
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if current, ok := w.node.trust.get(p.Node); !ok || !samePair(p, current) || w.existingLocked(p) != nil {
		return
	}
	if w.checks == nil {
		w.checks = make(map[string][]*pathCheck)
		w.tokens = make(map[checkToken]*pathCheck)
	}
	// Concurrent relay streams need not finish in the same order at both ends.
	previous := w.checks[p.Node]
	// Coordination can itself open a new relay. Keep its directional
	// tokens in the already active window without extending the deadline.
	if len(previous) > 0 && !previous[0].finished && samePair(previous[0].peer, p) {
		c.allowed, c.until = previous[0].allowed, previous[0].until
		for f, until := range c.until {
			if time.Now().Before(until) {
				w.tokens[c.receive[f]] = c
			}
		}
	}
	list := append([]*pathCheck{c}, previous...)
	if len(list) > 4 {
		w.forgetCheck(list[4])
		list = list[:4]
	}
	w.checks[p.Node] = list
}

// The following helpers require w.mu.
func (w *publicNet) forgetCheck(c *pathCheck) {
	for _, t := range c.receive {
		delete(w.tokens, t)
	}
}
func (w *publicNet) clearChecks(id string) {
	for _, c := range w.checks[id] {
		w.forgetCheck(c)
	}
	delete(w.checks, id)
}

// The QUIC accept loop can win the race against ReadNonQUICPacket.
// Allow late telemetry in the original window but never dial from it.
func (w *publicNet) finishChecks(id string, now time.Time) {
	for _, c := range w.checks[id] {
		c.finished = true
		if until := now.Add(time.Second); until.Before(c.expires) {
			c.expires = until
		}
	}
}

// Listen only during a coordinated attempt, and only for the endpoint IP
// provided by the rendezvous or the paired IPv6 exchange.
func (w *publicNet) armChecks(p TrustedPeer, addrs []netip.AddrPort) []byte {
	f := 0
	if addrs[0].Addr().Is6() {
		f = 1
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	var send []byte
	for _, c := range w.checks[p.Node] {
		if c.finished || !samePair(c.peer, p) || !now.Before(c.expires) {
			continue
		}
		if send == nil {
			send = c.send[f][:]
		}
		if c.receive[f] == (checkToken{}) {
			continue
		}
		c.allowed[f] = addrs
		c.until[f] = now.Add(5 * time.Second)
		w.tokens[c.receive[f]] = c
	}
	return send
}

func (w *publicNet) sendCheck(dst netip.AddrPort, token []byte) {
	t := w.transport
	if dst.Addr().Is6() {
		t = w.v6.transport
	}
	if _, err := t.WriteTo(token, net.UDPAddrFromAddrPort(dst)); err == nil {
		w.mu.Lock()
		if dst.Addr().Is6() {
			w.stats.IPv6CheckSent++
		} else {
			w.stats.IPv4CheckSent++
		}
		w.mu.Unlock()
	}
}

func (w *publicNet) readChecks(t *quic.Transport, v6 bool) {
	var buf [2048]byte
	for {
		size, from, err := t.ReadNonQUICPacket(w.ctx, buf[:])
		if err != nil {
			return
		}
		addr, ok := from.(*net.UDPAddr)
		if !ok {
			continue
		}
		src := netip.AddrPortFrom(addr.AddrPort().Addr().Unmap(), addr.AddrPort().Port())
		if src.Addr().Is6() != v6 {
			continue
		}
		if size != len(checkToken{}) {
			w.receiveSTUN(t, buf[:size], src)
			continue
		}
		if p, ok := w.checkSource(checkToken(buf[:32]), src, time.Now()); ok {
			w.node.wg.Go(func() { w.tryReflexive(p, src) })
		}
	}
}

func (w *publicNet) checkSource(t checkToken, src netip.AddrPort, now time.Time) (TrustedPeer, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	f := 0
	if src.Addr().Is6() {
		f = 1
	}
	c := w.tokens[t]
	if c == nil || c.receive[f] != t || !now.Before(c.until[f]) || !now.Before(c.expires) || src.Port() < 1024 {
		return TrustedPeer{}, false
	}
	for _, dst := range c.allowed[f] {
		if src.Addr() != dst.Addr() {
			continue
		}
		delete(w.tokens, t)
		c.receive[f] = checkToken{}
		if f == 1 {
			w.stats.IPv6CheckSeen++
		} else {
			w.stats.IPv4CheckSeen++
		}
		if !c.finished && f == 0 && dst.Port() != src.Port() && w.existingLocked(c.peer) == nil {
			w.stats.PeerReflexive++
			return c.peer, true
		}
		break
	}
	return TrustedPeer{}, false
}

func (w *publicNet) tryReflexive(p TrustedPeer, src netip.AddrPort) {
	if current, ok := w.node.trust.get(p.Node); !ok || !samePair(current, p) {
		return
	}
	ctx, cancel := context.WithTimeout(w.ctx, 2500*time.Millisecond)
	defer cancel()
	path, err := w.dial(ctx, p, src)
	if err == nil && !path.inbound && path.conn.RemoteAddr().(*net.UDPAddr).AddrPort() == src {
		w.mu.Lock()
		w.stats.ReflexiveWins++
		w.mu.Unlock()
	}
}
