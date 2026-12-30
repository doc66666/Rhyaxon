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
	return !v.userStopped && (!v.restored || s.resumeCommitted) && v.view.Phase == "blocked" && v.view.Resumable && !v.view.AwaitingAccess && len(v.recovery.Pending) > 0 && !v.view.Paused && v.recovery.active(now) && v.recovery.Local == s.fingerprint && v.recovery.Edit == nil
}

// Poll only uncertain receipts, outside the foreground and network watcher.
// A committed receipt permits the existing recovery path to revalidate the
// coordinator term, grants, workspace and original operation before proceeding.
// A restored queue with no in-flight ticket is safe to resume exactly once.
func (s *station) queuedRecovery(v *voyage) bool {
	return (!v.restored || s.resumeCommitted) && (v.view.AwaitingAccess && v.recovery.Search != nil || !v.view.AwaitingAccess && (v.restored && v.restartReady || v.recovery.WaitNode != "" && v.recovery.WaitPin != "")) && !v.userStopped && v.view.Resumable && v.view.Phase == "blocked" && !v.view.Paused &&
		len(v.recovery.Pending) == 0 && v.recovery.Local == s.fingerprint && v.recovery.active(time.Now()) && v.recovery.Edit == nil
}
func (s *station) readyForResume(ctx context.Context, v *voyage) bool {
	v.mu.Lock()
	search := v.recovery.Search
	id, node, pin, project, swarm := v.view.ID, v.recovery.WaitNode, v.recovery.WaitPin, v.view.Project, v.view.Swarm
	v.mu.Unlock()
	if s.engine == nil || ctx.Err() != nil {
		return false
	}
	if free, queue, _ := s.engine.Capacity(); !swarm && free == 0 && !queue {
		return false
	}
	if search != nil {
		pins := map[string]string{}
		for target := range search.Targets {
			if current := s.link.Pin(target); current != "" {
				pins[target] = current
			}
		}
		if len(pins) == 0 {
			return false
		}
		for _, p := range s.available(ctx, id, pins) {
			if p.Subject == s.host.Owner && !p.project && p.Fingerprint == pins[p.Node] && (p.Slots > 0 || p.Queueable) && slices.ContainsFunc(search.Targets[p.Node], func(need string) bool { return supportsNeed(p.Resources, need) }) {
				return true
			}
		}
		return false
	}
	if node == "" {
		return true
	}
	if pin == "" || s.planPin(node) != pin {
		return false
	}
	kind := "plan"
	if swarm {
		kind = "swarm"
	} else if project {
		kind = "project"
	}
	for _, p := range s.availableKind(ctx, id, map[string]string{node: pin}, kind) {
		if p.Fingerprint == pin && (p.Slots > 0 || p.Queueable) && (!swarm || p.PeerReads) {
			v.mu.Lock()
			same := v.recovery.Grants[node] == "" || v.recovery.Grants[node] == p.grant || p.automatic && v.recovery.Profiles[node].Automatic
			v.mu.Unlock()
			return same
		}
	}
	return false
}
func (s *station) wakeReceipts(ctx context.Context, now time.Time) {
	s.plans.mu.Lock()
	list := slices.Clone(s.plans.items)
	s.plans.mu.Unlock()
	for _, v := range list {
		v.mu.Lock()
		if !v.probing && !now.Before(v.probeNext) && s.queuedRecovery(v) {
			v.probing = true
			id := v.view.ID
			v.mu.Unlock()
			go func() {
				if s.readyForResume(ctx, v) && ctx.Err() == nil {
					_ = s.resumeIf(id, v, "")
				}
				v.mu.Lock()
				v.probing = false
				v.probeDelay = min(time.Minute, max(2*time.Second, 2*v.probeDelay))
				v.probeNext = time.Now().Add(v.probeDelay)
				v.mu.Unlock()
			}()
			continue
		}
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
		if t.pin == "" || s.planPin(req.To) != t.pin || req.OperationID == "" {
			return false
		}
		call, cancel := context.WithTimeout(ctx, s.directoryWait(req.To))
		rec, err := s.queryPlan(call, s.host.OwnerFor(req.TaskID), req.Operation())
		cancel()
		var info bridge.WorkResult
		if err != nil || rec.Operation != req.Operation() || rec.TaskID != req.TaskID || rec.Status != c.Committed || rec.Result == nil || json.Unmarshal(rec.Result.Data, &info) != nil || info.Revision != t.rev {
			return false
		}
	}
	return ctx.Err() == nil && s.resumeIf(id, v, key) == nil
}
