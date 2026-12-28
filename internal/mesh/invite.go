package mesh

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const (
	inviteVersion    = 1
	defaultInviteTTL = 5 * time.Minute
	maxInviteTTL     = 24 * time.Hour
)

const (
	inviteDomain     = "rhyaxon/mesh/invite/v1\x00"
	acceptanceDomain = "rhyaxon/mesh/accept/v1\x00"
)

// PeerRef is the signed identity and reachability hint carried by a pairing
// record. Addresses are candidates only; TLS must still authenticate the key.
type PeerRef struct {
	Node      string   `json:"node"`
	Subject   string   `json:"subject"`
	PublicKey []byte   `json:"publicKey"`
	Addresses []string `json:"addresses"`
}

// Invitation is a short-lived, signed permission to negotiate a pairing. It
// grants no task, file or catalog access by itself. Possession of a valid
// invitation lets the holder pin the inviter and return a signed acceptance.
type Invitation struct {
	Version        int       `json:"version"`
	ID             string    `json:"id"`
	Inviter        PeerRef   `json:"inviter"`
	JoinerAudience string    `json:"joinerAudience"`
	Nonce          []byte    `json:"nonce"`
	IssuedAt       time.Time `json:"issuedAt"`
	ExpiresAt      time.Time `json:"expiresAt"`
	Signature      []byte    `json:"signature"`
}

// Acceptance binds the joiner's device key to one exact invitation.
type Acceptance struct {
	Version          int     `json:"version"`
	InvitationID     string  `json:"invitationId"`
	InvitationDigest string  `json:"invitationDigest"`
	Accepter         PeerRef `json:"accepter"`
	Signature        []byte  `json:"signature"`
}

// AcceptOptions configures the joiner side. InviterAudience is the local
// audience label assigned to the inviter's future requests, and Addresses
// optionally overrides the candidate addresses advertised in the acceptance
// (for example a NAT address or an explicit test proxy).
type AcceptOptions struct {
	InviterAudience string
	Addresses       []string
}

func writeU32(buf *bytes.Buffer, n uint32) {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], n)
	buf.Write(b[:])
}

func writeU64(buf *bytes.Buffer, n uint64) {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], n)
	buf.Write(b[:])
}

func writeBytes(buf *bytes.Buffer, b []byte) {
	writeU32(buf, uint32(len(b)))
	buf.Write(b)
}

func writeString(buf *bytes.Buffer, s string) { writeBytes(buf, []byte(s)) }

func writePeerRef(buf *bytes.Buffer, p PeerRef) {
	writeString(buf, p.Node)
	writeString(buf, p.Subject)
	writeBytes(buf, p.PublicKey)
	writeU32(buf, uint32(len(p.Addresses)))
	for _, addr := range p.Addresses {
		writeString(buf, addr)
	}
}

func invitationPreimage(inv Invitation) []byte {
	var buf bytes.Buffer
	buf.WriteString(inviteDomain)
	writeU32(&buf, uint32(inv.Version))
	writeString(&buf, inv.ID)
	writePeerRef(&buf, inv.Inviter)
	writeString(&buf, inv.JoinerAudience)
	writeBytes(&buf, inv.Nonce)
	writeU64(&buf, uint64(inv.IssuedAt.UTC().UnixMilli()))
	writeU64(&buf, uint64(inv.ExpiresAt.UTC().UnixMilli()))
	return buf.Bytes()
}

func acceptancePreimage(acc Acceptance) []byte {
	var buf bytes.Buffer
	buf.WriteString(acceptanceDomain)
	writeU32(&buf, uint32(acc.Version))
	writeString(&buf, acc.InvitationID)
	writeString(&buf, acc.InvitationDigest)
	writePeerRef(&buf, acc.Accepter)
	return buf.Bytes()
}

// InvitationDigest returns a stable hex digest of the signed invitation. The
// joiner echoes it in the acceptance so a signature cannot be transplanted to
// a different invitation with the same ID.
func InvitationDigest(inv Invitation) string {
	sum := sha256.Sum256(append(invitationPreimage(inv), inv.Signature...))
	return hex.EncodeToString(sum[:])
}

func validatePeerRef(p PeerRef) error {
	if err := validName("node", p.Node); err != nil {
		return err
	}
	if err := validName("subject", p.Subject); err != nil {
		return err
	}
	if len(p.PublicKey) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: invalid device public key", c.ErrInvalid)
	}
	_, err := normalizeAddresses(p.Addresses)
	return err
}

