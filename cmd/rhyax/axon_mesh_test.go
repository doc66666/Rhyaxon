//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestAxonSwarmQueueAndChat(t *testing.T) {
	var called atomic.Int32
	a := planNode(t, "root", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if in.Goal == "hold" {
			return hold(ctx, in)
		}
		if in.Role == "chat" {
			return "CHAT_OK", nil
		}
		if in.Role != "delegate" {
			return "", c.ErrInvalid
		}
		called.Add(1)
		return `{"action":"complete","text":"done"}`, nil
	}))
	n := 1
	_, err := a.engine.Send(rhyax.Command{Op: "axonLimit", AxonLimit: &n})
	mustPlan(t, err)
	ctx, release := context.WithCancel(t.Context())
	defer release()
	_, err = a.engine.NewPlanLane().Start(ctx, "delegate", "policy", "hold")
	mustPlan(t, err)
	var ids []string
	for i := 0; i < 2; i++ {
		raw, _ := json.Marshal(planInput{Goal: "整理汇总", Swarm: true, Discover: true})
		got, err := a.action(t.Context(), request{Op: "plan", Payload: raw, ID: []string{"swarm-first", "swarm-next"}[i]})
		mustPlan(t, err)
		ids = append(ids, got.(string))
		if i == 0 {
			_, err = a.engine.Send(rhyax.Command{Op: "chat", Text: "你好"})
			mustPlan(t, err)
		}
	}
	for until := time.Now().Add(9 * time.Second); ; {
		if strings.Contains(string(a.engine.Console()), "CHAT_OK") && a.plans.get(ids[0]).snapshot().State["1"] == "queued" && a.plans.get(ids[1]).snapshot().State["1"] == "queued" {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("no progress %+v %+v", a.plans.get(ids[0]).snapshot(), a.plans.get(ids[1]).snapshot())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if called.Load() != 0 {
		t.Fatal("over capacity")
	}
	release()
	for _, id := range ids {
		p := wait33(t, a, id)
		if p.Phase != "completed" || len(p.Steps) != 1 || p.Steps[0].Node != a.host.Node || p.Answer != "done" {
			t.Fatal(p)
		}
	}
	if called.Load() != 2 {
		t.Fatal(called.Load())
	}
}

func TestAxonSwarmLocalHandoff(t *testing.T) {
	var turns atomic.Int32
	a := planNode(t, "root", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if turns.Add(1) == 1 {
			return `{"action":"handoff","node":"lab/other","text":"receipt-A"}`, nil
		}
		var w bridge.TextWork
		if json.Unmarshal([]byte(in.Goal), &w) != nil || !strings.Contains(in.Goal, "receipt-B") {
			return "", c.ErrInvalid
		}
		return `{"action":"complete","text":"joined"}`, nil
	}))
	b := planNode(t, "other", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if !strings.Contains(in.Goal, "receipt-A") {
			return "", c.ErrInvalid
		}
		return `{"action":"handoff","node":"lab/root","text":"receipt-B"}`, nil
	}))
	pairPlan(t, a, b)
	_, err := b.action(t.Context(), request{Op: "allowSwarm", Peer: a.host.Node})
	mustPlan(t, err)
	id, err := a.startPlan(planInput{Goal: "协作", Swarm: true, Entry: a.host.Node, Peers: []string{a.host.Node, b.host.Node}})
	mustPlan(t, err)
	p := wait33(t, a, id)
	if p.Phase != "completed" || p.Answer != "joined" || len(p.Steps) != 3 {
		t.Fatal(p)
	}
}

func TestAxonPlanSameDeviceParallel(t *testing.T) {
	both := make(chan struct{})
	var n atomic.Int32
	a := planNode(t, "root", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		switch in.Role {
		case "navigator":
			return `{"steps":[{"id":"first","node":"lab/root","check":"first"},{"id":"second","node":"lab/root","check":"second"}]}`, nil
		case "reconcile":
			return `{"answer":"joined"}`, nil
		case "delegate":
			if n.Add(1) == 2 {
				close(both)
			}
			select {
			case <-both:
				return "done", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return "", c.ErrInvalid
	}))
	id, err := a.startPlan(planInput{Goal: "独立核查", Peers: []string{a.host.Node}})
	mustPlan(t, err)
	if p := wait33(t, a, id); p.Phase != "completed" || n.Load() != 2 {
		t.Fatal(p)
	}
}

// Keep every holder active until the last one arrives, so the old book-size
// threshold cannot pass this test by recycling a finished conversation.
func TestAxonManySwarmsTogether(t *testing.T) {
	const count = 18
	entered := make(chan struct{}, count)
	release := make(chan struct{})
	a := planNode(t, "root", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if in.Role != "delegate" {
			return "", c.ErrInvalid
		}
		entered <- struct{}{}
		select {
		case <-release:
			return `{"action":"complete","text":"done"}`, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}))
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	ids := make([]string, count)
	for i := range ids {
		id, err := a.startPlan(planInput{Goal: fmt.Sprintf("独立汇总 #%d", i), Swarm: true, Discover: true})
		mustPlan(t, err)
		ids[i] = id
	}
	timeout := time.After(20 * time.Second)
	for i := range ids {
		select {
		case <-entered:
		case <-timeout:
			t.Fatalf("entered %d/%d: %+v", i, count, a.engine.Delegations())
		}
	}
	if n := a.engine.Delegations().Running; n != count {
		t.Fatal(n)
	}
	unblock()
	for _, id := range ids {
		p := wait33(t, a, id)
		if p.Phase != "completed" || p.Answer != "done" {
			t.Fatalf("%s: %s", p.Phase, p.Answer)
		}
	}
}
