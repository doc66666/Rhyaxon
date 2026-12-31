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

// A restored coordinator's checkpoint remains useful for auditing, but
// it no longer owns any ticket once a verified successor is known.
func (s *station) superseded(p planProgress) bool {
	if !p.Project || p.Home == "" || p.Term == 0 {
		return false
	}
	s.desk.mu.Lock()
	defer s.desk.mu.Unlock()
	newer := s.desk.state.Remote[p.ID]
	return newer.Project && newer.Home == p.Home && newer.Creator == p.Creator && newer.Term > p.Term
}

func (s *station) canProbeLocked(v *voyage, now time.Time) bool {
	return !v.userStopped && (!v.restored || s.resumeCommitted) && v.view.Phase == "blocked" && v.view.Resumable && !v.view.AwaitingAccess && len(v.recovery.Pending) > 0 && !v.view.Paused && v.recovery.active(now) && v.recovery.Local == s.fingerprint && v.recovery.Edit == nil && !s.superseded(v.view)
}

// Poll only uncertain receipts, outside the foreground and network watcher.
// A committed receipt permits the existing recovery path to revalidate the
// coordinator term, grants, workspace and original operation before proceeding.
// A restored queue with no in-flight ticket is safe to resume exactly once.
func (s *station) queuedRecovery(v *voyage) bool {
	return (!v.restored || s.resumeCommitted) && (v.view.AwaitingAccess && v.recovery.Search != nil || !v.view.AwaitingAccess && (v.restored && v.restartReady || v.recovery.WaitNode != "" && v.recovery.WaitPin != "")) && !v.userStopped && v.view.Resumable && v.view.Phase == "blocked" && !v.view.Paused &&
		len(v.recovery.Pending) == 0 && v.recovery.Local == s.fingerprint && v.recovery.active(time.Now()) && v.recovery.Edit == nil && !s.superseded(v.view)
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
		step string
		req  c.Request
		pin  string
		rev  uint64
	}
	todo := make([]ticket, 0, len(v.recovery.Pending))
	for step, req := range v.recovery.Pending {
		todo = append(todo, ticket{step, req, v.recovery.Pins[req.To], v.view.Required[step]})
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
	interrupted := map[string]uint64{}
	for _, t := range todo {
		req := t.req
		if t.pin == "" || s.planPin(req.To) != t.pin || req.OperationID == "" {
			return false
		}
		call, cancel := context.WithTimeout(ctx, s.directoryWait(req.To))
		rec, err := s.queryPlan(call, s.host.OwnerFor(req.TaskID), req.Operation())
		cancel()
		var info bridge.WorkResult
		if err != nil || rec.Operation != req.Operation() || rec.TaskID != req.TaskID || rec.Result == nil || json.Unmarshal(rec.Result.Data, &info) != nil || info.Revision != t.rev {
			return false
		}
		if rec.Status == c.Uncertain && rec.Code == bridge.InterruptedDuringTools {
			v.mu.Lock()
			if s.canProbeLocked(v, time.Now()) && pendingKey(v) == key && v.view.Required[t.step] == t.rev && v.recovery.Pending[t.step].OperationID == req.OperationID {
				msg := v.nodeLabelLocked(req.To) + " 在处理「" + t.step + "」时重启。写入或命令可能已经执行，还没有完成回执。请核对实际成果，系统不会自动重复执行。"
				if !slices.Contains(v.view.Events, msg) {
					v.view.Answer = msg
					v.view.Events = append(v.view.Events, msg)
					v.view.Updated = time.Now().UnixMilli()
					_ = v.saveLocked()
				}
			}
			v.mu.Unlock()
			return false
		}
		if rec.Status == c.Cancelled && rec.Code == bridge.InterruptedBeforeTools && req.Capability == bridge.PlanCapability && t.rev != 0 {
			interrupted[req.OperationID] = t.rev
		} else if rec.Status != c.Committed {
			return false
		}
	}
	return ctx.Err() == nil && s.resumeChecked(id, v, key, interrupted) == nil
}
