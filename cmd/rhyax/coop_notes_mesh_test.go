//go:build mesh

package main

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCoopSharedAmendments(t *testing.T) {
	var calls atomic.Int32
	a := coopNode(t, "desk/office", coopFixture("desk", &calls))
	b := coopNode(t, "west/office", coopFixture("west", &calls))
	c := coopNode(t, "other/office", coopFixture("other", &calls))
	pairPlan(t, a, b)
	pairPlan(t, a, c)
	spec := coopSpec{ID: "C-" + rand.Text(), Origin: a.host.Node, Mode: "joint", Parties: []coopParty{{Peer: a.host.Node}, {Peer: b.host.Node}}}
	id := spec.ID
	origin := &coopJob{Spec: spec, Phase: "running", Bound: true, Paused: true, Pins: []string{a.fingerprint, a.coopEpoch(b.host.Node)}, Reports: []coopReport{{State: "running"}, {State: "running", SharedView: true}}}
	other := &coopJob{Spec: spec, Phase: "running", Bound: true, Index: 1, OriginPin: b.coopEpoch(a.host.Node), Reports: []coopReport{{}, {State: "running"}}, PeerStates: origin.publicStates()}
	a.coop.Lock()
	a.coop.state.Jobs[id] = origin
	a.coop.Unlock()
	b.coop.Lock()
	b.coop.state.Jobs[id] = other
	b.coop.Unlock()
	token := rand.Text()
	// Two different authors may use the same id; each may retry a lost reply.
	ch := make(chan error, 4)
	for range 2 {
		go func() { _, err := a.addCoopNote(t.Context(), id, token, "change price"); ch <- err }()
		go func() { _, err := b.addCoopNote(t.Context(), id, token, "change count"); ch <- err }()
	}
	for range 4 {
		mustPlan(t, <-ch)
	}
	if _, err := b.addCoopNote(t.Context(), id, token, "overwrite"); err == nil {
		t.Fatal("retry replaced an edit")
	}
	var persisted coopState
	data, err := os.ReadFile(filepath.Join(a.coop.dir, "collaboration.json"))
	mustPlan(t, err)
	mustPlan(t, json.Unmarshal(data, &persisted))
	v := persisted.Jobs[id]
	if len(v.Notes) != 2 || len(v.NoteReceipts) != 2 || !slices.Contains(v.Notes, "change price") || v.NoteBy[slices.Index(v.Notes, "change count")] != b.host.Node {
		t.Fatal(v.Notes, v.NoteBy)
	}
	if len(other.Notes) != 0 {
		t.Fatal("submission bypassed dependency ordering")
	}
	send := func(s *station) error {
		return s.coopCall(t.Context(), a.host.Node, s.coopEpoch(a.host.Node), "amend", coopWire{ID: id, ChangeID: rand.Text(), Notes: []string{"foreign"}}, nil)
	}
	if send(c) == nil {
		t.Fatal("uninvited writer")
	}
	a.coop.Lock()
	origin.Reports[1].State = "left"
	a.coop.Unlock()
	if send(b) == nil {
		t.Fatal("departed writer")
	}
	a.coop.Lock()
	origin.Spec.Mode = "simple"
	origin.Reports[1].State = "running"
	a.coop.Unlock()
	if send(b) == nil {
		t.Fatal("direct delegation changed by worker")
	}
	a.coop.Lock()
	origin.Phase = "done"
	a.coop.Unlock()
	if _, err := a.addCoopNote(t.Context(), id, rand.Text(), "too late"); err == nil {
		t.Fatal("edited final delivery")
	}
	if _, err := a.addCoopNote(t.Context(), id, token, "change price"); err != nil {
		t.Fatal("lost terminal receipt", err)
	}
}

