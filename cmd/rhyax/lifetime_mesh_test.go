//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Set RHYAX_WALL_TEST=16m for the wall-clock soak. Only the test model
// supplies the long workload. All clocks and protocol code are production.
func TestDurableWall(t *testing.T) {
	span, err := time.ParseDuration(os.Getenv("RHYAX_WALL_TEST"))
	if err != nil || span <= 0 {
		t.Skip("opt in with RHYAX_WALL_TEST")
	}
	start := time.Now()
	var active, calls atomic.Int32
	var chunks atomic.Int64
	report := func(msg string) {
		t.Log(time.Now().Format(time.RFC3339), time.Since(start).Round(time.Millisecond), msg, "executions", calls.Load(), "chunks", chunks.Load())
	}
	worker := modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		switch in.Role {
		case "chat":
			return "FRONT_OK", nil
		case "navigator":
			return `{"steps":[{"id":"check","node":"lab/home","check":"核算交付"}]}`, nil
		case "reconcile":
			return `{"answer":"plan-ok"}`, nil
		case "delegate":
			n := calls.Add(1)
			if active.Add(1) != 1 {
				t.Error("capacity exceeded")
			}
			defer active.Add(-1)
			if n == 1 {
				ticker := time.NewTicker(200 * time.Millisecond)
				defer ticker.Stop()
				timer := time.NewTimer(span)
				defer timer.Stop()
				for {
					select {
					case <-ctx.Done():
						return "", ctx.Err()
					case <-timer.C:
						return `{"action":"complete","text":"long-ok"}`, nil
					case <-ticker.C:
						chunks.Add(1)
					}
				}
			}
			if strings.Contains(in.Goal, "核算交付") {
				return "checked", nil
			}
			return `{"action":"complete","text":"swarm-ok"}`, nil
		}
		return "", fmt.Errorf("role %s", in.Role)
	})
	a := planNode(t, "home", worker)
	n := 1
	_, err = a.engine.Send(rhyax.Command{Op: "axonLimit", AxonLimit: &n})
	mustPlan(t, err)
	submit := func(goal string, swarm bool) *voyage {
		in := planInput{Goal: goal, Swarm: swarm, Peers: []string{a.host.Node}}
		if swarm {
			in.Entry = a.host.Node
		}
		id, e := a.startPlan(in)
		mustPlan(t, e)
		v := a.plans.get(id)
		t.Cleanup(v.cancel)
		if _, e = os.Stat(v.path); e != nil || v.snapshot().Deadline != 0 {
			t.Fatal("no durable record", e)
		}
		report("accepted " + goal + " " + id)
		return v
	}
	wait := func(check func() bool) {
		t.Helper()
		for until := time.Now().Add(15 * time.Second); !check(); {
			if time.Now().After(until) {
				t.Fatal("condition timed out")
			}
			time.Sleep(30 * time.Millisecond)
		}
	}
	long := submit("持续执行", true)
	wait(func() bool { return calls.Load() == 1 })
	queued := submit("等待本机", true)
	paused := submit("等待确认恢复", true)
	wait(func() bool {
		return queued.snapshot().State["1"] == "queued" && paused.snapshot().State["1"] == "queued"
	})
	mustPlan(t, a.setPaused(paused.snapshot().ID, true))
	sinan := submit("分工复核", false)
	chat := func(text string) {
		_, e := a.engine.Send(rhyax.Command{Op: "chat", Text: text})
		mustPlan(t, e)
		wait(func() bool { return strings.Contains(string(a.engine.Console()), "FRONT_OK") })
		report("chat " + text + " load=" + fmt.Sprint(a.engine.Delegations()))
	}
	chat("你好")
	report("queue+pause")
	until := time.After(span + time.Minute)
	tick := time.NewTicker(min(time.Minute, span/2))
	defer tick.Stop()
