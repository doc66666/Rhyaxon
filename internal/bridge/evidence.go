package bridge

import (
	"bytes"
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
	Route                                   *ProjectRoute `json:"route,omitempty"`
}

type LocalEvidence struct {
	Revision uint64 `json:"revision"`
	Digest   string `json:"digest"`
}

// Resolve only within the currently checked task, author and grant. Never
// take a same-named step from a different revision or another local task.
func (v *live) resolveLocal(p c.Principal, step string, w *TextWork) bool {
	if !v.LocalReceipts || v.bound != p.TaskID || w.Project || w.Swarm != nil || w.Requires.Evidence() || len(w.Local)+len(w.Reads) > 16 {
		return false
	}
	if w.Inputs == nil {
		w.Inputs = map[string]string{}
	}
	for id, ref := range w.Local {
		_, inline := w.Inputs[id]
		_, remote := w.Reads[id]
		if id == "" || id == step || inline || remote || ref.Revision == 0 || ref.Revision > w.Revision {
			return false
		}
		for _, t := range v.turns {
			if t.step != id || t.author != p || !t.evidence || t.revision != ref.Revision || t.receipt.Status != c.Committed || t.receipt.Result == nil {
				continue
			}
			body := t.receipt.Result.Summary
			if hash([]byte(body)) == ref.Digest {
				w.Inputs[id] = body
				break
			}
		}
		if w.Inputs[id] == "" {
			return false
		}
	}
	w.Local = nil
	return true
}

// Only an already delivered, matching result can be delegated. Never expose
// the source collection, the driver or an address received from a peer.
func (h *Host) delegateEvidence(parent *live, d EvidenceDelegation) (string, error) {
	r := d.Reader
	if parent.Kind == "swarm" && !sameSwarmOwner(h.Owner, r.Peer) {
		return "", c.ErrDenied
	}
	readerKey, err := h.checkReader(parent.Peer, r)
	if err != nil {
		return "", err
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
			if len(readerKey) > 0 {
				h.live[id].readerKey = bytes.Clone(readerKey)
				h.live[id].issuerPin = h.ProjectPin(parent.Peer)
			}
		}
		return id, err
	}
	return "", c.ErrDenied
}
