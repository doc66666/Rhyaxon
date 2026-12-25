//go:build mesh && plantrial

package main

import (
	"crypto/rand"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func useTrialProxy(t *testing.T) {
	t.Helper()
	// Go's HTTP transport does not consult ALL_PROXY. Honor an existing
	// loopback HTTP proxy for this test only, never override HTTPS_PROXY.
	if os.Getenv("HTTPS_PROXY") == "" && os.Getenv("https_proxy") == "" {
		if u, err := url.Parse(os.Getenv("ALL_PROXY")); err == nil && u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback() && u.Port() != "" {
			t.Setenv("HTTPS_PROXY", u.String())
		}
	}
}

// Opt-in only. Use the same paired nodes, UI operations and real runtime as
// the offline regression. The user supplies no task graph, code or tests.
func TestLiveSparseFlood(t *testing.T) {
	if os.Getenv("RHYAX_FLOOD_TRIAL") != "openai" {
		t.Skip("live trial disabled")
	}
	key := os.Getenv("RHYAX_API_KEY")
	os.Unsetenv("RHYAX_API_KEY")
	if key == "" {
		t.Fatal("missing credential")
	}
	useTrialProxy(t)
	var mu sync.Mutex
	var attempts, reported, input, output, cached int
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		t.Logf("provider attempts=%d usage=%d input=%d output=%d cached=%d", attempts, reported, input, output, cached)
	}()
	root, err := filepath.Abs(filepath.Join(".local", "flood-"+rand.Text()[:9]))
	mustPlan(t, err)
	fmt.Println("root", root)
	busy := map[string]int{}
	runFlood(t, root, func(id string) bool { mu.Lock(); defer mu.Unlock(); return busy[id] > 0 }, func(name string) rhyax.Model {
		m, err := rhyax.NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", key)
		mustPlan(t, err)
		m.UseResponses(true)
		mustPlan(t, m.Configure("", "high", false))
		m.ObservePlanTrial(func(b []byte) func(rhyax.PlanTrialReceipt) {
			mu.Lock()
			defer mu.Unlock()
			attempts++
			stage := "developer"
			if name == "sinan" {
				idx := -1
				for _, s := range []string{"navigator", "reschedule", "reconcile"} {
					if pos := strings.LastIndex(string(b), `\"stage\":\"`+s+`\"`); pos > idx {
						stage = s
						idx = pos
					}
				}
			}
			fmt.Printf("provider start=%d node=%s stage=%s bytes=%d\n", attempts, name, stage, len(b))
			if name == "busy" || name == "bare" || strings.HasPrefix(name, "archive") || strings.Contains(string(b), privateCanary) {
				t.Error("archive in task")
			}
			return func(r rhyax.PlanTrialReceipt) {
				mu.Lock()
				defer mu.Unlock()
				busy["lab/"+name] = 0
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
				fmt.Printf("usage node=%s http=%d ms=%d input=%d cached=%d output=%d\n", name, r.HTTP, r.Elapsed, r.Usage.Input, hit, r.Usage.Output)
			}
		}, func() {
			mu.Lock()
			defer mu.Unlock()
			busy["lab/"+name] = 1
			fmt.Printf("provider written node=%s\n", name)
		})
		return m
	})
}
