package mesh

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const pairProtocol = "rhyaxon-own-receipt/v1"

// Only an explicit local user action enables automatic receipt delivery.
// Introductions and other-user invitations retain the manual approval path.
func (n *Node) OwnInvitation() (*Invitation, error) {
	inv, err := n.CreateInvitation(24*time.Hour, "own-device")
	if err != nil {
		return nil, err
	}
	n.pendingMu.Lock()
	defer n.pendingMu.Unlock()
	if n.autoReply == nil {
		n.autoReply = map[string]bool{}
	}
	n.autoReply[inv.ID] = true
	return inv, nil
}
func (n *Node) OwnInvitationPending(id string) bool {
	n.pendingMu.Lock()
	defer n.pendingMu.Unlock()
	return n.autoReply[id] && n.now().Before(n.pending[id].ExpiresAt)
}
func (n *Node) CancelOwnInvitation(id string) bool {
	n.pendingMu.Lock()
	defer n.pendingMu.Unlock()
	if !n.autoReply[id] {
		return false
	}
	if !n.dropOfferLocked(id) {
		return false
	}
	delete(n.autoReply, id)
	delete(n.pending, id)
	return true
}

func (n *Node) receivePairReply(conn *tls.Conn, pub []byte) {
	if n.cfg.AcceptOwnReply == nil || conn.ConnectionState().NegotiatedProtocol != pairProtocol {
		return
	}
	var acc Acceptance
	if json.NewDecoder(io.LimitReader(conn, 16<<10)).Decode(&acc) != nil || !bytes.Equal(pub, acc.Accepter.PublicKey) || acc.Accepter.Subject != n.cfg.Subject {
		return
	}
	n.pendingMu.Lock()
	allowed := n.autoReply[acc.InvitationID]
	replay := allowed && n.alreadyPairedLocked(acc)
	n.pendingMu.Unlock()
	// A lost acknowledgement can be retried without repinning that device.
	// New devices each complete their own signed acceptance.
	if replay || (allowed && n.cfg.AcceptOwnReply(acc) == nil) {
		_, _ = conn.Write([]byte{lightOK})
	}
}

// ReturnAcceptance sends only the signed response to the specific inviter
// already pinned by AcceptInvitation. The lighthouse cannot read it.
func (n *Node) ReturnAcceptance(ctx context.Context, inv Invitation, acc Acceptance) error {
	peer, ok := n.trust.get(inv.Inviter.Node)
	if !ok || inv.JoinerAudience != "own-device" || peer.Audience != "own-device" || peer.Subject != n.cfg.Subject || !bytes.Equal(peer.PublicKey, inv.Inviter.PublicKey) || acc.Accepter.Node != n.cfg.Node || validateAcceptance(acc, inv) != nil {
		return c.ErrDenied
	}
	cert, err := n.currentCertificate()
	if err != nil {
		return err
	}
	conf := clientTLSConfig(cert)
	conf.NextProtos = []string{pairProtocol}
	conf.VerifyConnection = func(s tls.ConnectionState) error {
		pub, err := peerPublicKey(s, n.now())
		if err != nil || !bytes.Equal(pub, peer.PublicKey) || s.NegotiatedProtocol != pairProtocol {
			return c.ErrDenied
		}
		return nil
	}
	deliver := func(conn *tls.Conn) bool {
		defer conn.Close()
		until, _ := ctx.Deadline()
		_ = conn.SetDeadline(until)
		return conn.HandshakeContext(ctx) == nil && json.NewEncoder(conn).Encode(acc) == nil && readOK(conn)
	}
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	for _, addr := range peer.Addresses {
		if strings.HasPrefix(addr, quicPrefix) {
			continue
		}
		attempt, stop := context.WithTimeout(ctx, 400*time.Millisecond)
		var d net.Dialer
		raw, e := d.DialContext(attempt, "tcp", addr)
		stop()
		if e == nil && deliver(tls.Client(raw, conf)) {
			return nil
		}
	}
	w := n.publicNet()
	if w != nil && len(w.lights) > 0 {
		for _, delay := range []time.Duration{0, 150 * time.Millisecond, 450 * time.Millisecond, 1200 * time.Millisecond} {
			if delay > 0 && sleepContext(ctx, delay) != nil {
				break
			}
			for _, l := range w.lights {
				session := l.current()
				if session == nil {
					continue
				}
				st, e := l.requestRelay(ctx, session, peer, lightPair)
				if e == nil && deliver(tls.Client(st, conf)) {
					return nil
				}
			}
		}
	}
	return c.ErrOffline
}
