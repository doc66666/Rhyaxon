package mesh

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"io"
	"net"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// The two wire roles are intentionally distinct: a delivery can terminate only
// at the named producer. No dial address, arbitrary next hop or chain is accepted.
const (
	streamPeerRequest  byte = 4
	streamPeerDelivery byte = 5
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

func (w *publicNet) forwardFile(src *udpStream, from TrustedPeer) {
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
	dst, err := w.fileLeg(ctx, to, streamPeerDelivery, from.PublicKey)
	if err != nil {
		return
	}
	defer dst.Close()
	// Forward only opaque records. Bound both directions and release both
	// legs on the first terminal event, including revocation or shutdown.
	until := time.Now().Add(3 * time.Minute)
	_ = src.SetDeadline(until)
	_ = dst.SetDeadline(until)
	w.mu.Lock()
	w.stats.PeerCircuits++
	w.mu.Unlock()
	done := make(chan int64, 2)
	copyLeg := func(out, in *udpStream, limit int64) {
		n, _ := io.Copy(out, io.LimitReader(in, limit))
		done <- n
	}
	go copyLeg(dst, src, 2<<20)
	go copyLeg(src, dst, 72<<20)
	first := <-done
	_ = dst.SetDeadline(time.Now())
	_ = src.SetDeadline(time.Now())
	total := first + <-done
	w.mu.Lock()
	w.stats.PeerBytes += uint64(total)
	w.mu.Unlock()
}

// TLS authenticates the original endpoints independently of the forwarding
// device. A new ALPN and mux admission restrict the channel to artifact pulls.
type peerFile struct {
	*tls.Conn
	leg *udpStream
}

func (p *peerFile) Close() error          { return p.leg.Close() }
func (s *udpStream) LocalAddr() net.Addr  { return net.UDPAddrFromAddrPort(s.path.bound) }
func (s *udpStream) RemoteAddr() net.Addr { return net.UDPAddrFromAddrPort(s.path.endpoint()) }

func (n *Node) fileTLS(ctx context.Context, link *udpStream, peer TrustedPeer, server bool) (*peerFile, error) {
	cert, err := n.currentCertificate()
	if err != nil {
		return nil, err
	}
	cfg, wrap := clientTLSConfig(cert), tls.Client
	if server {
		cfg, wrap = serverTLSConfig(cert), tls.Server
	}
	cfg.NextProtos = []string{peerFileProtocol}
	cfg.VerifyConnection = func(state tls.ConnectionState) error {
		actual, err := n.quicPeer(state)
		if err != nil || !samePair(actual, peer) || !n.sibling(actual) || state.NegotiatedProtocol != peerFileProtocol {
			return c.ErrDenied
		}
		return nil
	}
	secure := wrap(link, cfg)
	if err = secure.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	_ = secure.SetDeadline(time.Time{})
	return &peerFile{secure, link}, nil
}

func (w *publicNet) receiveFile(link *udpStream, via TrustedPeer) {
	peer, ok := w.filePeer(link, via)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(w.ctx, 2*time.Second)
	defer cancel()
	conn, err := w.node.fileTLS(ctx, link, peer, true)
	if err != nil {
		return
	}
	w.node.acceptMux(conn, peer)
}

// DialPeerFile borrows two already-open legs for one pull. Pin epochs for
// both the file owner and helper are rechecked after the TLS handshake.
func (n *Node) DialPeerFile(ctx context.Context, target, helper string) (*Session, error) {
	w := n.publicNet()
	if w == nil {
		return nil, c.ErrOffline
	}
	to, ok := n.trust.get(target)
	via, known := n.trust.get(helper)
	if !ok || !known || target == helper || !n.sibling(to) || !n.sibling(via) {
		return nil, c.ErrDenied
	}
	call, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	link, err := w.fileLeg(call, via, streamPeerRequest, to.PublicKey)
	if err != nil {
		return nil, err
	}
	conn, err := n.fileTLS(call, link, to, false)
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
	return s.server == incoming && o.Kind == c.StreamArtifact && (s.server && o.From == s.localNode && o.To == s.peer.Node ||
		!s.server && o.From == s.peer.Node && o.To == s.localNode)
}
