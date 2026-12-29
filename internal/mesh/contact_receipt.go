package mesh

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"time"
)

// Retain only locally signed, undelivered contact receipts. A pending
// reply must not survive a change in either identity or pairing epoch.
type contactReceipt struct {
	Invitation Invitation
	Response   Acceptance
	PairedAt   time.Time
	next       time.Time
	delay      time.Duration
}

func (n *Node) receiptPath() string { return filepath.Join(n.cfg.Dir, "contact-replies.json") }
func (n *Node) validContactReply(r *contactReceipt) bool {
	if r == nil {
		return false
	}
	inv, a := r.Invitation, r.Response
	p, ok := n.trust.get(inv.Inviter.Node)
	return ok && p.PairedAt.Equal(r.PairedAt) && p.Audience == "member" && inv.JoinerAudience == "member" && p.Subject != n.cfg.Subject &&
		bytes.Equal(p.PublicKey, inv.Inviter.PublicKey) && a.Accepter.Node == n.identity.Node && bytes.Equal(a.Accepter.PublicKey, n.identity.PublicKey) &&
		n.now().Before(inv.ExpiresAt) && CheckInvitation(inv, n.now()) == nil && validateAcceptance(a, inv) == nil
}
func (n *Node) restoreContactReplies() {
	raw, err := os.ReadFile(n.receiptPath())
	var rows []*contactReceipt
	if err != nil || decodeStrict(raw, &rows) != nil {
		return
	}
	n.contactReplies = make(map[string]*contactReceipt)
	for _, r := range rows {
		if n.validContactReply(r) {
			n.contactReplies[r.Invitation.Inviter.Node] = r
		}
	}
	if len(n.contactReplies) != len(rows) {
		_ = n.saveRepliesLocked()
	}
}
func (n *Node) saveRepliesLocked() error {
	rows := make([]*contactReceipt, 0, len(n.contactReplies))
	for _, r := range n.contactReplies {
		rows = append(rows, r)
	}
	return writeJSONAtomic(n.receiptPath(), rows, 0600)
}
func (n *Node) HoldContactReply(inv Invitation, a Acceptance) bool {
	p, ok := n.trust.get(inv.Inviter.Node)
	r := &contactReceipt{Invitation: inv, Response: a, PairedAt: p.PairedAt}
	if !ok || !n.validContactReply(r) {
		return false
	}
	n.pendingMu.Lock()
	defer n.pendingMu.Unlock()
	if n.contactReplies == nil {
		n.contactReplies = map[string]*contactReceipt{}
	}
	n.contactReplies[p.Node] = r
	return n.saveRepliesLocked() == nil
}

// The maintenance loop launches at most one attempt, independently of
// mailbox delivery. Retries do not prolong the signed invitation.
func (n *Node) RetryContactReply(ctx context.Context) {
	n.pendingMu.Lock()
	defer n.pendingMu.Unlock()
	now := n.now()
	for id, r := range n.contactReplies {
		if now.Before(r.next) {
			continue
		}
		if !n.validContactReply(r) {
			delete(n.contactReplies, id)
			_ = n.saveRepliesLocked()
			continue
		}
		r.delay = min(time.Minute, max(10*time.Second, r.delay*2))
		r.next = now.Add(r.delay)
		n.mu.Lock()
		if !n.closed {
			n.wg.Go(func() {
				if n.ReturnAcceptance(ctx, r.Invitation, r.Response) != nil {
					return
				}
				n.pendingMu.Lock()
				defer n.pendingMu.Unlock()
				if n.contactReplies[id] == r {
					delete(n.contactReplies, id)
					_ = n.saveRepliesLocked()
				}
			})
		}
		n.mu.Unlock()
		break
	}
}