loop:
	for {
		select {
		case <-until:
			t.Fatal("long task not completed")
		case <-long.done:
			break loop
		case <-tick.C:
			report(fmt.Sprintf("long=%s queue=%s paused=%t sinan=%s", long.snapshot().Phase, queued.snapshot().State["1"], paused.snapshot().Paused, sinan.snapshot().Phase))
			if !paused.snapshot().Paused {
				t.Fatal("pause lost")
			}
		}
	}
	for _, v := range []*voyage{long, queued, sinan} {
		select {
		case <-v.done:
		case <-time.After(25 * time.Second):
			t.Fatal(v.snapshot())
		}
		p := v.snapshot()
		report(p.Goal + " " + p.Phase + " " + p.Answer)
		if p.Phase != "completed" {
			t.Fatal(p)
		}
	}
	if !paused.snapshot().Paused || calls.Load() != 3 {
		t.Fatal("paused job ran", paused.snapshot(), calls.Load())
	}
	mustPlan(t, a.resumePlan(paused.snapshot().ID))
	select {
	case <-paused.done:
	case <-time.After(20 * time.Second):
		t.Fatal("resume failed")
	}
	if paused.snapshot().Phase != "completed" || calls.Load() != 4 {
		t.Fatal(paused.snapshot())
	}
	report("all complete")
}

func TestDurableCrashQueue(t *testing.T) {
	const key = "RHYAX_RESTORE_CHILD"
	if d := os.Getenv(key); d != "" {
		a := planNodeAt(t, "home", modelFunc(hold), d)
		blockSlots(t, a)
		for _, name := range []string{"ready", "paused", "planner"} {
			input := planInput{Goal: name, Peers: []string{a.host.Node}}
			if name != "planner" {
				input.Swarm = true
				input.Entry = a.host.Node
			}
			id, e := a.startPlan(input)
			mustPlan(t, e)
			v := a.plans.get(id)
			if input.Swarm {
				for end := time.Now().Add(10 * time.Second); v.snapshot().State["1"] != "queued"; {
					if time.Now().After(end) {
						t.Fatal(v.snapshot())
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
			if name == "paused" {
				mustPlan(t, a.setPaused(id, true))
			}
		}
		os.Exit(42) // no cleanup, no graceful shutdown
	}
	dir := t.TempDir()
	exe, e := os.Executable()
	mustPlan(t, e)
	proc := exec.CommandContext(t.Context(), exe, "-test.run=^TestDurableCrashQueue$")
	proc.Env = append(os.Environ(), key+"="+dir)
	raw, e := proc.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != 42 {
		t.Fatalf("child %v %s", e, raw)
	}
	var count atomic.Int32
	a := planNodeAt(t, "home", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		switch in.Role {
		case "navigator":
			return `{"steps":[{"id":"go","node":"lab/home","check":"review"}]}`, nil
		case "reconcile":
			return `{"answer":"ok"}`, nil
		case "delegate":
			count.Add(1)
			return `{"action":"complete","text":"done"}`, nil
		}
		return "", fmt.Errorf("role %s", in.Role)
	}), dir)
	a.resumeCommitted = true
	jobs := map[string]*voyage{}
	for _, v := range a.plans.items {
		p := v.snapshot()
		jobs[p.Goal] = v
		t.Log("restore", p.Goal, p.Phase, p.Paused, p.State)
	}
	if len(jobs) != 3 || jobs["paused"] == nil || !jobs["paused"].snapshot().Paused {
		t.Fatal("lost jobs", len(jobs))
	}
	for until := time.Now().Add(15 * time.Second); jobs["ready"].snapshot().Phase != "completed" || jobs["planner"].snapshot().Phase != "completed"; {
		if time.Now().After(until) {
			t.Fatal(jobs["ready"].snapshot(), jobs["planner"].snapshot())
		}
		a.wakeReceipts(t.Context(), time.Now())
		time.Sleep(50 * time.Millisecond)
	}
	p := jobs["paused"].snapshot()
	if !p.Paused || count.Load() != 2 {
		t.Fatal(p, count.Load())
	}
	mustPlan(t, a.resumePlan(p.ID))
	if got := wait33(t, a, p.ID); got.Phase != "completed" || count.Load() != 3 {
		t.Fatal(got, count.Load())
	}
}

func TestDurableRemote(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(fmt.Sprint("stop=", stop), func(t *testing.T) {
			text := strings.Repeat("汉字文", 15001)
			started, stopped := make(chan struct{}), make(chan struct{})
			a := planNode(t, "home", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
				if in.Role == "navigator" {
					return `{"steps":[{"id":"a","node":"lab/peer","check":"reading"}]}`, nil
				}
				return `{"answer":"ok"}`, nil
			}))
			b := planNode(t, "peer", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
				close(started)
				if stop {
					defer close(stopped)
					return hold(ctx, in)
				}
				return text, nil
			}))
			grantPlan(t, a, b)
			id, e := a.startPlan(planInput{Goal: "remote", Peers: []string{b.host.Node}})
			mustPlan(t, e)
			v := a.plans.get(id)
			defer v.cancel()
			select {
			case <-started:
			case <-time.After(8 * time.Second):
				t.Fatal(v.snapshot())
			}
			if stop {
				mustPlan(t, a.plans.stop(id))
				select {
				case <-stopped:
				case <-time.After(6 * time.Second):
					t.Fatal("remote worker did not stop")
				}
			}
			select {
			case <-v.done:
			case <-time.After(12 * time.Second):
				t.Fatal("did not finish")
			}
			p := v.snapshot()
			t.Log(p.Phase, p.Answer, len(p.Partial["a"]), p.Events)
			if stop && p.Phase != "cancelled" || !stop && (p.Phase != "completed" || p.Partial["a"] != text) {
				t.Fatal("incorrect receipt")
			}
		})
	}
}

