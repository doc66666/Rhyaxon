package rhyax

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestAxonLimitLive(t *testing.T) {
	e, p := start(t, "")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	change := func(n int) { t.Helper(); issue(t, e, Command{Op: "axonLimit", AxonLimit: &n}) }
	submit := func(i int) <-chan PlanReply {
		q, err := e.NewPlanLane().Start(ctx, "delegate", "work", fmt.Sprintf("batch-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	// Unlimited must run beyond both former thresholds.
	for i := 0; i < 17; i++ {
		submit(i)
		p.next(t, "delegate")
	}
	if got := e.Delegations(); got.Running != 17 || got.Waiting != 0 {
		t.Fatal(got)
	}
	change(1)
	submit(18)
	if got := e.Delegations(); got.Running != 17 || got.Waiting != 1 {
		t.Fatal(got)
	}
	send(t, e, "chat", "你好，今天聊点什么？", "")
	p.next(t, "chat").output <- "hello"
	change(0)
	p.next(t, "delegate")
	if got := e.Delegations(); got.Running != 18 || got.Waiting != 0 {
		t.Fatal(got)
	}
	negative := -1
	if _, err := e.Send(Command{Op: "axonLimit", AxonLimit: &negative}); err == nil {
		t.Fatal("negative limit")
	}
	t.Logf("unlimited=17 reduced=1 waiting=1 foreground=ok resumed=%d", e.Delegations().Running)
}

func TestAxonLimitSharedAndDurable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "axon.json")
	e, p := start(t, path)
	n := 1
	issue(t, e, Command{Op: "axonLimit", AxonLimit: &n})
	send(t, e, "chat", "后台处理 #blue 提案", "")
	bg := p.next(t, "execute")
	lane := e.NewPlanLane()
	ch, err := lane.Start(t.Context(), "navigator", "plan", "one")
	if err != nil {
		t.Fatal(err)
	}
	if d := e.Delegations(); d.Running != 0 || d.Waiting != 1 {
		t.Fatal(d)
	}
	send(t, e, "chat", "你好", "")
	p.next(t, "chat").output <- "hello"
	bg.output <- "done"
	p.next(t, "navigator").output <- "planned"
	if got := <-ch; got.Err != nil || got.Text != "planned" {
		t.Fatal(got)
	}
	e.Close()
	other, _ := start(t, path)
	if other.FreeSlots() != 1 {
		t.Fatal(other.FreeSlots())
	}
}
