//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestPlanMatchReadyTogether(t *testing.T) {
	p := func(name string, tags ...string) candidate {
		return candidate{Resources: c.Resources{Node: name, Subject: "owner", Fingerprint: name, Online: true, Slots: 1, Expires: time.Now().Add(time.Minute), Tags: tags}}
	}
	peers := []candidate{p("gpu", "compute", "gpu"), p("cpu", "compute")}
	steps := []c.PlanStep{{ID: "flex", Node: "gpu", Requires: &c.Needs{Tags: []string{"compute"}}}, {ID: "specialist", Node: "gpu", Requires: &c.Needs{Tags: []string{"gpu"}}}}
	got := assignReady(steps, []int{0, 1}, peers, map[string]bool{}, nil, nil, nil)
	if got[0].Node != "cpu" || got[1].Node != "gpu" {
		t.Fatal("stranded specialist", got)
	}
	locked := assignReady(steps, []int{0, 1}, peers, nil, nil, nil, map[string]planningProfile{"gpu": {Version: 1}})
	if len(locked) != 1 || locked[0].Node != "gpu" {
		t.Fatal("silently reassigned a snapshot", locked)
	}
	got = assignReady(steps, []int{0, 1}, peers, map[string]bool{"cpu": true}, map[string]map[string]bool{"flex": {"gpu": true}}, nil, nil)
	if len(got) != 1 || got[1].Node != "gpu" {
		t.Fatal(got)
	}
}

// Disconnect after admission. A separate branch must continue even after
// receipt polling gives up. Restart only the coordinator, with the same
// identity and directory, then verify Query unblocks the final join.
func TestPlanRestartAfterLostReceipt(t *testing.T) {
	restartAfterLostReceipt(t, false)
}
func TestReceiptAutoRestart(t *testing.T) {
	restartAfterLostReceipt(t, true)
}
func restartAfterLostReceipt(t *testing.T, auto bool) {
	var plans, primary, independent, follow, join, reviews atomic.Int32
	model := modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role == "navigator" {
			plans.Add(1)
			return `{"steps":[{"id":"a","node":"lab/primary","check":"first"},{"id":"b","node":"lab/side","check":"independent"},{"id":"c","node":"lab/side","check":"continue","depends":["b"]},{"id":"merge","node":"lab/join","check":"join","depends":["a","c"]}]}`, nil
		}
		reviews.Add(1)
		if !strings.Contains(in.Goal, "verified-join") {
			return "", errors.New("incomplete")
		}
		return `{"answer":"ok"}`, nil
	})
	a := planNode(t, "lead", model)
	first := planNode(t, "primary", modelFunc(func(context.Context, rhyax.Input) (string, error) { primary.Add(1); return "original", nil }))
	side := planNode(t, "side", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		var w struct {
			Instruction string
			Inputs      map[string]string
		}
		if err := json.Unmarshal([]byte(in.Goal), &w); err != nil {
			return "", err
		}
		if w.Instruction == "continue" {
			follow.Add(1)
			if w.Inputs["b"] != "independent-result" {
				return "", errors.New("no input")
			}
			return "side-result", nil
		}
		independent.Add(1)
		for {
			if a.plans.list()[0].State["a"] == "uncertain" {
				return "independent-result", nil
			}
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(20 * time.Millisecond):
			}
		}
	}))
	end := planNode(t, "join", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		join.Add(1)
		if !strings.Contains(in.Goal, "original") || !strings.Contains(in.Goal, "side-result") {
			return "", errors.New("missing branch")
		}
		return "verified-join", nil
	}))
	grantPlan(t, a, first, "original")
	grantPlan(t, a, side, "side")
	grantPlan(t, a, end, "merge")
	a.link = &missingResult{link: a.link}
	id, err := a.startPlan(planInput{Goal: "parallel recovery", Peers: []string{"lab/primary", "lab/side", "lab/join"}})
	mustPlan(t, err)
	v := a.plans.items[0]
	defer v.cancel()
	select {
	case <-v.done:
	case <-time.After(45 * time.Second):
		t.Fatal("stalled", v.snapshot())
	}
	p := v.snapshot()
	if !p.Resumable || p.Partial["c"] != "side-result" || p.State["a"] != "uncertain" || join.Load() != 0 {
		t.Fatal(p)
	}
	raw, err := os.ReadFile(v.path)
	mustPlan(t, err)
	var rec planRecord
	mustPlan(t, json.Unmarshal(raw, &rec))
	if len(rec.Resume.Pending) != 1 || rec.Resume.Pending["a"].OperationID == "" || rec.Resume.Pending["a"].Arguments != nil {
		t.Fatal("missing ticket or stored raw request")
	}
	mustPlan(t, a.link.Close())
	e, err := rhyax.New("", model)
	mustPlan(t, err)
	t.Cleanup(e.Close)
	b := localStation(e, "lab/lead")
	mustPlan(t, b.connect(filepath.Dir(a.plans.dir), "127.0.0.1:0"))
	t.Cleanup(func() { b.link.Close() })
	if len(b.plans.items) != 1 || !b.plans.list()[0].Resumable {
		t.Fatal("missing checkpoint")
	}
	restored := b.plans.items[0]
	pin := restored.recovery.Pins["lab/primary"]
	restored.recovery.Pins["lab/primary"] = "wrong"
	if err = b.resumePlan(id); !errors.Is(err, c.ErrDenied) {
		t.Fatal("resumed under wrong identity", err)
	}
	restored.recovery.Pins["lab/primary"] = pin
	if auto {
		if b.probeReceipts(t.Context(), restored) {
			t.Fatal("restart without opt-in")
		}
		b.resumeCommitted = true
		if !b.probeReceipts(t.Context(), restored) {
			t.Fatal("committed receipt did not wake original task")
		}
	} else {
		_, err = b.action(t.Context(), request{Op: "resumePlan", ID: id})
		mustPlan(t, err)
	}
	defer restored.cancel()
	if err = b.resumePlan(id); !errors.Is(err, c.ErrConflict) {
		t.Fatal("double resume", err)
	}
	select {
	case <-restored.done:
	case <-time.After(40 * time.Second):
		t.Fatal(restored.snapshot())
	}
	p = restored.snapshot()
	if p.Phase != "completed" || p.ID != id || p.Resumable || p.Answer != "ok" || plans.Load() != 1 || primary.Load() != 1 || independent.Load() != 1 || follow.Load() != 1 || join.Load() != 1 || reviews.Load() != 1 {
		t.Fatal(p, plans.Load(), primary.Load(), independent.Load(), follow.Load(), join.Load(), reviews.Load())
	}
	if _, err = os.Stat(v.path); !os.IsNotExist(err) {
		t.Fatal("checkpoint survived delivery", err)
	}
}
