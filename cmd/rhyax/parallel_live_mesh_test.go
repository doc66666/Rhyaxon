//go:build mesh && netaudit && plantrial

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Reuse the sparse four-station fixture and its real Responses adapter.
// Optional hold adds queue pressure after a real response. No answers are injected.
func runParallelTrial(t *testing.T, ctx context.Context, out string, record func(string, ...any), nodes map[string]*station, labels map[string]string, spent *atomic.Int32, delay *atomic.Int64) {
	a, b := nodes["A"], nodes["B"]
	hold, _ := time.ParseDuration(os.Getenv("RHYAX_TRIAL_HOLD"))
	if hold < 0 {
		t.Fatal("invalid hold")
	}
	var trial struct {
		Limit                              int
		Plan, Swarm, Entry, Chat, Expected string
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(out), filepath.Base(out)+".json"))
	mustPlan(t, err)
	mustPlan(t, json.Unmarshal(data, &trial))
	if trial.Limit < 0 || trial.Chat == "" || trial.Expected == "" || trial.Plan == "" || trial.Swarm == "" {
		t.Fatal("incomplete trial")
	}
	mustPlan(t, os.WriteFile(filepath.Join(out, "tasks.json"), data, 0600))
	for _, s := range []*station{a, b, nodes["C"]} {
		if trial.Limit > 0 {
			_, err := s.engine.Send(rhyax.Command{Op: "axonLimit", AxonLimit: &trial.Limit})
			mustPlan(t, err)
		}
	}
	save := func(name string, v any) {
		raw, err := json.MarshalIndent(v, "", "  ")
		mustPlan(t, err)
		mustPlan(t, os.WriteFile(filepath.Join(out, name+".json"), raw, 0600))
	}
	submit := func(name string, in planInput) *voyage {
		raw, err := json.Marshal(in)
		mustPlan(t, err)
		start := time.Now()
		res, err := a.action(ctx, request{Op: "plan", Payload: raw, ID: "parallel-" + name})
		mustPlan(t, err)
		v := a.plans.get(res.(string))
		if v == nil {
			t.Fatal("missing plan")
		}
		record("submit", "kind", name, "id", res, "latency_ms", time.Since(start).Milliseconds(), "slots", trial.Limit, "load", a.engine.Delegations())
		return v
	}
	plan := submit("sinan", planInput{Discover: true, Goal: trial.Plan})
	for until := time.Now().Add(35 * time.Second); a.engine.Delegations().Running == 0 || spent.Load() == 0; {
		if time.Now().After(until) || plan.snapshot().Phase == "blocked" {
			save("sinan", plan.snapshot())
			t.Fatal("initial plan not active")
		}
		time.Sleep(20 * time.Millisecond)
	}
	started := time.Now()
	_, err = a.engine.Send(rhyax.Command{Op: "chat", Text: trial.Chat})
	mustPlan(t, err)
	record("chat-submit", "load", a.engine.Delegations(), "sinan", plan.snapshot().Phase)
	in := planInput{Goal: trial.Swarm, Swarm: true, Discover: true}
	if trial.Entry != "" {
		in.Entry = nodes[trial.Entry].host.Node
		in.Peers = []string{in.Entry}
	}
	swarm := submit("swarm", in)
	if hold > 0 && os.Getenv("RHYAX_TRIAL_NODE") != "B" {
		for until := time.Now().Add(10 * time.Second); swarm.snapshot().State["1"] != "queued"; {
			if time.Now().After(until) {
				t.Fatal("swarm did not queue")
			}
			time.Sleep(20 * time.Millisecond)
		}
		mustPlan(t, a.setPaused(swarm.view.ID, true))
		record("paused", "job", swarm.view.ID, "since", time.Since(started).Milliseconds())
	}
	delay.Store(135)
	record("latency", "B_rtt_ms", 270)
	jobs := map[string]*voyage{"sinan": plan, "swarm": swarm}
	defer func() {
		for name, v := range jobs {
			save(name, v.snapshot())
		}
	}()
	replied, queued, overlap := false, false, false
	prev := ""
	for {
		var console struct{ Messages []rhyax.Message }
		mustPlan(t, json.Unmarshal(a.engine.Console(), &console))
		p, s := plan.snapshot(), swarm.snapshot()
		if hold > 0 && s.Paused && time.Since(started) > hold+time.Second {
			mustPlan(t, a.resumePlan(s.ID))
			record("resumed", "job", s.ID, "after_ms", time.Since(started).Milliseconds())
		}
		terminal := func(v planProgress) bool {
			return (v.Phase == "blocked" && (!v.Resumable || time.Since(started) > hold+2*time.Minute)) || v.Phase == "completed" || v.Phase == "cancelled"
		}
		load := a.engine.Delegations()
		if load.Waiting > 0 || s.State["1"] == "queued" {
			queued = true
		}
		if trial.Limit > 0 && load.Running > trial.Limit {
			t.Fatal("limit violated")
		}
		state, _ := json.Marshal([]any{p.Phase, p.State, s.Phase, s.State, load, b.engine.Delegations(), nodes["C"].engine.Delegations()})
		if string(state) != prev {
			record("progress", "snapshot", json.RawMessage(state))
			prev = string(state)
		}
		if !replied {
			for _, m := range console.Messages {
				if m.Role != "user" && strings.Contains(m.Text, trial.Expected) {
					replied = true
					overlap = !terminal(p)
					record("chat-answer", "answer", m.Text, "latency_ms", time.Since(started).Milliseconds(), "sinan_active", overlap, "load", load)
					break
				}
			}
		}
		if terminal(p) && terminal(s) && (replied || time.Since(started) > 60*time.Second) {
			save("chat", console.Messages)
			record("end", "chat", replied, "overlap", overlap, "queued", queued, "sinan", p.Phase, "swarm", s.Phase, "calls", spent.Load())
			t.Logf("sinan=%s swarm=%s chat=%t overlap=%t queued=%t requests=%d", p.Phase, s.Phase, replied, overlap, queued, spent.Load())
			if !overlap || p.Phase != "completed" || s.Phase != "completed" || len(s.Steps) == 0 || trial.Entry != "" && labels[s.Steps[0].Node] != trial.Entry || trial.Entry == "A" && trial.Limit == 1 && !queued {
				t.Error("incomplete concurrent trial")
			}
			return
		}
		if time.Since(started) > hold+5*time.Minute || spent.Load() > 14 {
			save("chat", console.Messages)
			plan.cancel()
			swarm.cancel()
			t.Fatal("trial budget reached")
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(75 * time.Millisecond):
		}
	}
}
