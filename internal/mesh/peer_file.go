package mesh

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// The two wire roles are intentionally distinct: a delivery can terminate only
// at the named producer. No dial address, arbitrary next hop or chain is accepted.
const (
	streamPeerRequest  byte = 4
	streamPeerDelivery byte = 5
	streamOwnRequest   byte = 6
	streamOwnDelivery  byte = 7
	peerRPCProtocol         = "rhyaxon-peer-call/v1"
	peerFileProtocol        = "rhyaxon-peer-file/v1"
	maxForwardedFiles       = 2
)

func (n *Node) sibling(p TrustedPeer) bool {
	return p.Audience == "own-device" && p.Subject == n.cfg.Subject && p.Node != n.cfg.Node
}

// Existing authenticated QUIC only. Never dial or fall back inside a circuit.
func (w *publicNet) fileLeg(ctx context.Context, peer TrustedPeer, kind byte, key ed25519.PublicKey) (*udpStream, error) {
	w.mu.Lock()
	p := w.existingLocked(peer)
	w.mu.Unlock()
	if p == nil || len(key) != ed25519.PublicKeySize {
		return nil, c.ErrOffline
	}
	stream, err := p.conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}
	link := w.wrap(p, stream)
	if d, ok := ctx.Deadline(); ok {
		_ = link.SetDeadline(d)
	}
	if _, err = link.Write(append([]byte{kind}, key...)); err != nil {
		link.Close()
		return nil, err
	}
	return link, nil
}

func (w *publicNet) filePeer(src *udpStream, via TrustedPeer) (TrustedPeer, bool) {
	var key [ed25519.PublicKeySize]byte
	if !w.node.sibling(via) {
		return TrustedPeer{}, false
	}
	if _, err := io.ReadFull(src, key[:]); err != nil {
		return TrustedPeer{}, false
	}
	peer, ok := w.node.trust.byKey(key[:])
	return peer, ok && peer.Node != via.Node && w.node.sibling(peer)
}

func (w *publicNet) forwardFile(src *udpStream, from TrustedPeer, rpc bool) {
	to, ok := w.filePeer(src, from)
	if !ok || w.node.cfg.FileRelayAvailable == nil {
		return
	}
	available := w.node.cfg.FileRelayAvailable()
	w.mu.Lock()
	if !available || w.forwarding >= maxForwardedFiles {
		w.stats.PeerBusy++
		w.mu.Unlock()
		return
	}
	w.forwarding++
	w.stats.PeerPeak = max(w.stats.PeerPeak, w.forwarding)
	w.mu.Unlock()
	defer func() { w.mu.Lock(); w.forwarding--; w.mu.Unlock() }()
	ctx, cancel := context.WithTimeout(w.ctx, time.Second)
	defer cancel()
	kind := streamPeerDelivery
	if rpc {
		kind = streamOwnDelivery
	}
	dst, err := w.fileLeg(ctx, to, kind, from.PublicKey)
	if err != nil {
		return
	}
	_ = dst.SetDeadline(time.Time{})
	_ = src.SetDeadline(time.Time{})
	// Forward only opaque records. Bound both directions and release both
	// legs on the first terminal event, including revocation or shutdown.
	w.mu.Lock()
	w.stats.PeerCircuits++
	w.mu.Unlock()
	// A lost leg can strand both readers while QUIC waits for a long
	// transport timeout. Reclaim the slot even when neither peer can FIN.
	start := time.Now()
	hard := time.NewTimer(3 * time.Minute)
	defer hard.Stop()
	idle := time.NewTicker(3 * time.Second)
	defer idle.Stop()
	var last atomic.Int64
	done := make(chan struct{}, 2)
	copyLeg := func(out, in *udpStream, limit int64) {
		sink := countForward(func(buf []byte) (int, error) {
			n, err := out.Write(buf)
			if n > 0 {
				last.Store(int64(time.Since(start)))
				w.mu.Lock()
				w.stats.PeerBytes += uint64(n)
				w.mu.Unlock()
			}
			return n, err
		})
		_, _ = io.Copy(sink, io.LimitReader(in, limit))
		done <- struct{}{}
	}
	go copyLeg(dst, src, 2<<20)
	go copyLeg(src, dst, 72<<20)
	outstanding := 2
	for {
		select {
		case <-done:
			outstanding--
		case <-hard.C:
		case <-w.ctx.Done():
		case <-idle.C:
			if time.Since(start)-time.Duration(last.Load()) < 6*time.Second {
				continue
			}
		}
		_ = src.Close()
		_ = dst.Close()
		for range outstanding {
			<-done
		}
		return
	}
}

