package bridge

import (
	"encoding/json"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// v1 workers reject v2 admissions. A v1 receipt can never justify a
// replacement after an ambiguous disconnect.
const (
	LeasedProject   = 2
	LeaseCapability = "plan.renew"
	LeaseExpired    = "lease_expired"
	ProjectLease    = 6 * time.Second
	ClockMargin     = time.Second
)

// An authorized standby needs one renewal window to detect the failure
// and reconcile existing tickets. Both the issuer's replacement fence and
// the worker use this same horizon. Admission itself is never extended.
func ProjectHorizon(standby bool) time.Duration {
	if standby {
		return 2 * ProjectLease
	}
	return ProjectLease
}

// All turn state, including timer callbacks, is serialized by Host.mu.
// A late timer after Reset must check the current deadline again.
func (t *turn) stopLease() {
	if t.timer != nil {
		t.timer.Stop()
	}
}
func (t *turn) checkLease() {
	if t.receipt.Status == c.Accepted && !t.lease.IsZero() && !time.Now().Before(t.lease) {
		t.receipt.Status, t.receipt.Code = c.Cancelled, LeaseExpired
		t.stopLease()
		t.cancel()
	}
}
func (h *Host) armLease(t *turn, until time.Time) bool {
	now := time.Now()
	remaining := until.Sub(now)
	if remaining <= 0 || remaining > ProjectLease+ClockMargin {
		return false
	}
	// Convert the issuer's absolute deadline to a local monotonic timer.
	// A delayed or repeated packet never buys another full lease.
	end := now.Add(remaining + (ProjectHorizon(t.standby != "") - ProjectLease))
	if !end.After(t.lease) {
		return true
	}
	t.lease = end
	if t.timer == nil {
		t.timer = time.AfterFunc(remaining, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			t.checkLease()
		})
	} else {
		t.timer.Reset(remaining)
	}
	return true
}

// Renew only an existing live execution. No new worker, transcript,
// operation slot or permission is created by a heartbeat.
func (h *Host) renewTurn(p c.Principal, r c.Request) (c.Receipt, error) {
	var op string
	if len(r.Arguments) > 256 || json.Unmarshal(r.Arguments, &op) != nil || op == "" || r.Artifact != nil {
		return c.Receipt{}, c.ErrInvalid
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune()
	v := h.live[r.GrantRef]
	if v == nil || !v.Project || v.Kind != "plan" || v.Peer != p.Node || v.bound != p.TaskID {
		return c.Receipt{}, c.ErrDenied
	}
	t := v.turns[op]
	if t == nil || t.author != p || t.step != r.StepID || t.attempt != r.AttemptID || t.lease.IsZero() {
		return c.Receipt{}, c.ErrDenied
	}
	t.checkLease()
	if t.receipt.Status != c.Accepted || !h.armLease(t, r.ExpiresAt) {
		return c.Receipt{}, c.ErrConflict
	}
	return c.Receipt{TaskID: r.TaskID, Operation: r.Operation(), Status: c.Committed}, nil
}
