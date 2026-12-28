//go:build mesh && netaudit

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// These are opt-in measurements, not CI timing assertions. Keep the expected
// graph outside the runtime: a peer's self-reported view is never the oracle.
func auditView(t *testing.T, s *station) localNetwork {
	t.Helper()
	out, err := s.action(t.Context(), request{Op: "network", ID: "visible"})
	mustPlan(t, err)
	return out.(localNetwork)
}

type auditEdge struct{ a, b string }

func auditPair(a, b string) auditEdge { return auditEdge{min(a, b), max(a, b)} }

func TestNetworkAuditCoverage(t *testing.T) {
	for _, spec := range []struct {
		name string
		n    int
	}{
		{"wheel", 97}, {"chain", 96}, {"star", 80}, {"tree", 127}, {"ring", 96}, {"dense", 12}, {"wide", 192}, {"sparse", 256}, {"larger", 384}, {"regional", 768},
	} {
		t.Run(spec.name, func(t *testing.T) {
			owner := freshID("u-") + "/"
			nodes := make([]*station, spec.n)
			inbound := make([]atomic.Int64, spec.n)
			for i := range nodes {
				nodes[i] = enrolledStation(t, owner+freshID("d-"), offline{})
				// Caller counters already include responses. Account for peers
				// acting as servers too, without changing production telemetry.
				if os.Getenv("AUDIT_METER") == "1" {
					serve := nodes[i].host.DirectoryRPC
					nodes[i].host.DirectoryRPC = func(ctx context.Context, p c.Principal, r c.Request) (any, error) {
						reply, err := serve(ctx, p, r)
						size := len(r.Arguments)
						if err == nil {
							buf, _ := json.Marshal(reply)
							size += len(buf)
						}
						inbound[i].Add(int64(size))
						return reply, err
					}
				}
				switch os.Getenv("AUDIT_MODE") {
				case "map", "no-vector", "mirrors":
					nodes[i].vectors.close()
				case "", "vector", "no-mirrors":
				default:
					t.Fatal("invalid AUDIT_MODE")
				}
			}
			edges := map[auditEdge]bool{}
			add := func(i, j int) {
				a, b := nodes[i], nodes[j]
				edge := auditPair(mapKey(a.host.Node), mapKey(b.host.Node))
				if edges[edge] {
					return
				}
				pairForProfile(t, a, b)
				edges[edge] = true
			}
			for i := 1; i < spec.n; i++ {
				switch spec.name {
				case "star", "wide", "wheel":
					add(0, i)
				case "tree", "sparse", "larger", "regional":
					add((i-1)/2, i)
				case "ring", "chain":
					add(i-1, i)
				case "dense":
					for j := range i {
						add(j, i)
					}
				}
			}
			if spec.name == "sparse" || spec.name == "larger" || spec.name == "regional" {
				for i := 0; i+17 < spec.n; i += 4 {
					add(i, i+17)
				}
			}
			if spec.name == "wheel" {
				for i := 1; i < spec.n; i++ {
					add(i, 1+i%(spec.n-1))
				}
			}
			if spec.name == "ring" {
				add(0, spec.n-1)
			}
			ctx, cancel := context.WithCancel(t.Context())
			var group sync.WaitGroup
			defer func() { cancel(); group.Wait() }()
			for _, s := range nodes {
				group.Go(func() {
					if os.Getenv("AUDIT_MODE") == "vector" {
						return
					}
					mode := os.Getenv("AUDIT_MODE")
					if mode == "" || mode == "no-vector" {
						s.watch(ctx)
						return
					}
					tick := time.NewTicker(time.Second)
					defer tick.Stop()
					for {
						switch mode {
						case "map":
							s.link.(*meshLink).maintainMap(ctx)
						case "mirrors":
							s.wakeMirrors(ctx)
						case "no-mirrors":
							s.link.maintain(ctx)
							s.wakeDesk(ctx)
							s.wakeReceipts(ctx, time.Now())
						}
						select {
						case <-ctx.Done():
							return
						case <-tick.C:
						}
					}
				})
			}
			start := time.Now()
			fmt.Printf("BEGIN shape=%s n=%d pairs=%d mode=%q\n", spec.name, spec.n, len(edges), os.Getenv("AUDIT_MODE"))
			samples := []int{5, 15, 30, 45, 60, 75, 90}
			if os.Getenv("AUDIT_FINE") == "1" {
				samples = []int{1, 2, 3, 4, 5, 6, 8, 10, 12, 15, 20, 25, 30, 35, 40, 45, 50, 60, 75, 90}
			}
			if os.Getenv("AUDIT_SOAK") == "1" {
				for sec := 95; sec <= 225; sec += 5 {
					samples = append(samples, sec)
				}
			}
			for _, sec := range samples {
				time.Sleep(time.Until(start.Add(time.Duration(sec) * time.Second)))
				var checks, dials, connected, online, paired, unknown, offline, stale, extra, full int
				var payload int64
				byViewer := make([]int64, 0, spec.n)
				var warm, peak int
				var counts, seenEdges, rows []int
				for viewer, s := range nodes {
					v := auditView(t, s)
					if sec == 90 && os.Getenv("AUDIT_DUMP") == "1" && (viewer == 0 || viewer == spec.n/2 || viewer == spec.n-1) {
						// No capabilities, keys, addresses, file offers or identifiers.
						peers := []map[string]any{}
						for _, p := range v.Peers {
							peers = append(peers, map[string]any{"mapId": p.MapID, "node": p.MapID, "online": p.Online, "route": p.Route, "connected": p.Connected})
						}
						data, err := json.Marshal(map[string]any{"rows": v.Topology, "peers": peers, "vertices": spec.n, "edges": len(edges), "viewer": viewer})
						mustPlan(t, err)
						fmt.Println("DUMP", string(data))
					}
					p := s.link.(*meshLink).pool
					p.mu.Lock()
					n := p.connectedLocked()
					p.mu.Unlock()
					warm += n
					peak = max(peak, n)
					checks += v.Stats.DirectChecks
					dials += v.Stats.Dials
					payload += v.Stats.DirectoryBytes
					byViewer = append(byViewer, v.Stats.DirectoryBytes+inbound[viewer].Load())
					seen := map[string]bool{mapKey(s.host.Node): true}
					for _, p := range v.Peers {
						paired++
						seen[mapKey(p.Node)] = true
						if p.Online {
							online++
						}
						if p.Connected {
							connected++
						}
						switch p.Route {
						case "unknown":
							unknown++
						case "offline":
							offline++
						case "stale":
							stale++
						}
					}
					links := map[auditEdge]bool{}
					for _, r := range v.Topology {
						seen[r.ID] = true
						for _, l := range r.Links {
							seen[l.To] = true
							if l.Route == "pending" || l.Route == "offline" {
								continue
							}
							e := auditPair(r.ID, l.To)
							if !edges[e] {
								extra++
							}
							links[e] = true
						}
					}
					if len(seen) == spec.n && len(links) == len(edges) && len(v.Topology) == spec.n && len(v.Peers) == len(v.Topology[0].Links) {
						full++
					}
					counts = append(counts, len(seen))
					seenEdges = append(seenEdges, len(links))
					rows = append(rows, len(v.Topology))
				}
				center := counts[0]
				if os.Getenv("AUDIT_METER") == "1" {
					fmt.Printf("HUB shape=%s sec=%d node0=%d elapsed_ms=%d\n", spec.name, sec, byViewer[0], time.Since(start).Milliseconds())
				}
				slices.Sort(byViewer)
				fmt.Printf("LOAD shape=%s sec=%d bytes_p50=%d bytes_p95=%d max_per_node=%d\n", spec.name, sec, byViewer[len(byViewer)/2], byViewer[(len(byViewer)*95-1)/100], byViewer[len(byViewer)-1])
				fmt.Printf("POOL shape=%s sec=%d warm=%d most_on_one=%d\n", spec.name, sec, warm, peak)
				dist := func(x []int) string { slices.Sort(x); return fmt.Sprintf("%d/%d/%d", x[0], x[len(x)/2], x[len(x)-1]) }
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				fmt.Printf("SAMPLE shape=%s sec=%d endpoints=%d online=%d connected=%d unknown=%d offline=%d stale=%d center=%d known=%s links=%s rows=%s full=%d extra=%d checks=%d directory_bytes=%d business_dials=%d heap_MiB=%d\n", spec.name, sec, paired, online, connected, unknown, offline, stale, center, dist(counts), dist(seenEdges), dist(rows), full, extra, checks, payload, dials, m.HeapAlloc>>20)
				if sec >= 90 && os.Getenv("AUDIT_MODE") == "" && (full != spec.n || online != paired || dials != 0) {
					t.Errorf("nonconvergent or idle business traffic: full=%d online=%d dials=%d", full, online, dials)
				}
				if paired != 2*len(edges) || extra != 0 {
					t.Errorf("unexpected trust or topology edge")
				}
			}
		})
	}
}

