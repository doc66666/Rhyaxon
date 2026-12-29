package rhyax

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDelegationSaturationSteerCancelAndIsolate(t *testing.T) {
	seen := make(chan Input, 4)
	e, err := New("", contextModelFunc(func(_ context.Context, in Input) (string, error) { seen <- in; return "private-" + in.Goal, nil }))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	const backgroundSlots = 2
	limit := backgroundSlots
	if _, err := e.Send(Command{Op: "axonLimit", AxonLimit: &limit}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	release := make(chan struct{})
	var reads []<-chan PlanReply
	for i := 0; i < backgroundSlots; i++ {
		ch, err := e.NewPlanLane().StartRead(ctx, func(c context.Context) (string, error) {
			select {
			case <-release:
				return "sample", nil
			case <-c.Done():
				return "", c.Err()
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		reads = append(reads, ch)
	}
	l := e.NewPlanLane()
	end, err := l.BeginInputs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = l.Guide("during-fetch"); err != nil {
		t.Fatal(err)
	}
	q, err := l.Start(ctx, "delegate", "work", "alpha")
	end()
	if err != nil {
		t.Fatal(err)
	}
	if err = l.Guide("new-weight"); err != nil {
		t.Fatal(err)
	}
	stopCtx, stop := context.WithCancel(ctx)
	stale, err := e.NewPlanLane().StartRead(stopCtx, func(context.Context) (string, error) { t.Error("ran cancelled work"); return "", nil })
	if err != nil {
		t.Fatal(err)
	}
	stop()
	if r := <-stale; !errors.Is(r.Err, context.Canceled) {
		t.Fatal(r)
	}
	if d := e.Delegations(); d.Waiting != 1 || d.Running != backgroundSlots {
		t.Fatal(d)
	}
	close(release)
	for _, ch := range reads {
		if r := <-ch; r.Err != nil {
			t.Fatal(r)
		}
	}
	if r := <-q; r.Err != nil {
		t.Fatal(r)
	}
	if in := <-seen; !strings.Contains(in.Guidance, "new-weight") || !strings.Contains(in.Guidance, "during-fetch") {
		t.Fatalf("lost queued update %q", in.Guidance)
	}
	next := func(l *PlanLane, goal string) Input {
		q, err := l.Start(ctx, "delegate", "work", goal)
		if err != nil {
			t.Fatal(err)
		}
		if r := <-q; r.Err != nil {
			t.Fatal(r)
		}
		return <-seen
	}
	other := next(e.NewPlanLane(), "beta")
	if strings.Contains(other.Context+other.Guidance, "alpha") || strings.Contains(other.Guidance, "new-weight") {
		t.Fatal("cross grant leak")
	}
	same := next(l, "continue")
	if !strings.Contains(same.Context, "private-alpha") || strings.Contains(same.Context, "private-beta") {
		t.Fatalf("history %q", same.Context)
	}
	if d := e.Delegations(); d.Waiting != 0 || d.Running != 0 || d.Created != backgroundSlots || d.Reused != 3 {
		t.Fatal(d)
	}
}
func TestNativeStage(t *testing.T) {
	for _, tc := range []struct {
		cmd, entry, src string
		files           ProjectFiles
	}{
		{"python -m unittest discover", "test_x.py", "from lib import report", ProjectFiles{"lib/__init__.py": "", "lib/report.py": "from . import tax", "lib/tax.py": "x=1"}},
		{"go run .", "main.go", "package main\nimport \"demo/tax\"", ProjectFiles{"go.mod": "module demo\ngo 1.23", "tax/tax.go": "package tax"}},
	} {
		all := ProjectFiles{tc.entry: tc.src}
		n := 0
		p := ProjectTurn{upstream: ProjectFiles{"unrelated.md": ""}, Fetch: func(_ context.Context, s string) (string, error) { n++; return tc.files[s], nil }}
		for file := range tc.files {
			p.upstream[file] = ""
		}
		for file := range p.upstream {
			all[file] = ""
		}
		for i := 0; i < 2; i++ {
			if err := p.stage(t.Context(), all, strings.Fields(tc.cmd)); err != nil {
				t.Fatal(err)
			}
		}
		if _, ok := all["unrelated.md"]; ok || n != len(tc.files) {
			t.Fatalf("%s loaded=%v count=%d", tc.cmd, all.Names(), n)
		}
	}
}
