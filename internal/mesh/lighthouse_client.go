package mesh

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	yamux "github.com/libp2p/go-yamux/v5"
)

// The control channel is outbound TCP so that two UDP-blocked devices
// still meet. QUIC to the same service is only for endpoint observation.
type lightClient struct {
	w      *publicNet
	config lightAccess
	// Mutable fields below share the path lock (w.mu).
	link     *yamux.Session
	observed bool
	routes   map[string]pathObservation
	retry    map[string]time.Time
	inbound  map[string]time.Time
	hints    map[string]time.Time
}
type relayed struct {
	*tls.Conn
	client  *lightClient
	peer    TrustedPeer
	session *yamux.Session
}

// A successful authenticated read is stronger evidence than a late timeout
// from another operation on the same, possibly congested, circuit.
func (r *relayed) Read(buf []byte) (int, error) {
	n, err := r.Conn.Read(buf)
	if n > 0 {
		l := r.client
		l.w.mu.Lock()
		if old, ok := l.routes[r.peer.Node]; ok && l.link == r.session && samePair(r.peer, old.peer) {
			old.at = time.Now()
			l.routes[r.peer.Node] = old
		}
		l.w.mu.Unlock()
	}
	return n, err
}

func (s *Session) Relayed() bool {
	_, ok := s.conn.(*relayed)
	return ok
}