func validateInvitation(inv Invitation) error {
	if inv.Version != inviteVersion {
		return fmt.Errorf("%w: unsupported invitation version", c.ErrUnsupported)
	}
	if len(inv.ID) != 32 {
		return fmt.Errorf("%w: invalid invitation id", c.ErrInvalid)
	}
	if _, err := hex.DecodeString(inv.ID); err != nil {
		return fmt.Errorf("%w: invalid invitation id", c.ErrInvalid)
	}
	if err := validatePeerRef(inv.Inviter); err != nil {
		return err
	}
	if err := validName("joiner audience", inv.JoinerAudience); err != nil {
		return err
	}
	if len(inv.Nonce) < 16 || len(inv.Nonce) > 64 {
		return fmt.Errorf("%w: invalid invitation nonce", c.ErrInvalid)
	}
	if inv.IssuedAt.IsZero() || inv.ExpiresAt.IsZero() || !inv.ExpiresAt.After(inv.IssuedAt) {
		return fmt.Errorf("%w: invalid invitation lifetime", c.ErrInvalid)
	}
	if inv.ExpiresAt.Sub(inv.IssuedAt) > maxInviteTTL {
		return fmt.Errorf("%w: invitation lifetime exceeds limit", c.ErrInvalid)
	}
	if len(inv.Signature) != ed25519.SignatureSize {
		return fmt.Errorf("%w: invalid invitation signature", c.ErrInvalid)
	}
	if !ed25519.Verify(ed25519.PublicKey(inv.Inviter.PublicKey), invitationPreimage(inv), inv.Signature) {
		return fmt.Errorf("%w: invalid invitation signature", c.ErrDenied)
	}
	return nil
}

func validateAcceptance(acc Acceptance, inv Invitation) error {
	if acc.Version != inviteVersion {
		return fmt.Errorf("%w: unsupported acceptance version", c.ErrUnsupported)
	}
	if acc.InvitationID != inv.ID || acc.InvitationDigest != InvitationDigest(inv) {
		return fmt.Errorf("%w: acceptance does not match invitation", c.ErrConflict)
	}
	if err := validatePeerRef(acc.Accepter); err != nil {
		return err
	}
	if len(acc.Signature) != ed25519.SignatureSize {
		return fmt.Errorf("%w: invalid acceptance signature", c.ErrInvalid)
	}
	if !ed25519.Verify(ed25519.PublicKey(acc.Accepter.PublicKey), acceptancePreimage(acc), acc.Signature) {
		return fmt.Errorf("%w: invalid acceptance signature", c.ErrDenied)
	}
	return nil
}

func checkInvitationTime(now, issued, expires time.Time, skew time.Duration) error {
	if !now.Before(expires) {
		return fmt.Errorf("%w: invitation expired", c.ErrConflict)
	}
	if issued.After(now.Add(skew)) {
		return fmt.Errorf("%w: invitation is not valid yet", c.ErrInvalid)
	}
	return nil
}

// CheckInvitation verifies an invitation before the first local identity
// is created. AcceptInvitation repeats the checks before storing a pin.
func CheckInvitation(inv Invitation, now time.Time) error {
	if err := validateInvitation(inv); err != nil {
		return err
	}
	return checkInvitationTime(now.UTC(), inv.IssuedAt, inv.ExpiresAt, defaultClockSkew)
}

// CreateInvitation creates a reusable signed pairing invitation. ttl <= 0
// uses five minutes; the maximum lifetime is 24 hours.
func (n *Node) CreateInvitation(ttl time.Duration, joinerAudience string) (*Invitation, error) {
	if err := validName("joiner audience", joinerAudience); err != nil {
		return nil, err
	}
	if ttl <= 0 {
		ttl = defaultInviteTTL
	}
	if ttl > maxInviteTTL {
		return nil, fmt.Errorf("%w: invitation lifetime exceeds limit", c.ErrInvalid)
	}
	idBytes := make([]byte, 16)
	nonce := make([]byte, 32)
	if _, err := rand.Read(idBytes); err != nil {
		return nil, err
	}
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	now := n.now().UTC()
	addrList, err := normalizeAddresses(n.Addresses())
	if err != nil {
		return nil, err
	}
	if len(addrList) == 0 {
		return nil, fmt.Errorf("%w: start the node before creating an invitation", c.ErrOffline)
	}
	inv := Invitation{
		Version: inviteVersion,
		ID:      hex.EncodeToString(idBytes),
		Inviter: PeerRef{
			Node:      n.identity.Node,
			Subject:   n.identity.Subject,
			PublicKey: clonePublic(n.identity.PublicKey),
			Addresses: addrList,
		},
		JoinerAudience: joinerAudience,
		Nonce:          nonce,
		IssuedAt:       now,
		ExpiresAt:      now.Add(ttl),
	}
	inv.Signature = ed25519.Sign(n.identity.PrivateKey, invitationPreimage(inv))
	n.pendingMu.Lock()
	if n.pending == nil {
		n.pending = map[string]Invitation{}
	}
	nowWall := n.now()
	for id, old := range n.pending {
		if !nowWall.Before(old.ExpiresAt) {
			delete(n.pending, id)
			delete(n.autoReply, id)
		}
	}
	n.pending[inv.ID] = inv
	n.pendingMu.Unlock()
	return &inv, nil
}

