//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestRouteColdMissingCapability(t *testing.T) {
	var selected []string
	a := planNode(t, "planner", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role == "discovery" {
			return `{"needs":["data.analysis","finance.reconcile"]}`, nil
		}
		var job struct{ Devices []c.Resources }
		if err := json.Unmarshal([]byte(in.Goal), &job); err != nil {
			return "", err
		}
		for _, d := range job.Devices {
			selected = append(selected, d.Node)
		}
		return `{"blocked":"stop after selection"}`, nil
	}))
	b := planNode(t, "warm", offline{})
	d := planNode(t, "cold", offline{})
	grantPlan(t, a, b, "统计分析")
	mustPlan(t, a.link.refresh(t.Context(), b.host.Node))
	grantPlan(t, a, d, "账目核对")
	id, err := a.startPlan(planInput{Goal: "先分析再对账", Discover: true})
	mustPlan(t, err)
	v := a.plans.get(id)
	defer v.cancel()
	select {
	case <-v.done:
	case <-time.After(20 * time.Second):
		t.Fatal("discovery hung")
	}
	slices.Sort(selected)
	if !slices.Equal(selected, []string{"lab/cold", "lab/warm"}) {
		t.Fatal("partial match hid cold candidate", selected, v.snapshot().Answer)
	}
}

func TestRouteConcurrentIntroduction(t *testing.T) {
	a, b, d := planNode(t, "a", offline{}), planNode(t, "b", offline{}), planNode(t, "d", offline{})
	pairPlan(t, a, b)
	pairPlan(t, b, d)
	_, err := d.action(t.Context(), request{Op: "allowIntro", Peer: b.host.Node, Tags: []string{"软件测试"}})
	mustPlan(t, err)
	ml := a.link.(*meshLink)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Go(func() {
			<-start
			tag := []string{"单元测试", "软件测试"}[i%2]
			res, e := ml.lookup(t.Context(), searchSpec{Tags: []string{tag}, Kind: "plan", automatic: true})
			if e != nil || len(res.Hints) != 1 || res.Hints[0].Node != d.host.Node || res.Hints[0].Status != "needs_pairing" {
				t.Errorf("lost result: %v %v", res, e)
			}
		})
	}
	close(start)
	wg.Wait()
	stats := ml.localPeers().Stats
	if stats.JoinedQueries == 0 || stats.FindQueries+stats.JoinedQueries != 24 {
		t.Fatal(stats)
	}
	t.Logf("requests=24 initiated=%d joined=%d", stats.FindQueries, stats.JoinedQueries)
}

func TestRouteSwitchAfterRevocation(t *testing.T) {
	ctx := t.Context()
	a := planNode(t, "origin", offline{})
	b, d := planNode(t, "old", offline{}), planNode(t, "new", offline{})
	x, y := planNode(t, "x", offline{}), planNode(t, "y", offline{})
	for _, edge := range [][2]*station{{a, b}, {a, d}, {b, x}, {d, y}} {
		pairPlan(t, edge[0], edge[1])
		mustPlan(t, edge[0].link.refresh(ctx, edge[1].host.Node))
	}
	allow := func(source, via *station) bridge.Share {
		g, err := source.action(ctx, request{Op: "allowIntro", Peer: via.host.Node, Tags: []string{"软件测试"}})
		mustPlan(t, err)
		mustPlan(t, via.link.refresh(ctx, source.host.Node))
		return g.(bridge.Share)
	}
	query := func(target, via *station) {
		got, err := a.link.lookup(ctx, searchSpec{Kind: "plan", Tags: []string{"单元测试"}, Limit: 1, automatic: true})
		mustPlan(t, err)
		if len(got.Hints) != 1 || got.Hints[0].Node != target.host.Node || got.Hints[0].Status != "needs_pairing" {
			t.Fatal("unexpected candidate", got)
		}
		order := a.link.(*meshLink).priority(searchSpec{Kind: "intro", Tags: []string{"software.test"}})
		if order[0].Node != via.host.Node {
			t.Fatal("did not promote verified direction", order[0].Node)
		}
	}
	g := allow(x, b)
	query(x, b)
	x.host.Revoke(g.ID)
	allow(y, d)
	query(y, d)
	before := a.link.localPeers().Stats.FindQueries
	query(y, d)
	if a.link.localPeers().Stats.FindQueries != before+1 {
		t.Fatal("did not reuse new direction")
	}
}

func TestRouteDecay(t *testing.T) {
	now := time.Unix(100000, 0)
	a := &peerRecord{}
	a.learnRoute("software.test", true, now)
	if a.routes["software.test"].score(now.Add(time.Minute)) <= 0 || a.routes["software.build"].score(now) != 0 || a.routes["software.test"].score(now.Add(time.Hour)) != 0 {
		t.Fatal("stale or cross-capability evidence")
	}
	a.learnRoute("software.test", false, now.Add(time.Minute))
	if a.routes["software.test"].score(now.Add(time.Minute)) >= 0 || routeKey([]string{"secret label"}) != "" {
		t.Fatal("stale route or arbitrary label")
	}
}

