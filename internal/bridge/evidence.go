package bridge

import (
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

type EvidenceDelegation struct {
	Reader   ProjectReader
	Step     string
	Digest   string
	Revision uint64
}
type EvidenceRead struct {
	Task, Attempt, Node, Pin, Token, Digest string
	Bytes                                   int
}

// Only an already delivered, matching result can be delegated. Never expose
// the source collection, the driver or an address received from a peer.
func (h *Host) delegateEvidence(parent *live, d EvidenceDelegation) (string, error) {
	r := d.Reader
	if h.ProjectPin == nil || r.Pin == "" || h.ProjectPin(r.Peer) != r.Pin || r.Peer == parent.Peer || r.Peer == h.Node {
		return "", c.ErrDenied
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune()
	if h.live[parent.ID] != parent || parent.bound != r.Task || r.Task == "" || r.Attempt == "" {
		return "", c.ErrDenied
	}
	for _, t := range parent.turns {
		if t.step != d.Step || t.revision != d.Revision || !t.evidence || t.receipt.Status != c.Committed || t.receipt.Result == nil {
			continue
		}
		text := t.receipt.Result.Summary
		if hash([]byte(text)) != d.Digest {
			continue
		}
		id, err := h.exposeLocked(r, map[string]string{"result.txt": text}, parent.ID, minTime(parent.Expires, time.Now().Add(2*time.Minute)))
		if err == nil {
			h.live[id].device = t.device
		}
		return id, err
	}
	return "", c.ErrDenied
}
