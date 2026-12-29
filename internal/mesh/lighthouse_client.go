package mesh

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	jitter "math/rand/v2"
	"net"
	"net/netip"
	"os"
	"sync/atomic"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	yamux "github.com/libp2p/go-yamux/v5"
)

// The control channel is outbound TCP so that two UDP-blocked devices
// still meet. QUIC to the same service is only for endpoint observation.
type lightClient struct {
	w           *publicNet
	config      lightAccess
	replacement atomic.Pointer[lightAccess]
	// Mutable fields below share the path lock (w.mu).
	streams         uint64
	projectActivity time.Time // health evidence only; never a discovery candidate
	registered      time.Time
	link            *yamux.Session
	observed        bool
	routes          map[string]pathObservation
	retry           map[string]punchGate
	inbound         map[string]punchGate
	hints           map[string]punchGate
}

type punchGate struct {
	addr     netip.AddrPort
	until    time.Time
	failures int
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
		if r.peer.Audience == "project-read" && r.peer.PairedAt.IsZero() && l.link == r.session {
			l.projectActivity = time.Now()
		} else if old, ok := l.routes[r.peer.Node]; ok && l.link == r.session && samePair(r.peer, old.peer) {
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
	return !n.DirectPathSince(id).IsZero()
}

// DirectPathSince distinguishes an authenticated replacement connection
// from renewed observations of the same stalled leg.
func (n *Node) DirectPathSince(id string) time.Time {
	w := n.publicNet()
	if w == nil {
		return time.Time{}
	}
	peer, ok := n.trust.get(id)
	if !ok {
		return time.Time{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.existingLocked(peer); p != nil {
		return p.started
	}
	return time.Time{}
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
	return l.currentLocked()
}

func (l *lightClient) currentLocked() *yamux.Session {
	if l.link != nil && !l.link.IsClosed() {
		return l.link
	}
	return nil
}

func (l *lightClient) access() *lightAccess {
	if a := l.replacement.Load(); a != nil {
		return a
	}
	return &l.config
}

// Switch the desktop reservation without touching paired sessions, workers
// or the task journal. Reject a late handshake against a previous endpoint.
func (n *Node) ReplaceLighthouse(ctx context.Context, file, staged string) error {
	w := n.publicNet()
	if w == nil || len(w.lights) != 1 || file != n.cfg.LighthouseFile {
		return c.ErrDisabled
	}
	a, err := readLight(staged)
	if err != nil {
		return err
	}
	l := w.lights[0]
	probe, cancel := context.WithTimeout(ctx, lightHandshake)
	defer cancel()
	test, err := l.reserveWith(probe, &a)
	if err != nil {
		return err
	}
	_ = test.Close()
	if err = os.Rename(staged, file); err != nil {
		return err
	}
	w.mu.Lock()
	l.replacement.Store(&a)
	old := l.link
	l.link = nil
	clear(l.routes)
	clear(l.hints)
	clear(l.retry)
	clear(l.inbound)
	l.observed = false
	w.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return nil
}

func (l *lightClient) tlsConfig(access *lightAccess) (*tls.Config, error) {
	cert, err := l.w.node.currentCertificate()
	if err != nil {
		return nil, err
	}
	conf := clientTLSConfig(cert)
	conf.NextProtos = []string{lightProto}
	conf.VerifyConnection = func(s tls.ConnectionState) error {
		key, err := peerPublicKey(s, time.Now())
		if err != nil || s.NegotiatedProtocol != lightProto || !bytes.Equal(key, access.PublicKey) {
			return c.ErrDenied
		}
		return nil
	}
	return conf, nil
}

func (l *lightClient) reserve(ctx context.Context) (*yamux.Session, error) {
	return l.reserveWith(ctx, l.access())
}
func (l *lightClient) reserveWith(ctx context.Context, access *lightAccess) (*yamux.Session, error) {
	conf, err := l.tlsConfig(access)
	if err != nil {
		return nil, err
	}
	d := tls.Dialer{Config: conf}
	raw, err := d.DialContext(ctx, "tcp4", access.Address)
	if err != nil {
		return nil, err
	}
	deadline, _ := ctx.Deadline()
	_ = raw.SetDeadline(deadline)
	if _, err = raw.Write(access.Access); err != nil || !readOK(raw) {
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
		access := l.access()
		session, err := l.reserveWith(ctx, access)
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
		if access != l.access() {
			w.mu.Unlock()
			_ = session.Close()
			continue
		}
		l.link = session
		l.registered = time.Now()
		close(w.ready)
		w.ready = make(chan struct{})
		w.stats.Reservations++
		w.mu.Unlock()
		ctx, stop := context.WithCancel(w.ctx)
		closeLink := context.AfterFunc(ctx, func() { _ = session.Close() })
		w.node.wg.Go(func() { l.renew(ctx, session) })
		w.node.wg.Go(func() { l.relist(ctx, session) })
		w.node.wg.Go(func() { l.observe(ctx, session, access) })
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
		l.projectActivity = time.Time{}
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
		if len(w.lights) > 1 {
			// Recovery belongs to the node. It must not wait for this
			// particular service to come back.
			for _, peer := range recent {
				w.node.wg.Go(func() { l.resume(w.ctx, peer) })
			}
			recent = nil
		}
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
		if !ok || !samePair(p, current) || l.w.node.HasDirectPath(p.Node) || l.w.node.relayRoute(current) {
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

// A busy TCP relay can queue a renewal response behind file data. Only
// authenticated progress on this exact reservation justifies waiting longer.
// Keep the original request and cap the total wait at the handshake budget.
func (l *lightClient) renewalAck(s *yamux.Session, st *yamux.Stream, sent time.Time) error {
	var ack [1]byte
	_, err := io.ReadFull(st, ack[:])
	if err == nil && ack[0] == lightOK {
		return nil
	}
	until := sent.Add(lightHandshake)
	if !errors.Is(err, yamux.ErrTimeout) || !time.Now().Before(until) {
		return c.ErrOffline
	}
	l.w.mu.Lock()
	progress := false
	if l.link == s {
		progress = l.projectActivity.After(sent)
		for _, path := range l.routes {
			if path.at.After(sent) {
				progress = true
				break
			}
		}
	}
	l.w.mu.Unlock()
	if !progress || st.SetReadDeadline(until) != nil || !readOK(st) {
		return c.ErrOffline
	}
	l.w.mu.Lock()
	l.w.stats.LateRenewals++
	l.w.mu.Unlock()
	return nil
}

func (l *lightClient) renew(ctx context.Context, s *yamux.Session) {
	// Detect a silent TCP black hole on a busy circuit before an artifact
	// read times out. Idle standby registrations keep the normal lease.
	last := time.Now()
	interval := lightLease / 3
	if len(l.w.lights) > 1 {
		interval = 3 * time.Second
	}
	for sleepContext(ctx, interval) == nil {
		limit := lightHandshake
		if len(l.w.lights) > 1 {
			l.w.mu.Lock()
			active := time.Since(l.projectActivity) < lightLease
			for _, path := range l.routes {
				if time.Since(path.at) < lightLease {
					active = true
					break
				}
			}
			l.w.mu.Unlock()
			if !active && time.Since(last) < lightLease/3 {
				continue
			}
			if active {
				limit = 2 * time.Second
			}
		}
		last = time.Now()
		call, cancel := context.WithTimeout(ctx, limit)
		st, err := s.OpenStream(call)
		if err == nil {
			_ = st.SetDeadline(time.Now().Add(limit))
			_, err = st.Write([]byte{lightRenew})
			if err == nil {
				err = l.renewalAck(s, st, last)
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
			if r, ok := sess.conn.(*relayed); ok && !sess.server && !sess.readOnly && r.client == l && r.session == s {
				live = append(live, sess.peer)
			}
		}
		n.sessionsMu.Unlock()
		for _, peer := range live {
			l.schedule(peer)
		}
	}
}
func (l *lightClient) observe(ctx context.Context, s *yamux.Session, access *lightAccess) {
	addr, err := net.ResolveUDPAddr("udp4", access.Address)
	if err != nil {
		return
	}
	wait := time.Second
	for ctx.Err() == nil {
		conf, err := l.tlsConfig(access)
		if err != nil {
			return
		}
		call, cancel := context.WithTimeout(ctx, 3*time.Second)
		conn, err := l.w.transport.Dial(call, addr, conf, udpConfig())
		cancel()
		if err == nil {
			wait = time.Second
			l.w.mu.Lock()
			if l.link == s {
				l.observed = true
				clear(l.retry)
				clear(l.inbound)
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
	host := netip.MustParseAddrPort(l.access().Address).Addr()
	ip := a.Addr()
	if ip.IsLoopback() && !host.IsLoopback() || ip.IsPrivate() && !host.IsPrivate() || !ip.IsGlobalUnicast() && !ip.IsLoopback() {
		return netip.AddrPort{}, c.ErrDenied
	}
	return parseQUICAddress(a.String())
}

// A missing UDP reservation or an older lighthouse simply yields no candidate.
func (l *lightClient) observedSelf(ctx context.Context) netip.AddrPort {
	var zero netip.AddrPort
	link := l.current()
	if link == nil {
		return zero
	}
	st, err := link.OpenStream(ctx)
	if err != nil {
		return zero
	}
	defer st.Close()
	until, _ := ctx.Deadline()
	_ = st.SetDeadline(until)
	if _, err = st.Write([]byte{lightSelf}); err != nil || !readOK(st) {
		return zero
	}
	addr, _ := l.candidate(st)
	return addr
}

func (w *publicNet) observedSelf(parent context.Context) (netip.AddrPort, netip.AddrPort) {
	ctx, cancel := context.WithTimeout(parent, 1200*time.Millisecond)
	defer cancel()
	// The client can finish the QUIC handshake just before the server
	// attaches the socket to the TCP reservation. Retry only at startup.
	for _, delay := range []time.Duration{0, 50 * time.Millisecond, 150 * time.Millisecond} {
		if delay > 0 && sleepContext(ctx, delay) != nil {
			break
		}
		starting := false
		for _, l := range w.lights {
			w.mu.Lock()
			recent := l.currentLocked() != nil && time.Since(l.registered) < time.Second
			w.mu.Unlock()
			if delay > 0 && !recent {
				continue
			}
			if ap := l.observedSelf(ctx); ap.IsValid() {
				return ap, netip.MustParseAddrPort(l.access().Address)
			}
			starting = starting || recent
		}
		if !starting {
			break
		}
	}
	return netip.AddrPort{}, netip.AddrPort{}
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
	if header[0] == lightPair {
		n := l.w.node
		if n.cfg.AcceptOwnReply == nil && n.cfg.AcceptContactReply == nil {
			return
		}
		cert, err := n.currentCertificate()
		if err != nil {
			return
		}
		cfg := serverTLSConfig(cert)
		cfg.NextProtos = []string{pairProtocol}
		if _, err = st.Write([]byte{lightOK}); err != nil {
			return
		}
		conn := tls.Server(st, cfg)
		if conn.HandshakeContext(ctx) != nil {
			return
		}
		defer conn.Close()
		pub, err := peerPublicKey(conn.ConnectionState(), n.now())
		if err == nil && bytes.Equal(pub, header[1:]) {
			n.receivePairReply(conn, pub)
		}
		return
	}
	if header[0] == lightProject {
		l.incomingProject(ctx, s, st, header[1:])
		return
	}
	peer, ok := l.w.node.trust.byKey(header[1:])
	if !ok {
		return
	}
	switch header[0] {
	case lightMeet:
		dst, err := l.candidate(st)
		if err != nil || !l.admitPunch(peer, l.inbound, dst) {
			return
		}
		l.w.armChecks(peer, []netip.AddrPort{dst})
		if _, err = st.Write([]byte{lightOK}); err != nil {
			return
		}
		var signal [1]byte
		if _, err = io.ReadFull(st, signal[:]); err == nil && signal[0] == lightSync {
			l.punch(peer, dst, false)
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
		if conn.HandshakeContext(ctx) != nil || l.exchange(conn, peer, false) != nil || l.note(s, peer) != nil {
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
func (l *lightClient) exchange(conn *tls.Conn, p TrustedPeer, initiator bool) error {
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
	w.rememberChecks(conn.ConnectionState(), p, initiator)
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
	if !n.closed && n.wan == w && l.admitPunch(p, l.hints, dst) {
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
func (l *lightClient) note(s *yamux.Session, p TrustedPeer) error {
	now := time.Now()
	l.w.mu.Lock()
	defer l.w.mu.Unlock()
	current, ok := l.w.node.trust.get(p.Node)
	if !ok || !samePair(current, p) {
		return c.ErrDenied
	}
	if l.link != s || s.IsClosed() {
		return c.ErrOffline
	}
	if before := l.w.preferred[p.Node]; before != nil && before != l {
		l.w.stats.RelaySwitches++
	}
	l.w.preferred[p.Node] = l
	l.streams++
	l.routes[p.Node] = pathObservation{peer: p, at: now}
	l.w.stats.RelayStreams++
	return nil
}

// On simultaneous startup the other reservation can arrive just after
// ours. Only repeat the rendezvous header, never a TLS or business stream.
func (l *lightClient) requestRelay(ctx context.Context, s *yamux.Session, p TrustedPeer, op byte) (*yamux.Stream, error) {
	deadline, _ := ctx.Deadline()
	for attempt := 0; ; attempt++ {
		st, err := s.OpenStream(ctx)
		if err != nil {
			return nil, c.ErrOffline
		}
		_ = st.SetDeadline(deadline)
		stop := context.AfterFunc(ctx, func() { _ = st.Reset() })
		_, err = st.Write(append([]byte{op}, p.PublicKey...))
		var status [1]byte
		if err == nil {
			_, err = io.ReadFull(st, status[:])
		}
		if stop() && err == nil && status[0] == lightOK {
			return st, nil
		}
		_ = st.Reset()
		if err == nil && op == lightProject && status[0] == lightDenied {
			return nil, c.ErrDenied
		}
		l.w.mu.Lock()
		starting := s == l.link && time.Since(l.registered) < time.Second
		l.w.mu.Unlock()
		if !starting || attempt != 0 || s.IsClosed() || sleepContext(ctx, 180*time.Millisecond) != nil {
			return nil, c.ErrOffline
		}
	}
}

func (l *lightClient) open(ctx context.Context, session *yamux.Session, p TrustedPeer, kind byte) (meshStream, error) {
	ctx, cancel := context.WithTimeout(ctx, lightHandshake)
	defer cancel()
	op := lightRelay
	if kind == streamProject {
		op = lightProject
	}
	st, err := l.requestRelay(ctx, session, p, op)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			_ = st.Reset()
		}
	}()
	cert, err := l.w.node.currentCertificate()
	if err != nil {
		return nil, err
	}
	conf := clientTLSConfig(cert)
	if kind == streamMux {
		conf = muxClientTLSConfig(cert)
	}
	conf.VerifyConnection = l.verify(p)
	if kind == streamProject {
		conf.NextProtos = []string{projectRelayProtocol}
		conf.VerifyConnection = l.w.node.projectVerifier(p)
	}
	conn := tls.Client(st, conf)
	if err = conn.HandshakeContext(ctx); err != nil {
		if errors.Is(err, c.ErrDenied) {
			return nil, c.ErrDenied
		}
		return nil, fmt.Errorf("%w: relay handshake: %v", c.ErrOffline, err)
	}
	if conn.ConnectionState().NegotiatedProtocol != conf.NextProtos[0] {
		return nil, c.ErrDenied
	}
	if kind == streamProject {
		// Wait for end-to-end admission before handing any request to mux.
		var admission [1]byte
		if _, err = io.ReadFull(conn, admission[:]); err != nil {
			return nil, c.ErrOffline
		}
		if admission[0] != lightOK {
			return nil, c.ErrDenied
		}
		if err = l.noteProject(session); err != nil {
			return nil, err
		}
		success = true
		_ = conn.SetDeadline(time.Time{})
		return &relayed{conn, l, p, session}, nil
	}
	if err = l.exchange(conn, p, true); err != nil {
		return nil, c.ErrOffline
	}
	if err = l.note(session, p); err != nil {
		return nil, err
	}
	success = true
	_ = conn.SetDeadline(time.Time{})
	l.schedule(p)
	return &relayed{conn, l, p, session}, nil
}

func (l *lightClient) admitPunch(p TrustedPeer, gate map[string]punchGate, addr netip.AddrPort) bool {
	w := l.w
	w.mu.Lock()
	defer w.mu.Unlock()
	prev := gate[p.Node]
	if w.existingLocked(p) != nil || prev.addr == addr && time.Now().Before(prev.until) {
		return false
	}
	if prev.addr != addr {
		prev = punchGate{addr: addr}
	}
	prev.until = time.Now().Add(6 * time.Second)
	gate[p.Node] = prev
	return true
}

func (l *lightClient) schedule(p TrustedPeer) {
	// Limit synchronization to recently used, paired, relayed destinations.
	w := l.w
	n := w.node
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed || n.wan != w || !l.admitPunch(p, l.retry, netip.AddrPort{}) {
		return
	}
	n.wg.Go(func() {
		// Defer the first attempt briefly to allow a new UDP observation.
		if sleepContext(w.ctx, 150*time.Millisecond) != nil {
			return
		}
		// A TCP-only relay and a UDP observation service can coexist.
		// Exchange candidates on one service, never mirror application data.
		w.mu.Lock()
		meet := l
		if !l.observed || l.currentLocked() == nil {
			for _, other := range w.lights {
				if other.observed && other.currentLocked() != nil {
					meet = other
					break
				}
			}
		}
		w.mu.Unlock()
		meet.meet(p)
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
	l.w.armChecks(p, []netip.AddrPort{dst})
	if _, err = st.Write([]byte{lightOK}); err == nil && sleepContext(ctx, oneWay) == nil {
		l.punch(p, dst, true)
	}
}

// The answering peer dials immediately after SYNC. On the initiating
// side prepare the UDP filter from the exact same socket before trying
// the reverse direction. Only the authenticated QUIC path can win.
func (l *lightClient) punch(p TrustedPeer, addr netip.AddrPort, prepare bool) {
	w := l.w
	actual, ok := w.node.trust.get(p.Node)
	if !ok || !samePair(actual, p) {
		return
	}
	w.mu.Lock()
	if w.existingLocked(p) != nil {
		w.mu.Unlock()
		return
	}
	gate := l.inbound
	if prepare {
		gate = l.retry
	}
	attempt := gate[p.Node]
	w.ice.observe(p, addr)
	w.stats.SyncAttempts++
	w.countSync(p, false)
	w.mu.Unlock()
	ctx, cancel := context.WithTimeout(w.ctx, 4*time.Second)
	defer cancel()
	check := w.armChecks(p, []netip.AddrPort{addr})
	if !prepare && check != nil {
		w.sendCheck(addr, check)
	}
	if prepare {
		for _, wait := range []int{50, 110, 180} {
			if w.node.HasDirectPath(p.Node) {
				break
			}
			current, trusted := w.node.trust.get(p.Node)
			if !trusted || !samePair(current, p) {
				return
			}
			// Not a QUIC packet. No reflection service and no identity in a probe.
			if check != nil {
				w.sendCheck(addr, check)
			} else {
				var b [32]byte
				rand.Read(b[:])
				b[0] &= 0x3f
				_, _ = w.transport.WriteTo(b[:], net.UDPAddrFromAddrPort(addr))
			}
			if sleepContext(ctx, time.Duration(wait/2+jitter.IntN(wait))*time.Millisecond) != nil {
				return
			}
		}
	}
	_, err := w.dial(ctx, p, addr)
	w.mu.Lock()
	defer w.mu.Unlock()
	g, ok := gate[p.Node]
	if path := w.existingLocked(p); path != nil {
		// A simultaneous LAN or IPv6 upgrade may have canceled this dial.
		if path.endpoint().Addr().Unmap() == addr.Addr() {
			w.stats.SyncSuccess++
		}
		return
	}
	if err == nil {
		return
	}
	if dialTimedOut(err) {
		w.stats.SyncTimeouts++
		if current, ok := w.node.trust.get(p.Node); ok && samePair(current, p) {
			w.countSync(p, true)
		}
	}
	// Never restore cooldown after a reconnect, revocation or new observation.
	if !ok || g != attempt || w.ctx.Err() != nil {
		return
	}
	gate[p.Node] = g.failed(time.Now())
}

func (g punchGate) failed(now time.Time) punchGate {
	g.failures = min(g.failures+1, 6)
	delay := min(time.Minute, (time.Second*2)<<g.failures)
	g.until = now.Add(delay)
	return g
}

func (n *Node) relayRoute(p TrustedPeer) bool {
	w := n.publicNet()
	if w == nil || len(w.lights) == 0 {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	via := w.lastRelayLocked(p.Node)
	return !via.at.IsZero() && samePair(via.peer, p) && w.existingLocked(p) == nil
}

func (n *Node) RelayActivity(id string) time.Time {
	w := n.publicNet()
	if w == nil || len(w.lights) == 0 {
		return time.Time{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lastRelayLocked(id).at
}
