//go:build mesh && plantrial

package main

import (
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"os"
	"strings"
	"sync"
	"testing"
)

// Opt-in only. Use the same paired nodes, UI operations and real runtime as
// the offline regression. No plan, task IDs or expected totals in model input.
func TestLiveSparseSettlement(t *testing.T) {
	if os.Getenv("RHYAX_SPARSE_TRIAL") != "openai" {
		t.Skip("live trial disabled")
	}
	key := os.Getenv("RHYAX_API_KEY")
	os.Unsetenv("RHYAX_API_KEY")
	if key == "" {
		t.Fatal("missing credential")
	}
	var mu sync.Mutex
	var attempts, reported, input, output, cached int
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		t.Logf("provider attempts=%d usage=%d input=%d output=%d cached=%d", attempts, reported, input, output, cached)
	}()
	snap := sparseTrial(t, func(name string) rhyax.Model {
		m, err := rhyax.NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", key)
		mustPlan(t, err)
		m.UseResponses(true)
		mustPlan(t, m.Configure("", "high", false))
		m.ObservePlanTrial(func(b []byte) func(rhyax.PlanTrialReceipt) {
			mu.Lock()
			defer mu.Unlock()
			attempts++
			if name == "archive" || strings.Contains(string(b), privateCanary) {
				t.Error("archive in task")
			}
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
				cached += hit
				output += r.Usage.Output
				t.Logf("node=%s http=%d ms=%d input=%d cached=%d output=%d", name, r.HTTP, r.Elapsed, r.Usage.Input, hit, r.Usage.Output)
			}
		}, nil)
		return m
	}, false, true)
	for _, fact := range []string{"174", "180", "354", "190", "53.67", "10.62", "179.38"} {
		if !strings.Contains(snap.Answer, fact) {
			t.Errorf("check answer for %s", fact)
		}
	}
}
