package main

import (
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
func (s *station) projectScope(selected []string) ([]string, map[string]string, error) {
	if len(selected) > 16 {
		return nil, nil, c.ErrInvalid
	}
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
	ids := []string{}
	grants := map[string]string{}
	for _, peer := range peers {
		if peer.Subject != s.host.Owner || len(selected) > 0 && !slices.Contains(selected, peer.Node) {
			continue
		}
		for _, g := range peer.Shares {
			if g.Kind != "plan" || !g.Project || g.Profile == nil || g.ID == "" || g.Peer != s.host.Node || g.BoundTask != "" || !g.Expires.After(time.Now()) || !supportsProjects(g.Profile.Tools) {
				continue
			}
			ids = append(ids, peer.Node)
			grants[peer.Node] = g.ID
			break
		}
	}
	if len(ids) == 0 || len(selected) > 0 && len(ids) != len(selected) {
		return nil, nil, c.ErrDenied
	}
	if len(ids) > 16 {
		return nil, nil, c.ErrInvalid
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
			if initial && r.Slots <= 0 {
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
	limit := maxHints
	if initial {
		limit = planBatchLimit
	}
	for _, p := range options[:min(limit, len(options))] {
		out[p.id] = pins[p.id]
	}
	return out
}
