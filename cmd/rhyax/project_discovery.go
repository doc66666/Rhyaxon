package main

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Freeze the owner's consent at submission. An introduction, a fresh grant
// replacing the original, or a device paired later cannot expand this task.
func (s *station) projectScope(selected []string, tool string) ([]string, map[string]string, error) {
	peers := s.link.localPeers().Peers
	// A long selection or pairing session may outlive the local directory.
	// Renew only previously observed, explicitly selected peers. Never fan
	// out during automatic discovery or reuse a stale offer on an error.
	if len(selected) != 0 {
		var stale []string
		for _, p := range peers {
			if p.Subject == s.host.Owner && p.directoryStale && p.Tier != "cooldown" && slices.Contains(selected, p.Node) {
				stale = append(stale, p.Node)
			}
		}
		if len(stale) != 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			var group sync.WaitGroup
			slots := make(chan struct{}, 4)
			for _, id := range stale {
				group.Go(func() {
					select {
					case slots <- struct{}{}:
						defer func() { <-slots }()
						_ = s.link.refresh(ctx, id)
					case <-ctx.Done():
					}
				})
			}
			group.Wait()
			cancel()
			peers = s.link.localPeers().Peers
		}
	}
	type worker struct {
		id, grant string
		slots     int
	}
	var workers []worker
	seen := 0
	if (len(selected) == 0 || slices.Contains(selected, s.host.Node)) && s.engine != nil && s.engine.PlanRoot() != "" && s.host.Profile != nil && !s.ownWorkPaused() {
		local := s.host.Profile()
		if !local.CommunicationOnly() && slices.Contains(local.Tools, tool) {
			workers = append(workers, worker{s.host.Node, localProjectGrant(s.fingerprint), local.Slots})
			seen++
		}
	}
	for _, peer := range peers {
		if peer.Subject != s.host.Owner || len(selected) > 0 && !slices.Contains(selected, peer.Node) {
			continue
		}
		hasOffer := false
		for _, g := range peer.Shares {
			if g.Kind != "plan" || !g.Project || g.Profile == nil || g.Profile.CommunicationOnly() || g.ID == "" || g.Peer != s.host.Node || g.BoundTask != "" || !g.Expires.After(time.Now()) || !supportsProjects(g.Profile.Tools) {
				continue
			}
			hasOffer = true
			if !slices.Contains(g.Profile.Tools, tool) {
				continue
			}
			workers = append(workers, worker{peer.Node, g.ID, g.Profile.Slots})
			break
		}
		if hasOffer {
			seen++
		}
	}
	if len(selected) > 0 && seen != len(selected) {
		return nil, nil, c.ErrDenied
	}
	if len(workers) == 0 {
		return nil, nil, noProjectWorker{tool}
	}
	slices.SortFunc(workers, func(a, b worker) int {
		return cmp.Or(cmp.Compare(b.slots, a.slots), strings.Compare(a.id, b.id))
	})
	ids := make([]string, 0, len(workers))
	grants := map[string]string{}
	for _, w := range workers {
		ids = append(ids, w.id)
		grants[w.id] = w.grant
	}
	return ids, grants, nil
}

// Rank local hints only. An offline candidate may regain a slot during a
// running plan. Never interpret an observation as a new execution grant.
func (s *station) projectShortlist(v *voyage, pins map[string]string, steps []c.PlanStep, initial bool) map[string]string {
	type option struct {
		id    string
		score int
	}
	var options []option
	if initial && len(steps) == 0 {
		steps = []c.PlanStep{{Check: v.view.Goal}}
	}
nextPeer:
	for _, peer := range s.link.localPeers().Peers {
		id := peer.Node
		if pins[id] == "" || v.recovery.Grants[id] == "" || peer.Tier == "cooldown" {
			continue
		}
		score := -1
		for _, g := range peer.Shares {
			if g.ID != v.recovery.Grants[id] || g.Profile == nil || !g.Project || !g.Expires.After(time.Now()) || g.BoundTask != "" && g.BoundTask != v.view.ID {
				continue
			}
			r := *g.Profile
			if !slices.Contains(r.Tools, projectLanguage(v.view.Goal)) {
				continue
			}
			if initial && r.Slots <= 0 && !r.Queueable {
				continue nextPeer
			}
			score = min(r.Slots, 4)
			// Screen static requirements before dialing. Recheck load at
			// the issuer since a previously busy worker can become free.
			r.Node, r.Online, r.Subject, r.Fingerprint, r.Expires = id, true, peer.Subject, pins[id], g.Expires
			r.Slots = max(1, r.Slots)
			// A scarce specialist should not fall out of the first batch just
			// because several general-purpose machines have more free slots.
			feasible := initial
			for _, st := range steps {
				if st.Requires != nil {
					match, err := bridge.Match([]c.Resources{r}, *st.Requires, time.Now())
					if err != nil || len(match) == 0 {
						continue
					}
				}
				feasible = true
				if slices.ContainsFunc(r.Tags, func(tag string) bool { return tag != "" && strings.Contains(st.Check, tag) }) {
					score += 8
				}
			}
			if !feasible {
				continue nextPeer
			}
			break
		}
		if initial && score < 0 {
			continue
		}
		options = append(options, option{id, score})
	}
	slices.SortStableFunc(options, func(a, b option) int { return b.score - a.score })
	out := map[string]string{}
	// Bound a discovery pass, never the size of a job or an explicit selection.
	if s.host != nil {
		if pin := pins[s.host.Node]; pin != "" && pin == s.fingerprint && v.recovery.Grants[s.host.Node] == localProjectGrant(pin) {
			out[s.host.Node] = pin
		}
	}
	limit := maxHints
	if initial && v.recovery.Explicit {
		limit = len(options)
	}
	for _, p := range options[:min(limit, len(options))] {
		out[p.id] = pins[p.id]
	}
	return out
}