func (n *Node) HasDirectPath(id string) bool {
	w := n.publicNet()
	if w == nil {
		return false
	}
	peer, ok := n.trust.get(id)
	if !ok {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.existingLocked(peer) != nil
}

func (s *WANStats) LastRelay(peer TrustedPeer) time.Time {
	if s != nil {
		if a, ok := s.relays[peer.Node]; ok && samePair(a.peer, peer) {
			return a.at
		}
	}
	return time.Time{}
}

func (s *WANStats) Relayed(peer TrustedPeer) bool {
	if s == nil {
		return false
	}
	via, ok := s.relays[peer.Node]
	return ok && samePair(via.peer, peer) && s.LastAuthenticated(peer).IsZero()
}

func (l *lightClient) current() *yamux.Session {
	l.w.mu.Lock()
	defer l.w.mu.Unlock()
	if l.link != nil && !l.link.IsClosed() {
		return l.link
	}
	return nil
}

func (l *lightClient) tlsConfig() (*tls.Config, error) {
	cert, err := l.w.node.currentCertificate()
	if err != nil {
		return nil, err
	}
	conf := clientTLSConfig(cert)
	conf.NextProtos = []string{lightProto}
	conf.VerifyConnection = func(s tls.ConnectionState) error {
		key, err := peerPublicKey(s, time.Now())
		if err != nil || s.NegotiatedProtocol != lightProto || !bytes.Equal(key, l.config.PublicKey) {
			return c.ErrDenied
		}
		return nil
	}
	return conf, nil
}

func (l *lightClient) reserve(ctx context.Context) (*yamux.Session, error) {
	conf, err := l.tlsConfig()
	if err != nil {
		return nil, err
	}
	d := tls.Dialer{Config: conf}
	raw, err := d.DialContext(ctx, "tcp4", l.config.Address)
	if err != nil {
		return nil, err
	}
	deadline, _ := ctx.Deadline()
	_ = raw.SetDeadline(deadline)
	if _, err = raw.Write(l.config.Access); err != nil || !readOK(raw) {
		_ = raw.Close()
		return nil, c.ErrDenied
	}
	_ = raw.SetDeadline(time.Time{})
	session, err := yamux.Client(raw, lightMux(), nil)
	if err != nil {
		_ = raw.Close()
	}
	return session, err
}

func (l *lightClient) run() {
	w := l.w
	var recent []TrustedPeer
	wait := 300 * time.Millisecond
	for w.ctx.Err() == nil {
		ctx, cancel := context.WithTimeout(w.ctx, lightHandshake)
		session, err := l.reserve(ctx)
		cancel()
		if err != nil {
			if sleepContext(w.ctx, wait) != nil {
				return
			}
			wait = min(10*time.Second, wait*2)
			continue
		}
		wait = 300 * time.Millisecond
		w.mu.Lock()
		l.link = session
		w.stats.Reservations++
		w.mu.Unlock()
		ctx, stop := context.WithCancel(w.ctx)
		closeLink := context.AfterFunc(ctx, func() { _ = session.Close() })
		w.node.wg.Go(func() { l.renew(ctx, session) })
		w.node.wg.Go(func() { l.observe(ctx, session) })
		for _, p := range recent {
			w.node.wg.Go(func() { l.resume(ctx, p) })
		}
		recent = nil
		for {
			st, err := session.AcceptStream()
			if err != nil {
				break
			}
			w.node.wg.Go(func() { l.incoming(ctx, session, st) })
		}
		stop()
		closeLink()
		_ = session.Close()
		w.mu.Lock()
		l.link = nil
		l.observed = false
		for _, path := range l.routes {
			if time.Since(path.at) < time.Minute && len(recent) < 6 {
				recent = append(recent, path.peer)
			}
		}
		clear(l.routes)
		clear(l.retry)
		clear(l.inbound)
		clear(l.hints)
		w.mu.Unlock()
		if sleepContext(w.ctx, wait) != nil {
			return
		}
	}
}

// Only re-verify recently used peers after an interruption. Never replay
// user operations, nor register a full subnet roster with the lighthouse.
func (l *lightClient) resume(ctx context.Context, p TrustedPeer) {
	for _, delay := range []time.Duration{400 * time.Millisecond, 2 * time.Second, 5 * time.Second} {
		if sleepContext(ctx, delay) != nil {
			return
		}
		current, ok := l.w.node.trust.get(p.Node)
		if !ok || !samePair(p, current) || l.w.node.HasDirectPath(p.Node) {
			return
		}
		probe, stop := context.WithTimeout(ctx, l.w.node.cfg.ProbeTimeout)
		alive := l.w.node.probe(probe, current)
		stop()
		if alive {
			return
		}
	}
}

func (l *lightClient) renew(ctx context.Context, s *yamux.Session) {
	for sleepContext(ctx, lightLease/3) == nil {
		call, cancel := context.WithTimeout(ctx, lightHandshake)
		st, err := s.OpenStream(call)
		if err == nil {
			_ = st.SetDeadline(time.Now().Add(lightHandshake))
			_, err = st.Write([]byte{lightRenew})
			if err == nil && !readOK(st) {
				err = c.ErrOffline
			}
			_ = st.Close()
		}
		cancel()
		if err != nil {
			_ = s.Close()
			return
		}
		l.w.mu.Lock()
		l.w.stats.Renewals++
		l.w.mu.Unlock()
		// An idle subnet never triggers scans. Recheck only live outgoing
		// relay sessions so a restored UDP path can replace them on demand.
		n := l.w.node
		var live []TrustedPeer
		n.sessionsMu.Lock()
		for sess := range n.sessions {
			if !sess.server && sess.Relayed() {
				live = append(live, sess.peer)
			}
		}
		n.sessionsMu.Unlock()
		for _, peer := range live {
			l.schedule(peer)
		}
	}
}
func (l *lightClient) observe(ctx context.Context, s *yamux.Session) {
	addr, err := net.ResolveUDPAddr("udp4", l.config.Address)
	if err != nil {
		return
	}
	wait := time.Second
	for ctx.Err() == nil {
		conf, err := l.tlsConfig()
		if err != nil {
			return
		}
		call, cancel := context.WithTimeout(ctx, 3*time.Second)
		conn, err := l.w.transport.Dial(call, addr, conf, udpConfig())
		cancel()
		if err == nil {
			l.w.mu.Lock()
			if l.link == s {
				l.observed = true
			}
			l.w.mu.Unlock()
			select {
			case <-ctx.Done():
			case <-conn.Context().Done():
			}
			_ = conn.CloseWithError(0, "closed")
			l.w.mu.Lock()
			if l.link == s {
				l.observed = false
			}
			l.w.mu.Unlock()
		}
		if sleepContext(ctx, wait) != nil {
			return
		}
		wait = min(30*time.Second, 2*wait)
	}
}

// The lighthouse only discloses an observed endpoint after the destination
// has checked the requesting key. Never promote the hint into a trust record.
func (l *lightClient) candidate(st io.Reader) (netip.AddrPort, error) {
	var b [6]byte
	var a netip.AddrPort
	if _, err := io.ReadFull(st, b[:]); err != nil {
		return a, err
	}
	if err := a.UnmarshalBinary(b[:]); err != nil {
		return a, err
	}
	host := netip.MustParseAddrPort(l.config.Address).Addr()
	ip := a.Addr()
	if ip.IsLoopback() && !host.IsLoopback() || ip.IsPrivate() && !host.IsPrivate() || !ip.IsGlobalUnicast() && !ip.IsLoopback() {
		return netip.AddrPort{}, c.ErrDenied
	}
	return parseQUICAddress(a.String())
}

func (l *lightClient) incoming(parent context.Context, s *yamux.Session, st *yamux.Stream) {
	defer st.Close()
	ctx, cancel := context.WithTimeout(parent, lightHandshake)
	defer cancel()
	deadline, _ := ctx.Deadline()
	_ = st.SetDeadline(deadline)
	var header [33]byte
	if _, err := io.ReadFull(st, header[:]); err != nil {
		return
	}
	peer, ok := l.w.node.trust.byKey(header[1:])
	if !ok {
		return
	}
	switch header[0] {
	case lightMeet:
		dst, err := l.candidate(st)
		if err != nil || !l.admitPunch(peer, l.inbound) {
			return
		}
		if _, err = st.Write([]byte{lightOK}); err != nil {
			return
		}
		var signal [1]byte
		if _, err = io.ReadFull(st, signal[:]); err == nil && signal[0] == lightSync {
			l.punch(peer, dst)
		}
	case lightRelay:
		cert, err := l.w.node.currentCertificate()
		if err != nil {
			return
		}
		if _, err = st.Write([]byte{lightOK}); err != nil {
			return
		}
		cfg := serverTLSConfig(cert)
		cfg.VerifyConnection = l.verify(peer)
		conn := tls.Server(st, cfg)
		if conn.HandshakeContext(ctx) != nil || l.exchange(conn, peer) != nil || !l.note(s, peer) {
			return
		}
		defer conn.Close()
		link := &relayed{conn, l, peer, s}
		switch conn.ConnectionState().NegotiatedProtocol {
		case muxProtocol:
			_ = link.SetDeadline(time.Time{})
			l.w.node.acceptMux(link, peer)
		case rpcProtocol:
			l.w.node.serveRPC(ctx, peer, link)
		}
	}
}

// Send a static public UDP hint inside pinned end-to-end TLS. In particular,
// a newly enabled port can be learned without replacing an old pairing.
// These transient hints never modify signed LAN addresses or permissions.
func (l *lightClient) exchange(conn *tls.Conn, p TrustedPeer) error {
	var local [6]byte
	w := l.w
	if w.node.cfg.UDPAdvertise != "" {
		_, _ = w.candidate.AppendBinary(local[:0])
	}
	if _, err := conn.Write(local[:]); err != nil {
		return err
	}
	var other [6]byte
	if _, err := io.ReadFull(conn, other[:]); err != nil {
		return err
	}
	if other == [6]byte{} {
		return nil
	}
	dst, err := l.candidate(bytes.NewReader(other[:]))
	if err != nil {
		return nil
	} // unusable hints must not disrupt a working circuit
	n := w.node
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.closed && n.wan == w && l.admitPunch(p, l.hints) {
		n.wg.Go(func() {
			current, ok := n.trust.get(p.Node)
			if !ok || !samePair(p, current) {
				return
			}
			ctx, cancel := context.WithTimeout(w.ctx, 2500*time.Millisecond)
			defer cancel()
			_, _ = w.dial(ctx, p, dst)
		})
	}
	return nil
}

func (l *lightClient) verify(p TrustedPeer) func(tls.ConnectionState) error {
	return func(state tls.ConnectionState) error {
		actual, err := l.w.node.quicPeer(state)
		if err != nil || !samePair(actual, p) {
			return c.ErrDenied
		}
		return nil
	}
}
func (l *lightClient) note(s *yamux.Session, p TrustedPeer) bool {
	now := time.Now()
	current, ok := l.w.node.trust.get(p.Node)
	if !ok || !samePair(current, p) {
		return false
	}
	l.w.mu.Lock()
	defer l.w.mu.Unlock()
	if l.link != s || s.IsClosed() {
		return false
	}
	l.routes[p.Node] = pathObservation{peer: p, at: now}
	l.w.stats.RelayStreams++
	return true
}
func (l *lightClient) open(ctx context.Context, session *yamux.Session, p TrustedPeer, kind byte) (meshStream, error) {
	ctx, cancel := context.WithTimeout(ctx, lightHandshake)
	defer cancel()
	st, err := session.OpenStream(ctx)
	if err != nil {
		return nil, c.ErrOffline
	}
	success := false
	defer func() {
		if !success {
			_ = st.Reset()
		}
	}()
	deadline, _ := ctx.Deadline()
	_ = st.SetDeadline(deadline)
	if _, err = st.Write(append([]byte{lightRelay}, p.PublicKey...)); err != nil || !readOK(st) {
		return nil, c.ErrOffline
	}
	cert, err := l.w.node.currentCertificate()
	if err != nil {
		return nil, err
	}
	conf := clientTLSConfig(cert)
	if kind == streamMux {
		conf = muxClientTLSConfig(cert)
	}
	conf.VerifyConnection = l.verify(p)
	conn := tls.Client(st, conf)
	if err = conn.HandshakeContext(ctx); err != nil {
		if errors.Is(err, c.ErrDenied) {
			return nil, c.ErrDenied
		}
		return nil, fmt.Errorf("%w: relay handshake: %v", c.ErrOffline, err)
	}
	if err = l.exchange(conn, p); err != nil {
		return nil, c.ErrOffline
	}
	if conn.ConnectionState().NegotiatedProtocol != conf.NextProtos[0] || !l.note(session, p) {
		return nil, c.ErrDenied
	}
	success = true
	_ = conn.SetDeadline(time.Time{})
	l.schedule(p)
	return &relayed{conn, l, p, session}, nil
}

func (l *lightClient) admitPunch(p TrustedPeer, gate map[string]time.Time) bool {
	w := l.w
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.existingLocked(p) != nil || time.Now().Before(gate[p.Node]) {
		return false
	}
	gate[p.Node] = time.Now().Add(4 * time.Second)
	return true
}

func (l *lightClient) schedule(p TrustedPeer) {
	// Limit synchronization to recently used, paired, relayed destinations.
	w := l.w
	n := w.node
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed || n.wan != w || !l.admitPunch(p, l.retry) {
		return
	}
	n.wg.Go(func() {
		// Defer the first attempt briefly to allow a new UDP observation.
		if sleepContext(w.ctx, 150*time.Millisecond) == nil {
			l.meet(p)
		}
	})
}

func (l *lightClient) meet(p TrustedPeer) {
	s := l.current()
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(l.w.ctx, lightHandshake)
	defer cancel()
	st, err := s.OpenStream(ctx)
	if err != nil {
		return
	}
	defer st.Close()
	_ = st.SetDeadline(time.Now().Add(lightHandshake))
	start := time.Now()
	if _, err = st.Write(append([]byte{lightMeet}, p.PublicKey...)); err != nil || !readOK(st) {
		return
	}
	dst, err := l.candidate(st)
	if err != nil {
		return
	}
	oneWay := min(time.Since(start)/2, 500*time.Millisecond)
	if _, err = st.Write([]byte{lightOK}); err == nil && sleepContext(ctx, oneWay) == nil {
		l.punch(p, dst)
	}
}

func (l *lightClient) punch(p TrustedPeer, addr netip.AddrPort) {
	w := l.w
	actual, ok := w.node.trust.get(p.Node)
	if !ok || !samePair(actual, p) {
		return
	}
	w.mu.Lock()
	w.stats.SyncAttempts++
	w.mu.Unlock()
	ctx, cancel := context.WithTimeout(w.ctx, 2500*time.Millisecond)
	defer cancel()
	if _, err := w.dial(ctx, p, addr); err == nil {
		w.mu.Lock()
		w.stats.SyncSuccess++
		w.mu.Unlock()
	}
}

// Reserve part of the caller deadline for relay setup. Only transport setup
// may fall back, never replay a business request after an ambiguous failure.
func (n *Node) openPeerStream(ctx context.Context, target TrustedPeer, kind byte) (meshStream, error) {
	w := n.publicNet()
	if w == nil || w.light == nil {
		return n.openDirectStream(ctx, target, kind)
	}
	s := w.light.current()
	if s == nil {
		return n.openDirectStream(ctx, target, kind)
	}
	budget := 450 * time.Millisecond
	if until, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(until)/3)
	}
	direct, cancel := context.WithTimeout(ctx, budget)
	link, err := n.openDirectStream(direct, target, kind)
	cancel()
	if err == nil || errors.Is(err, c.ErrDenied) {
		if err == nil {
			w.mu.Lock()
			delete(w.light.routes, target.Node)
			w.mu.Unlock()
		}
		return link, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return w.light.open(ctx, s, target, kind)
}

func (n *Node) relayRoute(p TrustedPeer) bool {
	w := n.publicNet()
	if w == nil || w.light == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	via, ok := w.light.routes[p.Node]
	return ok && samePair(via.peer, p) && w.existingLocked(p) == nil
}

func (n *Node) RelayActivity(id string) time.Time {
	w := n.publicNet()
	if w == nil || w.light == nil {
		return time.Time{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.light.routes[id].at
}
