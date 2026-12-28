//go:build mesh

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Replay the first trial's dependency rows in docs/sparse-project-transfers.csv.
// The requests and lengths stay fixed. No provider, user files or wall-clock
// failures are involved. Only the six consumers/producers and leader are needed.
func TestDependencyTrafficReplay(t *testing.T) {
	const graph = `{"steps":[
 {"id":"contract","node":"lab/spring","check":"contract"},
 {"id":"windows","node":"lab/maple","check":"windows","depends":["contract"]},
 {"id":"routing","node":"lab/route","check":"routing","depends":["contract","windows"]},
 {"id":"placement","node":"lab/lake","check":"placement","depends":["contract"]},
 {"id":"report","node":"lab/tally","check":"report","depends":["contract"]},
 {"id":"replay","node":"lab/spring","check":"replay","depends":["contract","windows","routing","placement","report"]},
 {"id":"tests","node":"lab/quartz","check":"tests","depends":["contract","windows","routing","placement","report","replay"]}
 ]}`
	type action struct {
		file string
		size int
	}
	const contract = "CONTRACT.md"
	const verify = "require('node:test')('merge',()=>{})"
	scripts := map[string][]action{
		"spring": {{contract, 14150}, {}, {contract, 0}, {"placement.js", 0}, {"report.js", 0}, {"routing.js", 0}, {"windows.js", 0}, {"replay.js", 7679}},
		"maple":  {{contract, 0}, {"windows.js", 1357}},
		"route":  {{contract, 0}, {"windows.js", 0}, {"routing.js", 4401}},
		"lake":   {{contract, 0}, {"placement.js", 4681}},
		"tally":  {{contract, 0}, {"report.js", 1994}},
		"quartz": {{contract, 0}, {"replay.js", 0}, {"report.js", 0}, {"placement.js", 0}, {"routing.js", 0}, {"windows.js", 0}, {"verify.test.cjs", len(verify)}},
	}
	for _, dynamic := range []bool{false, true} {
		label := "paired"
		if dynamic {
			label = "dynamic"
		}
		t.Run(label, func(t *testing.T) {
			leader := projectStation(t, "sinan", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
				if in.Role == "navigator" {
					return graph, nil
				}
				return `{"answer":"ok"}`, nil
			}), t.TempDir())
			m := &traffic{start: time.Now()}
			nodes := map[string]*station{}
			var peers []string
			for _, name := range []string{"spring", "maple", "route", "lake", "tally", "quartz"} {
				var turn atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					i := int(turn.Add(1)) - 1
					if i >= len(scripts[name]) || scripts[name][i].file == "" {
						replyProjectTool(w, 0, "", nil)
						return
					}
					a := scripts[name][i]
					args := map[string]string{"path": a.file}
					if a.size == 0 {
						replyProjectTool(w, i+1, "read_file", args)
						return
					}
					args["text"] = "//" + strings.Repeat("x", a.size-2)
					if name == "quartz" {
						args["text"] = verify
					}
					replyProjectTool(w, i+1, "write_file", args)
				}))
				t.Cleanup(server.Close)
				model, err := rhyax.NewChatModel(server.URL, "local-test", "fixture")
				mustPlan(t, err)
				n := planNode(t, name, model)
				grantProject(t, leader, n, name)
				mustPlan(t, leader.link.refresh(t.Context(), n.host.Node))
				nodes[name] = n
				peers = append(peers, n.host.Node)
			}
			for _, name := range []string{"spring", "maple", "route", "lake", "tally"} {
				pairPlan(t, nodes["quartz"], nodes[name])
			}
			pairPlan(t, nodes["maple"], nodes["lake"])
			pairPlan(t, nodes["route"], nodes["lake"])
			pairPlan(t, nodes["maple"], nodes["tally"])
			for _, n := range nodes {
				m.attach(n)
			}
			m.attach(leader)
			id, err := leader.startPlan(planInput{Goal: "exercise dependency reads", Peers: peers, Project: true, Discover: dynamic})
			mustPlan(t, err)
			v := leader.plans.get(id)
			defer v.cancel()
			select {
			case <-v.done:
			case <-time.After(time.Minute):
				t.Fatal("stalled", v.snapshot().Events)
			}
			p := v.snapshot()
			if p.Phase != "completed" {
				t.Fatal(p.Phase, p.Answer, p.Events)
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			var direct, backup, reused, reads, metadata int
			for _, event := range m.events {
				switch event.Kind {
				case "assignment":
					metadata += event.Bytes
				case "project.reuse":
					reused++
				case "project.chunk":
					reads++
					if event.From == "lab/sinan" {
						backup += event.Bytes
					} else {
						direct += event.Bytes
					}
				case "eager":
					t.Fatal(event)
				}
			}
			t.Logf("direct=%d viaLeader=%d files=%d cache=%d metadata=%d", direct, backup, reads, reused, metadata)
			if direct+backup != 104652 || reads != 15 || reused != 1 || dynamic && backup != 0 || !dynamic && backup != 70390 {
				t.Fatal(m.events)
			}
		})
	}
}
