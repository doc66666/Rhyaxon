package mesh

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const (
	defaultAttempts     = 2
	defaultRetryDelay   = 150 * time.Millisecond
	defaultRPCTimeout   = 5 * time.Second
	defaultProbeTimeout = 700 * time.Millisecond
	defaultClockSkew    = time.Minute
)

// OfferPolicy decides whether this node is willing to negotiate an offered
// capability. Willingness is not an execution grant; the host still requires
// a real grant and recorded approval before calling Executor.
type OfferPolicy interface {
	Decide(context.Context, c.Principal, c.Offer) (c.Terms, error)
}

// OfferPolicyFunc adapts a function to OfferPolicy.
type OfferPolicyFunc func(context.Context, c.Principal, c.Offer) (c.Terms, error)

func (f OfferPolicyFunc) Decide(ctx context.Context, p c.Principal, offer c.Offer) (c.Terms, error) {
	return f(ctx, p, offer)
}

// Config configures one mesh node. Dir persists identity.json, peers.json and
// address-seq.json (monotonic signed address-update sequence).
// Executor is required only for receiving Send/Query and is always injected by
// the host; this package ships no default executor and never opens local files.
type Config struct {
	// Optional packet transport adapter. When nil QUIC uses the native socket directly.
	PacketAdapter func(net.PacketConn) net.PacketConn
	// AcceptOwnReply is set by the interactive same-owner enrollment flow only.
	AcceptContactReply func(Acceptance) error
	AcceptOwnReply     func(Acceptance) error
	Dir                string
	Node               string
	Subject            string
	OwnerAudience      string
	ListenAddr         string
	// AdvertiseAddresses optionally overrides the dialing candidates published
	// in invitations, signed address records and LAN discovery beacons. When
	// empty, a bound wildcard listener is expanded to local IPv4 interface
	// addresses and otherwise the bound address is used.
	AdvertiseAddresses []string
	// UDPAddr opts in to public QUIC. STUNServer, if set, discovers a
	// candidate using the actual listener socket. It never carries mesh data.
	UDPAddr, STUNServer string
	// ICEDiagnostics enables a separate comparison agent and RFC 5780 tests
	// with the operator-selected server. Empty for regular clients.
	ICEDiagnostics    string
	UDP6Addr          string   // optional same-owner IPv6 candidates alongside the IPv4 transport
	UDPAdvertise      string   // explicit reachable UDP4 endpoint, independent of TCP
	LighthouseFile    string   // optional owner-distributed rendezvous configuration
	LighthouseBackups []string // additional independent reservations in preference order
	Executor          c.Executor
	OfferPolicy       OfferPolicy
	// MuxHandler receives each authenticated multiplexed session opened by a
	// paired peer. It should call Session.Accept (usually in a loop) until the
	// session closes. Nil disables mux connections and rejects their streams.
	MuxHandler func(*Session)
	// Nil disables lending existing paths to same-owner file transfers.
	FileRelayAvailable func() bool
	// ProjectReader resolves a temporary reader's authenticated TLS key.
	// An empty ticket checks admission only. Each RPC checks its own ticket.
	// No reader is added to the paired directory or admitted to ordinary RPC.
	ProjectReader func(key []byte, ticket string) string
	// DiscoveryAddr enables a signed LAN discovery beacon on an IPv4 multicast
	// group, for example "239.255.42.99:47899". Empty disables discovery and
	// opens no UDP socket. Discovery only updates already paired peers.
	DiscoveryAddr      string
	DiscoveryInterface string
	DiscoveryInterval  time.Duration
	AddressTTL         time.Duration

	// Attempts bounds each Send/Query/Offer RPC (default 2). A retry reuses
	// the exact Request and operation ID on a fresh authenticated connection.
	Attempts     int
	RetryDelay   time.Duration
	RPCTimeout   time.Duration
	ProbeTimeout time.Duration
	ClockSkew    time.Duration
	Now          func() time.Time

	// ReplyFault is an optional fault-injection hook for tests and demonstrations.
	// It runs after the injected Executor has handled the frame and before the
	// reply is written. Returning a non-nil error closes the connection without
	// a reply, simulating a lost acknowledgement after commit. It must be safe
	// for concurrent calls when used on a serving node.
	ReplyFault func(kind string) error
}

