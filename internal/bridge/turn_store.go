package bridge

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"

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
	h.receiptDir, h.receiptBoot = dir, rand.Text()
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

// An admission may be retried only if the previous worker was interrupted
// before its first potentially mutating tool. No instructions, grants or file contents are saved.
const InterruptedBeforeTools = "interrupted_before_tools"
const InterruptedDuringTools = "interrupted_during_tools"

type admissionRecord struct {
	Boot, Binding string
	Revision      uint64
}

func (h *Host) recordAdmission(p c.Principal, epoch, op string, rev uint64) (func() error, error) {
	path := h.receiptPath(p, epoch, op)
	if path == "" || h.receiptBoot == "" {
		return nil, nil
	}
	// A resent envelope must never re-arm an already consumed attempt.
	for _, suffix := range []string{"", ".start.executing"} {
		if _, err := os.Stat(path + suffix); !os.IsNotExist(err) {
			return nil, c.ErrConflict
		}
	}
	path += ".start"
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	err = json.NewEncoder(f).Encode(admissionRecord{h.receiptBoot, replyBinding(p, epoch, op), rev})
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	// The same barrier also disarms a turn that finishes without any tools.
	return sync.OnceValue(func() error { return os.Rename(path, path+".executing") }), nil
}

func (h *Host) interrupted(p c.Principal, epoch string, op c.Operation) (c.Receipt, bool) {
	path := h.receiptPath(p, epoch, op.OperationID)
	if path == "" || h.receiptBoot == "" {
		return c.Receipt{}, false
	}
	status, code := c.Cancelled, InterruptedBeforeTools
	raw, err := os.ReadFile(path + ".start.executing")
	if os.IsNotExist(err) {
		raw, err = os.ReadFile(path + ".start")
	} else {
		status, code = c.Uncertain, InterruptedDuringTools
	}
	var m admissionRecord
	if err != nil || json.Unmarshal(raw, &m) != nil || m.Boot == "" || m.Boot == h.receiptBoot || m.Revision == 0 || m.Binding != replyBinding(p, epoch, op.OperationID) {
		return c.Receipt{}, false
	}
	data, _ := json.Marshal(WorkResult{Revision: m.Revision})
	return c.Receipt{Operation: op, TaskID: p.TaskID, Status: status, Code: code, Result: &c.Result{Data: data}}, true
}