// A deterministic discrete-event study. No sockets, LLM or wall-clock
// latency claims. Directed neighborhoods consist of local and long edges.
// Full fanout (A) supplies reachability. B/C/D share the same hop limits.
// RTTs, unavailability, sources and target placements are identical per run.
func TestRouteSimulation(t *testing.T) {
	for _, size := range []int{100, 300, 1000} {
		rng := rand.New(rand.NewPCG(22, uint64(size)))
		adj := make([][]int, size)
		for i := range adj {
			adj[i] = []int{(i + 1) % size, (i + size - 1) % size}
			for len(adj[i]) < 6 {
				j := rng.IntN(size)
				if j != i && !slices.Contains(adj[i], j) {
					adj[i] = append(adj[i], j)
				}
			}
		}
		names := make([]string, size)
		for i := range names {
			names[i] = strconv.Itoa(i)
		}
		// Provider replicas of a fixed capability make density comparable across scales.
		tags := []string{"sensor.temperature", "software.test", "finance.reconcile", "document.lookup"}
		const rounds = 480
		var baselineHits, baselineMsgs int
		for mode := 0; mode < 4; mode++ {
			hist := make([]map[string]*peerRecord, size)
			for i := range hist {
				hist[i] = map[string]*peerRecord{}
				for _, j := range adj[i] {
					hist[i][names[j]] = &peerRecord{}
				}
			}
			var costs []int
			msgs, hit, duplicates, early, late, migrated, near := 0, 0, 0, 0, 0, 0, 0
			for q := 0; q < rounds; q++ {
				label := tags[q%len(tags)]
				now := time.Unix(100000+int64(q), 0)
				src := (q / len(tags)) % 5
				isUp := func(n int) bool { return n < 5 || (n+q/18)%31 != 0 }
				has := func(n int) bool {
					if n < 5 || !isUp(n) {
						return false
					}
					// move resources halfway; mix rare resources with common services.
					return (n+q%4*7+(q/240)*11)%([]int{37, 11, 23, 13}[q%4]) == 0
				}
				// Exact reachable-within-three-hops oracle, independent of search ordering.
				frontier := []int{src}
				seen := map[int]bool{src: true}
				reachable := false
				for depth := 0; depth < 3; depth++ {
					var next []int
					for _, i := range frontier {
						for _, j := range adj[i] {
							if !seen[j] && isUp(j) {
								seen[j] = true
								next = append(next, j)
								reachable = reachable || has(j)
							}
						}
					}
					frontier = next
				}
				if reachable {
					near++
				}
				cost := 0
				var walk func(int, int, int) bool
				walk = func(i, from, depth int) bool {
					if depth == 0 {
						return false
					}
					var opts []localPeer
					for _, j := range adj[i] {
						if j != from {
							opts = append(opts, localPeer{VisiblePeer: c.VisiblePeer{Node: names[j]}})
						}
					}
					if mode == 3 {
						preferRoutes(opts, hist[i], label, now)
					}
					if mode != 0 {
						// Existing local observations give a direct provider priority.
						slices.SortStableFunc(opts, func(a, b localPeer) int {
							x, _ := strconv.Atoi(a.Node)
							y, _ := strconv.Atoi(b.Node)
							if has(x) == has(y) {
								return 0
							}
							if has(x) {
								return -1
							}
							return 1
						})
						if mode >= 2 && depth == 3 {
							exploreRoute(opts, []string{label}, uint64(q/4+i))
						}
					}
					sent := 0
					for _, p := range opts {
						j, _ := strconv.Atoi(p.Node)
						if mode != 0 && sent >= relayFanout {
							break
						}
						sent++
						msgs++
						cost += 1 + (i*17+j*11)%7
						if !isUp(j) {
							cost += 12
							continue
						}
						if seen[j] {
							duplicates++
							continue
						}
						seen[j] = true
						found := has(j) || walk(j, i, depth-1)
						if mode == 3 && (found || depth > 1) {
							hist[i][p.Node].learnRoute(label, found, now)
						}
						if found {
							return true
						}
					}
					return false
				}
				seen = map[int]bool{src: true}
				ok := false
				if mode == 0 {
					// Flood every reachable edge once. Parallel flooding and
					// sequential probes do not have comparable latency here.
					queue := []int{src}
					for i := 0; i < len(queue); i++ {
						for _, j := range adj[queue[i]] {
							msgs++
							if !isUp(j) {
								continue
							}
							if seen[j] {
								duplicates++
								continue
							}
							seen[j] = true
							ok = ok || has(j)
							queue = append(queue, j)
						}
					}
				} else {
					ok = walk(src, -1, 2)
					if !ok {
						seen = map[int]bool{src: true}
						ok = walk(src, -1, 3)
					}
				}
				costs = append(costs, cost)
				if ok {
					hit++
					if q < 60 {
						early++
					}
					if q >= 240 && q < 300 {
						migrated++
					}
					if q >= 420 {
						late++
					}
				}
			}
			slices.Sort(costs)
			t.Logf("N=%d mode=%c success=%d/%d reachable3=%d messages=%.2f duplicate=%.2f simulated_ms_p50/p95=%d/%d first60=%d moved60=%d last60=%d", size, 'A'+mode, hit, rounds, near, float64(msgs)/rounds, float64(duplicates)/rounds, costs[rounds/2], costs[rounds*95/100], early, migrated, late)
			if mode == 1 {
				baselineHits, baselineMsgs = hit, msgs
			}
			if mode == 3 && (hit <= baselineHits || msgs >= baselineMsgs) {
				t.Errorf("routing regression %d: hits %d vs %d, messages %d vs %d", size, hit, baselineHits, msgs, baselineMsgs)
			}
			if mode != 0 && hit > near {
				t.Fatalf("impossible hit %d>%d", hit, near)
			}
		}
	}
}
