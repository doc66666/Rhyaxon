package mesh

import (
	"bytes"
	"fmt"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Register and start a handshaken connection atomically with respect to
// Close and RevokePeer. Never hold either lock across TLS or session I/O.
func (n *Node) trackSession(sess *Session) error {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return fmt.Errorf("%w: node is closed", c.ErrConflict)
	}
	n.sessionsMu.Lock()
	p, ok := n.trust.get(sess.PeerNode())
	if sess.readOnly {
		if !n.AllowsProjectEdge(sess.peer.Node, sess.peer.PublicKey) {
			n.sessionsMu.Unlock()
			n.mu.Unlock()
			return c.ErrDenied
		}
	} else if !ok || !bytes.Equal(p.PublicKey, sess.peer.PublicKey) || !p.PairedAt.Equal(sess.peer.PairedAt) {
		n.sessionsMu.Unlock()
		n.mu.Unlock()
		return fmt.Errorf("%w: pairing changed during handshake", c.ErrDenied)
	}
	n.sessions[sess] = struct{}{}
	sess.start()
	n.sessionsMu.Unlock()
	n.mu.Unlock()
	n.emitSession(EventSessionOpened, sess)
	go func() {
		<-sess.done
		n.sessionsMu.Lock()
		delete(n.sessions, sess)
		n.sessionsMu.Unlock()
		n.emitSession(EventSessionClosed, sess)
	}()
	return nil
}

func (n *Node) closeSessionsForPeer(node string) {
	n.sessionsMu.Lock()
	list := make([]*Session, 0)
	for sess := range n.sessions {
		if sess.PeerNode() == node {
			list = append(list, sess)
		}
	}
	n.sessionsMu.Unlock()
	for _, sess := range list {
		_ = sess.Close()
	}
}

func (n *Node) closeAllSessions() {
	n.sessionsMu.Lock()
	list := make([]*Session, 0, len(n.sessions))
	for sess := range n.sessions {
		list = append(list, sess)
	}
	n.sessionsMu.Unlock()
	for _, sess := range list {
		_ = sess.Close()
	}
}

// RevokePeer removes a paired device from local trust, persists a revocation
// tombstone and closes every active mux session with that peer. New TLS
// connections from it are rejected by the pinned-key lookup. Stale invitations,
// acceptances and signed address records cannot silently re-add it until the
// local operator explicitly calls ClearRevocation and performs a fresh pairing.
func (n *Node) RevokePeer(node string) error {
	if node == "" {
		return fmt.Errorf("%w: node is required", c.ErrInvalid)
	}
	if node == n.identity.Node {
		return fmt.Errorf("%w: cannot revoke local node", c.ErrInvalid)
	}
	if _, err := n.trust.revoke(node, n.now().UTC()); err != nil {
		return err
	}
	if w := n.publicNet(); w != nil {
		w.disconnect(node)
	}
	n.emitPeerRevoked(node)
	n.closeSessionsForPeer(node)
	return nil
}

// ClearRevocation removes a local revocation tombstone. It does not restore
// trust or addresses; a fresh invitation/acceptance is still required.
func (n *Node) ClearRevocation(node string) error {
	if node == "" {
		return fmt.Errorf("%w: node is required", c.ErrInvalid)
	}
	if err := n.trust.clearRevocation(node); err != nil {
		return err
	}
	n.emitPeerRevocationCleared(node)
	return nil
}

// RevokedPeers returns a copy of local revocation tombstones for diagnostics.
func (n *Node) RevokedPeers() []RevokedPeer { return n.trust.listRevoked() }
