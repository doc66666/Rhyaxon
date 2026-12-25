package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Keep the current operation identities. A probe never owns a send grant.
func pendingKey(v *voyage) string {
	keys := make([]string, 0, len(v.recovery.Pending))
	for _, req := range v.recovery.Pending {
		keys = append(keys, req.OperationID)
	}
	slices.Sort(keys)
	return strings.Join(keys, "/")
}

func (s *station) canProbeLocked(v *voyage, now time.Time) bool {
	return !v.userStopped && (!v.restored || s.resumeCommitted) && v.view.Phase == "blocked" && v.view.Resumable && !v.view.AwaitingAccess && len(v.recovery.Pending) > 0 && now.Before(v.recovery.Until) && v.recovery.Local == s.fingerprint && v.recovery.Edit == nil
}

// Poll only uncertain receipts, outside the foreground and network watcher.
// A committed receipt permits the existing recovery path to revalidate the
// coordinator term, grants, workspace and original operation before proceeding.
func (s *station) wakeReceipts(ctx context.Context, now time.Time) {
	s.plans.mu.Lock()
	list := slices.Clone(s.plans.items)
	s.plans.mu.Unlock()
	for _, v := range list {
		v.mu.Lock()
		if v.probing || now.Before(v.probeNext) || !s.canProbeLocked(v, now) || v.recovered == pendingKey(v) {
			v.mu.Unlock()
			continue
		}
		v.probing = true
		v.mu.Unlock()
		go s.probeReceipts(ctx, v)
	}
}
func (s *station) probeReceipts(ctx context.Context, v *voyage) bool {
	v.mu.Lock()
	key := pendingKey(v)
	ok := s.canProbeLocked(v, time.Now()) && v.recovered != key
	type ticket struct {
		req c.Request
		pin string
		rev uint64
	}
	todo := make([]ticket, 0, len(v.recovery.Pending))
	for step, req := range v.recovery.Pending {
		todo = append(todo, ticket{req, v.recovery.Pins[req.To], v.view.Required[step]})
	}
	id := v.view.ID
	v.mu.Unlock()
	defer func() {
		v.mu.Lock()
		v.probing = false
		if v.view.Phase == "blocked" && pendingKey(v) == key {
			v.probeDelay = min(time.Minute, max(2*time.Second, v.probeDelay*2))
			v.probeNext = time.Now().Add(v.probeDelay)
		}
		v.mu.Unlock()
	}()
	if !ok || s.link == nil || ctx.Err() != nil {
		return false
	}
	for _, t := range todo {
		req := t.req
		if t.pin == "" || s.link.Pin(req.To) != t.pin || req.OperationID == "" {
			return false
		}
		call, cancel := context.WithTimeout(ctx, 3*time.Second)
		rec, err := s.link.Query(call, s.host.OwnerFor(req.TaskID), req.Operation())
		cancel()
		var info bridge.WorkResult
		if err != nil || rec.Operation != req.Operation() || rec.TaskID != req.TaskID || rec.Status != c.Committed || rec.Result == nil || json.Unmarshal(rec.Result.Data, &info) != nil || info.Revision != t.rev {
			return false
		}
	}
	return ctx.Err() == nil && s.resumeIf(id, v, key) == nil
}
