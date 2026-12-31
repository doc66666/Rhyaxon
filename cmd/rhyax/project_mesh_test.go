//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"fmt"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/sandbox"
	"github.com/doc66666/Rhyaxon/internal/workspace"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func projectStation(t *testing.T, name string, m rhyax.Model, root string) *station {
	t.Helper()
	return projectStationAt(t, name, m, root, nil)
}
func projectStationAt(t *testing.T, name string, m rhyax.Model, root string, advertise []string) *station {
	return projectStationPath(t, name, m, root, advertise, "")
}
func projectStationPath(t *testing.T, name string, m rhyax.Model, root string, advertise []string, lighthouse string) *station {
	t.Helper()
	mustPlan(t, os.MkdirAll(root, 0700))
	w, err := workspace.Open(root)
	mustPlan(t, err)
	t.Cleanup(func() { w.Close() })
	if stub, ok := m.(modelFunc); ok {
		m = fixtureWithManifestReview(stub)
	}
	e, err := rhyax.NewWithWorkspace("", m, w)
	mustPlan(t, err)
	t.Cleanup(e.Close)
	s := localStation(e, "lab/"+name)
	s.lighthouseFile = lighthouse
	mustPlan(t, s.listenMesh(t.TempDir(), "127.0.0.1:0", advertise))
	t.Cleanup(func() { s.link.Close() })
	if lighthouse != "" {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		waitStrict(t, ctx, func() bool { return s.link.(*meshLink).WANStatus().Reserved })
	}
	return s
}
func grantProject(t *testing.T, a, b *station, tags ...string) {
	t.Helper()
	pairPlan(t, a, b)
	_, err := b.action(t.Context(), request{Op: "allowProject", Peer: a.host.Node, Tags: tags})
	mustPlan(t, err)
}
func TestPlanRevisions(t *testing.T) {
	v := voyage{view: planProgress{Steps: []c.PlanStep{{ID: "join", Depends: []string{"b", "c"}}, {ID: "b", Depends: []string{"a"}}, {ID: "c", Depends: []string{"a"}}, {ID: "a"}, {ID: "d"}}, Required: map[string]uint64{"d": 1}}}
	v.applyChange(3, "b", "second")
	v.applyChange(2, "a", "first")
	for k, x := range map[string]string{"a": "first", "b": "first,second", "c": "first", "join": "first,second", "d": ""} {
		got, rev := v.requirements(k)
		if strings.Join(got, ",") != x || rev != uint64(len(got)+1) {
			t.Fatal(k, rev, got)
		}
	}
	if v.aligned() {
		t.Fatal("unconfirmed results")
	}
}
func TestProjectReworkScope(t *testing.T) {
	if projectLocation("not ok 1 - main.js:1\nlocation: 'x/main.js:7:1'", "main.js") {
		t.Fatal("guessed owner")
	}
	if !projectLocation(`location: '<project>\\tasks\\work\\test\\x.mjs:2:1'`, "test/x.mjs") {
		t.Fatal("did not normalize Windows path")
	}
	msg := clipReport("接口 `totalFreeOrders`。" + strings.Repeat("后续说明。", 80) + "`someOtherField`")
	if len([]rune(msg)) > 320 || !strings.Contains(msg, "`totalFreeOrders`") || !strings.Contains(msg, "省略") {
		t.Fatal(msg)
	}
	files := rhyax.ProjectFiles{"x.test.js": "throw new Error('bad')"}
	v := voyage{view: planProgress{Steps: []c.PlanStep{{ID: "qa"}}, Applied: map[string]uint64{"qa": 1}, Required: map[string]uint64{"qa": 1}}, files: map[string]rhyax.ProjectFiles{"qa": files}}
	cur, err := v.integrate(t.Context(), integration{files: files, check: workspace.ProjectCheck{Kind: "assertion", Brief: "failed"}})
	if err != nil || !cur.repeated || cur.check.Passed || !strings.Contains(cur.summary(), "重新归因") {
		t.Fatal(cur, err)
	}
}

