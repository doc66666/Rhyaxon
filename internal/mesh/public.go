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
	"slices"
	"strings"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/pion/stun/v4"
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
	Migrations      uint64   `json:"migrations,omitempty"`
	MigrationMisses uint64   `json:"migrationMisses,omitempty"`
	PeerCircuits    uint64   `json:"peerCircuits,omitempty"`
	PeerActive      int      `json:"peerActive,omitempty"`
	PeerPeak        int      `json:"peerPeak,omitempty"`
	PeerBytes       uint64   `json:"peerBytes,omitempty"`
	PeerBusy        uint64   `json:"peerBusy,omitempty"`
	ICE             ICEStats `json:"ice"`
	IPv6Ready       bool     `json:"ipv6Ready,omitempty"`
	IPv6Connections int      `json:"ipv6Connections,omitempty"`
	IPv6Attempts    uint64   `json:"ipv6Attempts,omitempty"`
	IPv6Success     uint64   `json:"ipv6Success,omitempty"`
	IPv6CheckSent   uint64   `json:"ipv6CheckSent,omitempty"`
	IPv6CheckSeen   uint64   `json:"ipv6CheckSeen,omitempty"`
	IPv6Timeouts    uint64   `json:"ipv6Timeouts,omitempty"`
	IPv4CheckSent   uint64   `json:"ipv4CheckSent,omitempty"`
	IPv4CheckSeen   uint64   `json:"ipv4CheckSeen,omitempty"`
	PeerReflexive   uint64   `json:"peerReflexive,omitempty"`
	ReflexiveWins   uint64   `json:"reflexiveWins,omitempty"`
	OutboundOnly    bool     `json:"outboundOnly"`
	Mapped          bool     `json:"mapped"`
	Connections     int      `json:"connections"`
	Accepted        uint64   `json:"accepted"`
	Dialed          uint64   `json:"dialed"`
	Reused          uint64   `json:"reused"`
	Remapped        uint64   `json:"remapped"`
	Fallbacks       uint64   `json:"tcpFallbacks"`
	// Current QUIC paths only, including framing and retransmissions.
	Sent              uint64             `json:"sent"`
	Received          uint64             `json:"received"`
	Lost              uint64             `json:"lost"`
	Lighthouses       []LighthouseStatus `json:"lighthouses,omitempty"`
	RelaySwitches     uint64             `json:"relaySwitches,omitempty"`
	Reserved          bool               `json:"reserved,omitempty"`
	Observed          bool               `json:"observed,omitempty"`
	Reservations      uint64             `json:"reservations,omitempty"`
	Renewals          uint64             `json:"renewals,omitempty"`
	LateRenewals      uint64             `json:"lateRenewals,omitempty"`
	RelayStreams      uint64             `json:"relayStreams,omitempty"`
	SyncAttempts      uint64             `json:"syncAttempts,omitempty"`
	SyncTimeouts      uint64             `json:"syncTimeouts,omitempty"`
	SyncSuccess       uint64             `json:"syncSuccess,omitempty"`
	ReverseWins       uint64             `json:"reverseWins,omitempty"`
	DialTimeouts      uint64             `json:"dialTimeouts,omitempty"`
	PathTrials        uint64             `json:"pathTrials,omitempty"`
	PathPromotions    uint64             `json:"pathPromotions,omitempty"`
	PathRollbacks     uint64             `json:"pathRollbacks,omitempty"`
	InteractiveRelays uint64             `json:"interactiveRelays,omitempty"`
	BackoffHits       uint64             `json:"backoffHits,omitempty"`
	Retired           uint64             `json:"retired,omitempty"`
	tcpOutbound       map[string]pathObservation
	relays            map[string]pathObservation
	active            map[string]pathObservation
	probes            map[string]probeSummary
}

type probeSummary struct {
	peer               TrustedPeer
	attempts, timeouts uint64
	family             string
}

// DirectEvidence is local to a trust epoch. Never expose addresses or infer a
// remote network type from a failed handshake.
func (s *WANStats) DirectEvidence(p TrustedPeer) (string, uint64, uint64) {
	if s != nil {
		if e, ok := s.probes[p.Node]; ok && samePair(e.peer, p) {
			return e.family, e.attempts, e.timeouts
		}
	}
	return "", 0, 0
}

func (w *publicNet) countSync(p TrustedPeer, timeout bool) {
	if w.probes == nil {
		w.probes = make(map[string]probeSummary)
	}
	v := w.probes[p.Node]
	if !samePair(v.peer, p) {
		v = probeSummary{peer: p}
	}
	if timeout {
		v.timeouts++
	} else {
		v.attempts++
	}
	w.probes[p.Node] = v
}

