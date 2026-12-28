package mesh

import (
	"bytes"
	"context"
	"crypto/tls"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	yamux "github.com/libp2p/go-yamux/v5"
)

const (
	streamProject        byte = 3
	projectRelayProtocol      = "rhyaxon-project-read/v1"
)

// The producer pins the consuming key from a still-live delegation. On
// the reader side the coordinator vouches for the producing key. Neither
// side uses the lighthouse's header as an identity or grant.
func (n *Node) projectVerifier(peer TrustedPeer) func(tls.ConnectionState) error {
	return func(state tls.ConnectionState) error {
		pub, err := peerPublicKey(state, n.now())
		if err != nil || state.NegotiatedProtocol != projectRelayProtocol ||
			!bytes.Equal(pub, peer.PublicKey) || !n.AllowsProjectEdge(peer.Node, pub) {
			return c.ErrDenied
		}
		return nil
	}
}

// Count transport activity without advertising project readers, retaining
// them as routes, or asking the rendezvous service for UDP candidates.
func (l *lightClient) noteProject(s *yamux.Session) error {
	l.w.mu.Lock()
	defer l.w.mu.Unlock()
	if l.link != s || s.IsClosed() {
		return c.ErrOffline
	}
	l.projectActivity = time.Now()
	l.streams++
	l.w.stats.RelayStreams++
	return nil
}

func (l *lightClient) incomingProject(ctx context.Context, s *yamux.Session, st *yamux.Stream, key []byte) {
	n := l.w.node
	var reader string
	if n.cfg.ProjectReader != nil {
		reader = n.cfg.ProjectReader(key, "")
	}
	if reader == "" || !n.AllowsProjectEdge(reader, key) {
		_, _ = st.Write([]byte{lightDenied})
		return
	}
	cert, err := n.currentCertificate()
	if err != nil {
		return
	}
	if _, err = st.Write([]byte{lightOK}); err != nil {
		return
	}
	peer := TrustedPeer{Node: reader, Subject: n.cfg.Subject, Audience: "project-read", PublicKey: key}
	cfg := serverTLSConfig(cert)
	cfg.NextProtos = []string{projectRelayProtocol}
	cfg.VerifyConnection = n.projectVerifier(peer)
	conn := tls.Server(st, cfg)
	if conn.HandshakeContext(ctx) != nil {
		return
	}
	defer conn.Close()
	// A ticket could have expired or been withdrawn during the handshake.
	// The mux also checks the exact ticket again on every project.chunk.
	if n.cfg.ProjectReader(key, "") != reader || !n.AllowsProjectEdge(reader, key) {
		_, _ = conn.Write([]byte{lightDenied})
		return
	}
	if l.noteProject(s) != nil {
		return
	}
	if _, err = conn.Write([]byte{lightOK}); err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	n.acceptReader(&relayed{conn, l, peer, s}, peer)
}
