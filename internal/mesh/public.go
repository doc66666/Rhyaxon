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
	"strings"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/pion/stun/v3"
	"github.com/quic-go/quic-go"
)

const (
	quicPrefix        = "quic://"
	returnOnly        = quicPrefix + "return"
	quicProtocol      = "rhyaxon-mesh-quic/v1"
	streamRPC    byte = 1
	streamMux    byte = 2
)

// Both the existing TCP/TLS transport and a single QUIC stream provide
// ordered, authenticated bytes. Application frames and receipts stay identical.
type meshStream interface {
	io.ReadWriteCloser
	SetDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

func parseQUICAddress(raw string) (netip.AddrPort, error) {
	ap, err := netip.ParseAddrPort(strings.TrimPrefix(raw, quicPrefix))
	if err != nil || !ap.Addr().Is4() || ap.Port() == 0 || ap.Addr().IsUnspecified() || ap.Addr().IsMulticast() || ap.Addr() == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return netip.AddrPort{}, fmt.Errorf("%w: invalid QUIC candidate", c.ErrInvalid)
	}
	return ap, nil
}

func tcpCandidates(all []string) []string {
	out := make([]string, 0, len(all))
	for _, a := range all {
		if !strings.HasPrefix(a, quicPrefix) {
			out = append(out, a)
		}
	}
	return out
}

