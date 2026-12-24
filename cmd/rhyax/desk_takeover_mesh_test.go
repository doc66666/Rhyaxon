//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestDeskHandoff(t *testing.T) {
	user := freshID("u-") + "/"
	create := func(m rhyax.Model) *station { return enrolledStation(t, user+freshID("d-"), m) }
	entered := make(chan struct{}, 1)
	old := create(modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return "", ctx.Err()
	}))
	var delivered atomic.Int32
	worker := create(modelFunc(func(context.Context, rhyax.Input) (string, error) { delivered.Add(1); return "隔离2箱", nil }))
	client := create(offline{})
	next := create(modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		switch in.Role {
		case "discovery":
			return `{"needs":["quality.incoming"]}`, nil
		case "navigator":
			return fmt.Sprintf(`{"steps":[{"id":"qa","node":%q,"check":"隔离破损箱"}]}`, worker.host.Node), nil
		case "reconcile":
			return `{"answer":"隔离2箱"}`, nil
		}
		return "", errors.New("unexpected model role")
	}))
	deskPair(t, old, client)
	deskPair(t, client, next)
	for _, boss := range []*station{old, next} {
		pairForProfile(t, boss, worker)
		_, err := worker.host.AllowPlan(t.Context(), boss.host.Node, []string{"值班质检"})
		mustPlan(t, err)
		mustPlan(t, boss.link.refresh(t.Context(), worker.host.Node))
	}
	drainDesk(t, old)
	var id string
	deskDo(t, client, request{Op: "plan", ID: "quality-start", Payload: deskJSON(planInput{Goal: "判定17箱到货有2箱破损应如何隔离", Peers: []string{worker.host.Node}})}, &id)
	select {
	case <-entered:
	case <-time.After(6 * time.Second):
		t.Fatal("old not started", old.plans.list())
	}
	mustPlan(t, client.chooseLeader(next.host.Node, client.deskIndex().Choice.Version))
	// Losing contact is not a release. A manual attempt must not start a
	// second coordinator during the old execution window.
	mustPlan(t, old.grantDesk(client.host.Node, false))
	if _, err := client.takeoverDesk(t.Context(), id); err == nil || len(next.plans.list()) > 0 {
		t.Fatal("unfenced takeover")
	}
	mustPlan(t, old.grantDesk(client.host.Node, true))
	replacement, err := client.takeoverDesk(t.Context(), id)
	mustPlan(t, err)
	v := next.plans.get(replacement)
	if v == nil {
		t.Fatal("missing handoff")
	}
	select {
	case <-v.done:
	case <-time.After(15 * time.Second):
		v.cancel()
		t.Fatal("stalled")
	}
	p := v.snapshot()
	if p.Previous != id || p.Coordinator != next.host.Node || p.Phase != "completed" || !strings.Contains(p.Answer, "2") || delivered.Load() != 1 {
		t.Fatal(p, delivered.Load())
	}
	if snap := old.plans.get(id).snapshot(); snap.Editable || snap.Resumable || snap.Phase != "cancelled" {
		t.Fatal(snap)
	}
	if err = old.resumePlan(id); err == nil {
		t.Fatal("resurrected old task")
	}
	retry, err := client.takeoverDesk(t.Context(), id)
	mustPlan(t, err)
	if retry != replacement || delivered.Load() != 1 {
		t.Fatal("duplicate handoff")
	}
}

func TestDeskIsolation(t *testing.T) {
	owner := freshID("u-") + "/"
	a := enrolledStation(t, owner+freshID("d-"), offline{})
	b := enrolledStation(t, owner+freshID("d-"), offline{})
	z := enrolledStation(t, freshID("u-")+"/"+freshID("d-"), offline{})
	pairPlan(t, a, z)
	pairForProfile(t, a, b)
	if !errors.Is(a.grantDesk(z.host.Node, true), c.ErrDenied) {
		t.Fatal("foreign user")
	}
	if _, err := b.action(t.Context(), request{Op: "desk.view", Peer: a.host.Node}); err == nil {
		t.Fatal("ungranted")
	}
	mustPlan(t, b.grantDesk(a.host.Node, true))
	forged := deskRequest{Action: "send", Data: json.RawMessage(`{"op":"approve","target":"x","text":"ok","key":"forged1234"}`)}
	if _, err := b.callDesk(t.Context(), a.host.Node, deskRequest{Action: "view"}); err == nil {
		t.Fatal("one-sided admission")
	}
	mustPlan(t, a.grantDesk(b.host.Node, true))
	if _, err := b.callDesk(t.Context(), a.host.Node, forged); err == nil {
		t.Fatal("forwarded engine command")
	}
	if err := z.host.Call(t.Context(), z.link, a.host.Node, bridge.Share{Task: "directory"}, "directory.desk", deskRequest{Action: "view"}, nil); err == nil {
		t.Fatal("member bypassed owner guard")
	}
	if _, err := b.callDesk(t.Context(), a.host.Node, deskRequest{Action: "sync", Delta: &deskDelta{Notices: []deskNotice{{Source: z.host.Node, TimerRun: rhyax.TimerRun{ID: "fake"}}}}}); err == nil {
		t.Fatal("forged notification origin")
	}
	if len(a.deskIndex().Notices) != 0 {
		t.Fatal("unexpected notice")
	}
}