// Node is both the contracts.Transport implementation and owner of one local
// mesh identity/listener. All Send/Query/Offer calls are safe for concurrent use.
type Node struct {
	board       contactBoard
	publicOffer string // session-only invitation under pendingMu
	cfg         Config
	identity    *Identity
	trust       *trustStore

	certMu        sync.Mutex
	cert          tls.Certificate
	certRenewAt   time.Time
	certRotations int

	addressSeqMu sync.Mutex
	addressSeq   uint64

	pendingMu      sync.Mutex
	pending        map[string]Invitation
	autoReply      map[string]bool
	contactReplies map[string]*contactReceipt

	sessionsMu sync.Mutex
	sessions   map[*Session]struct{}

	discMu sync.Mutex
	disc   *discoveryRuntime

	eventsMu    sync.RWMutex
	subscribers map[chan NodeEvent]struct{}

	mu       sync.Mutex
	wan      *publicNet
	listener net.Listener
	addr     string
	closed   bool
	conns    map[net.Conn]struct{}
	wg       sync.WaitGroup
}

var _ c.Transport = (*Node)(nil)

func NewNode(cfg Config) (*Node, error) {
	if cfg.Dir == "" {
		return nil, fmt.Errorf("%w: state directory is required", c.ErrInvalid)
	}
	if cfg.OwnerAudience == "" {
		cfg.OwnerAudience = "owner"
	}
	if err := validName("owner audience", cfg.OwnerAudience); err != nil {
		return nil, err
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = "127.0.0.1:0"
	}
	if cfg.Attempts == 0 {
		cfg.Attempts = defaultAttempts
	}
	if cfg.Attempts < 1 || cfg.Attempts > 10 {
		return nil, fmt.Errorf("%w: attempts must be between 1 and 10", c.ErrInvalid)
	}
	if cfg.RetryDelay == 0 {
		cfg.RetryDelay = defaultRetryDelay
	}
	if cfg.RetryDelay < 0 {
		return nil, fmt.Errorf("%w: negative retry delay", c.ErrInvalid)
	}
	if cfg.RPCTimeout == 0 {
		cfg.RPCTimeout = defaultRPCTimeout
	}
	if cfg.RPCTimeout < 0 {
		return nil, fmt.Errorf("%w: negative RPC timeout", c.ErrInvalid)
	}
	if cfg.UDP6Addr != "" {
		ap, err := netip.ParseAddrPort(cfg.UDP6Addr)
		if err != nil || !ap.Addr().Is6() || ap.Addr().Is4In6() || ap.Addr().Zone() != "" || (!ap.Addr().IsUnspecified() && !ap.Addr().IsLoopback() && !publicV6(ap.Addr())) || cfg.UDPAddr == "" && cfg.LighthouseFile == "" {
			return nil, fmt.Errorf("%w: IPv6 requires an IPv6 bind address and an enabled QUIC transport", c.ErrInvalid)
		}
	}
	if cfg.UDPAdvertise != "" {
		ap, err := parseQUICAddress(cfg.UDPAdvertise)
		if err != nil || cfg.STUNServer != "" {
			return nil, fmt.Errorf("%w: static UDP requires an IPv4 endpoint and no STUN", c.ErrInvalid)
		}
		// Keep the advertised port by default. Explicit port forwarding
		// may still use a different internal bind.
		if cfg.UDPAddr == "" {
			cfg.UDPAddr = fmt.Sprintf("0.0.0.0:%d", ap.Port())
			if ap.Addr().IsLoopback() {
				cfg.UDPAddr = ap.String()
			}
		}
	}
	if len(cfg.LighthouseBackups) > 0 && cfg.LighthouseFile == "" {
		return nil, fmt.Errorf("%w: backup requires a primary lighthouse", c.ErrInvalid)
	}
	cfg.LighthouseBackups = append([]string(nil), cfg.LighthouseBackups...)
	if cfg.LighthouseFile != "" {
		if cfg.UDPAddr == "" {
			cfg.UDPAddr = "0.0.0.0:0"
		}
		if cfg.ProbeTimeout == 0 {
			cfg.ProbeTimeout = 2500 * time.Millisecond
		}
	}
	if cfg.ProbeTimeout == 0 {
		cfg.ProbeTimeout = defaultProbeTimeout
	}
	if cfg.ProbeTimeout < 0 {
		return nil, fmt.Errorf("%w: negative probe timeout", c.ErrInvalid)
	}
	if cfg.ClockSkew == 0 {
		cfg.ClockSkew = defaultClockSkew
	}
	if cfg.ClockSkew < 0 || cfg.ClockSkew > 5*time.Minute {
		return nil, fmt.Errorf("%w: invalid clock skew", c.ErrInvalid)
	}
	if cfg.STUNServer != "" && cfg.UDPAddr == "" {
		return nil, fmt.Errorf("%w: STUN requires a UDP listener", c.ErrInvalid)
	}
	if err := validateDiscoveryConfig(&cfg); err != nil {
		return nil, err
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	id, err := loadOrCreateIdentity(cfg.Dir, cfg.Node, cfg.Subject)
	if err != nil {
		return nil, err
	}
	cfg.Node, cfg.Subject = id.Node, id.Subject
	trust, err := loadTrust(filepath.Join(cfg.Dir, "peers.json"))
	if err != nil {
		return nil, err
	}
	addressSeq, err := loadAddressSequence(filepath.Join(cfg.Dir, "address-seq.json"))
	if err != nil {
		return nil, err
	}
	n := &Node{
		cfg:        cfg,
		identity:   id,
		trust:      trust,
		pending:    map[string]Invitation{},
		conns:      map[net.Conn]struct{}{},
		addressSeq: addressSeq,
		sessions:   map[*Session]struct{}{},
	}
	if _, err := n.currentCertificate(); err != nil {
		return nil, err
	}
	n.restoreOffer()
	n.restoreContacts()
	n.restoreContactReplies()
	return n, nil
}

func (n *Node) now() time.Time {
	if n.cfg.Now != nil {
		return n.cfg.Now()
	}
	return time.Now()
}

// currentCertificate returns the ephemeral TLS certificate for a new
// handshake. Once the certificate enters its final six hours (or is already
// expired, or the clock moved before its validity window), it is renewed
// lazily under certMu. Renewal keeps the same long-term Ed25519 key and never
// touches the trust store, so pinned peers remain trusted while strangers are
// still rejected. Concurrent handshakes share one freshly generated cert.
func (n *Node) currentCertificate() (tls.Certificate, error) {
	now := n.now().UTC()
	n.certMu.Lock()
	defer n.certMu.Unlock()
	if leaf := n.cert.Leaf; leaf != nil && !now.Before(leaf.NotBefore) && now.Before(n.certRenewAt) {
		return n.cert, nil
	}
	cert, err := makeTLSCertificate(n.identity, now)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("mesh certificate renewal failed: %w", err)
	}
	n.cert = cert
	n.certRenewAt = cert.Leaf.NotAfter.Add(-certificateRenewBefore)
	n.certRotations++
	return cert, nil
}

