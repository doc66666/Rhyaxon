//go:build mesh && plantrial

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Explicit paid opt-in. Use the same routes, production model adapter and
// natural language requests as the offline transport fixtures above.
func TestLiveDesk(t *testing.T) {
	mode := os.Getenv("RHYAX_DESK_TRIAL")
	if mode != "timer" && mode != "switch" && mode != "project" {
		t.Skip("opt in to one paid owner scenario")
	}
	key := os.Getenv("RHYAX_API_KEY")
	os.Unsetenv("RHYAX_API_KEY")
	if key == "" {
		t.Fatal("no credential")
	}
	var mu sync.Mutex
	var calls, input, output, cached int
	start := time.Now()
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		fmt.Printf("total scenario=%s wall=%v calls=%d input=%d cached=%d output=%d\n", mode, time.Since(start).Round(time.Millisecond), calls, input, cached, output)
	}()
	model := func(label string) rhyax.Model {
		m, err := rhyax.NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", key)
		mustPlan(t, err)
		m.UseResponses(true)
		mustPlan(t, m.Configure("", "low", false))
		m.ObservePlanTrial(func(raw []byte) func(rhyax.PlanTrialReceipt) {
			var payload struct{ Reasoning struct{ Effort string } }
			_ = json.Unmarshal(raw, &payload)
			return func(r rhyax.PlanTrialReceipt) {
				mu.Lock()
				defer mu.Unlock()
				hit := 0
				if r.Usage.InputDetails.Cached != nil {
					hit = *r.Usage.InputDetails.Cached
				}
				calls++
				input += r.Usage.Input
				output += r.Usage.Output
				cached += hit
				fmt.Printf("trial node=%s effort=%s http=%d ms=%d input=%d cached=%d output=%d\n", label, payload.Reasoning.Effort, r.HTTP, r.Elapsed, r.Usage.Input, hit, r.Usage.Output)
			}
		}, nil)
		return m
	}
	if mode == "project" {
		deskProjectScenario(t, model, false)
	} else if mode == "timer" {
		deskTimerScenario(t, model("source"))
	} else {
		deskSwitchScenario(t, model)
	}
}