// Only binding requests go to STUN. No identity, invitation or task data.
// The mapping is a reachability hint and can differ for another destination.
func mappedAddress(sock *net.UDPConn, server string) (netip.AddrPort, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	host, port, err := net.SplitHostPort(server)
	if err != nil {
		return netip.AddrPort{}, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil || len(ips) == 0 {
		return netip.AddrPort{}, fmt.Errorf("cannot resolve STUN server %s", host)
	}
	dst, err := netip.ParseAddrPort(net.JoinHostPort(ips[0].Unmap().String(), port))
	if err != nil || dst.Port() == 0 {
		return netip.AddrPort{}, c.ErrInvalid
	}
	m, err := stun.Build(stun.TransactionID, stun.BindingRequest)
	if err != nil {
		return netip.AddrPort{}, err
	}
	defer sock.SetReadDeadline(time.Time{})
	var packet [1500]byte
	for _, wait := range []time.Duration{350, 700, 1400, 1600} {
		if _, err = sock.WriteToUDPAddrPort(m.Raw, dst); err != nil {
			return netip.AddrPort{}, err
		}
		if err = sock.SetReadDeadline(time.Now().Add(wait * time.Millisecond)); err != nil {
			return netip.AddrPort{}, err
		}
		for ctx.Err() == nil {
			count, from, err := sock.ReadFromUDPAddrPort(packet[:])
			if err != nil {
				break
			}
			if from != dst || !stun.IsMessage(packet[:count]) {
				continue
			}
			var msg stun.Message
			var mapped stun.XORMappedAddress
			if stun.Decode(packet[:count], &msg) != nil || msg.Type != stun.BindingSuccess || msg.TransactionID != m.TransactionID || mapped.GetFrom(&msg) != nil {
				continue
			}
			return parseQUICAddress(mapped.String())
		}
		if ctx.Err() != nil {
			break
		}
	}
	return netip.AddrPort{}, fmt.Errorf("%w: STUN binding timed out", c.ErrOffline)
}

// Counts only, for local diagnostics. No public addresses or bearer data.
type WANStats struct {
	OutboundOnly bool   `json:"outboundOnly"`
	Mapped       bool   `json:"mapped"`
	Connections  int    `json:"connections"`
	Accepted     uint64 `json:"accepted"`
	Dialed       uint64 `json:"dialed"`
	Reused       uint64 `json:"reused"`
	Remapped     uint64 `json:"remapped"`
	Fallbacks    uint64 `json:"tcpFallbacks"`
	// Current QUIC paths only, including framing and retransmissions.
	Sent         uint64 `json:"sent"`
	Received     uint64 `json:"received"`
	Lost         uint64 `json:"lost"`
	Reserved     bool   `json:"reserved,omitempty"`
	Observed     bool   `json:"observed,omitempty"`
	Reservations uint64 `json:"reservations,omitempty"`
	Renewals     uint64 `json:"renewals,omitempty"`
	RelayStreams uint64 `json:"relayStreams,omitempty"`
	SyncAttempts uint64 `json:"syncAttempts,omitempty"`
	SyncSuccess  uint64 `json:"syncSuccess,omitempty"`
	relays       map[string]pathObservation
	active       map[string]pathObservation
}

type pathObservation struct {
	peer TrustedPeer
	at   time.Time
}

// LastAuthenticated only reports activity in the current trust epoch.
// It never serializes an identity, an address or a key into diagnostics.
func (s *WANStats) LastAuthenticated(peer TrustedPeer) time.Time {
	if s != nil {
		if a, ok := s.active[peer.Node]; ok && samePair(a.peer, peer) {
			return a.at
		}
	}
	return time.Time{}
}

type publicNet struct {
	node      *Node
	socket    *net.UDPConn
	candidate netip.AddrPort
	transport *quic.Transport
	listener  *quic.Listener
	ctx       context.Context
	cancel    context.CancelFunc
	mu        sync.Mutex
	paths     map[*quic.Conn]*udpPath
	flights   map[string]chan struct{}
	stats     WANStats
	light     *lightClient
}

type udpPath struct {
	conn    *quic.Conn
	peer    TrustedPeer
	inbound bool
	anchor  bool
	seen    time.Time
	started time.Time
	active  int
	last    time.Time
}

func (n *Node) publicNet() *publicNet {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.wan
}

func (n *Node) WANStatus() *WANStats {
	w := n.publicNet()
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.stats
	s.active = make(map[string]pathObservation)
	if l := w.light; l != nil && l.link != nil && !l.link.IsClosed() {
		s.Reserved = true
		s.Observed = l.observed
		s.relays = make(map[string]pathObservation, len(l.routes))
		for id, via := range l.routes {
			s.relays[id] = via
		}
	}
	for conn, p := range w.paths {
		if conn.Context().Err() != nil {
			continue
		}
		s.Connections++
		stats := conn.ConnectionStats()
		s.Sent += stats.BytesSent
		s.Received += stats.BytesReceived
		s.Lost += stats.BytesLost
		if p.seen.After(s.active[p.peer.Node].at) {
			s.active[p.peer.Node] = pathObservation{peer: p.peer, at: p.seen}
		}
	}
	return &s
}

func (n *Node) startPublic() error {
	if n.cfg.UDPAddr == "" {
		return nil
	}
	addr, err := net.ResolveUDPAddr("udp4", n.cfg.UDPAddr)
	if err != nil {
		return err
	}
	sock, err := net.ListenUDP("udp4", addr)
	if err != nil {
		return err
	}
	ready := false
	defer func() {
		if !ready {
			_ = sock.Close()
		}
	}()
	endpoint := sock.LocalAddr().(*net.UDPAddr).AddrPort()
	if n.cfg.UDPAdvertise != "" {
		endpoint, err = parseQUICAddress(n.cfg.UDPAdvertise)
		if err != nil {
			return err
		}
	} else if n.cfg.STUNServer != "" {
		// Binding is a convenience, never a condition for starting a node.
		// A paired public endpoint can receive our dial even if STUN is down.
		if _, _, err := net.SplitHostPort(n.cfg.STUNServer); err != nil {
			return err
		}
		endpoint, err = mappedAddress(sock, n.cfg.STUNServer)
		if err != nil {
			endpoint = netip.AddrPort{}
		}
	} else if len(n.cfg.AdvertiseAddresses) > 0 {
		// Static port-forwarding uses the configured public host and UDP bind port.
		host, _, _ := net.SplitHostPort(n.cfg.AdvertiseAddresses[0])
		if ip, e := netip.ParseAddr(host); e == nil && ip.Is4() {
			endpoint = netip.AddrPortFrom(ip, endpoint.Port())
		}
	}
	if endpoint.Addr().IsUnspecified() {
		endpoint = netip.AddrPort{}
	}
	if endpoint.IsValid() {
		if _, err = parseQUICAddress(endpoint.String()); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &publicNet{node: n, socket: sock, candidate: endpoint, ctx: ctx, cancel: cancel,
		transport: &quic.Transport{Conn: sock}, paths: make(map[*quic.Conn]*udpPath), flights: make(map[string]chan struct{})}
	w.stats.OutboundOnly = !endpoint.IsValid()
	w.stats.Mapped = n.cfg.STUNServer != "" && endpoint.IsValid() && endpoint != sock.LocalAddr().(*net.UDPAddr).AddrPort()
	if path := n.cfg.LighthouseFile; path != "" {
		config, err := readLight(path)
		if err != nil {
			cancel()
			return err
		}
		w.light = &lightClient{w: w, config: config, routes: make(map[string]pathObservation), retry: make(map[string]time.Time), inbound: make(map[string]time.Time), hints: make(map[string]time.Time)}
	}
	server := &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{quicProtocol}, ClientAuth: tls.RequireAnyClientCert,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			cert, err := n.currentCertificate()
			return &cert, err
		},
		VerifyConnection: func(state tls.ConnectionState) error { _, err := n.quicPeer(state); return err }}
	w.listener, err = w.transport.Listen(server, udpConfig())
	if err != nil {
		cancel()
		_ = w.transport.Close()
		return err
	}
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		w.close()
		return c.ErrConflict
	}
	n.wan = w
	ready = true
	n.wg.Go(w.listen)
	n.wg.Go(w.reap)
	if w.light != nil {
		n.wg.Go(w.light.run)
	}
	if n.cfg.STUNServer != "" || w.stats.OutboundOnly {
		n.wg.Go(w.reconnect)
	}
	n.mu.Unlock()
	return nil
}