// Start listens on the configured address. It does not open any other local
// service, file watcher, or application HTTP endpoint.
func (n *Node) Start() error {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return fmt.Errorf("%w: node is closed", c.ErrConflict)
	}
	if n.listener != nil {
		n.mu.Unlock()
		return fmt.Errorf("%w: node is already started", c.ErrConflict)
	}
	ln, err := net.Listen("tcp", n.cfg.ListenAddr)
	if err != nil {
		n.mu.Unlock()
		return err
	}
	n.listener = ln
	n.addr = ln.Addr().String()
	n.mu.Unlock()
	if err := n.startPublic(); err != nil {
		n.mu.Lock()
		n.listener = nil
		n.addr = ""
		_ = ln.Close()
		n.mu.Unlock()
		return err
	}
	if err := n.startDiscovery(); err != nil {
		n.stopPublic()
		n.mu.Lock()
		if n.listener == ln {
			n.listener = nil
			n.addr = ""
			_ = ln.Close()
		}
		n.mu.Unlock()
		return err
	}
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		n.stopDiscovery()
		_ = ln.Close()
		return fmt.Errorf("%w: node is closed", c.ErrConflict)
	}
	go n.acceptLoop(ln)
	n.mu.Unlock()
	return nil
}

func (n *Node) acceptLoop(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			n.mu.Lock()
			closed := n.closed
			n.mu.Unlock()
			if closed {
				return
			}
			select {
			case <-time.After(20 * time.Millisecond):
			}
			continue
		}
		n.mu.Lock()
		if n.closed {
			n.mu.Unlock()
			_ = conn.Close()
			return
		}
		n.conns[conn] = struct{}{}
		n.wg.Add(1)
		n.mu.Unlock()
		go n.serveConn(conn)
	}
}

