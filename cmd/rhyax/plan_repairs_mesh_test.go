//go:build mesh

package main

import (
	"context"
	"io"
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

func TestProjectRepairGraph(t *testing.T) {
	v := &voyage{view: planProgress{ID: "p", Project: true, Revision: 2, Changes: []amendment{{Revision: 2, Text: "new", Origin: "core", Affected: []string{"core"}}}, Required: map[string]uint64{}, Applied: map[string]uint64{}, State: map[string]string{}}, recovery: continuation{Pins: map[string]string{"n": "pin"}, Grants: map[string]string{"n": "grant"}, Fixes: map[string]string{}}, files: map[string]rhyax.ProjectFiles{}}
	results := map[string]string{}
	for _, id := range []string{"core", "report", "entry", "test", "other"} {
		st := c.PlanStep{ID: id, Check: id, Node: "n", Capability: bridge.ProjectCapability}
		if id == "test" {
			st.Depends = []string{"entry"}
		}
		v.view.Steps = append(v.view.Steps, st)
		v.view.Required[id], v.view.Applied[id] = 1, 1
		v.view.State[id] = "completed"
		v.files[id] = rhyax.ProjectFiles{id + ".js": id}
		results[id] = id
	}
	v.view.Required["core"], v.view.Applied["core"] = 2, 2
	good := []projectRepair{{Step: "report", Feedback: "revise", Revisions: []uint64{2}}, {Step: "entry", Feedback: "check", Depends: []string{"core", "report"}}}
	for _, bad := range []projectRepair{{Step: "test", Feedback: "bad", Depends: []string{"foreign"}}, {Step: "other", Feedback: "bad", Revisions: []uint64{99}}, {Step: "core", Feedback: "bad", Depends: []string{"test"}}, {Step: "entry", Feedback: "duplicate"}} {
		if _, err := v.repairGraph("boss", v.view.Steps, append(slices.Clone(good), bad), results); err == nil {
			t.Fatal(bad)
		}
		if len(v.view.Steps[2].Depends) > 0 || len(v.view.Changes[0].Affected) != 1 || len(results) != 5 {
			t.Fatal("partial update")
		}
	}
	next, err := v.repairGraph("boss", v.view.Steps, good, results)
	mustPlan(t, err)
	v.queueRepairsLocked(next, good, results)
	if len(results) != 2 || len(v.files) != 2 || results["other"] == "" || results["core"] == "" || len(v.recovery.Fixes) != 2 {
		t.Fatal(results, v.files)
	}
	for _, id := range []string{"report", "entry", "test"} {
		updates, rev := v.requirements(id)
		if rev != 2 || !slices.Equal(updates, []string{"new"}) || v.view.Applied[id] != 0 || v.view.State[id] != "queued" {
			t.Fatal(id, v.view)
		}
	}
	if !ancestors(v.view.Steps, "test")["report"] || v.view.Required["other"] != 1 {
		t.Fatal(v.view)
	}
}

func TestProjectInterfaceNoteScope(t *testing.T) {
	steps := []c.PlanStep{{ID: "a", Check: "provider"}, {ID: "b", Check: "consumer"}, {ID: "c", Check: "isolated"}}
	if !attachAgreements(steps, []projectAgreement{{Steps: []string{"a", "b"}, Text: "named export"}}) {
		t.Fatal("rejected agreement")
	}
	if steps[2].Check != "isolated" || !strings.Contains(steps[0].Check, "named export") || !strings.Contains(steps[1].Check, "named export") || strings.Contains(steps[1].Check, "provider") {
		t.Fatal(steps)
	}
	if attachAgreements(steps, []projectAgreement{{Steps: []string{"other", "b"}, Text: "unexpected"}}) {
		t.Fatal("unknown participant")
	}
}

func TestProjectParallelRepairIntegration(t *testing.T) {
	var reviews atomic.Int32
	leader := projectStation(t, "lead", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if in.Role == "navigator" {
			return `{"steps":[{"id":"producer","node":"lab/a","check":"library"},{"id":"consumer","node":"lab/b","check":"test"}],"agreements":[{"steps":["producer","consumer"],"text":"named-api"}]}`, nil
		}
		if reviews.Add(1) == 1 {
			return `{"repairs":[{"step":"producer","feedback":"fix export"},{"step":"consumer","feedback":"read the library and verify","depends":["producer"]}]}`, nil
		}
		return `{"answer":"done"}`, nil
	}), t.TempDir())
	var matched atomic.Bool
	for _, name := range []string{"a", "b"} {
		var count atomic.Int32
		h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := int(count.Add(1))
			req, _ := io.ReadAll(r.Body)
			if n == 1 && !strings.Contains(string(req), "named-api") {
				t.Error("agreement not delivered")
			}
			switch n {
			case 1:
				path, body := "a.js", "module.exports = 4"
				if name == "b" {
					path, body = "b.test.js", "require('node:test')('named',()=>require('node:assert').equal(require('./a').answer,4))"
				}
				replyProjectTool(w, n, "write_file", map[string]string{"path": path, "text": body})
			case 3:
				if name == "a" {
					replyProjectTool(w, n, "edit_file", map[string]string{"path": "a.js", "old": "= 4", "text": "= {answer: 4}"})
				} else {
					replyProjectTool(w, n, "read_file", map[string]string{"path": "a.js"})
				}
			case 4:
				if name == "b" {
					matched.Store(strings.Contains(string(req), "module.exports = {answer: 4}"))
				}
				replyProjectTool(w, 0, "", nil)
			default:
				replyProjectTool(w, 0, "", nil)
			}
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
	case <-time.After(45 * time.Second):
		t.Fatal(v.snapshot())
	}
	p := v.snapshot()
	if p.Phase != "completed" || reviews.Load() != 2 || !matched.Load() || len(p.Checks) != 2 || !strings.Contains(p.Checks[0], "exit 1") || !strings.Contains(p.Checks[1], "exit 0") {
		t.Fatal(p.Events, p.Checks, matched.Load())
	}
}
