//go:build mesh

package main

import (
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
	"time"
)

// Each hub retains two independent ring links and 12 eligible spokes.
// A spoke pair can forward to one another only with reciprocal evidence.
// Costs are simulated. The ledger, smoothing and election are production code.
func TestCoverageLab(t *testing.T) {
	if os.Getenv("RHY_COVERAGE_LAB") == "" {
		t.Skip("large opt-in replay")
	}
	for _, hubs := range []int{3, 10, 40, 80} {
		for seed := uint64(1); seed <= 6; seed++ {
			for _, strategy := range []string{"stable", "greedy", "adaptive"} {
				rng := rand.New(rand.NewPCG(78, seed))
				var costs []int
				var changes, spikes, restored, skips, edges, checks, maxdeg, failures int
				type hub struct {
					db      mapLedger
					peers   []localPeer
					records []peerRecord
					epoch   map[string]string
					report  map[string]mapReport
					last    [6]int
				}
				groups := make([]hub, hubs)
				now := time.Unix(10000, 0)
				for x := range groups {
					g := &groups[x]
					g.epoch = map[string]string{}
					g.report = map[string]mapReport{}
					for i := 0; i < 12; i++ {
						id := fmt.Sprintf("h%d/p%d", x, i)
						var p localPeer
						p.Node = id
						p.Online = true
						g.peers = append(g.peers, p)
						g.records = append(g.records, peerRecord{})
						g.epoch[id] = "pin"
						g.db.cursor(id, "pin").session = "live"
					}
				}
				for step := 0; step < 120; step++ {
					now = now.Add(2 * time.Second)
					graph := make([][]int, hubs*13)
					add := func(a, b int) { graph[a] = append(graph[a], b); graph[b] = append(graph[b], a); edges++ }
					for x := range groups {
						g := &groups[x]
						root := x * 13
						// Loss of a ring link must not isolate even the smallest district.
						if step < 50 || step > 58 || x != 0 {
							add(root, (root+13)%len(graph))
						}
						var sample [12]int
						var paired [6]bool
						for i := 0; i < 12; i += 2 {
							// Congestion migrates. There are jitter bursts, misleading single
							// samples, disappearing witnesses and a sustained near tie.
							phase := step / 24
							bad := (x + i/2 + phase + int(seed)) % 2
							paired[i/2] = !(step%31 < 4 && (x+i)%5 == 0)
							if paired[i/2] {
								add(root+1+i, root+2+i)
							}
							for j := i; j < i+2; j++ {
								p := &g.peers[j]
								cost := 12 + rng.IntN(12)
								if j%2 == bad {
									cost += 44 + rng.IntN(65)
								}
								if phase == 2 {
									cost = 36 + rng.IntN(13)
								}
								if rng.IntN(24) == 0 {
									cost += 100
								}
								sample[j] = cost
								id := p.Node
								g.report[id] = mapReport{"pin", now, nil}
								row := mapRow{ID: mapKey(id), Rev: uint64(step + 1), Hops: 1}
								if paired[i/2] || j%2 == 0 {
									row.Links = []mapEdge{{mapKey(g.peers[j^1].Node), "direct"}}
								}
								g.db.origins[row.ID] = originRecord{row, id, "pin", now, uint64(step + 1)}
								r := &g.records[j]
								// Feed both policies exactly the same observations through the preceding tick.
								if r.latency > 0 {
									r.observeForward(r.latency, now)
								}
								if strategy == "adaptive" {
									p.measuredCost = r.forwardCost(now)
								}
								if strategy == "greedy" {
									p.measuredCost = r.latency
								}
								r.latency = time.Duration(cost) * time.Millisecond
							}
						}
						g.db.balance(g.peers, g.epoch, g.report, now)
						for i := 0; i < 12; i += 2 {
							k := i / 2
							a, b := g.db.peers[g.peers[i].Node], g.db.peers[g.peers[i+1].Node]
							if strategy == "greedy" && paired[k] {
								a.covered = g.peers[i].measuredCost > g.peers[i+1].measuredCost
								b.covered = !a.covered
							}
							if a.covered && b.covered || !paired[k] && (a.covered || b.covered) {
								t.Fatal("lost coverage")
							}
							if !a.covered {
								add(root, root+1+i)
							}
							if !b.covered {
								add(root, root+2+i)
							}
							if !paired[k] {
								restored++
								continue
							}
							skips++
							pick := i
							if a.covered {
								pick++
							}
							if g.last[k] != 0 && g.last[k] != pick+1 {
								changes++
								if step/24 == 2 {
									spikes++
								}
							}
							g.last[k] = pick + 1
							costs = append(costs, sample[pick])
						}
					}
					// Validate the entire elected graph including every rollback.
					seen := make([]bool, len(graph))
					seen[0] = true
					queue := []int{0}
					for k := 0; k < len(queue); k++ {
						u := queue[k]
						maxdeg = max(maxdeg, len(graph[u]))
						for _, v := range graph[u] {
							if !seen[v] {
								seen[v] = true
								queue = append(queue, v)
							}
						}
					}
					checks++
					if len(queue) != len(graph) {
						failures++
					}
				}
				if failures > 0 || maxdeg > 14 {
					t.Fatal(failures, maxdeg)
				}
				sum := 0
				for _, v := range costs {
					sum += v
				}
				slices.Sort(costs)
				t.Logf("LAB nodes=%d seed=%d strategy=%s picks=%d mean=%.4f p95=%d changes=%d near_changes=%d resets=%d spared=%d degree=%.4f peak=%d checks=%d broken=%d", 13*hubs, seed, strategy, len(costs), float64(sum)/float64(len(costs)), costs[(len(costs)*95-1)/100], changes, spikes, restored, skips, 2*float64(edges)/float64(hubs*13*120), maxdeg, checks, failures)
			}
		}
	}
}