func TestDurableWidePlan(t *testing.T) {
	var count atomic.Int32
	a := planNode(t, "home", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		switch in.Role {
		case "navigator":
			var steps []map[string]string
			for i := 0; i < 19; i++ {
				steps = append(steps, map[string]string{"id": fmt.Sprintf("p%d", i), "node": "lab/home", "check": fmt.Sprintf("test%d", i)})
			}
			data, _ := json.Marshal(map[string]any{"steps": steps})
			return string(data), nil
		case "delegate":
			count.Add(1)
			return "done", nil
		case "reconcile":
			return `{"answer":"ok"}`, nil
		}
		return "", fmt.Errorf("role %s", in.Role)
	}))
	id, e := a.startPlan(planInput{Goal: "wide", Peers: []string{a.host.Node}})
	mustPlan(t, e)
	if p := wait33(t, a, id); p.Phase != "completed" || count.Load() != 19 {
		t.Fatal(p.Phase, p.Answer, count.Load())
	}
}

func TestDurableGuideAndLegacyDeadline(t *testing.T) {
	a := planNode(t, "home", modelFunc(hold))
	blockSlots(t, a)
	lane := a.engine.NewPlanLane()
	defer lane.Close()
	_, err := lane.Start(t.Context(), "delegate", "policy", "test pending")
	mustPlan(t, err)
	for i := 1; i <= 65; i++ {
		mustPlan(t, lane.Guide(fmt.Sprintf("补充要求%d", i)))
	}
	for _, deadline := range []time.Time{{}, time.Now().Add(-time.Second), time.Now().Add(time.Hour)} {
		r := continuation{Until: deadline}
		ctx, stop := r.runContext()
		actual, ok := ctx.Deadline()
		if ok == deadline.IsZero() || !actual.Equal(deadline) || r.active(time.Now()) != (ctx.Err() == nil) {
			t.Fatal(deadline)
		}
		stop()
	}
}

type directoryCut struct {
	link
	offline atomic.Bool
}

func (d *directoryCut) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if d.offline.Load() {
		return c.Receipt{}, c.ErrOffline
	}
	return d.link.Send(ctx, p, r)
}
func TestDurableAdmissionWake(t *testing.T) {
	var calls, designs atomic.Int32
	a := planNode(t, "home", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if in.Role == "navigator" {
			designs.Add(1)
			return `{"steps":[{"id":"s","node":"lab/peer","check":"review"}]}`, nil
		}
		return `{"answer":"ok"}`, nil
	}))
	b := planNode(t, "peer", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		calls.Add(1)
		return "check", nil
	}))
	grantPlan(t, a, b)
	net := &directoryCut{link: a.link}
	net.offline.Store(true)
	a.link = net
	id, e := a.startPlan(planInput{Goal: "audit", Peers: []string{b.host.Node}})
	mustPlan(t, e)
	p := wait33(t, a, id)
	if !p.Resumable || p.Phase != "blocked" || designs.Load() != 0 {
		t.Fatal(p)
	}
	v := a.plans.get(id)
	if a.readyForResume(t.Context(), v) {
		t.Fatal("offline peer cannot run")
	}
	net.offline.Store(false)
	for until := time.Now().Add(15 * time.Second); v.snapshot().Phase != "completed"; {
		if time.Now().After(until) {
			t.Fatal(v.snapshot())
		}
		a.wakeReceipts(t.Context(), time.Now())
		time.Sleep(30 * time.Millisecond)
	}
	if calls.Load() != 1 || designs.Load() != 1 {
		t.Fatal(calls.Load(), designs.Load())
	}
}
