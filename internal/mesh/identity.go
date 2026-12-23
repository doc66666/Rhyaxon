package mesh

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const identityVersion = 1

// Identity is the local device key plus its user-facing node and subject
// aliases. The aliases are only trusted after being pinned by pairing; the
// Ed25519 public key is the actual device identity.
type Identity struct {
	Node       string
	Subject    string
	PrivateKey ed25519.PrivateKey
	PublicKey  ed25519.PublicKey
}

type storedIdentity struct {
	Version    int    `json:"version"`
	Node       string `json:"node"`
	Subject    string `json:"subject"`
	PublicKey  []byte `json:"publicKey"`
	PrivateKey []byte `json:"privateKey"`
}

func validName(field, value string) error {
	if value == "" || len(value) > 128 || !utf8.ValidString(value) {
		return fmt.Errorf("%w: invalid %s", c.ErrInvalid, field)
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: invalid %s", c.ErrInvalid, field)
		}
	}
	return nil
}

// Fingerprint is a printable short digest of a public key. It can be shown to
// a user for comparing a pairing invitation out of band.
func Fingerprint(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

func clonePublic(pub ed25519.PublicKey) ed25519.PublicKey {
	return append(ed25519.PublicKey(nil), pub...)
}

// SavedNode returns the verified public name without creating an identity.
func SavedNode(dir string) (string, error) {
	if _, err := os.Stat(filepath.Join(dir, "identity.json")); errors.Is(err, os.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	id, err := loadOrCreateIdentity(dir, "", "")
	if err != nil {
		return "", err
	}
	return id.Node, nil
}

func loadOrCreateIdentity(dir, node, subject string) (*Identity, error) {
	if dir == "" {
		return nil, fmt.Errorf("%w: state directory is required", c.ErrInvalid)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "identity.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := validName("node", node); err != nil {
			return nil, err
		}
		if err := validName("subject", subject); err != nil {
			return nil, err
		}
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		stored := storedIdentity{Version: identityVersion, Node: node, Subject: subject, PublicKey: pub, PrivateKey: priv}
		if err := writeJSONAtomic(path, stored, 0600); err != nil {
			return nil, err
		}
		return &Identity{Node: node, Subject: subject, PrivateKey: priv, PublicKey: pub}, nil
	}
	if err != nil {
		return nil, err
	}
	var stored storedIdentity
	if err := decodeStrict(data, &stored); err != nil {
		return nil, fmt.Errorf("%w: unreadable identity", c.ErrInvalid)
	}
	if stored.Version != identityVersion || len(stored.PrivateKey) != ed25519.PrivateKeySize || len(stored.PublicKey) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: unsupported identity", c.ErrInvalid)
	}
	if err := validName("node", stored.Node); err != nil {
		return nil, err
	}
	if err := validName("subject", stored.Subject); err != nil {
		return nil, err
	}
	priv := ed25519.PrivateKey(bytes.Clone(stored.PrivateKey))
	pub := ed25519.PublicKey(bytes.Clone(stored.PublicKey))
	if !bytes.Equal(priv.Public().(ed25519.PublicKey), pub) {
		return nil, fmt.Errorf("%w: identity key mismatch", c.ErrInvalid)
	}
	if node != "" && node != stored.Node {
		return nil, fmt.Errorf("%w: node does not match saved identity", c.ErrConflict)
	}
	if subject != "" && subject != stored.Subject {
		return nil, fmt.Errorf("%w: subject does not match saved identity", c.ErrConflict)
	}
	return &Identity{Node: stored.Node, Subject: stored.Subject, PrivateKey: priv, PublicKey: pub}, nil
}
