package mesh

import (
	"fmt"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func (n *Node) trackSession(sess *Session) {
	n.sessionsMu.Lock()
	n.sessions[sess] = struct{}{}
	n.sessionsMu.Unlock()
	go func() {
		<-sess.done
		n.sessionsMu.Lock()
		delete(n.sessions, sess)
		n.sessionsMu.Unlock()
	}()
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
	n.closeSessionsForPeer(node)
	return nil
}

// ClearRevocation removes a local revocation tombstone. It does not restore
// trust or addresses; a fresh invitation/acceptance is still required.
func (n *Node) ClearRevocation(node string) error {
	if node == "" {
		return fmt.Errorf("%w: node is required", c.ErrInvalid)
	}
	return n.trust.clearRevocation(node)
}

// RevokedPeers returns a copy of local revocation tombstones for diagnostics.
func (n *Node) RevokedPeers() []RevokedPeer { return n.trust.listRevoked() }
