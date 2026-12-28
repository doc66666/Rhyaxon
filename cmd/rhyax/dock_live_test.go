//go:build mesh && plantrial

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestLiveDockHeterogeneous(t *testing.T) {
	if os.Getenv("RHYAX_DOCK_TRIAL") != "openai" {
		t.Skip("explicit live opt-in required")
	}
	liveDock(t, nil)
}
func TestLiveDockCompetition(t *testing.T) {
	if os.Getenv("RHYAX_DOCK_TRIAL") != "competition-openai" {
		t.Skip("explicit live opt-in required")
	}
	liveDock(t, &dockCompetition{})
}
func liveDock(t *testing.T, dynamic *dockCompetition) {
	t.Helper()
	key := os.Getenv("RHYAX_API_KEY")
	os.Unsetenv("RHYAX_API_KEY")
	if key == "" {
		t.Fatal("missing credential")
	}
	var mu sync.Mutex
	var calls, reported, input, output, cached int
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		fmt.Printf("provider attempts=%d withUsage=%d input=%d cached=%d output=%d\n", calls, reported, input, cached, output)
	}()
	p, _ := runDock(t, func(name string) rhyax.Model {
		m, err := rhyax.NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", key)
		mustPlan(t, err)
		m.UseResponses(true)
		mustPlan(t, m.Configure("", "high", false))
		m.ObservePlanTrial(func(raw []byte) func(rhyax.PlanTrialReceipt) {
			mu.Lock()
			defer mu.Unlock()
			calls++
			n := calls
			if strings.Contains(string(raw), privateCanary) {
				t.Error("unapproved archive in model payload")
			}
			stage := "delegate"
			if name == "sinan" {
				idx := -1
				for _, s := range []string{"navigator", "reschedule", "reconcile"} {
					if i := strings.LastIndex(string(raw), `\"stage\":\"`+s+`\"`); i > idx {
						idx = i
						stage = s
					}
				}
			}
			if dynamic != nil && name == "sinan" {
				var req struct {
					Input []struct {
						Role    string
						Content json.RawMessage
					}
				}
				if json.Unmarshal(raw, &req) == nil {
					for i := len(req.Input) - 1; i >= 0; i-- {
						var body string
						if req.Input[i].Role == "user" && json.Unmarshal(req.Input[i].Content, &body) == nil {
							if summary := dockModelView(body); summary != "" {
								fmt.Println(summary)
							}
							break
						}
					}
				}
			}
			fmt.Printf("model %d %s %s bytes=%d\n", n, name, stage, len(raw))
			return func(r rhyax.PlanTrialReceipt) {
				mu.Lock()
				defer mu.Unlock()
				hit := 0
				if r.Usage.InputDetails.Cached != nil {
					hit = *r.Usage.InputDetails.Cached
				}
				if r.Usage.Input > 0 {
					reported++
				}
				input += r.Usage.Input
				output += r.Usage.Output
				cached += hit
				fmt.Printf("usage %d %s %s http=%d ms=%d status=%s input=%d output=%d cached=%d\n", n, name, stage, r.HTTP, r.Elapsed, r.Finish, r.Usage.Input, r.Usage.Output, hit)
			}
		}, nil)
		return m
	}, dynamic)
	for _, fact := range []string{"86", "53", "29.9", "31.4", "217.35"} {
		if !strings.Contains(p.Answer, fact) {
			t.Errorf("check answer for %s", fact)
		}
	}
}
