//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Drop only the response to a remote start that has already been accepted.
// A subsequent outage must never cause a second dispatch on the caller.
type deskAckLink struct {
	*meshLink
	offline atomic.Bool
	starts  atomic.Int32
}

func (l *deskAckLink) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	var q deskRequest
	if r.Capability != "directory.desk" || json.Unmarshal(r.Arguments, &q) != nil || q.Action != "plan.available" && q.Action != "start" {
		return l.meshLink.Send(ctx, p, r)
	}
	if l.offline.Load() {
		return c.Receipt{}, c.ErrOffline
	}
	result, err := l.meshLink.Send(ctx, p, r)
	if err == nil && q.Action == "start" && l.starts.Add(1) == 1 {
		l.offline.Store(true)
		return c.Receipt{}, c.ErrOffline
	}
	return result, err
}

func TestDeskFallbackBeforeStartOnly(t *testing.T) {
	owner := freshID("u-") + "/"
	model := modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) { <-ctx.Done(); return "", ctx.Err() })
	boss := enrolledStation(t, owner+freshID("d-"), model)
	a := enrolledStation(t, owner+freshID("d-"), model)
	deskPair(t, boss, a)
	drainDesk(t, boss)
	if a.deskIndex().Choice.Node != boss.host.Node {
		mustPlan(t, a.chooseLeader(boss.host.Node, a.deskIndex().Choice.Version))
		drainDesk(t, a)
	}
	tap := &deskAckLink{meshLink: a.link.(*meshLink)}
	a.link = tap
	defer func() {
		for _, s := range []*station{boss, a} {
			for _, p := range s.plans.list() {
				_ = s.plans.stop(p.ID)
			}
		}
	}()
	input := planInput{Discover: true, Goal: "统计库存差异"}
	if _, err := a.routePlan(t.Context(), input, "lost"); err == nil || tap.starts.Load() != 1 {
		t.Fatal("expected a lost acknowledgement", err, tap.starts.Load())
	}
	if _, err := a.routePlan(t.Context(), input, "lost"); err == nil || len(a.plans.list()) != 0 {
		t.Fatal("ambiguous start ran locally")
	}
	local, err := a.routePlan(t.Context(), input, "fresh")
	mustPlan(t, err)
	if a.plans.get(local) == nil || a.deskIndex().Choice.Node != boss.host.Node {
		t.Fatal("must only coordinate the new task locally")
	}
	tap.offline.Store(false)
	same, err := a.routePlan(t.Context(), input, "fresh")
	mustPlan(t, err)
	if same != local || tap.starts.Load() != 1 || len(boss.plans.list()) != 1 || len(a.plans.list()) != 1 {
		t.Fatal("pinned task replayed after recovery")
	}
}
