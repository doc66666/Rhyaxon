//go:build mesh

package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestLeanPlanSearch(t *testing.T) {
	for _, warm := range []bool{true, false} {
		t.Run(fmt.Sprint("warm=", warm), func(t *testing.T) {
			var calls atomic.Int32
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				n := calls.Add(1)
				raw := string(b)
				if !strings.Contains(raw, "find_nodes") || strings.Contains(raw, "list_capabilities") || strings.Contains(raw, "workerBlock") || strings.Contains(raw, "reschedule") {
					t.Error("unexpected discovery or review surface")
				}
				w.Header().Set("Content-Type", "application/json")
				if !warm && n == 1 {
					fmt.Fprint(w, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"find_nodes","arguments":"{\"needs\":[\"finance.reconcile\"]}"}}]}}]}`)
					return
				}
				if !strings.Contains(raw, "lab/books") || !warm && !strings.Contains(raw, "call_1") {
					t.Error("no authorized profile")
				}
				fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"{\"blocked\":\"end-of-selection\"}"}}]}`)
			}))
			t.Cleanup(h.Close)
			m, err := rhyax.NewChatModel(h.URL, "local-test", "fixture")
			mustPlan(t, err)
			a, b := planNode(t, "root", m), planNode(t, "books", offline{})
			grantPlan(t, a, b, "账目核对")
			want := int32(2)
			if warm {
				mustPlan(t, a.link.refresh(t.Context(), b.host.Node))
				for _, p := range a.link.localPeers().Peers {
					t.Logf("online=%t connected=%t tier=%s grants=%d", p.Online, p.Connected, p.Tier, len(p.Shares))
				}
				want = 1
			}
			id, err := a.startPlan(planInput{Goal: "核对收支", Discover: true})
			mustPlan(t, err)
			v := a.plans.get(id)
			defer v.cancel()
			select {
			case <-v.done:
			case <-time.After(25 * time.Second):
				t.Fatal("hung")
			}
			p := v.snapshot()
			if !strings.Contains(p.Answer, "end-of-selection") || calls.Load() != want || len(p.Steps) != 0 {
				t.Fatal(p.Answer, calls.Load(), p.Events)
			}
		})
	}
}
func TestLeanSwarmConsult(t *testing.T) {
	for _, n := range []int{1, 2} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			var turns, consults atomic.Int32
			a := planNode(t, "origin", offline{})
			b := planNode(t, "holder", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
				if turns.Add(1) == 1 {
					return `{"action":"find","needs":["data.analysis"],"text":"统计","question":"求和 1+2"}`, nil
				}
				if n == 2 {
					if !strings.Contains(in.Goal, "lab/stat0") || !strings.Contains(in.Goal, "lab/stat1") {
						t.Error("choices missing")
					}
				} else if !strings.Contains(in.Goal, "sum=3") {
					t.Error("missing result")
				}
				return `{"action":"complete","text":"done"}`, nil
			}))
			pairPlan(t, a, b)
			_, err := b.action(t.Context(), request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{"记录员"}})
			mustPlan(t, err)
			for i := 0; i < n; i++ {
				d := planNode(t, fmt.Sprint("stat", i), modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
					consults.Add(1)
					if !strings.Contains(in.Goal, "求和 1+2") {
						t.Error("wrong question")
					}
					return "sum=3", nil
				}))
				pairPlan(t, a, d)
				pairPlan(t, b, d)
				_, err = d.action(t.Context(), request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{"统计分析"}})
				mustPlan(t, err)
				mustPlan(t, a.link.refresh(t.Context(), d.host.Node))
			}
			p := awaitSwarm(t, swarmStart(t, a, planInput{Goal: "求和", Swarm: true, Entry: b.host.Node, Peers: []string{b.host.Node}, Discover: true}))
			if p.Phase != "completed" || turns.Load() != 2 || consults.Load() != int32(2-n) {
				t.Fatal(p.Answer, turns.Load(), consults.Load())
			}
		})
	}
}
