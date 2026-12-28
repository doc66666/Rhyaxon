//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestCriticalJoinAndResume(t *testing.T) {
	steps := []c.PlanStep{
		{ID: "short", Depends: []string{"start"}}, {ID: "join", Depends: []string{"short", "long"}},
		{ID: "long", Depends: []string{"start"}}, {ID: "start"}, {ID: "same"}}
	v := new(voyage)
	v.rememberEffort(steps, json.RawMessage(`{"long":7,"short":-2,"join":2,"start":"bad","same":3,"unknown":8}`))
	if len(v.recovery.Effort) != 3 {
		t.Fatal(v.recovery.Effort)
	}
	ranks := bottomLevels(steps, v.recovery.Effort, nil)
	ready := []int{0, 4, 2}
	prioritize(ready, steps, ranks)
	if ranks["start"] != 10 || !slices.Equal(ready, []int{2, 0, 4}) {
		t.Fatal(ranks, ready)
	}
	if r := bottomLevels(steps, v.recovery.Effort, map[string]string{"long": "ok"}); r["start"] != 4 || r["long"] != 0 {
		t.Fatal(r)
	}
}

func TestCriticalLocalityUsesOnlyMatchingInputs(t *testing.T) {
	v := &voyage{view: planProgress{Steps: []c.PlanStep{{ID: "src"}, {ID: "unrelated"}, {ID: "test", Depends: []string{"src"}}},
		State: map[string]string{"src": "completed", "unrelated": "completed"}, Applied: map[string]uint64{"src": 2}, Required: map[string]uint64{"src": 2}},
		files: map[string]rhyax.ProjectFiles{"src": {"a": "private", "b": "new"}, "unrelated": {"c": "else"}}}
	key := bridge.ProjectCacheKey
	peers := []deviceStatus{{Resources: c.Resources{Node: "a", Fingerprint: "secret"}, reuse: &bridge.ProjectReuse{Steps: []string{"test", "foo"}, Files: []string{key("a", "private"), key("a", "private"), key("b", "old"), key("c", "else")}}}, {}}
	list, total := v.projectDevices(peers, "test")
	raw, _ := json.Marshal(list)
	if total != 10 || list[0].Local != 7 || !slices.Equal(list[0].Warm, []string{"test"}) || list[1].Local != 0 || strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "private") || strings.Contains(string(raw), key("a", "private")) {
		t.Fatal(string(raw), total)
	}
	v.view.Required["src"]++
	if _, total := v.projectDevices(peers, "test"); total != 0 {
		t.Fatal(total)
	}
}

// The shorter, independent branch is intentionally listed first. The
// planner must be able to move it while the long one is already executing.
func TestCriticalParallelChoice(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var choices atomic.Int32
	leader := projectStation(t, "lead", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		switch in.Role {
		case "navigator":
			return `{"steps":[{"id":"short","node":"lab/first","check":"short"},{"id":"long","node":"lab/first","check":"long"}],"effort":{"short":2,"long":7}}`, nil
		case "reschedule":
			choices.Add(1)
			if !strings.Contains(in.Goal, `"remainingPath":{"long":7,"short":2}`) || !strings.Contains(in.Goal, `"id":"short"`) {
				t.Error(in.Goal)
			}
			select {
			case <-started:
			case <-time.After(8 * time.Second):
				t.Error("blocked on planner")
			}
			close(release)
			return `{"node":"lab/second","reason":"split"}`, nil
		}
		return `{"answer":"done"}`, nil
	}), t.TempDir())
	for _, name := range []string{"first", "second"} {
		var count atomic.Int32
		h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if count.Add(1) > 1 {
				replyProjectTool(w, 0, "", nil)
				return
			}
			if name == "first" {
				close(started)
				select {
				case <-release:
				case <-time.After(10 * time.Second):
					t.Error("no parallel decision")
				}
			}
			replyProjectTool(w, 1, "write_file", map[string]string{"path": name + ".test.js", "text": "require('node:test')('" + name + "',()=>{})"})
		}))
		t.Cleanup(h.Close)
		m, err := rhyax.NewChatModel(h.URL, "local-test", "fixture")
		mustPlan(t, err)
		n := planNode(t, name, m)
		grantProject(t, leader, n, "build")
		mustPlan(t, leader.link.refresh(t.Context(), n.host.Node))
	}
	id, err := leader.startPlan(planInput{Project: true, Discover: true, Goal: "build"})
	mustPlan(t, err)
	v := leader.plans.get(id)
	defer v.cancel()
	select {
	case <-v.done:
	case <-time.After(40 * time.Second):
		t.Fatal(v.snapshot())
	}
	p := v.snapshot()
	if p.Phase != "completed" || choices.Load() != 1 || len(p.Takeovers) != 1 || !p.Takeovers[0].Rebalanced || p.Steps[0].Node != "lab/second" || p.Steps[1].Node != "lab/first" {
		t.Fatal(p.Events, p.Takeovers)
	}
}
