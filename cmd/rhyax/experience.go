package main

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	emb "github.com/doc66666/Rhyaxon/internal/embedding"
	"github.com/doc66666/Rhyaxon/internal/learning"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type experienceHit struct {
	Capability string `json:"capability"`
	Title      string `json:"title"`
	Local      bool   `json:"local"`
	Shared     bool   `json:"shared"`
}

func (s *station) experiences(now time.Time) map[string]experienceHit {
	catalog := bridge.CapabilityCatalog()
	out := map[string]experienceHit{}
	include := func(seen map[string]time.Time, local bool) {
		for id, at := range seen {
			if catalog[id] == "" || !now.Before(at.Add(routeRetention)) {
				continue
			}
			h := out[id]
			h.Capability, h.Title = id, catalog[id]
			if local {
				h.Local = true
			} else {
				h.Shared = true
			}
			out[id] = h
		}
	}
	epochs := s.ownerEpochs()
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	include(d.state.Routes.Seen, true)
	for peer, h := range d.hints {
		if h.epoch != "" && epochs[peer] == h.epoch && d.state.Routes.Share[peer] == h.epoch && now.Before(h.until) {
			include(h.seen, false)
		}
	}
	return out
}

// The in-memory vector cache stores public dictionary entries only. Private
// history, owner IDs, peers and consent state never become vector documents.
func (s *station) searchExperience(ctx context.Context, text string) ([]experienceHit, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 1024 || workspace.Redact(text) != text {
		return nil, c.ErrInvalid
	}
	initial := s.experiences(time.Now())
	q := c.MemoryQuery{Scope: "capability-v1", Text: text, Limit: 4}
	for id, h := range initial {
		q.Allowed = append(q.Allowed, c.MemoryCandidate{Revision: id, Title: h.Title, Tags: []string{id}})
	}
	var ids []string
	var err error
	if exact := bridge.CapabilityID(text); exact != "" {
		ids = []string{exact}
	} else if len(q.Allowed) > 0 {
		err = emb.ErrUnavailable
		if v := s.vectors; v != nil && v.started.Load() && v.experience != nil && v.status().Providers > 0 && v.rankingExperience.CompareAndSwap(false, true) {
			func() {
				defer v.rankingExperience.Store(false)
				call, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
				defer cancel()
				inventory := func() emb.Inventory {
					var items []c.MemoryCandidate
					for id, title := range bridge.CapabilityCatalog() {
						items = append(items, c.MemoryCandidate{Revision: id, Title: title, Tags: []string{id}})
					}
					slices.SortFunc(items, func(a, b c.MemoryCandidate) int { return strings.Compare(a.Revision, b.Revision) })
					return emb.Inventory{Scope: q.Scope, Items: items}
				}
				if v.experience.Reconcile(call, inventory, v.encode) != nil {
					return
				}
				reply, e := v.encode(call, emb.Request{Space: emb.Space, Query: true, Texts: []string{emb.QueryText(text)}})
				if e == nil && len(reply.Vectors) == 1 {
					ids, err = v.experience.Prepared(reply.Vectors[0]).Rank(call, q)
				}
			}()
		}
		if err != nil {
			ids, err = learning.NewMemoryRanker().Rank(ctx, q)
		}
	}
	if err != nil {
		return nil, err
	}
	current := s.experiences(time.Now())
	hits := []experienceHit{}
	for _, key := range ids {
		prior := initial[key]
		h := current[key]
		h.Local = h.Local && prior.Local
		h.Shared = h.Shared && prior.Shared
		if h.Local || h.Shared {
			hits = append(hits, h)
		}
	}
	return hits, ctx.Err()
}
