//go:build mesh && plantrial

package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Build with mesh,plantrial. Only an explicit opt-in can spend API credits.
func TestLiveProfileScenario(t *testing.T) {
	mode := os.Getenv("RHYAX_PROFILE_TRIAL")
	if mode != "openai" && mode != "openai-resources" && mode != "openai-sparse" {
		t.Skip("opt in to paid profile trial")
	}
	key := os.Getenv("RHYAX_API_KEY")
	os.Unsetenv("RHYAX_API_KEY")
	if key == "" {
		t.Fatal("missing credential")
	}
	var mu sync.Mutex
	var attempts, reported, input, output, cached, draftCalls, draftInput, draftOutput int
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		fmt.Printf("total attempts=%d reported=%d input=%d cached=%d output=%d; profiles calls=%d input=%d output=%d\n", attempts, reported, input, cached, output, draftCalls, draftInput, draftOutput)
	}()
	scenario := strings.TrimPrefix(mode, "openai-")
	resume := os.Getenv("RHYAX_PROFILE_DISCOVERY_REPLAY")
	os.Unsetenv("RHYAX_PROFILE_DISCOVERY_REPLAY")
	if resume != "" && scenario != "sparse" {
		t.Fatal("discovery replay requires the sparse scenario")
	}
	runProfileScenario(t, scenario, func(label string) rhyax.Model {
		m, err := rhyax.NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", key)
		mustPlan(t, err)
		m.UseResponses(true)
		mustPlan(t, m.Configure("", "low", false))
		m.ObservePlanTrial(func(raw []byte) func(rhyax.PlanTrialReceipt) {
			mu.Lock()
			defer mu.Unlock()
			attempts++
			if scenario == "sparse" && attempts == 1 && resume == "" {
				payload := string(raw)
				if !strings.Contains(payload, "你尚未看到设备") || strings.Contains(payload, "u-") || strings.Contains(payload, "设备1") || strings.Contains(payload, "31.4") || strings.Contains(payload, "R8") {
					t.Error("unexpected data in discovery prompt")
				}
			}
			draft := strings.Contains(string(raw), "为协作分工拟一份")
			if draft {
				draftCalls++
				for _, secret := range []string{"KX-83", "31.4", "fingerprint", "grantRef", "profileDemand", "own-device"} {
					if strings.Contains(string(raw), secret) {
						t.Error("unwanted data in draft request", secret)
					}
				}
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
				output += r.Usage.Output
				cached += hit
				if draft {
					draftInput += r.Usage.Input
					draftOutput += r.Usage.Output
				}
				fmt.Printf("usage %s draft=%v http=%d ms=%d status=%s input=%d output=%d cached=%d\n", label, draft, r.HTTP, r.Elapsed, r.Finish, r.Usage.Input, r.Usage.Output, hit)
			}
		}, nil)
		if resume != "" && label == "lead" {
			return modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
				if in.Role == "discovery" {
					fmt.Println("replay previous discovery response only", resume)
					return resume, nil
				}
				return m.Generate(ctx, in)
			})
		}
		return m
	})
	want := 4
	if scenario == "sparse" {
		want = 0
	} else if scenario == "resources" {
		want = 2
	}
	if draftCalls != want {
		t.Errorf("expected %d independent drafts, got %d", want, draftCalls)
	}
}