type pathObservation struct {
	peer TrustedPeer
	at   time.Time
}

// LastOutboundTCP is directional display evidence, not a liveness signal.
func (s *WANStats) LastOutboundTCP(peer TrustedPeer) time.Time {
	if s != nil {
		if a, ok := s.tcpOutbound[peer.Node]; ok && samePair(a.peer, peer) && a.peer.AddressSeq == peer.AddressSeq && slices.Equal(a.peer.Addresses, peer.Addresses) {
			return a.at
		}
	}
	return time.Time{}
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
	trials     map[string]*pathTrial
	measuring  int
	forwarding int
	labUntil   time.Time
	ice        iceState
	v6         *ipv6PathService
	node       *Node
	socket     *net.UDPConn
	candidate  netip.AddrPort
	transport  *quic.Transport
	listener   *quic.Listener
	ctx        context.Context
	cancel     context.CancelFunc
	mu         sync.Mutex
	paths      map[*quic.Conn]*udpPath
	flights    map[dialKey]*dialFlight
	checks     map[string][]*pathCheck
	tokens     map[checkToken]*pathCheck
	routes     map[string]routeMemory
	stats      WANStats
	probes     map[string]probeSummary
	lights     []*lightClient
	ready      chan struct{}
	preferred  map[string]*lightClient
}