func TestCoopPeerStatesProjection(t *testing.T) {
	origin := &coopJob{Bound: true, Spec: coopSpec{Mode: "joint"}, Notes: []string{"n"}, Reports: []coopReport{{State: "done", Text: "private"}, {State: "done", Version: 1}, {State: "running"}}}
	view := origin.publicStates()
	if !slices.Equal(view, []string{"updating", "done", "running"}) {
		t.Fatal(view)
	}
	remote := &coopJob{Spec: origin.Spec, Index: 1, OriginPin: "p", Phase: "running", Reports: []coopReport{{}, {State: "done"}, {}}}
	if !remote.applyPeerStates(view) || remote.applyPeerStates(view) || remote.applyPeerStates([]string{"done"}) || remote.applyPeerStates([]string{"done", "done", "fake"}) {
		t.Fatal("status delta")
	}
	view[0] = "failed"
	ui := coopCopy(remote)
	ui.projectPeerStates()
	if ui.Reports[0].State != "updating" || ui.Reports[0].Text != "" || ui.Reports[2].State != "running" || remote.Reports[0].State != "" {
		t.Fatal("receipt changed")
	}
	ui.Phase = "done"
	ui.PeerStates = nil
	ui.projectPeerStates()
	if !ui.every("done") {
		t.Fatal("verified historical completion shown as waiting")
	}
}

func TestCoopAmendmentProvenance(t *testing.T) {
	old := &coopJob{Spec: coopSpec{Mode: "joint", Parties: []coopParty{{Peer: "a/x"}, {Peer: "b/y"}, {Peer: "c/z"}}}, Notes: []string{"one", "two"}, NoteBy: map[int]string{1: "b/y"}}
	for _, bad := range []map[int]string{nil, {1: "c/z"}, {1: "outsider"}, {1: "b/y", 2: "a/x"}} {
		if (coopWire{Notes: old.Notes, NoteBy: bad}).validAuthors(old.Spec, old) {
			t.Fatal("invalid origin", bad)
		}
	}
	next := coopSpec{Mode: "joint", Parties: []coopParty{{Peer: "a/x"}, {Peer: "c/z"}}}
	w := coopWire{Notes: old.Notes, NoteBy: old.authorsFor(next)}
	if !w.validAuthors(next, nil) || w.NoteBy[1] != "former" || old.NoteBy[1] != "b/y" {
		t.Fatal("stale author after handoff")
	}
	wire, _ := json.Marshal(w)
	if strings.Contains(string(wire), "b/y") {
		t.Fatal("former identity sent to replacement")
	}
}

func TestCoopSharedHandoffAfterInviteExpiry(t *testing.T) {
	var calls atomic.Int32
	a := coopNode(t, "desk/pc", coopFixture("desk", &calls))
	successor := coopNode(t, "new/pc", coopFixture("new", &calls))
	pairPlan(t, a, successor)
	spec := coopSpec{ID: "C-" + rand.Text(), Round: 1, Project: true, Goal: "Node.js 工程", Mode: "joint", Until: time.Now().Add(-time.Hour).UnixMilli(), Origin: a.host.Node,
		Parties: []coopParty{{Peer: a.host.Node, Role: "test"}, {Peer: "old/pc", Role: "cli"}, {Peer: "stay/pc", Role: "docs"}}}
	j := &coopJob{Spec: spec, Index: 0, Bound: true, Phase: "running", Reports: []coopReport{{State: "running"}, {State: "left"}, {State: "running"}}, Pins: []string{a.fingerprint, "old", "stable"}, Build: newCoopBuild(3), Notes: []string{"revision"}, NoteBy: map[int]string{0: "old/pc"}}
	viewer := coopCopy(j)
	viewer.Index = 2
	if validSpec(spec) {
		t.Fatal("stale invitation")
	}
	mustPlan(t, a.replaceLocked(j, "old/pc", successor.host.Node))
	if !validSpec(j.Spec) {
		t.Fatal("new invitation kept expired deadline")
	}
	viewer.Phase = "invited" // install a live test run below to avoid launching work
	viewer.Phase = "running"
	viewer.OriginPin = "paired"
	viewer.Reports[2].State = "bound"
	a.coop.Lock()
	defer a.coop.Unlock()
	a.coop.run(viewer)
	message := coopWire{Action: "poll", SameNotes: true, Roster: []string{a.host.Node, successor.host.Node, "stay/pc"}}
	_, err := a.coopControlLocked(viewer, message)
	mustPlan(t, err)
	if viewer.NoteBy[0] != "former" {
		t.Fatal("former author leaked", viewer.NoteBy)
	}
	_, err = a.coopControlLocked(viewer, coopWire{Action: "poll", SameNotes: true})
	mustPlan(t, err)
}
