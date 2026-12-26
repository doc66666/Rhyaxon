package mesh

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const trustVersion = 1

// TrustedPeer is a locally pinned device identity. Addresses are dialing
// hints carried by the signed pairing record; the public key, not an address,
// is what authenticates the peer.
type TrustedPeer struct {
	Node             string    `json:"node"`
	Subject          string    `json:"subject"`
	Audience         string    `json:"audience"`
	PublicKey        []byte    `json:"publicKey"`
	Addresses        []string  `json:"addresses"`
	PairedAt         time.Time `json:"pairedAt"`
	AddressSeq       uint64    `json:"addressSeq,omitempty"`
	AddressExpiresAt time.Time `json:"addressExpiresAt,omitempty"`
}

func (p TrustedPeer) clone() TrustedPeer {
	p.PublicKey = bytes.Clone(p.PublicKey)
	p.Addresses = slices.Clone(p.Addresses)
	return p
}

// RevokedPeer is a local revocation tombstone. It prevents a revoked device
// from being silently re-added by a stale invitation, acceptance or address
// record until an explicit ClearRevocation by the local operator.
type RevokedPeer struct {
	Node      string    `json:"node"`
	PublicKey []byte    `json:"publicKey"`
	RevokedAt time.Time `json:"revokedAt"`
}

func (r RevokedPeer) clone() RevokedPeer {
	r.PublicKey = bytes.Clone(r.PublicKey)
	return r
}

func normalizeAddresses(input []string) ([]string, error) {
	if len(input) > 8 {
		return nil, fmt.Errorf("%w: too many addresses", c.ErrInvalid)
	}
	out := make([]string, 0, len(input))
	for _, raw := range input {
		raw = strings.TrimSpace(raw)
		if raw == "" || len(raw) > 255 {
			return nil, fmt.Errorf("%w: invalid address", c.ErrInvalid)
		}
		if raw == returnOnly {
			if !slices.Contains(out, raw) {
				out = append(out, raw)
			}
			continue
		}
		if strings.HasPrefix(raw, quicPrefix) {
			a, err := parseQUICAddress(raw)
			if err != nil {
				return nil, err
			}
			addr := quicPrefix + a.String()
			if !slices.Contains(out, addr) {
				out = append(out, addr)
			}
			continue
		}
		host, portText, err := net.SplitHostPort(raw)
		if err != nil || host == "" {
			return nil, fmt.Errorf("%w: invalid address", c.ErrInvalid)
		}
		port, err := strconv.Atoi(portText)
		if err != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("%w: invalid address port", c.ErrInvalid)
		}
		addr := net.JoinHostPort(host, strconv.Itoa(port))
		if !slices.Contains(out, addr) {
			out = append(out, addr)
		}
	}
	return out, nil
}

func validateTrustedPeer(p TrustedPeer) (TrustedPeer, error) {
	if err := validName("peer node", p.Node); err != nil {
		return p, err
	}
	if err := validName("peer subject", p.Subject); err != nil {
		return p, err
	}
	if err := validName("peer audience", p.Audience); err != nil {
		return p, err
	}
	if len(p.PublicKey) != ed25519.PublicKeySize {
		return p, fmt.Errorf("%w: invalid peer public key", c.ErrInvalid)
	}
	addrs, err := normalizeAddresses(p.Addresses)
	if err != nil {
		return p, err
	}
	p.Addresses = addrs
	p.PublicKey = bytes.Clone(p.PublicKey)
	if !p.AddressExpiresAt.IsZero() {
		p.AddressExpiresAt = p.AddressExpiresAt.UTC()
	}
	return p, nil
}

type storedTrust struct {
	Version int           `json:"version"`
	Peers   []TrustedPeer `json:"peers"`
	Revoked []RevokedPeer `json:"revoked,omitempty"`
}

type trustStore struct {
	mu      sync.RWMutex
	path    string
	peers   map[string]TrustedPeer
	revoked map[string]RevokedPeer
}

