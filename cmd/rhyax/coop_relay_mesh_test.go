//go:build mesh

package main

import (
	"errors"
	"maps"
	"path/filepath"
	"testing"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func swapParty(t *testing.T, a *station, id, old string, next *station) {
	t.Helper()
	coopDo(t, a, "replace", id, coopCommand{Text: old, Parties: []coopParty{{Peer: next.host.Node}}})
	inv := coopPhase(t, next, id, "invited")
	if inv.Bound || len(inv.Build.Transfers) != 0 || len(inv.Build.Starts) != 0 {
		t.Fatal("work before consent")
	}
	coopDo(t, next, "accept", id, coopCommand{})
}

// Shut the listener and sessions, reopen the same identity from disk, then
// exercise the network path, including two requests from the retired peer.
func offlineWriter(t *testing.T, old, a *station, id string, seed codeTree) func() {
	t.Helper()
	addr, dir, fp := old.link.(*meshLink).Addr(), old.coop.dir, old.fingerprint
	mustPlan(t, old.link.Close())
	old.link = nil
	return func() {
		t.Helper()
		mustPlan(t, old.connect(dir, addr))
		if old.fingerprint != fp {
			t.Fatal("identity changed")
		}
		p := a.host.Node
		pin := old.coopEpoch(p)
		var card coopProfile
		mustPlan(t, old.coopCall(t.Context(), p, pin, "profile", nil, &card))
		for op, msg := range map[string]coopWire{"leave": {ID: id}, "bundle": {ID: id, Want: seed}} {
			err := old.coopCall(t.Context(), p, pin, op, msg, nil)
			if !errors.Is(err, c.ErrDenied) {
				t.Errorf("late %s: %v", op, err)
			}
			t.Log("retired", old.host.Node, op, err)
		}
		j := coopPhase(t, old, id, "left")
		if len(j.Build.Starts) != 1 {
			t.Error(j.Build.Starts)
		}
	}
}

func TestCoopRelay(t *testing.T) {
	root := t.TempDir()
	left, next := make(chan struct{}), make(chan struct{})
	desk := func(name string, hold ...<-chan struct{}) *station {
		return buildDesk(t, name, filepath.Join(root, name), fixtureBuild(t, name, hold...))
	}
	a, b, old, d := desk("home"), desk("one", left), desk("two"), desk("reserve", next)
	declined := desk("declined")
	for _, n := range []*station{b, old, d, declined} {
		pairPlan(t, a, n)
	}
	id := coopDo(t, a, "start", "", coopCommand{Mode: "joint", Project: true, Goal: "Node.js 两个模块求和", Parties: []coopParty{{Peer: b.host.Node}, {Peer: old.host.Node}}}).(string)
	for _, n := range []*station{b, old} {
		coopPhase(t, n, id, "invited")
		coopDo(t, n, "accept", id, coopCommand{})
	}
	snap := buildWait(t, a, id, func(j *coopJob) bool {
		for _, r := range j.Reports[1:] {
			if r.State != "running" || len(r.Code.Tree) == 0 {
				return false
			}
		}
		return true
	})
	coopDo(t, old, "exit", id, coopCommand{})
	vacant := buildWait(t, a, id, func(j *coopJob) bool { return j.Phase == "running" && j.Reports[2].State == "left" })
	if vacant.currentWriter(2, old.host.Node, snap.Pins[2]) {
		t.Fatal("old reply still accepted")
	}
	resume := offlineWriter(t, old, a, id, vacant.Reports[2].Code.Tree)
	close(left)
	progressed := buildWait(t, a, id, func(j *coopJob) bool { return j.Reports[1].State == "done" })
	if progressed.Reports[0].State != "bound" || len(progressed.Reports[1].Code.Tree) != 2 {
		t.Fatal("barrier or progress lost")
	}
	// A refusal must neither reset the first writer's seed nor unfreeze
	// dependents, and the next invitation needs fresh consent.
	coopDo(t, a, "replace", id, coopCommand{Text: old.host.Node, Parties: []coopParty{{Peer: declined.host.Node}}})
	coopPhase(t, declined, id, "invited")
	coopDo(t, declined, "exit", id, coopCommand{})
	second := buildWait(t, a, id, func(j *coopJob) bool { return j.Reports[2].State == "left" })
	if second.Phase != "running" || second.Reports[0].State != "bound" || !maps.Equal(second.Build.Seeds[2], snap.Reports[2].Code.Tree) {
		t.Fatal("refusal lost earlier source")
	}
	if len(coopPhase(t, declined, id, "left").Build.Transfers) != 0 {
		t.Fatal("unapproved transfer")
	}
	swapParty(t, a, id, declined.host.Node, d)
	buildWait(t, d, id, func(j *coopJob) bool { return len(j.Build.Transfers) == 1 })
	resume()
	// Replayed starts are idempotent and a conflicting payload cannot rewrite the same pass.
	d.coop.Lock()
	live := d.coop.state.Jobs[id]
	w := &codeWork{Pass: 1, Own: live.Reports[2].Code.Seed, Read: codeTree{}}
	err := d.startCodeLocked(live, d.coop.runs[id], w)
	w.Feedback = "different"
	conflict := d.startCodeLocked(live, d.coop.runs[id], w)
	d.coop.Unlock()
	mustPlan(t, err)
	if !errors.Is(conflict, c.ErrConflict) {
		t.Fatal(conflict)
	}
	close(next)
	end := buildWait(t, a, id, func(j *coopJob) bool { return j.Phase == "done" })
	if len(end.Build.Moves) != 2 || end.Spec.Round != 1 || !maps.Equal(end.Build.Seeds[2], snap.Reports[2].Code.Tree) || !maps.Equal(end.Reports[1].Code.Tree, progressed.Reports[1].Code.Tree) {
		t.Fatal(end.Build)
	}
	peerView := coopPhase(t, b, id, "done")
	if peerView.Spec.Parties[2].Peer != d.host.Node {
		t.Fatal("stale assignment")
	}
	if err := peerView.updateRoster([]string{a.host.Node, old.host.Node, d.host.Node}); !errors.Is(err, c.ErrDenied) {
		t.Fatal("recipient changed")
	}
	if len(peerView.Build.Starts) != 1 || len(coopPhase(t, d, id, "done").Build.Starts) != 2 || len(end.Build.Starts) != 1 || len(end.Build.Checks) != 2 {
		t.Fatal("unexpected dispatches", end.Build)
	}
	verifyBundle(t, a, end)
}

func TestCoopRelayRefresh(t *testing.T) {
	for _, changed := range []bool{false, true} {
		s := &station{}
		j := &coopJob{
			Spec: coopSpec{ID: "C-test", Project: true, Parties: []coopParty{
				{Peer: "home/desk", Depends: []int{1}}, {Peer: "mid/desk", Depends: []int{2}}, {Peer: "src/desk"}, {Peer: "other/desk"},
			}},
			Pins: []string{"a", "b", "c", "d"}, Build: newCoopBuild(4), Phase: "review", Bound: true,
			Reports: []coopReport{
				{State: "done", Code: &coopCode{Pass: 1, Tree: codeTree{"out": "0"}, InputHash: coopSum(codeTree{"mid": "1", "src": "2"})}},
				{State: "done", Code: &coopCode{Pass: 1, Tree: codeTree{"mid": "1"}, InputHash: coopSum(codeTree{"src": "2"})}},
				{State: "done", Code: &coopCode{Pass: 1, Tree: codeTree{"src": "2"}}},
				{State: "done", Code: &coopCode{Pass: 1, Tree: codeTree{"other": "3"}}},
			},
		}
		s.departLocked(j, 2)
		s.departLocked(j, 2)
		j.settleInputs()
		if j.Phase != "running" || len(j.Build.Refresh) != 2 || j.Build.Refresh[3] {
			t.Fatal("incorrect downstream barrier", j.Build.Refresh)
		}
		if w, err := j.codeWork(0); err != nil || w != nil {
			t.Fatal("transitive dependency bypass", w, err)
		}
		j.Reports[2].State = "done"
		if changed {
			j.Reports[2].Code.Tree["src"] = "new"
		}
		j.settleInputs()
		if changed {
			w, err := j.codeWork(1)
			mustPlan(t, err)
			if w == nil || w.Pass != 2 || w.Read["src"] != "new" {
				t.Fatal("stale read", w)
			}
			if _, ready := j.depends(0); ready {
				t.Fatal("released too soon")
			}
			j.Reports[1].Code.InputHash = coopSum(w.Read)
			j.settleInputs()
			w, err = j.codeWork(0)
			mustPlan(t, err)
			if w == nil || w.Pass != 2 || w.Read["src"] != "new" || w.Read["mid"] != "1" {
				t.Fatal("missing indirect input", w)
			}
			j.Reports[0].Code.InputHash = coopSum(w.Read)
			j.settleInputs()
		}
		if len(j.Build.Refresh) != 0 {
			t.Fatal("unnecessary restart", j.Build.Refresh)
		}
		for i := range j.Reports {
			if w, err := j.codeWork(i); w != nil || err != nil {
				t.Fatal("re-dispatched", i, w, err)
			}
		}
	}
}

func TestCoopRelayReceipts(t *testing.T) {
	w := &codeWork{Pass: 1, Read: codeTree{"a": "src"}}
	live := coopReport{State: "running", Code: &coopCode{Pass: 1, Request: coopSum(w), InputHash: coopSum(w.Read)}}
	prev := coopReport{State: "bound"}
	if validCodeReply(prev, live, nil) || !validCodeReply(prev, live, w) || !validCodeReply(prev, prev, w) {
		t.Fatal("lost ack")
	}
	done := coopCopy(live)
	done.State = "done"
	done.Code.Tree = codeTree{"b": "first"}
	done.Code.Revision++
	if !validCodeReply(live, done, nil) {
		t.Fatal("valid completion")
	}
	late := coopCopy(done)
	late.Code.Tree["b"] = "second"
	if validCodeReply(done, late, nil) || validCodeReply(done, live, nil) {
		t.Fatal("late completion overwrote sealed tree")
	}
}
