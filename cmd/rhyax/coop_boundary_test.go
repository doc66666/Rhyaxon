package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Inject events into the real controller transitions. No clocks, network
// or providers involved. J is the origin at slot zero.
// A -> B -> (D,E) -> H -> J ; A -> C -> (F,G) -> I -> J
func TestCoopBoundaryDAG(t *testing.T) {
	rng := rand.New(rand.NewSource(19831))
	now := time.Now()
	for trial := 0; trial < 512; trial++ {
		s := &station{}
		j := &coopJob{Phase: "review", Bound: true, Build: newCoopBuild(10), Spec: coopSpec{Project: true, ID: "C-fault"}}
		edges := [][]int{{8, 9}, nil, {1}, {1}, {2}, {2}, {3}, {3}, {4, 5}, {6, 7}}
		for k, deps := range edges {
			peer := fmt.Sprintf("p%d/desk", k)
			j.Spec.Parties = append(j.Spec.Parties, coopParty{Peer: peer, Depends: deps})
			j.Pins = append(j.Pins, peer)
			j.Reports = append(j.Reports, coopReport{State: "bound"})
		}
		for _, k := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 0} {
			w, e := j.codeWork(k)
			if w == nil || e != nil {
				t.Fatal(trial, k, e)
			}
			tree := codeTree{fmt.Sprint(k): "v1"}
			if k == 2 {
				tree["other"] = "v1"
			}
			used := maps.Clone(w.Read)
			if k == 4 {
				delete(used, "other")
			}
			if k == 5 {
				delete(used, "2")
			}
			j.Reports[k] = coopReport{State: "done", Code: &coopCode{Pass: 1, Request: coopSum(w), InputHash: coopSum(w.Read), Names: inputNames(w.Read), Used: used, Tree: tree}}
		}
		// Multiple independent disconnections, duplicate events and recovery in
		// either order. No connection gets to clear a sibling's status.
		j.noteLink(2, false, now)
		j.noteLink(3, false, now)
		j.noteLink(2, false, now.Add(time.Second))
		j.noteLink(3, true, now.Add(time.Second))
		if j.replaceable(2, now.Add(projectGrace-time.Millisecond)) || !j.replaceable(2, now.Add(projectGrace)) || j.replaceable(3, now.Add(projectGrace)) {
			t.Fatal("grace period", trial)
		}
		j.Build.Pending = map[int]*codeWork{2: {Pass: 2}}
		j.Build.Allowed[2] = codeTree{"1": "v1"}
		for _, k := range rng.Perm(3) {
			s.departLocked(j, []int{2, 2, 6}[k])
		}
		if j.Phase != "running" || len(j.Build.Missing) != 0 || j.Build.Allowed[2] != nil || len(j.Build.Pending) > 0 || j.currentWriter(2, "p2/desk", "p2/desk") {
			t.Fatal("fence", trial)
		}
		if trial%2 == 0 {
			j = coopCopy(j)
		}
		for _, k := range []int{0, 4, 5, 8, 9} {
			if _, ready := j.depends(k); ready {
				t.Fatal("premature join", trial, k)
			}
		}
		if _, ready := j.depends(7); !ready {
			t.Fatal("unrelated branch blocked")
		}
		// Simulate two verified replacement results. Only one file on B
		// changes. F publishes identical bytes.
		edited := trial % 3
		for _, idx := range rng.Perm(2) {
			k := []int{2, 6}[idx]
			j.Spec.Parties[k].Peer = fmt.Sprintf("replacement%d/desk", k)
			j.Pins[k] = "new"
			j.Reports[k].State = "done"
			if k == 2 && edited != 0 {
				j.Reports[k].Code.Tree[[]string{"", "2", "other"}[edited]] = "v2"
			}
			j.settleInputs()
			if j.currentWriter(k, fmt.Sprintf("p%d/desk", k), fmt.Sprintf("p%d/desk", k)) {
				t.Fatal("old peer readmitted")
			}
		}
		for _, k := range []int{4, 5, 7, 9, 8, 0} {
			w, e := j.codeWork(k)
			if e != nil {
				t.Fatal(e)
			}
			expected := edited != 0 && (k == 8 || k == 0 || k == edited+3)
			if (w != nil) != expected {
				t.Fatal("unexpected refresh", trial, k, w)
			}
			if w != nil {
				if w.Pass != 2 {
					t.Fatal("duplicate dispatch")
				}
				j.Reports[k].Code.InputHash = coopSum(w.Read)
				j.Reports[k].Code.Pass = 2
				j.settleInputs()
			}
		}
		if len(j.Build.Refresh) != 0 {
			t.Fatal("stuck join", trial)
		}
		// A receipt acknowledged late must not roll a writer's checkpoint back.
		w := &codeWork{Pass: 2, Read: codeTree{}}
		prev := coopReport{State: "running", Code: &coopCode{Pass: 2, InputHash: coopSum(w.Read), Request: coopSum(w)}}
		for _, rev := range rng.Perm(12) {
			next := coopCopy(prev)
			next.Code.Tree = codeTree{"change": fmt.Sprint(rev)}
			next.Code.Revision = uint64(rev + 1)
			if validCodeReply(prev, next, nil) {
				prev = next
			}
			if !validCodeReply(prev, prev, nil) {
				t.Fatal("repeated receipt")
			}
		}
		if prev.Code.Revision != 12 {
			t.Fatal("stale checkpoint won")
		}
	}
	t.Log("512 schedules; 10 slots, dual departures, shuffled receipts, duplicate notifications, 256 state round trips")
}

func TestCoopBoundaryStorage(t *testing.T) {
	s := &station{}
	s.coop.dir = t.TempDir()
	id := "C-12345678901234567890"
	src := rhyax.ProjectFiles{"a.js": "module.exports=7"}
	tree, err := s.storeCode(id, src)
	if err != nil {
		t.Fatal(err)
	}
	other := "C-22345678901234567890"
	if _, err = s.codeObjects(other, tree); err == nil {
		t.Fatal("cross-job content leak")
	}
	file := filepath.Join(s.codeDir(id), tree["a.js"])
	if err = os.Truncate(file, 4); err != nil {
		t.Fatal(err)
	}
	if _, err = s.codeObjects(id, tree); err == nil {
		t.Fatal("partial source accepted")
	}
	if _, err = s.storeCode(id, src); err != nil {
		t.Fatal(err)
	}
	if got, err := s.codeObjects(id, tree); err != nil || !maps.Equal(src, got) {
		t.Fatal("failed to restore source", err)
	}
	j := &coopJob{Spec: coopSpec{ID: id}, Phase: "running"}
	s.coop.state.Jobs = map[string]*coopJob{id: j}
	if err = s.coop.change(j); err != nil {
		t.Fatal(err)
	}
	dir := s.coop.dir
	s.coop.dir = file // deterministic write failure, no host disk exhaustion
	j.Notes = []string{"unsaved"}
	if s.coop.change(j) == nil || j.Phase != "hung" {
		t.Fatal("write failure not surfaced")
	}
	var state coopState
	raw, e := os.ReadFile(filepath.Join(dir, "collaboration.json"))
	if e != nil || json.Unmarshal(raw, &state) != nil || len(state.Jobs[id].Notes) != 0 {
		t.Fatal("previous state lost")
	}
}