// Addr returns the bound listener address, or "" before Start.
func (n *Node) Addr() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.addr
}

// Addresses returns the dialing candidates published for this node: explicit
// AdvertiseAddresses when configured, otherwise the bound listener address
// (expanded to local IPv4 interface addresses if the listener is a wildcard).
func (n *Node) Addresses() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	list := n.tcpAddressesLocked()
	if n.wan == nil {
		return list
	}
	// Never export a loopback control address as a NAT fallback.
	if len(list) == 1 && len(n.cfg.AdvertiseAddresses) == 0 {
		host, _, _ := net.SplitHostPort(list[0])
		if net.ParseIP(host).IsLoopback() && !n.wan.candidate.Addr().IsLoopback() {
			list = nil
		}
	}
	udp := returnOnly
	if n.wan.candidate.IsValid() {
		udp = quicPrefix + n.wan.candidate.String()
	}
	return append([]string{udp}, list[:min(7, len(list))]...)
}

func (n *Node) tcpAddressesLocked() []string {
	if len(n.cfg.AdvertiseAddresses) > 0 {
		return append([]string(nil), n.cfg.AdvertiseAddresses...)
	}
	if n.addr == "" {
		return nil
	}
	host, port, err := net.SplitHostPort(n.addr)
	if err != nil {
		return []string{n.addr}
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsUnspecified() {
		return []string{n.addr}
	}
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, raw := range addrs {
		var local net.IP
		switch v := raw.(type) {
		case *net.IPNet:
			local = v.IP
		case *net.IPAddr:
			local = v.IP
		}
		ip4 := local.To4()
		if ip4 == nil || ip4.IsLoopback() {
			continue
		}
		addr := net.JoinHostPort(ip4.String(), port)
		found := false
		for _, existing := range out {
			if existing == addr {
				found = true
				break
			}
		}
		if !found {
			out = append(out, addr)
		}
		if len(out) == 8 {
			break
		}
	}
	if len(out) == 0 {
		out = []string{net.JoinHostPort("127.0.0.1", port)}
	}
	return out
}

// TrustedPeers returns a copy of locally pinned peers for diagnostics.
func (n *Node) TrustedPeers() []TrustedPeer { return n.trust.list() }

// LocalFingerprint returns a short printable digest for out-of-band comparison.
func (n *Node) LocalFingerprint() string { return Fingerprint(n.identity.PublicKey) }

// Close stops accepting new connections, closes active RPC connections and
// waits for serving goroutines. It is safe to call more than once.
func (n *Node) Close() error {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		n.stopDiscovery()
		n.closeAllSessions()
		n.wg.Wait()
		return nil
	}
	n.closed = true
	if n.listener != nil {
		_ = n.listener.Close()
	}
	for conn := range n.conns {
		_ = conn.Close()
	}
	n.mu.Unlock()
	n.stopPublic()
	n.stopDiscovery()
	n.closeAllSessions()
	n.wg.Wait()
	return nil
}