func udpConfig() *quic.Config {
	return &quic.Config{HandshakeIdleTimeout: 3 * time.Second, MaxIdleTimeout: 35 * time.Second,
		// Keep both directions within the QUIC minimum on asymmetric paths.
		// Small probes can succeed even when large reverse transfers stall.
		InitialPacketSize: 1200, DisablePathMTUDiscovery: true,
		KeepAlivePeriod: 12 * time.Second, MaxIncomingStreams: 32, MaxIncomingUniStreams: -1}
}
func (n *Node) stopPublic() {
	n.mu.Lock()
	w := n.wan
	n.wan = nil
	n.mu.Unlock()
	if w != nil {
		w.close()
	}
}
func (w *publicNet) close() {
	w.cancel()
	_ = w.listener.Close()
	_ = w.transport.Close()
	_ = w.socket.Close()
}

func (n *Node) quicPeer(state tls.ConnectionState) (TrustedPeer, error) {
	key, err := peerPublicKey(state, n.now())
	if err != nil {
		return TrustedPeer{}, err
	}
	p, ok := n.trust.byKey(key)
	if !ok {
		return TrustedPeer{}, c.ErrDenied
	}
	return p, nil
}
func samePair(p, q TrustedPeer) bool {
	return p.Node == q.Node && p.PairedAt.Equal(q.PairedAt) && bytes.Equal(p.PublicKey, q.PublicKey)
}
func (w *publicNet) listen() {
	for {
		conn, err := w.listener.Accept(w.ctx)
		if err != nil {
			return
		}
		_, _ = w.register(conn, nil)
	}
}

