//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestRemotePlanGraphAndEdits(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 55*time.Second)
	defer stop()
	var originals, downstream, appendCalls atomic.Int32
	started := make(chan struct{})
	gated := make(chan struct{})
	leader := planNode(t, "lead", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role == "navigator" {
			if strings.Contains(in.Goal, "continueFrom") {
				return `{"steps":[{"id":"new","node":"lab/second","check":"extend","depends":["merge"]}]}`, nil
			}
			return `{"steps":[{"id":"origin","node":"lab/first","check":"source"},{"id":"merge","node":"lab/second","check":"report","depends":["origin"]}]}`, nil
		}
		if !strings.Contains(in.Goal, "edited") {
			return "", errors.New("missing edits")
		}
		return `{"answer":"done"}`, nil
	}))
	a := planNode(t, "first", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		switch originals.Add(1) {
		case 1:
			close(started)
			<-ctx.Done()
			return "", ctx.Err()
		case 2:
			if !strings.Contains(in.Guidance, "adjust") {
				return "", errors.New("wrong amendment")
			}
			return "edited", nil
		}
		if !strings.Contains(in.Goal, "rollback") {
			return "", errors.New("missed rollback")
		}
		return "edited-again", nil
	}))
	b := planNode(t, "second", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if strings.Contains(in.Goal, "extend") {
			appendCalls.Add(1)
			if !strings.Contains(in.Goal, "second-delivery") {
				return "", errors.New("missing prior handoff")
			}
			return "extended", nil
		}
		if downstream.Add(1) == 1 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-gated:
				return "stale", nil
			}
		}
		if !strings.Contains(in.Goal, "edited-again") {
			return "", errors.New("missed new handoff")
		}
		return "second-delivery", nil
	}))
	viewer := planNode(t, "viewer", offline{})
	grantPlan(t, leader, a, "a")
	grantPlan(t, leader, b, "b")
	pairPlan(t, leader, viewer)
	id, err := leader.startPlan(planInput{Goal: "order", Peers: []string{a.host.Node, b.host.Node}})
	mustPlan(t, err)
	v := leader.plans.items[0]
	defer v.cancel()
	grant := func(guide bool) bridge.Share {
		share, err := leader.action(ctx, request{Op: "sharePlan", Task: id, Peer: viewer.host.Node, Guide: guide})
		mustPlan(t, err)
		return share.(bridge.Share)
	}
	share := grant(false)
	snapshot := func() planProgress {
		view, err := viewer.action(ctx, request{Op: "planGraph", Peer: leader.host.Node, Share: share})
		mustPlan(t, err)
		p := view.(planProgress)
		if p.ID != id || p.Folder != "" || p.Checks != nil || p.Events != nil {
			t.Fatal("private fields", p)
		}
		return p
	}
	send := func(e bridge.PlanEdit) error {
		raw, _ := json.Marshal(e)
		_, err := viewer.action(ctx, request{Op: "editPlan", ID: id, Peer: leader.host.Node, Share: share, Payload: raw})
		return err
	}
	wait := func(step string) planProgress {
		for ctx.Err() == nil {
			p := snapshot()
			if p.Phase != "running" && p.Phase != "planning" {
				t.Fatal("unexpected early stop", v.snapshot(), originals.Load(), downstream.Load())
			}
			if p.Targets[step] != "" {
				return p
			}
			time.Sleep(120 * time.Millisecond)
		}
		t.Fatal("no target", step)
		return planProgress{}
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	p := wait("origin")
	edit := bridge.PlanEdit{ID: "first", Revision: 1, Step: "origin", Attempt: p.Targets["origin"], Kind: "guide", Text: "adjust"}
	share.Guide = true // changing the client projection cannot grant permission
	if err := send(edit); !errors.Is(err, c.ErrDenied) {
		t.Fatal("read-only", err)
	}
	share = grant(true)
	mustPlan(t, send(edit))
	mustPlan(t, send(edit))
	wrong := edit
	wrong.Text = "fork"
	if err := send(wrong); !errors.Is(err, c.ErrConflict) {
		t.Fatal("replay", err)
	}
	p = wait("merge")
	if p.Partial["origin"] != "edited" || p.Revision != 2 || p.Changes[0].Author != viewer.host.Node {
		t.Fatal(p)
	}
	rollback := bridge.PlanEdit{ID: "second", Step: "origin", Revision: 1, Kind: "redo", Text: "rollback"}
	if err := send(rollback); !errors.Is(err, c.ErrConflict) {
		t.Fatal("stale request", err)
	}
	rollback.Revision = 2
	mustPlan(t, send(rollback))
	if snapshot().PendingStep != "origin" {
		t.Fatal("not queued")
	}
	close(gated)
	select {
	case <-v.done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	p = snapshot()
	if p.Phase != "completed" || p.Revision != 3 || p.Partial["merge"] != "second-delivery" {
		t.Fatal(p)
	}
	extend := bridge.PlanEdit{ID: "third", Step: "merge", Revision: 3, Kind: "continue", Text: "one more"}
	mustPlan(t, send(extend))
	mustPlan(t, send(extend))
	v.mu.Lock()
	done := v.done
	v.mu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	p = snapshot()
	if p.Phase != "completed" || p.Revision != 4 || p.Partial["new"] != "extended" || len(p.Steps) != 3 || originals.Load() != 3 || downstream.Load() != 2 || appendCalls.Load() != 1 {
		t.Fatal(p, originals.Load(), downstream.Load(), appendCalls.Load())
	}
	leader.host.Revoke(share.ID)
	if err := send(extend); !errors.Is(err, c.ErrDenied) {
		t.Fatal("revoked", err)
	}
	if _, err := viewer.action(ctx, request{Op: "planGraph", Peer: leader.host.Node, Share: share}); !errors.Is(err, c.ErrDenied) {
		t.Fatal("revoked read", err)
	}
}

// A title and a step name need not be unique across projects. Even a client
// that replaces the task field on a copied grant must not cross this boundary.
func TestRemotePlanSameTitleQueuedEdit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	started := make(chan string, 2)
	release := make(chan struct{})
	leader := planNode(t, "lead", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role != "navigator" {
			return `{"answer":"ok"}`, nil
		}
		name := "alpha"
		if strings.Contains(in.Goal, "lab/beta") {
			name = "beta"
		}
		return strings.ReplaceAll(`{"steps":[{"id":"first","node":"lab/worker","check":"source"},{"id":"last","node":"lab/worker","check":"summary","depends":["first"]}]}`, "lab/worker", "lab/"+name), nil
	}))
	viewer := planNode(t, "viewer", offline{})
	pairPlan(t, leader, viewer)
	var plans []*voyage
	for _, name := range []string{"alpha", "beta"} {
		var n atomic.Int32
		worker := planNode(t, name, modelFunc(func(c context.Context, in rhyax.Input) (string, error) {
			switch n.Add(1) {
			case 1:
				started <- name
				select {
				case <-release:
					return "upstream", nil
				case <-c.Done():
					return "", c.Err()
				}
			case 2:
				if !strings.Contains(in.Goal, "upstream") || strings.Contains(in.Goal, "selected-only") != (name == "alpha") {
					return "", errors.New("project mismatch")
				}
				return "ok", nil
			default:
				return "", errors.New("duplicate execution")
			}
		}))
		grantPlan(t, leader, worker, name)
		id, err := leader.startPlan(planInput{Goal: "same title", Peers: []string{worker.host.Node}})
		mustPlan(t, err)
		v := leader.plans.get(id)
		defer v.cancel()
		plans = append(plans, v)
		select {
		case <-started:
		case <-v.done:
			t.Fatal(v.snapshot())
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	a, b := plans[0].snapshot(), plans[1].snapshot()
	grant, err := leader.action(ctx, request{Op: "sharePlan", Peer: viewer.host.Node, Task: a.ID, Guide: true})
	mustPlan(t, err)
	raw, _ := json.Marshal(bridge.PlanEdit{ID: "pick", Kind: "redo", Step: "last", Revision: 1, Text: "selected-only"})
	req := request{Op: "editPlan", Peer: leader.host.Node, ID: b.ID, Share: grant.(bridge.Share), Payload: raw}
	req.Share.Task = b.ID
	if _, err = viewer.action(ctx, req); !errors.Is(err, c.ErrDenied) {
		t.Fatal("cross-plan edit", err)
	}
	req.ID, req.Share.Task = a.ID, a.ID
	_, err = viewer.action(ctx, req)
	mustPlan(t, err)
	close(release)
	for i, v := range plans {
		select {
		case <-v.done:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		p := v.snapshot()
		if p.Phase != "completed" || p.Applied["first"] != 1 || p.Applied["last"] != uint64(2-i) || len(p.Changes) != 1-i {
			t.Fatal(p)
		}
	}
}