func replyProjectTool(w http.ResponseWriter, i int, fn string, args map[string]string) {
	msg := map[string]any{"role": "assistant", "content": "saved"}
	finish := "stop"
	if fn != "" {
		raw, _ := json.Marshal(args)
		msg["content"] = nil
		msg["tool_calls"] = []any{map[string]any{"type": "function", "id": fmt.Sprintf("tool_%d", i), "function": map[string]string{"name": fn, "arguments": string(raw)}}}
		finish = "tool_calls"
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg, "finish_reason": finish}}})
}

func TestProjectHandoff(t *testing.T) {
	if err := sandbox.Probe(t.Context()); err != nil {
		t.Skip(err)
	}
	root := t.TempDir()
	var reviews atomic.Int32
	a := projectStation(t, "lead", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role == "navigator" {
			return `{"steps":[{"id":"src","node":"lab/one","check":"source"},{"id":"tests","node":"lab/two","check":"test","depends":["src"]}]}`, nil
		}
		// First fix an upstream error, then fix the test step alone.
		switch reviews.Add(1) {
		case 1:
			if !strings.Contains(in.Goal, "# fail 1") {
				t.Errorf("missing failure %s", in.Goal)
			}
			return `{"redo":"src","feedback":"return 42"}`, nil

		}
		if !strings.Contains(in.Goal, "# pass 1") {
			t.Errorf("missing evidence %s", in.Goal)
		}
		return `{"answer":"ready"}`, nil
	}), root)
	add := func(name, path string, turns []string) {
		var n atomic.Int32
		h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			i := int(n.Add(1)) - 1
			var fn string
			var args map[string]string
			if i < len(turns) && turns[i] != "" {
				fn = "write_file"
				args = map[string]string{"path": path, "text": turns[i]}
				if turns[i] == "run" {
					fn = "run_command"
					args = map[string]string{"command": "node --test"}
				}
			}
			replyProjectTool(w, i, fn, args)
		}))
		t.Cleanup(h.Close)
		m, err := rhyax.NewChatModel(h.URL, "local-test", "fixture")
		mustPlan(t, err)
		grantProject(t, a, planNode(t, name, m), name)
	}
	add("one", "source.mjs", []string{"export default 41", "", "export default 42", ""})
	linked := "import test from 'node:test';import assert from 'node:assert';import x from './source.mjs';test('linked',()=>assert.equal(x,42))"
	spawn := linked + ";import {execFileSync} from 'node:child_process';test('cli',()=>execFileSync(process.execPath,['source.mjs']))"
	add("two", "x.test.mjs", []string{linked, "run", "", spawn, "run", "", "", linked, "run", ""})
	input, _ := json.Marshal(planInput{Project: true, Goal: "linked", Peers: []string{"lab/one", "lab/two"}})
	_, err := a.action(t.Context(), request{Op: "plan", Payload: input})
	mustPlan(t, err)
	v := a.plans.items[0]
	defer v.cancel()
	select {
	case <-v.done:
	case <-time.After(40 * time.Second):
		t.Fatal("stalled", v.snapshot())
	}
	p := v.snapshot()
	if reviews.Load() != 2 || !strings.Contains(strings.Join(p.Events, " "), "ERR_ACCESS_DENIED") {
		t.Errorf("expected runtime recovery without a model review: %d, %v", reviews.Load(), p.Events)
	}
	if p.Phase != "completed" || p.Folder == "" || len(p.Checks) != 3 || !strings.Contains(p.Partial["tests"], "node --test exit 0") {
		t.Fatalf("%+v", p)
	}
	b, err := os.ReadFile(filepath.Join(root, p.Folder, "source.mjs"))
	mustPlan(t, err)
	if string(b) != "export default 42" {
		t.Error("wrong source")
	}
}
