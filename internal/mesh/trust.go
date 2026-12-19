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
	Node      string    `json:"node"`
	Subject   string    `json:"subject"`
	Audience  string    `json:"audience"`
	PublicKey []byte    `json:"publicKey"`
	Addresses []string  `json:"addresses"`
	PairedAt  time.Time `json:"pairedAt"`
}

func (p TrustedPeer) clone() TrustedPeer {
	p.PublicKey = bytes.Clone(p.PublicKey)
	p.Addresses = slices.Clone(p.Addresses)
	return p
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
	return p, nil
}

type storedTrust struct {
	Version int           `json:"version"`
	Peers   []TrustedPeer `json:"peers"`
}

type trustStore struct {
	mu    sync.RWMutex
	path  string
	peers map[string]TrustedPeer
}

func loadTrust(path string) (*trustStore, error) {
	s := &trustStore{path: path, peers: map[string]TrustedPeer{}}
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
	return s, nil
}

func (s *trustStore) saveLocked(peers map[string]TrustedPeer) error {
	names := make([]string, 0, len(peers))
	for name := range peers {
		names = append(names, name)
	}
	slices.Sort(names)
	stored := storedTrust{Version: trustVersion, Peers: make([]TrustedPeer, 0, len(names))}
	for _, name := range names {
		stored.Peers = append(stored.Peers, peers[name].clone())
	}
	return writeJSONAtomic(s.path, stored, 0600)
}

// put pins a peer. A saved node name or public key cannot be silently rebound
// to a different identity; changing devices requires an explicit future
// revocation/re-pair operation rather than overwriting a trust record.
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
	if err := s.saveLocked(next); err != nil {
		return err
	}
	s.peers = next
	return nil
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
