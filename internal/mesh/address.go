package mesh

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const (
	addressRecordVersion = 1
	defaultAddressTTL    = 10 * time.Minute
	maxAddressRecordTTL  = 24 * time.Hour
	addressRecordDomain  = "rhyaxon/mesh/address/v1\x00"
)

// AddressRecord is a short-lived signed reachability update from one paired
// device. It carries only the node alias, long-term public key, candidate
// dialing addresses, sequence and validity window. It never grants access,
// changes trust or advertises files, capabilities or user attributes.
type AddressRecord struct {
	Version   int       `json:"version"`
	Node      string    `json:"node"`
	PublicKey []byte    `json:"publicKey"`
	Seq       uint64    `json:"seq"`
	IssuedAt  time.Time `json:"issuedAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	Addresses []string  `json:"addresses"`
	Signature []byte    `json:"signature"`
}

func addressRecordPreimage(rec AddressRecord) []byte {
	var buf bytes.Buffer
	buf.WriteString(addressRecordDomain)
	writeU32(&buf, uint32(rec.Version))
	writeString(&buf, rec.Node)
	writeBytes(&buf, rec.PublicKey)
	writeU64(&buf, rec.Seq)
	writeU64(&buf, uint64(rec.IssuedAt.UTC().UnixMilli()))
	writeU64(&buf, uint64(rec.ExpiresAt.UTC().UnixMilli()))
	writeU32(&buf, uint32(len(rec.Addresses)))
	for _, addr := range rec.Addresses {
		writeString(&buf, addr)
	}
	return buf.Bytes()
}

func normalizeAddressRecord(rec AddressRecord, now time.Time, skew time.Duration) (AddressRecord, error) {
	if rec.Version != addressRecordVersion {
		return rec, fmt.Errorf("%w: unsupported address record version", c.ErrUnsupported)
	}
	if err := validName("address record node", rec.Node); err != nil {
		return rec, err
	}
	if len(rec.PublicKey) != ed25519.PublicKeySize {
		return rec, fmt.Errorf("%w: invalid address record public key", c.ErrInvalid)
	}
	if rec.Seq == 0 {
		return rec, fmt.Errorf("%w: address record sequence is required", c.ErrInvalid)
	}
	if rec.IssuedAt.IsZero() || rec.ExpiresAt.IsZero() {
		return rec, fmt.Errorf("%w: address record timestamps are required", c.ErrInvalid)
	}
	rec.IssuedAt = rec.IssuedAt.UTC().Truncate(time.Millisecond)
	rec.ExpiresAt = rec.ExpiresAt.UTC().Truncate(time.Millisecond)
	if !rec.ExpiresAt.After(now) {
		return rec, fmt.Errorf("%w: address record expired", c.ErrInvalid)
	}
	if rec.IssuedAt.After(now.Add(skew)) {
		return rec, fmt.Errorf("%w: address record issued in the future", c.ErrInvalid)
	}
	if !rec.ExpiresAt.After(rec.IssuedAt) || rec.ExpiresAt.Sub(rec.IssuedAt) > maxAddressRecordTTL+skew {
		return rec, fmt.Errorf("%w: invalid address record validity window", c.ErrInvalid)
	}
	addrs, err := normalizeAddresses(rec.Addresses)
	if err != nil {
		return rec, err
	}
	if len(addrs) == 0 {
		return rec, fmt.Errorf("%w: address record has no candidate addresses", c.ErrInvalid)
	}
	rec.Addresses = addrs
	rec.PublicKey = bytes.Clone(rec.PublicKey)
	rec.Signature = bytes.Clone(rec.Signature)
	if len(rec.Signature) != ed25519.SignatureSize {
		return rec, fmt.Errorf("%w: invalid address record signature length", c.ErrInvalid)
	}
	return rec, nil
}

func signAddressRecord(rec AddressRecord, priv ed25519.PrivateKey) AddressRecord {
	rec.Version = addressRecordVersion
	rec.Signature = ed25519.Sign(priv, addressRecordPreimage(rec))
	return rec
}

type storedAddressSequence struct {
	Version int    `json:"version"`
	Seq     uint64 `json:"seq"`
}

func loadAddressSequence(path string) (uint64, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var stored storedAddressSequence
	if err := decodeStrict(data, &stored); err != nil {
		return 0, fmt.Errorf("%w: unreadable address sequence", c.ErrInvalid)
	}
	if stored.Version != 1 {
		return 0, fmt.Errorf("%w: unsupported address sequence", c.ErrUnsupported)
	}
	return stored.Seq, nil
}

func (n *Node) nextAddressSeq() (uint64, error) {
	n.addressSeqMu.Lock()
	defer n.addressSeqMu.Unlock()
	next := n.addressSeq + 1
	if err := writeJSONAtomic(filepath.Join(n.cfg.Dir, "address-seq.json"), storedAddressSequence{Version: 1, Seq: next}, 0600); err != nil {
		return 0, err
	}
	n.addressSeq = next
	return next, nil
}

// AddressRecord creates a signed reachability update for this node. The
// sequence is persisted across restarts in address-seq.json so a restarted
// device cannot regress its monotonic address version.
func (n *Node) AddressRecord(ttl time.Duration) (AddressRecord, error) {
	if ttl == 0 {
		ttl = defaultAddressTTL
	}
	if ttl <= 0 || ttl > maxAddressRecordTTL {
		return AddressRecord{}, fmt.Errorf("%w: invalid address record ttl", c.ErrInvalid)
	}
	addrs, err := normalizeAddresses(n.Addresses())
	if err != nil {
		return AddressRecord{}, err
	}
	if len(addrs) == 0 {
		return AddressRecord{}, fmt.Errorf("%w: node has no bound address; call Start first", c.ErrOffline)
	}
	seq, err := n.nextAddressSeq()
	if err != nil {
		return AddressRecord{}, err
	}
	now := n.now().UTC().Truncate(time.Millisecond)
	rec := AddressRecord{
		Version: addressRecordVersion, Node: n.identity.Node,
		PublicKey: clonePublic(n.identity.PublicKey), Seq: seq,
		IssuedAt: now, ExpiresAt: now.Add(ttl), Addresses: addrs,
	}
	return signAddressRecord(rec, n.identity.PrivateKey), nil
}

// ApplyAddressRecord verifies a signed reachability update against the local
// pinned key and applies it only if it is fresh, higher sequence than the
// stored record, and the peer is currently trusted (not revoked).
func (n *Node) ApplyAddressRecord(rec AddressRecord) (TrustedPeer, error) {
	now := n.now().UTC()
	normalized, err := normalizeAddressRecord(rec, now, n.cfg.ClockSkew)
	if err != nil {
		return TrustedPeer{}, err
	}
	if !ed25519.Verify(normalized.PublicKey, addressRecordPreimage(normalized), normalized.Signature) {
		return TrustedPeer{}, fmt.Errorf("%w: address record signature is invalid", c.ErrDenied)
	}
	updated, err := n.trust.updateAddresses(normalized.Node, normalized.PublicKey, normalized.Addresses, normalized.Seq, normalized.ExpiresAt)
	if err != nil {
		return TrustedPeer{}, err
	}
	n.emitPeerAddressUpdated(updated)
	return updated, nil
}