func (w *publicNet) register(conn *quic.Conn, expected *TrustedPeer) (*udpPath, error) {
	peer, err := w.node.quicPeer(conn.ConnectionState().TLS)
	if err != nil || expected != nil && !samePair(*expected, peer) {
		_ = conn.CloseWithError(1, "unpaired")
		return nil, c.ErrDenied
	}
	now := time.Now()
	p := &udpPath{conn: conn, peer: peer, last: now, started: now, seen: now, inbound: expected == nil}
	// A private own-device endpoint may have no other way back. Its public
	// partner must not tear down the only return path every idle minute.
	p.anchor = p.inbound && peer.Audience == "own-device" && peer.Subject == w.node.cfg.Subject && len(tcpCandidates(peer.Addresses)) == 0
	n := w.node
	n.mu.Lock()
	defer n.mu.Unlock()
	current, ok := n.trust.get(peer.Node)
	if n.closed || n.wan != w || !ok || !samePair(peer, current) {
		_ = conn.CloseWithError(1, "inactive")
		return nil, c.ErrDenied
	}
	w.mu.Lock()
	// Never let a late timeout on a previous NAT mapping replace the new path.
	var superseded []*udpPath
	if p.inbound {
		for _, path := range w.paths {
			if path.inbound && path.peer.Node == peer.Node {
				path.anchor = false
				superseded = append(superseded, path)
			}
		}
	}
	w.paths[conn] = p
	if expected == nil {
		w.stats.Accepted++
		for _, hint := range peer.Addresses {
			if strings.HasPrefix(hint, quicPrefix) {
				if hint != returnOnly && hint != quicPrefix+conn.RemoteAddr().String() {
					w.stats.Remapped++
				}
				break
			}
		}
	} else {
		w.stats.Dialed++
	}
	w.mu.Unlock()
	n.wg.Go(func() {
		for _, old := range superseded {
			w.retireIdle(old, 0)
		}
		w.serve(p)
	})
	return p, nil
}

func (w *publicNet) disconnect(peer string) {
	w.mu.Lock()
	if w.light != nil {
		delete(w.light.routes, peer)
		delete(w.light.retry, peer)
		delete(w.light.inbound, peer)
		delete(w.light.hints, peer)
	}
	var closed []*quic.Conn
	for conn, p := range w.paths {
		if p.peer.Node == peer {
			delete(w.paths, conn)
			closed = append(closed, conn)
		}
	}
	w.mu.Unlock()
	for _, conn := range closed {
		_ = conn.CloseWithError(1, "revoked")
	}
}

func (w *publicNet) reap() {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-w.ctx.Done():
			return
		case now := <-ticker.C:
			var closed []*quic.Conn
			w.mu.Lock()
			for conn, p := range w.paths {
				if !p.anchor && p.active == 0 && now.Sub(p.last) > time.Minute {
					delete(w.paths, conn)
					closed = append(closed, conn)
				}
			}
			w.mu.Unlock()
			for _, conn := range closed {
				_ = conn.CloseWithError(0, "idle")
			}
		}
	}
}

type udpStream struct {
	path *udpPath
	*quic.Stream
	owner   *publicNet
	finish  func()
	writeMu sync.Mutex
	closed  bool
}

func (s *udpStream) Read(buf []byte) (int, error) {
	n, err := s.Stream.Read(buf)
	if n > 0 {
		s.owner.mu.Lock()
		s.path.seen = time.Now()
		s.owner.mu.Unlock()
	}
	return n, err
}

func (s *udpStream) Write(buf []byte) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed {
		return 0, net.ErrClosed
	}
	return s.Stream.Write(buf)
}

func (s *udpStream) Close() error {
	s.finish()
	return nil
}

func (w *publicNet) wrap(p *udpPath, st *quic.Stream) *udpStream {
	w.mu.Lock()
	p.active++
	w.mu.Unlock()
	link := &udpStream{path: p, Stream: st, owner: w}
	link.finish = sync.OnceFunc(func() {
		st.CancelRead(0)
		// quic-go forbids simultaneous Write and Close. Only reset a
		// blocked write; normal replies must flush before sending FIN.
		if link.writeMu.TryLock() {
			_ = st.Close()
		} else {
			st.CancelWrite(0)
			link.writeMu.Lock()
		}
		link.closed = true
		link.writeMu.Unlock()
		w.mu.Lock()
		p.active--
		p.last = time.Now()
		w.mu.Unlock()
	})
	return link
}