// Leave the outage times unchanged but shift the scans and periodic reads
// relative to both the migration and the outage. Count cold opens separately.
func TestNetworkAuditDemand(t *testing.T) {
	t.Run("fast", func(t *testing.T) { runSparseScale(t, []int{20, 35, 50, 75}, 20, 140) })
	t.Run("slow", func(t *testing.T) { runSparseScale(t, []int{50, 95, 125}, 95, 215) })
	t.Run("cluster", func(t *testing.T) { runSparseScale(t, []int{25, 40, 70}, 110, 125) })
}

func TestNetworkAuditPartitions(t *testing.T) {
	auditChanges(t, false, false)
}

func TestNetworkAuditHubChanges(t *testing.T) {
	auditChanges(t, true, false)
}

func TestNetworkAuditHubTraffic(t *testing.T) {
	auditChanges(t, true, true)
}

func auditChanges(t *testing.T, wheel, traffic bool) {
	owner := freshID("u-") + "/"
	var nodes []*station
	ctx, cancel := context.WithCancel(t.Context())
	var work sync.WaitGroup
	defer func() { cancel(); work.Wait() }()
	n := 18
	if wheel {
		n = 38
	}
	for range n {
		nodes = append(nodes, enrolledStation(t, owner+freshID("d-"), offline{}))
	}
	edges := map[auditEdge]bool{}
	key := func(i int) string { return mapKey(nodes[i].host.Node) }
	add := func(i, j int) { pairForProfile(t, nodes[i], nodes[j]); edges[auditPair(key(i), key(j))] = true }
	cut := func(i, j int) {
		mustPlan(t, nodes[i].link.(*meshLink).RevokePeer(nodes[j].host.Node))
		mustPlan(t, nodes[j].link.(*meshLink).RevokePeer(nodes[i].host.Node))
		delete(edges, auditPair(key(i), key(j)))
	}
	if wheel {
		// 24 spokes with alternate paths around the perimeter, a
		// 12-hop tail, and one initially unpaired observer.
		for i := 1; i <= 24; i++ {
			add(0, i)
			add(i, 1+i%24)
		}
		for i := 25; i <= 36; i++ {
			add(i-1, i)
		}
	} else {
		for i := 1; i < 17; i++ {
			add((i-1)/2, i)
		}
	}
	for _, s := range nodes {
		work.Go(func() { s.watch(ctx) })
	}
	// Read the same project branch throughout. In parallel, move two
	// active transfers with the hub; no other edge gets a business dial.
	var fixed, moving []sparseRead
	var first *peerConn
	var reads sparseSamples
	allowed := map[auditEdge]bool{}
	workload := func(a, b int) sparseRead {
		allowed[auditEdge{key(a), key(b)}] = true
		return sparseEdge(t, nodes[a], nodes[b])
	}
	if traffic {
		fixed = []sparseRead{workload(18, 17)}
		moving = []sparseRead{workload(0, 1), workload(0, 2)}
	}
	check := func(label string) {
		if traffic {
			switch label {
			case "hub-left":
				moving = []sparseRead{workload(24, 1), workload(24, 23)}
			case "hub-moved":
				moving = []sparseRead{workload(37, 1), workload(37, 2)}
			}
		}
		start := time.Now()
		stable := 0
		for {
			if traffic {
				batch := slices.Concat(fixed, moving)
				sampleSparseBatch(t, ctx, batch, len(batch), &reads, nil)
				if first == nil {
					first = fixed[0].conn()
				}
				if fixed[0].conn() != first {
					t.Fatal("unrelated branch redialed")
				}
			}
			correct := 0
			for i, s := range nodes {
				reachable := map[string]bool{key(i): true}
				for changed := true; changed; {
					changed = false
					for e := range edges {
						if reachable[e.a] != reachable[e.b] {
							reachable[e.a], reachable[e.b], changed = true, true, true
						}
					}
				}
				seen := map[string]bool{key(i): true}
				links := map[auditEdge]bool{}
				oriented := map[auditEdge]bool{}
				v := auditView(t, s)
				for _, r := range v.Topology {
					seen[r.ID] = true
					for _, l := range r.Links {
						seen[l.To] = true
						if l.Route != "offline" && l.Route != "pending" {
							links[auditPair(r.ID, l.To)] = true
							oriented[auditEdge{r.ID, l.To}] = true
						}
					}
				}
				valid := len(seen) == len(reachable) && len(v.Topology) == len(reachable) && len(oriented) == 2*len(links)
				if len(v.Topology) == 0 || len(v.Peers) != len(v.Topology[0].Links) || !traffic && v.Stats.Dials != 0 {
					t.Fatal("unexpected direct peers or business dial", label, i, v.Stats.Dials)
				}
				for _, p := range v.Peers {
					if !edges[auditPair(key(i), mapKey(p.Node))] {
						t.Fatal("uninvited neighbour", label, i)
					}
				}
				if traffic {
					p := s.link.(*meshLink).pool
					p.mu.Lock()
					for id, c := range p.peers {
						if c.session != nil && !allowed[auditEdge{key(i), mapKey(id)}] {
							p.mu.Unlock()
							t.Fatal("unrequested business connection", i, label)
						}
					}
					p.mu.Unlock()
				}
				for id := range seen {
					valid = valid && reachable[id]
				}
				for e := range links {
					valid = valid && edges[e]
				}
				for e := range edges {
					valid = valid && links[e] == reachable[e.a]
				}
				if !valid && time.Since(start) > 39*time.Second {
					fmt.Printf("missing stage=%s viewer=%d rows=%d reachable=%d links=%d\n", label, i, len(v.Topology), len(reachable), len(links))
				}
				if valid {
					correct++
				}
			}
			if correct == len(nodes) {
				stable++
			} else {
				stable = 0
			}
			if stable == 5 {
				fmt.Printf("CHANGE stage=%s verified=%d pairs=%d after=%v\n", label, correct, len(edges), time.Since(start))
				break
			}
			if time.Since(start) > 40*time.Second {
				t.Fatalf("stage=%s correct=%d", label, correct)
			}
			time.Sleep(300 * time.Millisecond)
		}
	}
	check("initial")
	if wheel {
		covered := func(i int) int {
			v := &nodes[i].link.(*meshLink).view
			v.mu.Lock()
			defer v.mu.Unlock()
			total := 0
			for _, p := range v.ledger.peers {
				if p.covered {
					total++
				}
			}
			return total
		}
		if covered(0) == 0 {
			t.Fatal("no forwarding delegated")
		}
		fmt.Printf("DELEGATE center=0 covered=%d\n", covered(0))
		add(11, 37)
		check("join")
		// Remove the local alternate paths on both sides of one spoke.
		// The hub must lift suppression and deliver a new remote branch.
		cut(4, 5)
		cut(5, 6)
		add(35, 37)
		check("spoke-isolated")
		cut(11, 37)
		cut(24, 25)
		check("split")
		add(3, 25)
		check("tail-rejoined")
		for i := 1; i <= 24; i++ {
			cut(0, i)
		}
		check("hub-left")
		for i := 1; i <= 24; i++ {
			// 11 explicitly left this pairing earlier. Keep it revoked.
			if i != 11 {
				add(37, i)
			}
		}
		check("hub-moved")
		fmt.Printf("DELEGATE center=37 covered=%d\n", covered(37))
		if covered(37) == 0 {
			t.Fatal("no delegation at new hub")
		}
		for _, e := range [][2]int{{0, 19}, {19, 0}} {
			mustPlan(t, nodes[e[0]].link.(*meshLink).ClearRevocation(nodes[e[1]].host.Node))
		}
		add(0, 19)
		check("old-hub-returned")
		if traffic {
			dials := 0
			for _, s := range nodes {
				dials += auditView(t, s).Stats.Dials
			}
			fmt.Printf("TRAFFIC reads=%d cold=%d dials=%d allowed=%d fixed_resets=0\n", len(reads.cold)+len(reads.reused), len(reads.cold), dials, len(allowed))
			if dials != len(allowed) {
				t.Fatalf("unexpected dial count %d", dials)
			}
		}
		return
	}
	cut(0, 1)
	check("split")
	add(10, 14)
	check("merge")
	add(17, 13)
	check("join")
	cut(10, 14)
	check("bridge-removed")
	// A fresh invitation is allowed only after each owner has cleared the
	// corresponding tombstone. A network reconnect must never clear it.
	for _, e := range [][2]int{{0, 1}, {1, 0}} {
		mustPlan(t, nodes[e[0]].link.(*meshLink).ClearRevocation(nodes[e[1]].host.Node))
	}
	add(0, 1)
	check("repair")
}
