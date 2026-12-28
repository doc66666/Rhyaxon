package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"strconv"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Access to an experiment is opt-in, per paired device and per report. A
// restart, another pairing or revocation requires a new grant by the owner.
// Lock order when both are needed: desk.mu, then lesson.mu.
type labAccess struct {
	pin, task, nonce string
}
type labResume struct {
	Action  string   `json:"action"`
	Version string   `json:"version,omitempty"`
	Base    string   `json:"base,omitempty"`
	Value   *float64 `json:"value,omitempty"`
}

func (b *reviewLedger) hasAccess(peer, pin string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	g, ok := b.access[peer]
	if pin != "" && b.table != nil && b.exp != nil && (!ok || g.pin != pin || g.task != b.exp.TaskID) {
		if b.access == nil {
			b.access = map[string]labAccess{}
		}
		b.access[peer] = labAccess{pin: pin, task: b.exp.TaskID, nonce: rand.Text()}
		return true
	}
	return ok && g.pin == pin && b.table != nil && b.exp != nil && g.task == b.exp.TaskID
}

func (b *reviewLedger) revokeAccess(peer string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.access, peer)
	if b.pending != nil && b.pending.actor == peer {
		b.pending = nil
		b.turn++
	}
}

func (s *station) grantLab(peer string, allow bool) error {
	d, b := &s.desk, &s.lesson
	d.mu.Lock()
	defer d.mu.Unlock()
	if peer == "" || peer == s.host.Node {
		return c.ErrDenied
	}
	if !allow {
		b.revokeAccess(peer)
		return nil
	}
	if !s.grantedLocked(peer) {
		return c.ErrDenied
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.table == nil || b.exp == nil {
		return c.ErrDisabled
	}
	if b.access == nil {
		b.access = map[string]labAccess{}
	}
	b.access[peer] = labAccess{pin: d.state.Allow[peer], task: b.exp.TaskID, nonce: rand.Text()}
	return nil
}

// Report digest alone does not change on rejection or expiry. Include the
// proposal generation and the live handle so stale views cannot perform writes.
func (b *reviewLedger) version(g labAccess, v labView) string {
	pending := ""
	if b.pending != nil && v.Pending != nil {
		pending = b.pending.ID
	}
	return reportSum([]byte(g.nonce + "|" + v.Digest + "|" + strconv.FormatUint(b.turn, 10) + "|" + pending + "|" + v.SourceName))
}

// No forwarding of generic requests. Only the owner can start an experiment,
// operate a probe, preview an export or share a file.
func (s *station) serveLab(ctx context.Context, actor string, data json.RawMessage) (any, error) {
	var q labResume
	if decodeLocal(data, &q) != nil {
		return nil, c.ErrInvalid
	}
	a := request{Op: "lab07." + q.Action}
	switch q.Action {
	case "status", "confirm", "reject":
		if q.Value != nil || q.Base != "" {
			return nil, c.ErrInvalid
		}
	case "manual":
		if q.Base == "" || q.Value == nil {
			return nil, c.ErrInvalid
		}
		var err error
		a.Payload, err = json.Marshal(struct {
			Base  string
			Value *float64
		}{q.Base, q.Value})
		if err != nil {
			return nil, c.ErrInvalid
		}
	default:
		return nil, c.ErrDenied
	}
	d, b := &s.desk, &s.lesson
	d.mu.Lock()
	defer d.mu.Unlock()
	if !s.grantedLocked(actor) {
		return nil, c.ErrDenied
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	g, ok := b.access[actor]
	if !ok || g.pin != d.state.Allow[actor] || b.table == nil {
		return nil, c.ErrDenied
	}
	return s.labLocked(ctx, a, actor, g, q.Version)
}
