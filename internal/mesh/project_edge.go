package mesh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// AllowsProjectEdge checks local identity exclusions, including tombstones
// under other names. This does not authorize a read or mutate trust.
func (n *Node) AllowsProjectEdge(id string, key []byte) bool {
	owner, name, ok := strings.Cut(id, "/")
	if !ok || name == "" || owner != n.cfg.Subject || id == n.cfg.Node || len(key) != ed25519.PublicKeySize || bytes.Equal(key, n.identity.PublicKey) {
		return false
	}
	n.trust.mu.RLock()
	defer n.trust.mu.RUnlock()
	if n.trust.revokedConflictLocked(id, key) {
		return false
	}
	for _, p := range n.trust.peers {
		if p.Node == id || bytes.Equal(p.PublicKey, key) {
			return false
		}
	}
	return true
}

// DialProjectMux uses the existing mutual TLS transport with a per-project
// endpoint. The key comes from the authenticated coordinator, never a lookup
// hint. Temporary clients are kept separate from normal paired sessions.
func (n *Node) DialProjectMux(ctx context.Context, id string, key []byte, addrs []string) (*Session, error) {
	if !n.AllowsProjectEdge(id, key) {
		return nil, c.ErrDenied
	}
	target, err := validateTrustedPeer(TrustedPeer{Node: id, Subject: n.cfg.Subject, Audience: "project-read", PublicKey: key, Addresses: addrs})
	if err != nil {
		return nil, err
	}
	target.Addresses = tcpCandidates(target.Addresses)
	conn, err := n.dialPeerMux(ctx, target)
	if err != nil {
		return nil, err
	}
	s := newSession(n, conn, target, false)
	s.readOnly = true
	if err := n.trackSession(s); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func (n *Node) acceptReader(conn *tls.Conn, peer TrustedPeer) {
	s := newSession(n, conn, peer, true)
	s.readOnly = true
	if n.trackSession(s) != nil {
		_ = s.Close()
		return
	}
	defer s.Close()
	// Bound the lifetime even if the remote end never reaps an idle socket.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	s.ServeHost(ctx, nil)
}