// A verified connection is symmetric. In particular, the public endpoint
// never needs to dial a NAT client's possibly destination-specific STUN port.
func (w *publicNet) serve(p *udpPath) {
	defer func() {
		w.mu.Lock()
		delete(w.paths, p.conn)
		w.mu.Unlock()
		_ = p.conn.CloseWithError(0, "closed")
	}()
	for {
		st, err := p.conn.AcceptStream(w.ctx)
		if err != nil {
			return
		}
		link := w.wrap(p, st)
		w.node.wg.Go(func() {
			defer link.Close()
			deadline := time.Now().Add(w.node.cfg.RPCTimeout)
			_ = link.SetDeadline(deadline)
			var kind [1]byte
			if _, err := io.ReadFull(link, kind[:]); err != nil {
				return
			}
			current, ok := w.node.trust.get(p.peer.Node)
			if !ok || !samePair(p.peer, current) {
				return
			}
			switch kind[0] {
			case streamMux:
				_ = link.SetDeadline(time.Time{})
				w.node.acceptMux(link, current)
			case streamRPC:
				ctx, cancel := context.WithDeadline(w.ctx, deadline)
				defer cancel()
				w.node.serveRPC(ctx, current, link)
			}
		})
	}
}

func (w *publicNet) existingLocked(target TrustedPeer) *udpPath {
	var best *udpPath
	for conn, p := range w.paths {
		if conn.Context().Err() == nil && samePair(p.peer, target) && (best == nil || best.started.Before(p.started)) {
			best = p
		}
	}
	return best
}
func (w *publicNet) dial(ctx context.Context, target TrustedPeer, addr netip.AddrPort) (*udpPath, error) {
	w.mu.Lock()
	if p := w.existingLocked(target); p != nil {
		w.stats.Reused++
		w.mu.Unlock()
		return p, nil
	}
	if !addr.IsValid() {
		w.mu.Unlock()
		return nil, c.ErrOffline
	}
	if done := w.flights[target.Node]; done != nil {
		w.mu.Unlock()
		select {
		case <-done:
			w.mu.Lock()
			p := w.existingLocked(target)
			w.mu.Unlock()
			if p != nil {
				return p, nil
			}
			return nil, c.ErrOffline
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	done := make(chan struct{})
	w.flights[target.Node] = done
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		delete(w.flights, target.Node)
		close(done)
		w.mu.Unlock()
	}()
	cert, err := w.node.currentCertificate()
	if err != nil {
		return nil, err
	}
	conf := clientTLSConfig(cert)
	conf.NextProtos = []string{quicProtocol}
	conf.VerifyConnection = func(state tls.ConnectionState) error {
		current, err := w.node.quicPeer(state)
		if err != nil || !samePair(current, target) {
			return c.ErrDenied
		}
		return nil
	}
	conn, err := w.transport.Dial(ctx, net.UDPAddrFromAddrPort(addr), conf, udpConfig())
	if err != nil {
		// Both peers can initiate simultaneously. The reciprocal handshake
		// may already have reached us through the other NAT mapping.
		w.mu.Lock()
		p := w.existingLocked(target)
		w.mu.Unlock()
		if p != nil {
			return p, nil
		}
		return nil, err
	}
	return w.register(conn, &target)
}

func (w *publicNet) open(ctx context.Context, target TrustedPeer, addr netip.AddrPort, kind byte) (meshStream, error) {
	p, err := w.dial(ctx, target, addr)
	if err != nil {
		return nil, err
	}
	st, err := p.conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}
	link := w.wrap(p, st)
	if deadline, ok := ctx.Deadline(); ok {
		_ = st.SetWriteDeadline(deadline)
	}
	if _, err = link.Write([]byte{kind}); err != nil {
		_ = link.Close()
		return nil, err
	}
	_ = st.SetWriteDeadline(time.Time{})
	return link, nil
}

func quicCandidate(target TrustedPeer) (netip.AddrPort, bool) {
	for _, a := range target.Addresses {
		if strings.HasPrefix(a, quicPrefix) {
			ap, err := parseQUICAddress(a)
			if err == nil {
				return ap, true
			}
		}
	}
	return netip.AddrPort{}, false
}

