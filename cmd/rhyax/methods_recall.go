package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	emb "github.com/doc66666/Rhyaxon/internal/embedding"
	"github.com/doc66666/Rhyaxon/internal/learning"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Never encode the actual instructions, even on a shared GPU. The exact
// phrase and title/tag indexes are local fallbacks, not CPU model inference.
func (s *station) rankMethods(ctx context.Context, q c.MemoryQuery) []string {
	if v := s.vectors; v != nil && v.started.Load() && v.methods != nil && v.status().Providers > 0 && v.rankingMethods.CompareAndSwap(false, true) {
		defer v.rankingMethods.Store(false)
		call, cancel := context.WithTimeout(ctx, 650*time.Millisecond)
		defer cancel()
		inventory := func() emb.Inventory { return emb.Inventory{Scope: q.Scope, Items: q.Allowed} }
		if err := v.methods.Reconcile(call, inventory, v.encode); err == nil {
			reply, err := v.encode(call, emb.Request{Space: emb.Space, Query: true, Texts: []string{emb.QueryText(q.Text)}})
			if err == nil && len(reply.Vectors) == 1 {
				if ids, err := v.methods.Prepared(reply.Vectors[0]).Rank(call, q); err == nil {
					v.queries.Add(1)
					return ids
				}
			}
		}
		v.fallbacks.Add(1)
	}
	ids, _ := learning.NewMemoryRanker().Rank(ctx, q)
	return ids
}
func (s *station) recallMethods(ctx context.Context, text string) string {
	d := &s.desk
	d.mu.Lock()
	if len(d.state.Methods.Records) == 0 {
		d.mu.Unlock()
		return ""
	}
	d.mu.Unlock()
	text = strings.TrimSpace(text)
	if text == "" || workspace.Redact(text) != text {
		return ""
	}
	q := c.MemoryQuery{Scope: "adopted-methods-v1", Text: text, Limit: 2}
	now := time.Now()
	epochs := s.ownerEpochs()
	d.mu.Lock()
	for key, item := range d.state.Methods.Records {
		e := item.Entry
		if item.OriginEpoch == "" || !item.valid(epochs, now) {
			continue
		}
		if in := d.methods[e.SourceNode]; in != nil && in.stale {
			continue
		}
		q.Allowed = append(q.Allowed, c.MemoryCandidate{Revision: key, Title: e.Title, Tags: slices.Clone(e.Tags), UpdatedUnixNano: e.IssuedAt.UnixNano()})
	}
	d.mu.Unlock()
	if len(q.Allowed) == 0 {
		return ""
	}
	slices.SortFunc(q.Allowed, func(a, b c.MemoryCandidate) int { return strings.Compare(a.Revision, b.Revision) })
	ids := s.rankMethods(ctx, q)
	if len(ids) == 0 || ctx.Err() != nil {
		return ""
	}
	epochs = s.ownerEpochs()
	d.mu.Lock()
	defer d.mu.Unlock()
	var selected, keys []string
	now = time.Now()
	for _, key := range ids {
		item, ok := d.state.Methods.Records[key]
		if !ok || item.OriginEpoch == "" || !item.valid(epochs, now) {
			continue
		}
		if in := d.methods[item.Entry.SourceNode]; in != nil && in.stale {
			continue
		}
		if slices.Contains(selected, item.Body) {
			continue
		}
		selected = append(selected, item.Body)
		keys = append(keys, key)
	}
	if len(selected) == 0 {
		return ""
	}
	// Count actual injections, not page views or search candidates.
	_ = d.update(func(st *deskState) {
		for _, key := range keys {
			item := st.Methods.Records[key]
			item.Uses++
			st.Methods.Records[key] = item
		}
	})
	raw, _ := json.Marshal(selected)
	return string(raw)
}
