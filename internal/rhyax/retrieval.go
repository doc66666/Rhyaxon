package rhyax

import (
	"context"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/pool"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type rankedMemory struct {
	scope, query string
	ids          []string
}

// Explicitly opted-in encoder. MemoryRetriever.Rank remains a local-only API.
type VectorQuery func(context.Context, string) (c.MemoryRetriever, error)

func (e *Engine) SetVectorQuery(f VectorQuery) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.vectorQuery = f
}

type MemoryGeneration struct {
	Scope, Recall, Today string
	Revision             uint64
}

func (e *Engine) MemoryGeneration() MemoryGeneration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return MemoryGeneration{e.owner().ID, e.recallDay, time.Now().Format(dayLayout), e.pool.Generation()}
}

func (e *Engine) IndexableMemory() (string, []c.MemoryCandidate) {
	e.mu.Lock()
	scope, day := e.owner().ID, e.recallDay
	e.mu.Unlock()
	return scope, e.memoryCandidates(scope, day)
}
func (e *Engine) memoryCandidates(scope, day string) []c.MemoryCandidate {
	var items []c.MemoryCandidate
	for _, v := range e.pool.Recent(scope, 2048) {
		if v.Stage == "end" && currentDay(v, day) {
			items = append(items, c.MemoryCandidate{Revision: v.ID, Title: workspace.Redact(v.Title), Tags: append([]string(nil), v.Tags...), UpdatedUnixNano: v.Time})
		}
	}
	return items
}

func (e *Engine) SetRetriever(r c.MemoryRetriever) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.retriever = r
}

// Call outside the engine lock. A provider ignoring cancellation can only
// occupy one slot. Another request then uses the original local index.
func (e *Engine) rank(cmd Command) *rankedMemory {
	q := strings.TrimSpace(cmd.Text)
	if cmd.Op != "chat" || q == "" || len(q) > maxText*4 || pool.HasSelector(q) || anyText(q, "继续刚才", "继续上次") {
		return nil
	}
	if _, ok := directTool(q); ok {
		return nil
	}
	e.mu.Lock()
	r, scope, day, prepare := e.retriever, e.owner().ID, e.recallDay, e.vectorQuery
	if (r == nil && prepare == nil) || e.ranking || e.stopped || cmd.Session != "" && cmd.Session != scope {
		e.mu.Unlock()
		return nil
	}
	e.ranking = true
	e.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	reply := make(chan *rankedMemory, 1)
	go func() {
		var result *rankedMemory
		defer func() { e.mu.Lock(); e.ranking = false; e.mu.Unlock(); reply <- result }()
		req := c.MemoryQuery{Scope: scope, Text: workspace.Redact(q), Limit: 1}
		if anyText(q, "合并", "综合", "结合") {
			req.Limit = 4
		}
		eligible := map[string]bool{}
		req.Allowed = e.memoryCandidates(scope, day)
		for _, v := range req.Allowed {
			eligible[v.Revision] = true
		}
		if prepare != nil && len(req.Allowed) > 0 {
			if local, err := prepare(ctx, req.Text); err == nil && local != nil {
				r = local
			}
		}
		if r == nil {
			return
		}
		ids, err := r.Rank(ctx, req)
		if err != nil || len(ids) > req.Limit {
			return
		}
		for _, id := range ids {
			if !eligible[id] {
				return
			}
			delete(eligible, id)
		}
		result = &rankedMemory{scope, q, append([]string(nil), ids...)}
	}()
	select {
	case <-ctx.Done():
		return nil
	case result := <-reply:
		return result
	}
}
func currentDay(v pool.Version, recall string) bool {
	day := time.Unix(0, v.Time).Format(dayLayout)
	return day >= time.Now().AddDate(0, 0, -2).Format(dayLayout) || day == recall
}
func (e *Engine) selected(x *Session, m *Message, q string) ([]pool.Version, error) {
	if m != nil && m.ranked != nil && m.ranked.scope == x.ID && m.ranked.query == q {
		var out []pool.Version
		for _, id := range m.ranked.ids {
			vs, err := e.pool.Candidates(x.ID, "版本 "+id)
			if err != nil || len(vs) != 1 || vs[0].ID != id || vs[0].Stage != "end" || !currentDay(vs[0], e.recallDay) {
				return e.candidates(x, q)
			}
			out = append(out, vs[0])
		}
		return out, nil
	}
	return e.candidates(x, q)
}