func (n *Node) openDirectStream(ctx context.Context, target TrustedPeer, kind byte) (meshStream, error) {
	dst, hasUDP := quicCandidate(target)
	if !hasUDP {
		for _, a := range target.Addresses {
			if a == returnOnly {
				hasUDP = true
				break
			}
		}
	}
	if hasUDP {
		target.Addresses = tcpCandidates(target.Addresses)
	}
	// A paired legacy TCP record may now have a live QUIC path learned
	// through the encrypted relay without an address-record update.
	if w := n.publicNet(); w != nil && (hasUDP || w.light != nil && n.HasDirectPath(target.Node)) {
		budget := min(2500*time.Millisecond, n.cfg.RPCTimeout)
		if deadline, ok := ctx.Deadline(); ok && len(target.Addresses) > 0 {
			budget = min(budget, time.Until(deadline)/2)
		}
		dial, cancel := context.WithTimeout(ctx, budget)
		conn, err := w.open(dial, target, dst, kind)
		cancel()
		if err == nil {
			return conn, nil
		}
		if errors.Is(err, c.ErrDenied) {
			return nil, c.ErrDenied
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(target.Addresses) == 0 {
			return nil, fmt.Errorf("%w: QUIC connection failed: %v", c.ErrOffline, err)
		}
		w.mu.Lock()
		w.stats.Fallbacks++
		w.mu.Unlock()
	}
	if kind == streamMux {
		return n.dialPeerMux(ctx, target)
	}
	return n.dialPeer(ctx, target)
}

// When a private device changes its NAT mapping, the other end cannot
// reliably dial the old address. Keep one reachable, already paired home
// device as a return path. Other peers are reached only on demand.
func (w *publicNet) reconnect() {
	wait := time.Second
	index := 0
	for sleepContext(w.ctx, wait) == nil {
		var peer TrustedPeer
		var addr netip.AddrPort
		peers := w.node.TrustedPeers()
		for i := range peers {
			pos := (index + i) % len(peers)
			candidate := peers[pos]
			if candidate.Audience != "own-device" || candidate.Subject != w.node.cfg.Subject || len(tcpCandidates(candidate.Addresses)) == 0 {
				continue
			}
			if ap, ok := quicCandidate(candidate); ok {
				peer, addr = candidate, ap
				index = pos
				break
			}
		}
		if peer.Node == "" {
			wait = 10 * time.Second
			continue
		}
		ctx, cancel := context.WithTimeout(w.ctx, 3*time.Second)
		p, err := w.dial(ctx, peer, addr)
		cancel()
		if err != nil {
			index++
			wait = min(30*time.Second, wait*2)
			continue
		}
		wait = time.Second
		w.mu.Lock()
		p.anchor = true
		w.mu.Unlock()
		select {
		case <-w.ctx.Done():
			return
		case <-p.conn.Context().Done():
		}
	}
}

// A short, simultaneous opening attempt from the actual QUIC socket. Send
// only to signed endpoints of paired peers. This never grants task access.
func (n *Node) punch(peer TrustedPeer) {
	dst, ok := quicCandidate(peer)
	if !ok {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	w := n.wan
	if n.closed || w == nil {
		return
	}
	n.wg.Go(func() {
		for _, pause := range []time.Duration{150 * time.Millisecond, time.Second, 2 * time.Second} {
			if sleepContext(w.ctx, pause) != nil {
				return
			}
			current, ok := n.trust.get(peer.Node)
			if !ok || !samePair(current, peer) {
				return
			}
			ctx, cancel := context.WithTimeout(w.ctx, 1800*time.Millisecond)
			_, err := w.dial(ctx, peer, dst)
			cancel()
			if err == nil {
				return
			}
		}
	})
}

// A failed liveness probe should not keep an idle stale path alive until
// the long QUIC timeout. Never interrupt another stream or a replacement.
func (w *publicNet) retireIdle(p *udpPath, probes int) {
	// A pooled but idle mux stream is not an in-flight transfer. Evict only
	// sessions on this exact path, respecting outstanding stream leases.
	n := w.node
	n.sessionsMu.Lock()
	var sessions []*Session
	for sess := range n.sessions {
		if link, ok := sess.conn.(*udpStream); ok && link.path == p {
			sessions = append(sessions, sess)
		}
	}
	n.sessionsMu.Unlock()
	for _, sess := range sessions {
		_, _ = sess.CloseIfIdle()
	}
	w.mu.Lock()
	idle := p.active == probes && w.paths[p.conn] == p
	if idle {
		delete(w.paths, p.conn)
	}
	w.mu.Unlock()
	if idle {
		_ = p.conn.CloseWithError(0, "unreachable")
	}
}
