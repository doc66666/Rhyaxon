//go:build mesh && plantrial

package main

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestLiveSwarmGallery(t *testing.T) {
	if os.Getenv("RHYAX_SWARM_TRIAL") != "gallery-openai" {
		t.Skip("explicit opt-in required")
	}
	key := os.Getenv("RHYAX_API_KEY")
	os.Unsetenv("RHYAX_API_KEY")
	if key == "" {
		t.Fatal("missing key")
	}
	var mu sync.Mutex
	var calls, input, cached, output int
	p, _ := gallery(t, func(name string) rhyax.Model {
		m, err := rhyax.NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", key)
		mustPlan(t, err)
		m.UseResponses(true)
		mustPlan(t, m.Configure("", "high", false))
		m.ObservePlanTrial(func(raw []byte) func(rhyax.PlanTrialReceipt) {
			mu.Lock()
			defer mu.Unlock()
			if strings.Contains(string(raw), privateCanary) || strings.Contains(string(raw), `\"ticket\":`) {
				t.Error("unexpected private model data")
			}
			calls++
			id := calls
			fmt.Printf("model %d %s %dB\n", id, name, len(raw))
			return func(r rhyax.PlanTrialReceipt) {
				mu.Lock()
				defer mu.Unlock()
				hit := 0
				if r.Usage.InputDetails.Cached != nil {
					hit = *r.Usage.InputDetails.Cached
				}
				input += r.Usage.Input
				output += r.Usage.Output
				cached += hit
				fmt.Printf("usage %d %s http=%d ms=%d input=%d output=%d cached=%d\n", id, name, r.HTTP, r.Elapsed, r.Usage.Input, r.Usage.Output, hit)
			}
		}, nil)
		return m
	}, false)
	mu.Lock()
	defer mu.Unlock()
	fmt.Printf("provider attempts=%d input=%d cached=%d output=%d\n", calls, input, cached, output)
	for _, term := range []string{"29.9", "31.4", "24", "21"} {
		if !strings.Contains(p.Answer, term) {
			t.Errorf("check answer for %s", term)
		}
	}
}