func (n *Node) serveConn(raw net.Conn) {
	defer func() {
		_ = raw.Close()
		n.mu.Lock()
		delete(n.conns, raw)
		n.mu.Unlock()
		n.wg.Done()
	}()
	deadline := time.Now().Add(n.cfg.RPCTimeout)
	_ = raw.SetDeadline(deadline)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	cert, err := n.currentCertificate()
	if err != nil {
		return
	}
	conf := serverTLSConfig(cert)
	if n.cfg.AcceptOwnReply != nil || n.cfg.AcceptContactReply != nil {
		conf.NextProtos = append(conf.NextProtos, pairProtocol)
	}
	tlsConn := tls.Server(raw, conf)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		return
	}
	pub, err := peerPublicKey(tlsConn.ConnectionState(), n.now())
	if err != nil {
		return
	}
	if tlsConn.ConnectionState().NegotiatedProtocol == pairProtocol {
		n.receivePairReply(tlsConn, pub)
		return
	}
	peer, ok := n.trust.byKey(pub)
	if !ok {
		if n.cfg.ProjectReader != nil && tlsConn.ConnectionState().NegotiatedProtocol == muxProtocol {
			id := n.cfg.ProjectReader(pub, "")
			if id != "" && n.AllowsProjectEdge(id, pub) {
				_ = tlsConn.SetDeadline(time.Time{})
				n.acceptReader(tlsConn, TrustedPeer{Node: id, Subject: n.cfg.Subject, PublicKey: pub, Audience: "project-read"})
			}
		}
		// A stranger may finish its local view of the handshake, but it gets
		// no reply and no access to dispatch, executor, or directory state.
		return
	}
	if tlsConn.ConnectionState().NegotiatedProtocol == muxProtocol {
		_ = tlsConn.SetDeadline(time.Time{})
		n.acceptMux(tlsConn, peer)
		return
	}
	n.serveRPC(ctx, peer, tlsConn)
}

func (n *Node) serveRPC(ctx context.Context, peer TrustedPeer, conn meshStream) {
	frame, err := readFrame(conn)
	if err != nil {
		return
	}
	reply := n.dispatch(ctx, peer, frame)
	if n.cfg.ReplyFault != nil {
		if err := n.cfg.ReplyFault(frame.Kind); err != nil {
			return
		}
	}
	_ = writeReply(conn, reply)
}

