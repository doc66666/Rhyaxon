//go:build mesh

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Two joins, a full eight-step delivery, coordinator restart and an
// extension. This deterministic regression is separate from the live trial.
func TestCompletedProjectRestartAndExtension(t *testing.T) {
	root := t.TempDir()
	var planners, srcCalls atomic.Int32
	model := fixtureWithManifestReview(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role != "navigator" {
			return `{"answer":"ok"}`, nil
		}
		if planners.Add(1) == 2 {
			if !strings.Contains(in.Goal, `"continueFrom":"final"`) {
				return "", errors.New("no existing graph")
			}
			return `{"steps":[{"id":"extra","node":"lab/add","depends":["final"],"check":"verify"}]}`, nil
		}
		return `{"steps":[{"id":"root","node":"lab/a","check":"root"},{"id":"l","node":"lab/a","depends":["root"],"check":"l"},{"id":"r","node":"lab/b","depends":["root"],"check":"r"},{"id":"mix","node":"lab/a","depends":["l","r"],"check":"mix"},{"id":"x","node":"lab/a","depends":["mix"],"check":"x"},{"id":"y","node":"lab/b","depends":["mix"],"check":"y"},{"id":"join","node":"lab/b","depends":["x","y"],"check":"join"},{"id":"final","node":"lab/a","depends":["join"],"check":"final"}]}`, nil
	})
	leader := projectStation(t, "lead", model, root)
	var peers []*station
	var ids []string
	for _, name := range []string{"a", "b", "add"} {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := int(calls.Add(1))
			write := func(path, body string) {
				replyProjectTool(w, n, "write_file", map[string]string{"path": path, "text": body})
			}
			if name == "add" {
				switch n {
				case 1:
					replyProjectTool(w, n, "read_file", map[string]string{"path": "a1.cjs"})
					return
				case 2:
					write("extra.test.cjs", "require('node:test')('extra',()=>require('node:assert').equal(require('./a1.cjs'),42))")
					return
				}
			} else {
				srcCalls.Add(1)
				if n%2 == 1 {
					if name == "a" && n == 9 {
						write("base.test.cjs", "require('node:test')('ok',()=>{})")
						return
					}
					write(fmt.Sprintf("%s%d.cjs", name, n), "module.exports=42")
					return
				}
			}
			replyProjectTool(w, 0, "", nil)
		}))
		t.Cleanup(server.Close)
		m, e := rhyax.NewChatModel(server.URL, "local-test", "fixture")
		mustPlan(t, e)
		node := planNode(t, name, m)
		for _, peer := range peers {
			pairPlan(t, peer, node)
		}
		grantProject(t, leader, node, name)
		peers = append(peers, node)
		ids = append(ids, node.host.Node)
	}
	id, err := leader.startPlan(planInput{Project: true, Goal: "two joins", Peers: ids})
	mustPlan(t, err)
	wait := func(v *voyage) planProgress {
		v.mu.Lock()
		done := v.done
		v.mu.Unlock()
		select {
		case <-done:
		case <-time.After(90 * time.Second):
			t.Fatal("timeout", v.snapshot())
		}
		p := v.snapshot()
		if p.Phase != "completed" || !v.aligned() {
			t.Fatal(p)
		}
		return p
	}
	v := leader.plans.get(id)
	first := wait(v)
	if len(first.Steps) != 8 || srcCalls.Load() != 16 {
		t.Fatal(first, srcCalls.Load())
	}
	raw, err := os.ReadFile(v.path)
	mustPlan(t, err)
	if strings.Contains(string(raw), `"leaseUntil"`) {
		t.Fatal("restoring execution rights")
	}
	mustPlan(t, leader.link.Close())
	w, err := workspace.Open(root)
	mustPlan(t, err)
	t.Cleanup(func() { w.Close() })
	engine, err := rhyax.NewWithWorkspace("", model, w)
	mustPlan(t, err)
	t.Cleanup(engine.Close)
	restored := localStation(engine, leader.host.Node)
	mustPlan(t, restored.connect(filepath.Dir(leader.plans.dir), "127.0.0.1:0"))
	t.Cleanup(func() { restored.link.Close() })
	view := restored.plans.get(id)
	if view == nil || view.snapshot().Phase != "completed" || !errors.Is(restored.resumePlan(id), c.ErrConflict) {
		t.Fatal("restored as executable or not found")
	}
	m := &traffic{start: time.Now()}
	m.attach(restored)
	for _, peer := range peers {
		m.attach(peer)
	}
	change := bridge.PlanEdit{ID: "follow", Step: "final", Revision: 1, Text: "add checks", Kind: "continue"}
	mustPlan(t, restored.changePlan(t.Context(), id, "local", change, func() bool { return true }))
	second := wait(view)
	if len(second.Steps) != 9 || srcCalls.Load() != 16 || second.Required["extra"] != 2 || second.Folder == first.Folder || planners.Load() != 2 {
		t.Fatal(second, srcCalls.Load())
	}
	if _, err := os.Stat(filepath.Join(root, first.Folder, "base.test.cjs")); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.events {
		if e.Kind == "project.chunk" && e.File == "a1.cjs" && e.From == "lab/a" && e.To == "lab/add" {
			return
		}
	}
	t.Fatal("no direct transfer after restart", m.events)
}
