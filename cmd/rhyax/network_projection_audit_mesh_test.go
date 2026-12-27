//go:build mesh && netaudit

package main

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
	"time"
)

// Exercise production projection and merge in memory. Every device keeps
// a cycle plus randomized chords. No sockets, clocks, loss or model calls
// influence the information ceiling in this idealized synchronous replay.
func TestNetworkAuditProjection(t *testing.T) {
	for _, n := range []int{32, 64, 128, 256, 512, 1024} {
		for _, degree := range []int{4, 12} {
			rng := rand.New(rand.NewPCG(1227, uint64(n+degree)))
			own := make([]mapRow, n)
			epochs := make([]map[string]string, n)
			neighbors := make([][]int, n)
			views := make([]subnetMap, n)
			for i := range n {
				own[i].ID = mapKey(strconv.Itoa(i))
				epochs[i] = map[string]string{}
			}
			link := func(i, j int) {
				if i == j || epochs[i][strconv.Itoa(j)] != "" {
					return
				}
				neighbors[i] = append(neighbors[i], j)
				epochs[i][strconv.Itoa(j)] = "1"
				own[i].Links = append(own[i].Links, mapEdge{To: own[j].ID, Route: "direct"})
			}
			for layer := range degree / 2 {
				perm := make([]int, n)
				for i := range n {
					perm[i] = i
				}
				if layer > 0 {
					perm = rng.Perm(n)
				}
				for k, i := range perm {
					j := perm[(k+1)%n]
					link(i, j)
					link(j, i)
				}
			}
			var directed int
			for i := range n {
				directed += len(neighbors[i])
			}
			start := time.Unix(1000, 0)
			// Transit delivery uses the production versioned merge, one batch per
			// neighbour. Reverse traversal every other pass exercises reordering.
			for round := 0; round < 10; round++ {
				now := start.Add(time.Duration(round) * time.Second)
				for z := range n {
					i := z
					if round%2 == 1 {
						i = n - 1 - z
					}
					for _, j := range neighbors[i] {
						d := views[i].ledger.packet(strconv.Itoa(j), "1", own[i], now)
						frame, err := packTopology(d)
						mustPlan(t, err)
						d, err = frame.unpack()
						mustPlan(t, err)
						if i < 2 && !validateRows(d.Rows, own[i].ID, rosterLimit, rosterLimit, rosterEdges, rosterLimit, rosterLife) {
							t.Fatal("invalid projection")
						}
						views[j].ledger.merge(strconv.Itoa(i), "1", own[j].ID, epochs[j], d, now)
					}
				}
			}
			var known, links, rows []int
			full := 0
			for i := range n {
				view := views[i].snapshot(own[i], epochs[i], "", start.Add(10*time.Second))
				ids := map[string]bool{}
				pairs := map[auditEdge]bool{}
				for _, r := range view {
					ids[r.ID] = true
					for _, l := range r.Links {
						ids[l.To] = true
						pairs[auditPair(r.ID, l.To)] = true
					}
				}
				known = append(known, len(ids))
				links = append(links, len(pairs))
				rows = append(rows, len(view))
				if len(ids) == n && len(pairs) == directed/2 {
					full++
				}
			}
			if full != n {
				t.Errorf("only %d/%d full", full, n)
			}
			slices.Sort(known)
			slices.Sort(links)
			slices.Sort(rows)
			fmt.Printf("PROJECT n=%d degree_limit=%d pairs=%d known_min=%d known_med=%d known_max=%d rows_med=%d links_med=%d full=%d\n", n, degree, directed/2, known[0], known[n/2], known[n-1], rows[n/2], links[n/2], full)
		}
	}
}

func TestNetworkAuditReordering(t *testing.T) {
	var v subnetMap
	now := time.Now()
	self := mapRow{ID: mapKey("A"), Links: []mapEdge{{mapKey("B"), "relay"}}}
	before := []mapRow{{Rev: 1, ID: mapKey("B"), Links: []mapEdge{{mapKey("C"), "direct"}}}}
	after := []mapRow{{Rev: 2, ID: mapKey("B")}}
	epochs := map[string]string{"B": "current"}
	for _, sequence := range [][]mapRow{after, before} {
		if !validateMap(sequence, mapKey("B")) {
			t.Fatal("rejected fixture")
		}
		v.ledger.merge("B", "current", self.ID, epochs, mapDelta{Session: "fixture", mapExchange: mapExchange{Rows: sequence}}, now)
		now = now.Add(time.Millisecond)
		snap := v.snapshot(self, epochs, "", now)
		if len(snap) != 2 {
			t.Fatal("missing neighbor")
		}
		if len(snap[1].Links) > 0 {
			t.Fatal("older report restored removed edge")
		}
		fmt.Printf("REORDER visible_B_C=%t\n", len(snap[1].Links) > 0)
	}
}