func (n *Node) dispatch(ctx context.Context, peer TrustedPeer, frame wireFrame) wireReply {
	reply := wireReply{Version: uint32(c.Version), RPCID: frame.RPCID}
	fail := func(err error) wireReply {
		reply.OK = false
		reply.Error = errorCode(err)
		return reply
	}
	if frame.RPCID == "" {
		return fail(fmt.Errorf("%w: missing rpc id", c.ErrInvalid))
	}
	if frame.Version != uint32(c.Version) {
		return fail(fmt.Errorf("%w: protocol version", c.ErrUnsupported))
	}
	switch frame.Kind {
	case kindPing:
		if frame.Offer != nil || frame.Request != nil || frame.Operation != nil {
			return fail(fmt.Errorf("%w: unexpected ping body", c.ErrInvalid))
		}
		reply.OK = true
		return reply
	case kindOffer:
		if frame.Offer == nil {
			return fail(fmt.Errorf("%w: missing offer", c.ErrInvalid))
		}
		if frame.Request != nil || frame.Operation != nil || frame.TaskID != "" {
			return fail(fmt.Errorf("%w: unexpected offer body", c.ErrInvalid))
		}
		offer := *frame.Offer
		if offer.To != n.identity.Node {
			return fail(fmt.Errorf("%w: offer recipient mismatch", c.ErrDenied))
		}
		if offer.Capability == "" || offer.Scope == "" || offer.ExpiresAt.IsZero() {
			return fail(fmt.Errorf("%w: incomplete offer", c.ErrInvalid))
		}
		if !offer.ExpiresAt.After(n.now()) {
			return fail(fmt.Errorf("%w: offer expired", c.ErrInvalid))
		}
		terms := c.Terms{Willing: false}
		if n.cfg.OfferPolicy != nil {
			var err error
			p := c.Principal{Subject: peer.Subject, Node: peer.Node, Audience: peer.Audience}
			terms, err = n.cfg.OfferPolicy.Decide(ctx, p, offer)
			if err != nil {
				return fail(err)
			}
		}
		reply.OK = true
		reply.Terms = &terms
		return reply
	case kindSend:
		if frame.Request == nil {
			return fail(fmt.Errorf("%w: missing request", c.ErrInvalid))
		}
		if frame.Offer != nil || frame.Operation != nil || frame.TaskID != "" {
			return fail(fmt.Errorf("%w: unexpected send body", c.ErrInvalid))
		}
		req := *frame.Request
		if req.ProtocolVersion != uint32(c.Version) {
			return fail(fmt.Errorf("%w: request protocol version", c.ErrUnsupported))
		}
		if req.To != n.identity.Node || req.From != peer.Node {
			return fail(fmt.Errorf("%w: request endpoint mismatch", c.ErrDenied))
		}
		if req.MessageID == "" || req.TaskID == "" || req.OperationID == "" {
			return fail(fmt.Errorf("%w: incomplete request", c.ErrInvalid))
		}
		if n.cfg.Executor == nil {
			return fail(c.ErrDisabled)
		}
		p := c.Principal{Subject: peer.Subject, Node: peer.Node, TaskID: req.TaskID, Audience: peer.Audience}
		receipt, err := n.cfg.Executor.Accept(ctx, p, req)
		if err != nil {
			return fail(err)
		}
		reply.OK = true
		reply.Receipt = &receipt
		return reply
	case kindQuery:
		if frame.Operation == nil {
			return fail(fmt.Errorf("%w: missing operation", c.ErrInvalid))
		}
		if frame.Offer != nil || frame.Request != nil {
			return fail(fmt.Errorf("%w: unexpected query body", c.ErrInvalid))
		}
		op := *frame.Operation
		if op.To != n.identity.Node {
			return fail(fmt.Errorf("%w: operation recipient mismatch", c.ErrDenied))
		}
		if op.OperationID == "" || frame.TaskID == "" {
			return fail(fmt.Errorf("%w: incomplete query", c.ErrInvalid))
		}
		if n.cfg.Executor == nil {
			return fail(c.ErrDisabled)
		}
		p := c.Principal{Subject: peer.Subject, Node: peer.Node, TaskID: frame.TaskID, Audience: peer.Audience}
		receipt, err := n.cfg.Executor.Lookup(ctx, p, op)
		if err != nil {
			return fail(err)
		}
		reply.OK = true
		reply.Receipt = &receipt
		return reply
	default:
		return fail(fmt.Errorf("%w: unknown frame kind", c.ErrUnsupported))
	}
}

