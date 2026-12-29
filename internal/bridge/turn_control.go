package bridge

import (
	"encoding/json"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Inline size is a frame optimization, not a limit on the result. The
// canonical receipt (also used by local evidence) retains the whole text.
const (
	TextChunk           = 32 << 10
	ResultCapability    = "plan.result"
	StopCapability      = "plan.stop"
	CollectedCapability = "plan.collected"
)

type TurnRef struct {
	Operation string `json:"operation"`
	Offset    int    `json:"offset,omitempty"`
}

func (t *turn) wireReceipt() c.Receipt {
	if t.projection != nil {
		return *t.projection
	}
	return t.receipt
}
func (t *turn) projectText(info WorkResult) {
	r := t.receipt
	if r.Result == nil || len(r.Result.Summary) <= TextChunk {
		return
	}
	info.Bytes = len(r.Result.Summary)
	info.Digest = hash([]byte(r.Result.Summary))
	data, _ := json.Marshal(info)
	r.Result = &c.Result{Data: data}
	t.projection = &r
}

// These RPCs never create work. Authorization is bound to the original
// authenticated principal, task, grant, step and immutable operation.
func (h *Host) controlTurn(p c.Principal, r c.Request) (c.Receipt, error) {
	var ref TurnRef
	if json.Unmarshal(r.Arguments, &ref) != nil || ref.Operation == "" || ref.Offset < 0 {
		return c.Receipt{}, c.ErrInvalid
	}
	epoch := h.receiptEpoch(p)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune()
	v := h.live[r.GrantRef]
	var t *turn
	if v != nil && v.bound == p.TaskID && v.Peer == p.Node && (v.Kind == "plan" || v.Kind == "swarm") {
		t = v.turns[ref.Operation]
	} else if r.Capability != StopCapability {
		t = h.retainedTurn(p, epoch, ref.Operation)
		if t != nil && t.grantDigest != fingerprint(r.GrantRef) {
			return c.Receipt{}, c.ErrDenied
		}
	}
	if t == nil || t.author != p || t.step != r.StepID || t.receipt.TaskID != r.TaskID || t.operationAttempt != r.AttemptID {
		return c.Receipt{}, c.ErrDenied
	}
	t.checkLease()
	ack := c.Receipt{Operation: r.Operation(), TaskID: r.TaskID, Status: c.Committed}
	if r.Capability == CollectedCapability && t.receipt.Status == c.Committed {
		t.collected()
		return ack, nil
	}
	if r.Capability == StopCapability {
		if t.receipt.Status == c.Accepted {
			t.cancel()
		}
		return ack, nil
	}
	if t.receipt.Status != c.Committed || t.projection == nil || t.receipt.Result == nil {
		return c.Receipt{}, c.ErrConflict
	}
	body := t.receipt.Result.Summary
	if ref.Offset >= len(body) || ref.Offset%TextChunk != 0 {
		return c.Receipt{}, c.ErrInvalid
	}
	data, _ := json.Marshal([]byte(body[ref.Offset:min(len(body), ref.Offset+TextChunk)]))
	ack.Result = &c.Result{Data: data}
	return ack, nil
}
