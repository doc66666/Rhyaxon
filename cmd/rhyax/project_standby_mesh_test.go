//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestProjectStandbyFenceAndPause(t *testing.T) {
	a, b := deliveryPair(t)
	p := planProgress{ID: "S-0123456789abcdef01234567", Goal: "new", Revision: 1, Phase: "running", Project: true, State: map[string]string{"a": "running", "b": "completed"}, Partial: map[string]string{"b": "done"}, Updated: time.Now().UnixMilli(), Steps: []c.PlanStep{{ID: "a"}, {ID: "b"}}}
	p.Home, p.Coordinator, p.Term, p.CoordinatorPin, p.Creator = b.host.Node, a.host.Node, 1, a.fingerprint, a.host.Node
	files := rhyax.ProjectFiles{"main.js": "123"}
	raw, _ := json.Marshal(files)
	j := projectJournal{Automatic: true, Record: planRecord{Version: 1, View: p, Resume: continuation{Serial: 1, Discover: true, Local: a.fingerprint, Pending: map[string]c.Request{"a": {OperationID: "old"}}}, Files: map[string]rhyax.ProjectFiles{"b": files}}, Digests: map[string]string{"b": projectDigest(string(raw))}}
	data, _ := json.Marshal(j)
	mustPlan(t, b.stageProject(a.host.Node, p.ID, data, false))
	pause := func(term uint64, on bool) error {
		body, _ := json.Marshal(struct {
			Term   uint64
			Paused bool
		}{term, on})
		_, err := b.pauseMirror(a.host.Node, deskRequest{ID: p.ID, Data: body})
		return err
	}
	mustPlan(t, pause(1, true))
	b.desk.mu.Lock()
	b.watchProjectsLocked(context.Background(), nil)
	paused := b.desk.state.Projects[p.ID].Record.View.Paused && b.desk.standby[p.ID] == nil
	b.desk.mu.Unlock()
	if !paused {
		t.Fatal("elected during pause")
	}
	mustPlan(t, pause(1, false))
	d := &b.desk
	d.mu.Lock()
	old := d.state.Projects[p.ID]
	old.Owner = deskChoice{Node: b.host.Node, Pin: b.fingerprint}
	old.Moving = true
	old.Term++
	d.state.Projects[p.ID] = old
	views := b.handoffViewsLocked(nil)
	twice := b.handoffViewsLocked(views)
	d.mu.Unlock()
	if len(views) != 1 || len(twice) != 1 || views[0].Coordinator != b.host.Node || views[0].Term != 2 || views[0].State["a"] != "recovering" || views[0].State["b"] != "completed" || old.Record.View.State["a"] != "running" {
		t.Fatal(views)
	}
	if !errors.Is(pause(1, true), c.ErrConflict) {
		t.Fatal("old leader paused a newer term")
	}
	j.Record.Resume.Serial++
	data, _ = json.Marshal(j)
	if !errors.Is(b.stageProject(a.host.Node, p.ID, data, false), c.ErrConflict) {
		t.Fatal("old leader overwrote task")
	}
}

func TestProjectStandbyServesOnlyOriginalInputs(t *testing.T) {
	old, home := deliveryPair(t)
	id := "S-0123456789abcdef01234567"
	req := c.Request{From: old.host.Node, To: home.host.Node, TaskID: id, StepID: "caller", AttemptID: "original", PlanVersion: 1}
	files := map[string]rhyax.ProjectFiles{"parent": {"lib.js": "answer"}, "other": {"private.js": "outside"}}
	p := planProgress{ID: id, Project: true, Goal: "user goal", Phase: "running", Steps: []c.PlanStep{{ID: "parent"}, {ID: "other"}, {ID: "caller", Depends: []string{"parent"}}}, Required: map[string]uint64{"caller": 1, "parent": 1, "other": 1}, Applied: map[string]uint64{"parent": 1, "other": 1}, Partial: map[string]string{"parent": "ok", "other": "ok"}}
	p.Home, p.Coordinator, p.CoordinatorPin = home.host.Node, old.host.Node, old.fingerprint
	j := projectJournal{Automatic: true, Moving: true, Record: planRecord{View: p, Files: files, Resume: continuation{Pending: map[string]c.Request{"caller": req}, Pins: map[string]string{home.host.Node: home.fingerprint}}}}
	home.desk.mu.Lock()
	home.desk.state.Projects = map[string]projectJournal{id: j}
	home.desk.mu.Unlock()
	idx := &bridge.ProjectIndex{Task: id, Attempt: "original", Standby: home.host.Node}
	fetch := func(path, attempt string) (string, error) {
		b, err := home.readMirror(t.Context(), old.host.Node, idx, bridge.ProjectChunk{Attempt: attempt, Path: path})
		return string(b), err
	}
	for path, want := range map[string]string{"lib.js": "answer", "": "user goal"} {
		if got, err := fetch(path, "original"); err != nil || got != want {
			t.Fatal(path, got, err)
		}
	}
	if _, err := fetch("private.js", "original"); !errors.Is(err, c.ErrDenied) {
		t.Fatal("unrelated step", err)
	}
	if _, err := fetch("lib.js", "retired"); !errors.Is(err, c.ErrDenied) {
		t.Fatal("retired attempt", err)
	}
	// No issuer session. Even the real chunk reader must use the mirror
	// and reject a mismatch against the digest issued before the outage.
	mustPlan(t, old.link.Close())
	idx.Backup = "primary"
	idx.Parts = map[string]bridge.ProjectPart{"lib.js": {Bytes: 6, Digest: projectDigest("answer")}}
	text, err := home.pullProject(t.Context(), old.host.Node, idx, "lib.js", nil)
	if err != nil || text != "answer" {
		t.Fatal("offline read", text, err)
	}
	idx.Parts["lib.js"] = bridge.ProjectPart{Bytes: 6, Digest: projectDigest("forged")}
	if _, err := home.pullProject(t.Context(), old.host.Node, idx, "lib.js", nil); !errors.Is(err, errSource) {
		t.Fatal("tamper", err)
	}
}