// Reserve time for later addresses, including when TCP succeeds but the
// handshake stalls. Redistribute unused time after a fast failure. A sole
// or final candidate keeps the caller's entire remaining budget.
func (n *Node) dialCandidate(ctx context.Context, address string, remaining int, config *tls.Config) (*tls.Conn, error) {
	if remaining > 1 {
		budget := n.cfg.RPCTimeout
		if deadline, ok := ctx.Deadline(); ok {
			budget = time.Until(deadline) / time.Duration(remaining)
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	var dialer net.Dialer
	raw, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	conn := tls.Client(raw, config)
	if err := conn.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		return nil, err
	}
	return conn, nil
}

func (n *Node) dialPeer(ctx context.Context, target TrustedPeer) (*tls.Conn, error) {
	if len(target.Addresses) == 0 {
		return nil, fmt.Errorf("%w: peer has no reachable address", c.ErrOffline)
	}
	cert, err := n.currentCertificate()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", c.ErrOffline, err)
	}
	var last error
	for i, address := range target.Addresses {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		tlsConn, err := n.dialCandidate(ctx, address, len(target.Addresses)-i, clientTLSConfig(cert))
		if err != nil {
			last = err
			continue
		}
		pub, err := peerPublicKey(tlsConn.ConnectionState(), n.now())
		if err != nil || !bytes.Equal(pub, target.PublicKey) {
			_ = tlsConn.Close()
			return nil, fmt.Errorf("%w: peer certificate does not match pinned key", c.ErrDenied)
		}
		return tlsConn, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if last == nil {
		last = errors.New("unreachable")
	}
	return nil, fmt.Errorf("%w: %v", c.ErrOffline, last)
}

var errSilentDelivery = fmt.Errorf("%w: lost QUIC path, delivery unknown", c.ErrOffline)

func (n *Node) attemptRPC(ctx context.Context, target TrustedPeer, frame wireFrame) (wireReply, error) {
	start := time.Now()
	conn, err := n.openPeerStream(ctx, target, streamRPC)
	if err != nil {
		return wireReply{}, err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	watch := watchPath(conn)
	if err := writeFrame(conn, frame); err != nil {
		if watch.retireSilent(err, 1) && frame.Kind == kindSend {
			return wireReply{}, errSilentDelivery
		}
		if errors.Is(err, ErrProtocol) {
			return wireReply{}, err
		}
		return wireReply{}, fmt.Errorf("%w: %v", c.ErrOffline, err)
	}
	reply, err := readReply(conn)
	if err == nil && reply.Version == uint32(c.Version) && reply.RPCID == frame.RPCID {
		n.observePath(target, conn, time.Since(start))
	}
	if err != nil {
		if s, ok := conn.(*udpStream); ok && frame.Kind == kindPing && ctx.Err() != context.Canceled {
			if w := n.publicNet(); w != nil {
				w.retireIdle(s.path, 1)
			}
		} else if watch.retireSilent(err, 1) && frame.Kind == kindSend {
			// A directory RPC may also carry a write. Only the caller
			// knows whether this request can safely be repeated.
			return wireReply{}, errSilentDelivery
		}
		if errors.Is(err, ErrProtocol) {
			return wireReply{}, err
		}
		return wireReply{}, fmt.Errorf("%w: %v", c.ErrOffline, err)
	}
	return reply, nil
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (n *Node) rpc(ctx context.Context, target TrustedPeer, frame wireFrame, attempts int) (wireReply, error) {
	if attempts <= 0 {
		attempts = n.cfg.Attempts
	}
	var last error
	for attempt := 0; attempt < attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return wireReply{}, err
		}
		attemptCtx, cancel := context.WithTimeout(ctx, n.cfg.RPCTimeout)
		reply, err := n.attemptRPC(attemptCtx, target, frame)
		cancel()
		if err == nil {
			if reply.Version != uint32(c.Version) || reply.RPCID != frame.RPCID {
				last = fmt.Errorf("%w: reply version or rpc id mismatch", ErrProtocol)
			} else if !reply.OK {
				return wireReply{}, errorFromCode(reply.Error)
			} else {
				return reply, nil
			}
		} else {
			if errors.Is(err, c.ErrDenied) || errors.Is(err, ErrProtocol) {
				return wireReply{}, err
			}
			last = err
		}
		if ctx.Err() != nil {
			return wireReply{}, ctx.Err()
		}
		if errors.Is(last, errSilentDelivery) {
			return wireReply{}, last
		}
		if attempt+1 < attempts {
			if err := sleepContext(ctx, n.cfg.RetryDelay); err != nil {
				return wireReply{}, err
			}
		}
	}
	if last == nil {
		last = fmt.Errorf("%w: unreachable", c.ErrOffline)
	}
	if errors.Is(last, ErrProtocol) {
		return wireReply{}, last
	}
	// A dial/read failure after retries is an offline/unknown-delivery outcome.
	// The caller must Query the original operation before inferring failure.
	return wireReply{}, fmt.Errorf("%w: %v", c.ErrOffline, last)
}

func newRPCID() (string, error) {
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return "", err
	}
	return hex.EncodeToString(id), nil
}

func (n *Node) checkLocal(p c.Principal, requireTask bool) error {
	if p.Node != n.identity.Node || p.Subject != n.identity.Subject || p.Audience == "" {
		return fmt.Errorf("%w: caller is not the local authenticated principal", c.ErrDenied)
	}
	if requireTask && p.TaskID == "" {
		return fmt.Errorf("%w: task id is required", c.ErrInvalid)
	}
	return nil
}

func (n *Node) target(node string) (TrustedPeer, error) {
	if node == n.identity.Node {
		return TrustedPeer{}, fmt.Errorf("%w: local node cannot use the remote RPC path", c.ErrInvalid)
	}
	peer, ok := n.trust.get(node)
	if !ok {
		return TrustedPeer{}, fmt.Errorf("%w: peer is not paired", c.ErrDenied)
	}
	return peer, nil
}

