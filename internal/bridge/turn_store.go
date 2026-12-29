package bridge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Only a completed, undelivered text result is spooled. The record contains
// no tool arguments or admission credentials and can never start a worker.
type savedTurn struct {
	Binding                    string
	Step, Attempt, GrantDigest string
	Receipt                    c.Receipt
}

func (h *Host) OpenReceipts(root, identity string) error {
	dir := filepath.Join(root, "receipts", fingerprint(identity))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	h.mu.Lock()
	h.receiptDir = dir
	h.mu.Unlock()
	return nil
}
func (h *Host) receiptEpoch(p c.Principal) string {
	if p == h.OwnerFor(p.TaskID) {
		return "local"
	}
	if h.OwnEpoch != nil && p.Subject == h.Owner && p.Node != h.Node {
		return h.OwnEpoch(p)
	}
	return ""
}

// Principal never marshals to JSON. Bind each field explicitly, including
// the authenticated pairing epoch, without persisting the principal.
func replyBinding(p c.Principal, epoch, op string) string {
	return fingerprint([]string{p.Subject, p.Node, p.TaskID, p.Audience, epoch, op})
}
func (h *Host) receiptPath(p c.Principal, epoch, op string) string {
	if h.receiptDir == "" || epoch == "" || !strings.HasPrefix(op, PlanPrefix) {
		return ""
	}
	return filepath.Join(h.receiptDir, replyBinding(p, epoch, op)+".json")
}
func (h *Host) retain(t *turn, grant, epoch string) bool {
	path := h.receiptPath(t.author, epoch, t.receipt.Operation.OperationID)
	if path == "" {
		return false
	}
	tmp, err := os.CreateTemp(h.receiptDir, ".reply-")
	if err != nil {
		return false
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(savedTurn{replyBinding(t.author, epoch, t.receipt.OperationID), t.step, t.operationAttempt, fingerprint(grant), t.receipt})
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err != nil || closeErr != nil || os.Rename(tmp.Name(), path) != nil {
		return false
	}
	t.retained = path
	return true
}
func (h *Host) retainedTurn(p c.Principal, epoch, op string) *turn {
	path := h.receiptPath(p, epoch, op)
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	var saved savedTurn
	if err != nil || json.Unmarshal(raw, &saved) != nil || saved.Binding != replyBinding(p, epoch, op) {
		return nil
	}
	r := saved.Receipt
	var info WorkResult
	if r.Operation.To != h.Node || r.Operation.OperationID != op || r.TaskID != p.TaskID || r.Status != c.Committed || r.Result == nil ||
		json.Unmarshal(r.Result.Data, &info) != nil || !info.Retained || info.Output != nil {
		return nil
	}
	t := &turn{receipt: r, author: p, step: saved.Step, operationAttempt: saved.Attempt, grantDigest: saved.GrantDigest, retained: path}
	t.projectText(info)
	return t
}
func (t *turn) collected() {
	if t.retained != "" {
		if err := os.Remove(t.retained); err == nil || os.IsNotExist(err) {
			t.retained = ""
		}
	}
}
