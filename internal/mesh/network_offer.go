package mesh

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// Only the explicitly published desktop invitation survives a restart.
// Accept legacy first-device fields without restricting later participants.
type savedOffer struct {
	Invite    Invitation
	Node      string `json:",omitempty"`
	PublicKey []byte `json:",omitempty"`
}

func (n *Node) offerPath() string { return filepath.Join(n.cfg.Dir, "network-offer.json") }
func (n *Node) readOffer() (savedOffer, error) {
	var o savedOffer
	b, err := os.ReadFile(n.offerPath())
	if err == nil {
		err = decodeStrict(b, &o)
	}
	return o, err
}
func (n *Node) restoreOffer() {
	o, err := n.readOffer()
	inv := o.Invite
	if err != nil || inv.JoinerAudience != "own-device" || inv.Inviter.Node != n.identity.Node || !bytes.Equal(inv.Inviter.PublicKey, n.identity.PublicKey) || CheckInvitation(inv, n.now()) != nil || !n.now().Before(inv.ExpiresAt) {
		return
	}
	n.pending[inv.ID] = inv
	n.autoReply = map[string]bool{inv.ID: true}
}
func (n *Node) SaveNetworkOffer(id string) error {
	n.pendingMu.Lock()
	defer n.pendingMu.Unlock()
	inv, ok := n.pending[id]
	if !ok || inv.JoinerAudience != "own-device" || !n.autoReply[id] {
		return errors.New("邀请已失效")
	}
	old, _ := n.readOffer()
	if err := writeJSONAtomic(n.offerPath(), savedOffer{Invite: inv}, 0600); err != nil {
		return err
	}
	if prev := old.Invite.ID; prev != "" && prev != id {
		delete(n.autoReply, prev)
		delete(n.pending, prev)
	}
	return nil
}
func (n *Node) dropOfferLocked(id string) bool {
	o, err := n.readOffer()
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	return err == nil && (o.Invite.ID != id || os.Remove(n.offerPath()) == nil)
}
func (n *Node) alreadyPairedLocked(a Acceptance) bool {
	inv, ok := n.pending[a.InvitationID]
	if !ok || !n.autoReply[inv.ID] || !n.now().Before(inv.ExpiresAt) {
		return false
	}
	p, ok := n.trust.get(a.Accepter.Node)
	return ok && p.Audience == inv.JoinerAudience && p.Subject == a.Accepter.Subject &&
		bytes.Equal(p.PublicKey, a.Accepter.PublicKey) && validateAcceptance(a, inv) == nil
}

// Separate from the own-device offer. Multiple explicitly issued contact
// invitations may overlap. Each expires on its original signed deadline.
func (n *Node) contactFile() string { return filepath.Join(n.cfg.Dir, "contact-offers.json") }
func (n *Node) restoreContacts() {
	var offers []Invitation
	raw, err := os.ReadFile(n.contactFile())
	if err != nil || decodeStrict(raw, &offers) != nil {
		return
	}
	for _, inv := range offers {
		if inv.JoinerAudience != "member" || inv.Inviter.Node != n.identity.Node || !bytes.Equal(inv.Inviter.PublicKey, n.identity.PublicKey) || CheckInvitation(inv, n.now()) != nil || !n.now().Before(inv.ExpiresAt) {
			continue
		}
		if n.autoReply == nil {
			n.autoReply = map[string]bool{}
		}
		n.pending[inv.ID] = inv
		n.autoReply[inv.ID] = true
	}
}
func (n *Node) saveContactsLocked(skip string) error {
	var offers []Invitation
	for id, inv := range n.pending {
		if id != skip && id != n.publicOffer && n.autoReply[id] && inv.JoinerAudience == "member" && n.now().Before(inv.ExpiresAt) {
			offers = append(offers, inv)
		}
	}
	return writeJSONAtomic(n.contactFile(), offers, 0600)
}
func (n *Node) ContactInvitation() (*Invitation, error) {
	inv, err := n.CreateInvitation(24*time.Hour, "member")
	if err != nil {
		return nil, err
	}
	n.pendingMu.Lock()
	defer n.pendingMu.Unlock()
	if n.autoReply == nil {
		n.autoReply = map[string]bool{}
	}
	n.autoReply[inv.ID] = true
	if err = n.saveContactsLocked(""); err != nil {
		delete(n.pending, inv.ID)
		delete(n.autoReply, inv.ID)
		return nil, err
	}
	return inv, nil
}
