package main

import (
	"cmp"
	"context"
	"log"
	"slices"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Only materialized, owner-authenticated snapshots can populate conversation.
// Never replace the original request with a shortened desk control packet.
func (s *station) projectChatTurn(p planProgress, recovered bool) bool {
	if s.engine == nil || p.Creator != s.host.Node || p.Parent != "" || p.Detail != "" || p.Goal == "" {
		return false
	}
	p = presentedPlan(p, s.host.Node)
	mode := "司南计划"
	if p.Swarm {
		mode = "蜂群协作"
	} else if p.Project {
		mode = "工程协作"
	}
	phase := p.Phase
	if p.Paused {
		phase = "paused"
	}
	if err := s.engine.SyncPlanTurn(rhyax.PlanTurn{ID: p.ID, Mode: mode, Goal: p.Goal, Phase: phase, Term: p.Term, Revision: p.Revision, Updated: p.Updated, Answer: p.Answer, Recovered: recovered}); err != nil {
		log.Printf("plan %s chat sync pending: %v", p.ID, err)
		return false
	}
	return true
}

// Also repairs the window between remote acceptance and a lost start reply.
// Engine persistence is idempotent and retried after disk or connection errors.
func (s *station) watchPlanChat(ctx context.Context) {
	// Keep desk/engine disk I/O off the network heartbeat loop. Compare
	// strings, not full graph copies. Never hold a desk lock at commit.
	type version struct {
		phase, answer  string
		paused         bool
		term, revision uint64
		updated        int64
	}
	seen := map[string]version{}
	var nextFiles time.Time
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if s.leaving.Load() {
			return
		}
		var rows []planProgress
		latest := map[string]uint64{}
		collect := func(p planProgress) {
			if p.Creator == s.host.Node && p.Parent == "" && p.Detail == "" && p.Goal != "" {
				latest[p.ID] = max(latest[p.ID], p.Term)
				rows = append(rows, p)
			}
		}
		s.plans.mu.Lock()
		items := slices.Clone(s.plans.items)
		s.plans.mu.Unlock()
		if !time.Now().Before(nextFiles) && s.engine != nil {
			root := s.engine.PlanRoot()
			for _, v := range items {
				s.checkPlanFiles(v, root)
			}
			if err := s.engine.RefreshDeliveries(); err != nil {
				log.Printf("refresh delivery view: %v", err)
			}
			nextFiles = time.Now().Add(5 * time.Second)
		}
		for _, v := range items {
			v.mu.Lock()
			collect(v.view)
			v.mu.Unlock()
		}
		s.desk.mu.Lock()
		for _, p := range s.desk.state.Interrupted {
			collect(p)
		}
		epochs := s.ownerEpochs()
		for _, p := range s.desk.state.Remote {
			if s.visibleCopyLocked(p, epochs) {
				collect(p)
			}
		}
		s.desk.mu.Unlock()
		slices.SortStableFunc(rows, func(a, b planProgress) int { return cmp.Compare(a.Updated, b.Updated) })
		next := make(map[string]version, len(rows))
		for _, p := range rows {
			if p.Term < latest[p.ID] {
				continue
			}
			key := version{p.Phase, p.Answer, p.Paused, p.Term, p.Revision, p.Updated}
			if pendingFiles(p, s.host.Node) {
				key.phase = "receiving"
			}
			if seen[p.ID] == key || s.projectChatTurn(p, true) {
				next[p.ID] = key
			}
		}
		seen = next
	}
}
