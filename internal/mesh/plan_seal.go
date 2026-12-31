package mesh

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
)

// Seal only owner-workbench snapshots, never arbitrary peer requests.
func (n *Node) SealPlan(digest [sha256.Size]byte) ([]byte, []byte) {
	b, _ := json.Marshal([]any{"rhyaxon/owner-plan/v1", n.identity.Subject, n.identity.Node, digest})
	return clonePublic(n.identity.PublicKey), ed25519.Sign(n.identity.PrivateKey, b)
}