type udpPath struct {
	destination, bound netip.AddrPort
	migrations         uint64
	conn               *quic.Conn
	peer               TrustedPeer
	inbound            bool
	anchor             bool
	draining           bool
	seen               time.Time
	started            time.Time
	active             int
	last               time.Time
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
	s.PeerActive = w.forwarding
	s.probes = make(map[string]probeSummary, len(w.probes))
	for k, v := range w.probes {
		s.probes[k] = v
	}
	s.active = make(map[string]pathObservation)
	for id, r := range w.routes {
		if !r.outboundTCP.IsZero() {
			if s.tcpOutbound == nil {
				s.tcpOutbound = make(map[string]pathObservation)
			}
			s.tcpOutbound[id] = pathObservation{peer: r.peer, at: r.outboundTCP}
		}
	}
	if len(w.lights) > 0 {
		s.relays = make(map[string]pathObservation)
		for i, l := range w.lights {
			online := l.currentLocked() != nil
			s.Lighthouses = append(s.Lighthouses, LighthouseStatus{Index: i + 1, Reserved: online, Observed: online && l.observed, RelayStreams: l.streams})
			if !online {
				continue
			}
			s.Reserved = true
			s.Observed = s.Observed || l.observed
			for id, via := range l.routes {
				if via.at.After(s.relays[id].at) {
					s.relays[id] = via
				}
			}
		}
	}
	for conn, p := range w.paths {
		if conn.Context().Err() != nil || p.draining {
			continue
		}
		s.Connections++
		if p.endpoint().Addr().Is6() {
			s.IPv6Connections++
		}
		stats := conn.ConnectionStats()
		s.Sent += stats.BytesSent
		s.Received += stats.BytesReceived
		s.Lost += stats.BytesLost
		if p.seen.After(s.active[p.peer.Node].at) {
			s.active[p.peer.Node] = pathObservation{peer: p.peer, at: p.seen}
			v := s.probes[p.peer.Node]
			if !samePair(v.peer, p.peer) {
				v = probeSummary{peer: p.peer}
			}
			v.family = "IPv4"
			if p.endpoint().Addr().Is6() {
				v.family = "IPv6"
			}
			s.probes[p.peer.Node] = v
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
	var packets net.PacketConn = sock
	if n.cfg.PacketAdapter != nil {
		packets = n.cfg.PacketAdapter(sock)
	}
	w := &publicNet{node: n, socket: sock, candidate: endpoint, ctx: ctx, cancel: cancel,
		transport: &quic.Transport{Conn: packets}, paths: make(map[*quic.Conn]*udpPath),
		flights: make(map[dialKey]*dialFlight), routes: make(map[string]routeMemory)}
	w.stats.OutboundOnly = !endpoint.IsValid()
	w.stats.Mapped = n.cfg.STUNServer != "" && endpoint.IsValid() && endpoint != sock.LocalAddr().(*net.UDPAddr).AddrPort()
	if n.cfg.ICEDiagnostics != "" {
		w.labUntil = time.Now().Add(TrialWindow)
	}
	if n.cfg.LighthouseFile != "" {
		if err := w.configureLights(append([]string{n.cfg.LighthouseFile}, n.cfg.LighthouseBackups...)); err != nil {
			cancel()
			return err
		}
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
	if n.cfg.UDP6Addr != "" {
		w.v6 = openIPv6(n.cfg.UDP6Addr, server.Clone())
		w.stats.IPv6Ready = w.v6 != nil
	}
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		w.close()
		return c.ErrConflict
	}
	n.wan = w
	ready = true
	n.wg.Go(func() { w.listen(w.listener) })
	if len(w.lights) != 0 {
		n.wg.Go(func() { w.readChecks(w.transport, false) })
		if w.v6 != nil {
			n.wg.Go(func() { w.readChecks(w.v6.transport, true) })
		}
	}
	if w.v6 != nil {
		n.wg.Go(func() { w.listen(w.v6.listener) })
	}
	n.wg.Go(w.reap)
	for _, l := range w.lights {
		n.wg.Go(l.run)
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
	if w.v6 != nil {
		w.v6.close()
	}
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
func (w *publicNet) listen(listener *quic.Listener) {
	for {
		conn, err := listener.Accept(w.ctx)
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
	dst := conn.RemoteAddr().(*net.UDPAddr).AddrPort()
	bind := conn.LocalAddr().(*net.UDPAddr).AddrPort()
	var source netip.Addr
	monitor := expected != nil && bind.Addr().IsUnspecified() && !dst.Addr().IsLoopback()
	if monitor {
		source = routeSource(dst)
	}
	p := &udpPath{conn: conn, destination: dst, bound: bind, peer: peer, last: now, started: now, seen: now, inbound: expected == nil}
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
	// An authenticated incoming path is already bidirectional. Do not
	// wait for a stale, destination-specific mapping to time out.
	for key, f := range w.flights {
		if key.node == peer.Node && samePair(f.peer, peer) {
			f.cancel()
		}
	}
	delete(w.trials, peer.Node)
	delete(w.routes, peer.Node)
	w.finishChecks(peer.Node, now)
	if conn.RemoteAddr().(*net.UDPAddr).AddrPort().Addr().Is6() {
		w.stats.IPv6Success++
	}
	if w.v6 != nil {
		delete(w.v6.gates, peer.Node)
	}
	for _, l := range w.lights {
		delete(l.retry, peer.Node)
		delete(l.inbound, peer.Node)
	}
	if !p.inbound {
		w.routes[peer.Node] = routeMemory{peer: peer, verified: conn.RemoteAddr().(*net.UDPAddr).AddrPort(), until: now.Add(5 * time.Minute)}
	}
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
	if monitor {
		n.wg.Go(func() { w.watchSource(p, source) })
	}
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
	delete(w.trials, peer)
	delete(w.routes, peer)
	delete(w.probes, peer)
	w.ice.forget(peer)
	w.clearChecks(peer)
	if w.v6 != nil {
		delete(w.v6.gates, peer)
	}
	for k, f := range w.flights {
		if k.node == peer {
			f.cancel()
			delete(w.flights, k)
		}
	}
	delete(w.preferred, peer)
	for _, l := range w.lights {
		delete(l.routes, peer)
		delete(l.retry, peer)
		delete(l.inbound, peer)
		delete(l.hints, peer)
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
			for id, list := range w.checks {
				if !now.Before(list[0].expires) {
					w.clearChecks(id)
				}
			}
			for conn, p := range w.paths {
				if !p.anchor && p.active == 0 && (now.Sub(p.last) > time.Minute || p.draining && now.Sub(p.last) > 5*time.Second) {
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

// DeliveryPath describes this particular session. A concurrent ICE promotion
// can change WANStatus without moving a transfer already using the relay.
// Do not expose peer addresses or infer the active path from global counters.
func (s *Session) DeliveryPath() string {
	switch v := s.conn.(type) {
	case *peerFile:
		return "peer"
	case *relayed:
		return "relay"
	case *udpStream:
		if v.path.endpoint().Addr().Unmap().Is6() {
			return "quic6"
		}
		return "quic4"
	case *tls.Conn:
		return "tcp"
	default:
		return "unknown"
	}
}

// A NAT mapping can disappear while QUIC still accepts local writes. Count
// return traffic on this connection, including transport ACKs. Waiting for
// a slow executor or sharing the path with a file transfer is not an outage.
type pathWatch struct {
	link     *udpStream
	start    time.Time
	received uint64
}

func watchPath(conn meshStream) pathWatch {
	if link, ok := conn.(*udpStream); ok {
		return pathWatch{link, time.Now(), link.path.conn.ConnectionStats().PacketsReceived}
	}
	return pathWatch{}
}

func (p pathWatch) retireSilent(err error, probes int) bool {
	var timeout net.Error
	if p.link == nil || time.Since(p.start) < 300*time.Millisecond || !errors.As(err, &timeout) || !timeout.Timeout() {
		return false
	}
	path := p.link.path
	if path.conn.ConnectionStats().PacketsReceived != p.received {
		return false
	}
	p.link.owner.retireIdle(path, probes)
	return true
}

// Draining reports that new leases should use a different transport.
// Existing leases still own their streams until the callers release them.
func (s *Session) Draining() bool {
	if r, ok := s.conn.(*relayed); ok {
		// The other endpoint can notice a lost circuit first. Its new
		// authenticated relay is usable even before our own heartbeat
		// times out. Do not disrupt any outstanding leases here.
		w := r.client.w
		w.mu.Lock()
		defer w.mu.Unlock()
		other := w.preferred[r.peer.Node]
		return r.session.IsClosed() || other != nil && other != r.client && other.currentLocked() != nil
	}
	link, ok := s.conn.(*udpStream)
	if !ok {
		return false
	}
	link.owner.mu.Lock()
	defer link.owner.mu.Unlock()
	return link.path.draining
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
			case streamPeerRequest, streamOwnRequest:
				w.forwardFile(link, current, kind[0] == streamOwnRequest)
			case streamPeerDelivery, streamOwnDelivery:
				w.receiveFile(link, current, kind[0] == streamOwnDelivery)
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
		if !p.draining && conn.Context().Err() == nil && samePair(p.peer, target) && (best == nil || best.started.Before(p.started)) {
			best = p
		}
	}
	return best
}

// QUIC may expire its handshake timer before the caller deadline.
func dialTimedOut(err error) bool {
	var timeout net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout()
}
func (w *publicNet) dial(ctx context.Context, target TrustedPeer, addr netip.AddrPort) (*udpPath, error) {
	return w.dialFrom(ctx, target, addr, nil)
}
func (w *publicNet) dialFrom(ctx context.Context, target TrustedPeer, addr netip.AddrPort, alternate *ipv6PathService) (_ *udpPath, dialErr error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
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
	key := dialKey{node: target.Node, addr: addr}
	if alternate != nil && addr.Addr().Is6() {
		key.localPort = alternate.bound.Port()
	}
	if f := w.flights[key]; f != nil && samePair(f.peer, target) {
		w.mu.Unlock()
		select {
		case <-f.done:
			if errors.Is(f.err, c.ErrDenied) {
				return nil, c.ErrDenied
			}
			w.mu.Lock()
			p := w.existingLocked(target)
			w.mu.Unlock()
			if p != nil {
				return p, nil
			}
			if f.err != nil {
				return nil, f.err
			}
			return nil, c.ErrOffline
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	dialCtx, cancel := context.WithCancel(ctx)
	f := &dialFlight{peer: target, done: make(chan struct{}), cancel: cancel}
	w.flights[key] = f
	w.mu.Unlock()
	defer func() {
		cancel()
		w.mu.Lock()
		if w.flights[key] == f {
			delete(w.flights, key)
		}
		f.err = dialErr
		close(f.done)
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
	transport := w.transport
	if addr.Addr().Is6() {
		if w.v6 == nil {
			return nil, c.ErrOffline
		}
		transport = w.v6.transport
		if alternate != nil {
			transport = alternate.transport
		}
	}
	conn, err := transport.Dial(dialCtx, net.UDPAddrFromAddrPort(addr), conf, udpConfig())
	if err != nil {
		if errors.Is(err, c.ErrDenied) {
			return nil, c.ErrDenied
		}
		w.mu.Lock()
		p := w.existingLocked(target)
		if p != nil && p.inbound {
			w.stats.ReverseWins++
		}
		if p == nil && dialTimedOut(err) {
			w.stats.DialTimeouts++
		}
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
			if candidate.Audience != "own-device" || candidate.Subject != w.node.cfg.Subject {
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
		if !p.draining {
			p.anchor = true
		}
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

// Stop assigning new work to a failed or superseded path. A live
// transfer may finish on that path; its replacement is independent.
func (w *publicNet) retireIdle(p *udpPath, probes int) {
	w.mu.Lock()
	if w.paths[p.conn] != p || p.draining {
		w.mu.Unlock()
		return
	}
	p.draining = true
	p.anchor = false
	w.stats.Retired++
	w.mu.Unlock()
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