// Offer sends a scoped capability offer and returns the peer's non-binding
// willingness terms. It never sends file bytes, arguments, or a grant.
func (n *Node) Offer(ctx context.Context, p c.Principal, offer c.Offer) (c.Terms, error) {
	if err := n.checkLocal(p, false); err != nil {
		return c.Terms{}, err
	}
	if offer.Capability == "" || offer.Scope == "" || offer.ExpiresAt.IsZero() {
		return c.Terms{}, fmt.Errorf("%w: incomplete offer", c.ErrInvalid)
	}
	if !offer.ExpiresAt.After(n.now()) {
		return c.Terms{}, fmt.Errorf("%w: offer expired", c.ErrInvalid)
	}
	target, err := n.target(offer.To)
	if err != nil {
		return c.Terms{}, err
	}
	rpcID, err := newRPCID()
	if err != nil {
		return c.Terms{}, err
	}
	frame := wireFrame{Version: uint32(c.Version), RPCID: rpcID, Kind: kindOffer, Offer: &offer}
	reply, err := n.rpc(ctx, target, frame, n.cfg.Attempts)
	if err != nil {
		return c.Terms{}, err
	}
	if reply.Terms == nil {
		return c.Terms{}, fmt.Errorf("%w: offer reply missing terms", ErrProtocol)
	}
	return *reply.Terms, nil
}

// Send delivers one structured request to an already paired node and returns
// the executor's receipt. Transport failures are retried only by resending
// the exact same Request (same MessageID and operationId). If delivery remains
// unknown, it returns an error matching contracts.ErrOffline; it never reports
// a write as failed, and the caller must Query or resend the same operation.
func (n *Node) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if err := n.checkLocal(p, true); err != nil {
		return c.Receipt{}, err
	}
	if r.ProtocolVersion != uint32(c.Version) {
		return c.Receipt{}, fmt.Errorf("%w: request protocol version", c.ErrUnsupported)
	}
	if r.From != p.Node || r.TaskID != p.TaskID {
		return c.Receipt{}, fmt.Errorf("%w: request does not match the local principal", c.ErrDenied)
	}
	if r.MessageID == "" || r.OperationID == "" || r.To == "" {
		return c.Receipt{}, fmt.Errorf("%w: incomplete request", c.ErrInvalid)
	}
	target, err := n.target(r.To)
	if err != nil {
		return c.Receipt{}, err
	}
	rpcID, err := newRPCID()
	if err != nil {
		return c.Receipt{}, err
	}
	frame := wireFrame{Version: uint32(c.Version), RPCID: rpcID, Kind: kindSend, Request: &r}
	reply, err := n.rpc(ctx, target, frame, n.cfg.Attempts)
	if err != nil {
		return c.Receipt{}, err
	}
	if reply.Receipt == nil {
		return c.Receipt{}, fmt.Errorf("%w: send reply missing receipt", ErrProtocol)
	}
	return *reply.Receipt, nil
}

// Query asks the receiver for the stored receipt of an operation. The
// TaskID of p scopes the lookup and is checked by the injected executor.
func (n *Node) Query(ctx context.Context, p c.Principal, op c.Operation) (c.Receipt, error) {
	if err := n.checkLocal(p, true); err != nil {
		return c.Receipt{}, err
	}
	if op.OperationID == "" || op.To == "" {
		return c.Receipt{}, fmt.Errorf("%w: incomplete operation", c.ErrInvalid)
	}
	target, err := n.target(op.To)
	if err != nil {
		return c.Receipt{}, err
	}
	rpcID, err := newRPCID()
	if err != nil {
		return c.Receipt{}, err
	}
	frame := wireFrame{Version: uint32(c.Version), RPCID: rpcID, Kind: kindQuery, TaskID: p.TaskID, Operation: &op}
	reply, err := n.rpc(ctx, target, frame, n.cfg.Attempts)
	if err != nil {
		return c.Receipt{}, err
	}
	if reply.Receipt == nil {
		return c.Receipt{}, fmt.Errorf("%w: query reply missing receipt", ErrProtocol)
	}
	return *reply.Receipt, nil
}