type countForward func([]byte) (int, error)

func (f countForward) Write(buf []byte) (int, error) { return f(buf) }

// TLS authenticates the original endpoints independently of the forwarding
// device. A new ALPN and mux admission restrict the channel to artifact pulls.
type peerFile struct {
	*tls.Conn
	leg *udpStream
	rpc bool
}

func (p *peerFile) Close() error          { return p.leg.Close() }
func (s *udpStream) LocalAddr() net.Addr  { return net.UDPAddrFromAddrPort(s.path.bound) }
func (s *udpStream) RemoteAddr() net.Addr { return net.UDPAddrFromAddrPort(s.path.endpoint()) }

func (n *Node) fileTLS(ctx context.Context, link *udpStream, peer TrustedPeer, server, rpc bool) (*peerFile, error) {
	cert, err := n.currentCertificate()
	if err != nil {
		return nil, err
	}
	cfg, wrap := clientTLSConfig(cert), tls.Client
	if server {
		cfg, wrap = serverTLSConfig(cert), tls.Server
	}
	proto := peerFileProtocol
	if rpc {
		proto = peerRPCProtocol
	}
	cfg.NextProtos = []string{proto}
	cfg.VerifyConnection = func(state tls.ConnectionState) error {
		actual, err := n.quicPeer(state)
		if err != nil || !samePair(actual, peer) || !n.sibling(actual) || state.NegotiatedProtocol != proto {
			return c.ErrDenied
		}
		return nil
	}
	secure := wrap(link, cfg)
	if err = secure.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	_ = secure.SetDeadline(time.Time{})
	return &peerFile{secure, link, rpc}, nil
}

func (w *publicNet) receiveFile(link *udpStream, via TrustedPeer, rpc bool) {
	peer, ok := w.filePeer(link, via)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(w.ctx, 2*time.Second)
	defer cancel()
	conn, err := w.node.fileTLS(ctx, link, peer, true, rpc)
	if err != nil {
		return
	}
	w.node.acceptMux(conn, peer)
}

// DialPeerFile borrows two already-open legs for one pull. Pin epochs for
// both the file owner and helper are rechecked after the TLS handshake.
func (n *Node) DialPeerFile(ctx context.Context, target, helper string) (*Session, error) {
	return n.dialSibling(ctx, target, helper, false)
}
func (n *Node) DialPeerCall(ctx context.Context, target, helper string) (*Session, error) {
	return n.dialSibling(ctx, target, helper, true)
}
func (n *Node) dialSibling(ctx context.Context, target, helper string, rpc bool) (*Session, error) {
	w := n.publicNet()
	if w == nil {
		return nil, c.ErrOffline
	}
	to, ok := n.trust.get(target)
	via, known := n.trust.get(helper)
	if !ok || !known || target == helper || !n.sibling(to) || !n.sibling(via) {
		return nil, c.ErrDenied
	}
	call, cancel := context.WithCancel(ctx)
	if _, ok := ctx.Deadline(); !ok {
		cancel()
		call, cancel = context.WithTimeout(ctx, 2*time.Second)
	}
	defer cancel()
	kind := streamPeerRequest
	if rpc {
		kind = streamOwnRequest
	}
	link, err := w.fileLeg(call, via, kind, to.PublicKey)
	if err != nil {
		return nil, err
	}
	conn, err := n.fileTLS(call, link, to, false, rpc)
	if err != nil {
		link.Close()
		return nil, err
	}
	current, ok := n.trust.get(helper)
	if !ok || !samePair(current, via) {
		link.Close()
		return nil, c.ErrDenied
	}
	s := newSession(n, conn, to, false)
	if err = n.trackSession(s); err != nil {
		link.Close()
		return nil, err
	}
	return s, nil
}

func (s *Session) fileAllowed(o c.StreamOpen, incoming bool) bool {
	if _, ok := s.conn.(*peerFile); !ok {
		return true
	}
	if p := s.conn.(*peerFile); p.rpc {
		if o.Kind != c.StreamControl && o.Kind != c.StreamEvents {
			return false
		}
		if incoming != s.server {
			return false
		}
		from, to := s.localNode, s.peer.Node
		if s.server {
			from, to = to, from
		}
		return strings.HasPrefix(o.StreamID, "rpc/") && o.From == from && o.To == to || strings.HasPrefix(o.StreamID, "reply/") && o.From == to && o.To == from
	}
	return s.server == incoming && o.Kind == c.StreamArtifact && (s.server && o.From == s.localNode && o.To == s.peer.Node ||
		!s.server && o.From == s.peer.Node && o.To == s.localNode)
}
