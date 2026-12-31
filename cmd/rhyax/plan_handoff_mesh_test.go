//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// A coordinator has two workers, neither of which trusts the other.
// A corrupted paraphrase must never replace the original user data.
func TestPlanSparseEvidence(t *testing.T) {
	for _, deny := range []bool{false, true} {
		name := "deliver"
		if deny {
			name = "refused"
		}
		t.Run(name, func(t *testing.T) {
			owner := freshID("u-")
			goal := "云电脑负责统计，云服务器负责复核。原始记录 甲 31，乙 47。"
			var b, d *station
			var called, matched atomic.Int32
			node := func(name string) *station {
				s := enrolledStation(t, owner+"/"+freshID("d-"), modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
					switch in.Role {
					case "navigator":
						steps := []map[string]any{
							{"node": b.host.Node, "id": "first", "check": "云电脑负责统计，甲 11，乙 22"},
							{"node": d.host.Node, "id": "last", "check": "云服务器负责复核", "depends": []string{"first"}},
						}
						data, _ := json.Marshal(map[string]any{"steps": steps})
						return string(data), nil
					case "delegate":
						var payload struct {
							UserRequest string
							Inputs      map[string]string
						}
						if json.Unmarshal([]byte(in.Goal), &payload) == nil && payload.UserRequest == goal {
							matched.Add(1)
						}
						if name == "云服务器" {
							called.Add(1)
							if payload.Inputs["first"] != "78" {
								t.Error("lost dependency")
							}
						}
						return "78", nil
					case "reconcile":
						return `{"answer":"78"}`, nil
					}
					return "ok", nil
				}))
				s.networkSetup = true
				mustPlan(t, s.defaultCard())
				testCard(s, name)
				return s
			}
			a := node("笔记本")
			b, d = node("云电脑"), node("云服务器")
			if deny {
				b.host.ProjectEdge = func(string, string, string, []byte) bool { return false }
			}
			for _, peer := range []*station{b, d} {
				invite, err := a.pairStation(request{Op: "inviteOwn"})
				mustPlan(t, err)
				raw, _ := json.Marshal(invite)
				reply, err := peer.pairStation(request{Op: "accept", Payload: raw})
				mustPlan(t, err)
				raw, _ = json.Marshal(reply)
				_, err = a.pairStation(request{Op: "complete", Payload: raw})
				mustPlan(t, err)
				mustPlan(t, a.link.refresh(t.Context(), peer.host.Node))
			}
			id, err := a.startPlan(planInput{Goal: goal, Discover: true})
			mustPlan(t, err)
			view := wait33(t, a, id)
			takeover := "last 云服务器 · " + d.host.Node[len(d.host.Node)-6:] + " 接手"
			events := strings.Join(view.Events, "\n")
			if strings.Contains(events, d.host.Node) || strings.Contains(events, b.host.Node) {
				t.Fatalf("raw device identity in events: %s", events)
			}
			if b.planPin(d.host.Node) != "" || d.planPin(b.host.Node) != "" {
				t.Fatal("persistent worker pairing")
			}
			if deny {
				if view.Phase != "blocked" || !view.Resumable || called.Load() != 0 || matched.Load() != 1 || strings.Contains(events, takeover) || !strings.Contains(view.Answer, "交接") || strings.Contains(view.Answer, "工程文件") {
					t.Fatalf("wrong failure %+v", view)
				}
			} else if view.Phase != "completed" || called.Load() != 1 || matched.Load() != 2 || !strings.Contains(events, takeover) {
				t.Fatalf("lost handoff or original: %+v, matched %d", view, matched.Load())
			}
		})
	}
}