// AcceptInvitation verifies an invitation, pins the inviter and returns a
// signed acceptance for the inviter to complete.
func (n *Node) AcceptInvitation(inv *Invitation, opts AcceptOptions) (*Acceptance, error) {
	if inv == nil {
		return nil, fmt.Errorf("%w: missing invitation", c.ErrInvalid)
	}
	if err := validateInvitation(*inv); err != nil {
		return nil, err
	}
	now := n.now().UTC()
	if err := checkInvitationTime(now, inv.IssuedAt, inv.ExpiresAt, n.cfg.ClockSkew); err != nil {
		return nil, err
	}
	if err := validName("inviter audience", opts.InviterAudience); err != nil {
		return nil, err
	}
	inviterPub := ed25519.PublicKey(inv.Inviter.PublicKey)
	if inv.Inviter.Node == n.identity.Node || bytes.Equal(inviterPub, n.identity.PublicKey) {
		return nil, fmt.Errorf("%w: cannot pair a node with itself", c.ErrInvalid)
	}
	addresses := opts.Addresses
	if addresses == nil {
		addresses = n.Addresses()
	}
	addrs, err := normalizeAddresses(addresses)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%w: start the node or provide an advertised address before accepting", c.ErrOffline)
	}
	inviterAddrs, err := normalizeAddresses(inv.Inviter.Addresses)
	if err != nil {
		return nil, err
	}
	acceptance := Acceptance{
		Version:          inviteVersion,
		InvitationID:     inv.ID,
		InvitationDigest: InvitationDigest(*inv),
		Accepter: PeerRef{
			Node:      n.identity.Node,
			Subject:   n.identity.Subject,
			PublicKey: clonePublic(n.identity.PublicKey),
			Addresses: addrs,
		},
	}
	acceptance.Signature = ed25519.Sign(n.identity.PrivateKey, acceptancePreimage(acceptance))
	peer := TrustedPeer{
		Node:      inv.Inviter.Node,
		Subject:   inv.Inviter.Subject,
		Audience:  opts.InviterAudience,
		PublicKey: bytes.Clone(inviterPub),
		Addresses: inviterAddrs,
		PairedAt:  now,
	}
	if err := n.trust.put(peer); err != nil {
		return nil, err
	}
	n.emitPeerTrusted(peer)
	n.punch(peer)
	return &acceptance, nil
}

// CompleteInvitation pins one accepter under the signed audience. Other
// devices can present their own acceptance until the invitation expires.
func (n *Node) CompleteInvitation(acc *Acceptance) (TrustedPeer, error) {
	return n.CompletePair(acc, nil)
}

// CompletePair checks the application scope against the signed joiner
// identity before committing the pairing.
func (n *Node) CompletePair(acc *Acceptance, allow func(audience, node, subject string) bool) (TrustedPeer, error) {
	if acc == nil {
		return TrustedPeer{}, fmt.Errorf("%w: missing acceptance", c.ErrInvalid)
	}
	n.pendingMu.Lock()
	defer n.pendingMu.Unlock()
	inv, ok := n.pending[acc.InvitationID]
	if !ok {
		return TrustedPeer{}, fmt.Errorf("%w: invitation is unknown or revoked", c.ErrConflict)
	}
	if err := validateInvitation(inv); err != nil {
		return TrustedPeer{}, err
	}
	now := n.now().UTC()
	if err := checkInvitationTime(now, inv.IssuedAt, inv.ExpiresAt, n.cfg.ClockSkew); err != nil {
		return TrustedPeer{}, err
	}
	if err := validateAcceptance(*acc, inv); err != nil {
		return TrustedPeer{}, err
	}
	if allow != nil && !allow(inv.JoinerAudience, acc.Accepter.Node, acc.Accepter.Subject) {
		return TrustedPeer{}, c.ErrDenied
	}
	if acc.Accepter.Node == n.identity.Node || bytes.Equal(acc.Accepter.PublicKey, n.identity.PublicKey) {
		return TrustedPeer{}, fmt.Errorf("%w: cannot pair a node with itself", c.ErrInvalid)
	}
	addrs, err := normalizeAddresses(acc.Accepter.Addresses)
	if err != nil {
		return TrustedPeer{}, err
	}
	peer := TrustedPeer{
		Node:      acc.Accepter.Node,
		Subject:   acc.Accepter.Subject,
		Audience:  inv.JoinerAudience,
		PublicKey: bytes.Clone(acc.Accepter.PublicKey),
		Addresses: addrs,
		PairedAt:  now,
	}
	// A duplicate receipt must not rewrite addresses or emit a second event.
	if old, ok := n.trust.get(peer.Node); ok && !old.PairedAt.Before(inv.IssuedAt) &&
		old.Subject == peer.Subject && old.Audience == peer.Audience && bytes.Equal(old.PublicKey, peer.PublicKey) {
		if n.autoReply[inv.ID] {
			return old, nil
		}
		return TrustedPeer{}, fmt.Errorf("%w: device is already paired", c.ErrConflict)
	}
	if err := n.trust.put(peer); err != nil {
		return TrustedPeer{}, err
	}
	n.emitPeerTrusted(peer)
	n.punch(peer)
	saved, ok := n.trust.get(peer.Node)
	if !ok {
		return TrustedPeer{}, fmt.Errorf("%w: saved peer disappeared", c.ErrConflict)
	}
	return saved, nil
}