func loadTrust(path string) (*trustStore, error) {
	s := &trustStore{path: path, peers: map[string]TrustedPeer{}, revoked: map[string]RevokedPeer{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var stored storedTrust
	if err := decodeStrict(data, &stored); err != nil {
		return nil, fmt.Errorf("%w: unreadable trust store", c.ErrInvalid)
	}
	if stored.Version != trustVersion {
		return nil, fmt.Errorf("%w: unsupported trust store", c.ErrUnsupported)
	}
	for _, item := range stored.Peers {
		p, err := validateTrustedPeer(item)
		if err != nil {
			return nil, fmt.Errorf("invalid saved peer: %w", err)
		}
		if _, exists := s.peers[p.Node]; exists {
			return nil, fmt.Errorf("%w: duplicate peer in trust store", c.ErrInvalid)
		}
		for _, existing := range s.peers {
			if bytes.Equal(existing.PublicKey, p.PublicKey) {
				return nil, fmt.Errorf("%w: duplicate key in trust store", c.ErrInvalid)
			}
		}
		s.peers[p.Node] = p
	}
	for _, item := range stored.Revoked {
		if err := validName("revoked node", item.Node); err != nil {
			return nil, fmt.Errorf("invalid revoked peer: %w", err)
		}
		if len(item.PublicKey) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("%w: invalid revoked public key", c.ErrInvalid)
		}
		if item.RevokedAt.IsZero() {
			return nil, fmt.Errorf("%w: revoked peer missing timestamp", c.ErrInvalid)
		}
		item.PublicKey = bytes.Clone(item.PublicKey)
		item.RevokedAt = item.RevokedAt.UTC()
		if _, exists := s.revoked[item.Node]; exists {
			return nil, fmt.Errorf("%w: duplicate revoked peer", c.ErrInvalid)
		}
		for _, existing := range s.revoked {
			if bytes.Equal(existing.PublicKey, item.PublicKey) {
				return nil, fmt.Errorf("%w: duplicate revoked key", c.ErrInvalid)
			}
		}
		if _, exists := s.peers[item.Node]; exists {
			return nil, fmt.Errorf("%w: peer is both pinned and revoked", c.ErrInvalid)
		}
		for _, existing := range s.peers {
			if bytes.Equal(existing.PublicKey, item.PublicKey) {
				return nil, fmt.Errorf("%w: revoked key is still pinned", c.ErrInvalid)
			}
		}
		s.revoked[item.Node] = item
	}
	return s, nil
}

func (s *trustStore) saveLocked(peers map[string]TrustedPeer, revoked map[string]RevokedPeer) error {
	names := make([]string, 0, len(peers))
	for name := range peers {
		names = append(names, name)
	}
	slices.Sort(names)
	stored := storedTrust{Version: trustVersion, Peers: make([]TrustedPeer, 0, len(names))}
	for _, name := range names {
		stored.Peers = append(stored.Peers, peers[name].clone())
	}
	revokedNames := make([]string, 0, len(revoked))
	for name := range revoked {
		revokedNames = append(revokedNames, name)
	}
	slices.Sort(revokedNames)
	for _, name := range revokedNames {
		stored.Revoked = append(stored.Revoked, revoked[name].clone())
	}
	return writeJSONAtomic(s.path, stored, 0600)
}

func (s *trustStore) revokedConflictLocked(node string, pub ed25519.PublicKey) bool {
	if _, ok := s.revoked[node]; ok {
		return true
	}
	for _, existing := range s.revoked {
		if bytes.Equal(existing.PublicKey, pub) {
			return true
		}
	}
	return false
}

// put pins a peer. A saved node name or public key cannot be silently rebound
// to a different identity; changing devices requires an explicit local
// revocation and fresh pairing rather than overwriting a trust record.
func (s *trustStore) put(p TrustedPeer) error {
	p, err := validateTrustedPeer(p)
	if err != nil {
		return err
	}
	if p.PairedAt.IsZero() {
		p.PairedAt = time.Now().UTC()
	} else {
		p.PairedAt = p.PairedAt.UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.peers[p.Node]; ok {
		if !bytes.Equal(old.PublicKey, p.PublicKey) {
			return fmt.Errorf("%w: peer name is already pinned to another key", c.ErrConflict)
		}
		if old.Subject != p.Subject || old.Audience != p.Audience {
			return fmt.Errorf("%w: peer identity attributes differ from saved trust", c.ErrConflict)
		}
		// Same identity: allow refreshed signed address hints without rewriting PairedAt.
		p.PairedAt = old.PairedAt
		if p.AddressSeq < old.AddressSeq {
			p.AddressSeq = old.AddressSeq
		}
		if p.AddressExpiresAt.IsZero() {
			p.AddressExpiresAt = old.AddressExpiresAt
		}
	}
	if s.revokedConflictLocked(p.Node, p.PublicKey) {
		return fmt.Errorf("%w: peer is locally revoked", c.ErrDenied)
	}
	for name, existing := range s.peers {
		if name != p.Node && bytes.Equal(existing.PublicKey, p.PublicKey) {
			return fmt.Errorf("%w: public key is already pinned to another peer", c.ErrConflict)
		}
	}
	next := make(map[string]TrustedPeer, len(s.peers)+1)
	for name, existing := range s.peers {
		next[name] = existing.clone()
	}
	next[p.Node] = p.clone()
	if err := s.saveLocked(next, s.revoked); err != nil {
		return err
	}
	s.peers = next
	return nil
}

// updateAddresses applies a verified, monotonic signed address record to an
// already pinned peer. It never adds trust, changes identity attributes or
// resurrects a revoked peer.
func (s *trustStore) updateAddresses(node string, pub ed25519.PublicKey, addresses []string, seq uint64, expires time.Time) (TrustedPeer, error) {
	addrs, err := normalizeAddresses(addresses)
	if err != nil {
		return TrustedPeer{}, err
	}
	if len(addrs) == 0 || seq == 0 {
		return TrustedPeer{}, fmt.Errorf("%w: incomplete address update", c.ErrInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.peers[node]
	if !ok {
		if _, revoked := s.revoked[node]; revoked {
			return TrustedPeer{}, fmt.Errorf("%w: peer is locally revoked", c.ErrDenied)
		}
		return TrustedPeer{}, fmt.Errorf("%w: peer is not paired", c.ErrDenied)
	}
	if !bytes.Equal(old.PublicKey, pub) {
		return TrustedPeer{}, fmt.Errorf("%w: address record key does not match pinned peer", c.ErrDenied)
	}
	if seq <= old.AddressSeq {
		return TrustedPeer{}, fmt.Errorf("%w: stale address record sequence", c.ErrConflict)
	}
	next := make(map[string]TrustedPeer, len(s.peers))
	for name, existing := range s.peers {
		next[name] = existing.clone()
	}
	updated := old.clone()
	updated.Addresses = addrs
	updated.AddressSeq = seq
	updated.AddressExpiresAt = expires.UTC()
	next[node] = updated.clone()
	if err := s.saveLocked(next, s.revoked); err != nil {
		return TrustedPeer{}, err
	}
	s.peers = next
	return updated, nil
}

// revoke removes a peer from trust, persists a tombstone and returns the
// revoked identity. Revoking an already revoked node is idempotent.
func (s *trustStore) revoke(node string, now time.Time) (RevokedPeer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.revoked[node]; ok {
		return existing.clone(), nil
	}
	old, ok := s.peers[node]
	if !ok {
		return RevokedPeer{}, fmt.Errorf("%w: peer is not paired", c.ErrNotFound)
	}
	entry := RevokedPeer{Node: old.Node, PublicKey: bytes.Clone(old.PublicKey), RevokedAt: now.UTC()}
	nextPeers := make(map[string]TrustedPeer, len(s.peers))
	for name, existing := range s.peers {
		if name == node {
			continue
		}
		nextPeers[name] = existing.clone()
	}
	nextRevoked := make(map[string]RevokedPeer, len(s.revoked)+1)
	for name, existing := range s.revoked {
		nextRevoked[name] = existing.clone()
	}
	nextRevoked[node] = entry
	if err := s.saveLocked(nextPeers, nextRevoked); err != nil {
		return RevokedPeer{}, err
	}
	s.peers = nextPeers
	s.revoked = nextRevoked
	return entry.clone(), nil
}

func (s *trustStore) clearRevocation(node string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.revoked[node]; !ok {
		return fmt.Errorf("%w: node is not revoked", c.ErrNotFound)
	}
	nextRevoked := make(map[string]RevokedPeer, len(s.revoked)-1)
	for name, existing := range s.revoked {
		if name == node {
			continue
		}
		nextRevoked[name] = existing.clone()
	}
	if err := s.saveLocked(s.peers, nextRevoked); err != nil {
		return err
	}
	s.revoked = nextRevoked
	return nil
}

func (s *trustStore) listRevoked() []RevokedPeer {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]RevokedPeer, 0, len(s.revoked))
	for _, p := range s.revoked {
		out = append(out, p.clone())
	}
	slices.SortFunc(out, func(a, b RevokedPeer) int { return strings.Compare(a.Node, b.Node) })
	return out
}

func (s *trustStore) get(node string) (TrustedPeer, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.peers[node]
	if !ok {
		return TrustedPeer{}, false
	}
	return p.clone(), true
}

func (s *trustStore) byKey(pub ed25519.PublicKey) (TrustedPeer, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.peers {
		if bytes.Equal(p.PublicKey, pub) {
			return p.clone(), true
		}
	}
	return TrustedPeer{}, false
}

func (s *trustStore) list() []TrustedPeer {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TrustedPeer, 0, len(s.peers))
	for _, p := range s.peers {
		out = append(out, p.clone())
	}
	slices.SortFunc(out, func(a, b TrustedPeer) int { return strings.Compare(a.Node, b.Node) })
	return out
}
