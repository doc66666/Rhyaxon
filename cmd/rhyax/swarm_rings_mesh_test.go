//go:build mesh

package main

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Run the real grant and handoff path, with deterministic requests in place
// of a model. Coordinator and workers have separate identities and stores.
func TestSwarmFreezeMeshRings(t *testing.T) {
	for _, n := range []int{2, 3, 4} {
		t.Run(fmt.Sprintf("%d-workers", n), func(t *testing.T) {
			root := planNode(t, "root", offline{})
			var calls atomic.Int32
			workers := make([]*station, n)
			var peers []string
			for i := range workers {
				name := fmt.Sprintf("worker%d", i)
				next := fmt.Sprintf("lab/worker%d", (i+1)%n)
				worker := planNode(t, name, modelFunc(func(_ context.Context, _ rhyax.Input) (string, error) {
					calls.Add(1)
					return fmt.Sprintf(`{"action":"handoff","text":"请求协作","node":%q}`, next), nil
				}))
				workers[i] = worker
				peers = append(peers, worker.host.Node)
				pairPlan(t, root, worker)
				_, err := worker.action(t.Context(), request{Op: "allowSwarm", Peer: root.host.Node})
				mustPlan(t, err)
			}
			for i, worker := range workers {
				for _, other := range workers[i+1:] {
					pairPlan(t, worker, other)
				}
			}
			v := swarmStart(t, root, planInput{Goal: "检索未提供的资料", Peers: peers, Entry: peers[0], Swarm: true})
			p := awaitSwarm(t, v)
			got := len(v.recovery.Swarm.Moves)
			t.Logf("workers=%d calls=%d confirmed=%d phase=%s", n, calls.Load(), got, p.Phase)
			if p.Phase != "blocked" || !strings.Contains(p.Answer, "冻结") || int(calls.Load()) != 2*n || got != 2*n {
				t.Fatalf("expected freeze on the second complete lap, got %q", p.Answer)
			}
		})
	}
}
