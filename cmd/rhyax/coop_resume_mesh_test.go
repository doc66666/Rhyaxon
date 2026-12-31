//go:build mesh

package main

import (
	"crypto/rand"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestCoopResumeDecisions(t *testing.T) {
	a, b := coopNode(t, "east/main", offline{}), coopNode(t, "west/main", offline{})
	pairPlan(t, a, b)
	a.resumeCommitted, b.resumeCommitted = true, true
	spec := coopSpec{ID: "C-" + rand.Text(), Mode: "joint", Origin: a.host.Node, Round: 1, Goal: "复核账目", Until: time.Now().Add(time.Hour).UnixMilli(), Parties: []coopParty{{Peer: a.host.Node, Role: "复核"}, {Peer: b.host.Node, Role: "汇总"}}}
	origin := &coopJob{Spec: spec, Phase: "asking", Pins: []string{a.coopEpoch(a.host.Node), a.coopEpoch(b.host.Node)}, Reports: []coopReport{{State: "accepted"}, {State: "invited"}}}
	worker := &coopJob{Spec: spec, Phase: "accepted", Index: 1, OriginPin: b.coopEpoch(a.host.Node), Reports: []coopReport{{}, {State: "accepted"}}}
	if !a.resumeCollaboration(origin) || !b.resumeCollaboration(worker) {
		t.Fatal("lost invitation or acceptance")
	}
	draft := coopCopy(origin)
	draft.Gathering = true
	draft.Phase = "draft"
	draft.Spec.Parties[1].Role = ""
	if validSpec(draft.Spec) || !a.resumeCollaboration(draft) {
		t.Fatal("local draft is recoverable but cannot be sent")
	}
	draft.Gathering = false
	if a.resumeCollaboration(draft) {
		t.Fatal("repeated planner invocation")
	}
	stale := coopCopy(origin)
	stale.Pins[1] += "-new"
	if a.resumeCollaboration(stale) {
		t.Fatal("repaired contact inherited task")
	}
	origin.Spec.Until = time.Now().Add(-time.Second).UnixMilli()
	if validSpec(origin.Spec) || a.resumeCollaboration(origin) {
		t.Fatal("renewed expired offer")
	}
	origin.Reports[1].State = "accepted"
	if !a.resumeCollaboration(origin) {
		t.Fatal("accepted work expired with invitation")
	}
	worker.Spec.Until = origin.Spec.Until
	worker.Bound = true
	worker.Phase = "running"
	worker.Child = "child"
	worker.Reports[1].State = "running"
	if b.resumeCollaboration(worker) {
		t.Fatal("replayed uncommitted invocation")
	}
	worker.Reports[1].State = "done"
	if !b.resumeCollaboration(worker) {
		t.Fatal("lost receipt after expiry")
	}
	worker.OriginPin += "-new"
	if b.resumeCollaboration(worker) {
		t.Fatal("new origin inherited task")
	}
	origin.Phase = "hung"
	if a.resumeCollaboration(origin) {
		t.Fatal("replayed terminal job")
	}
}

func TestCoopFinalCheckpoint(t *testing.T) {
	b := &coopBook{}
	j := &coopJob{Spec: coopSpec{ID: "C-" + rand.Text(), Origin: "a/user", Parties: []coopParty{{Peer: "a/user", Role: "owner"}, {Peer: "b/user", Role: "left"}, {Peer: "c/user", Role: "offline"}}}, Phase: "hung", Reports: []coopReport{{State: "accepted"}, {State: "left"}, {State: "invited"}}, Pins: []string{"a", "b", "c"}}
	if !b.queueFinal(j) {
		t.Fatal("lost terminal state")
	}
	raw, err := json.Marshal(b.state)
	mustPlan(t, err)
	var state coopState
	mustPlan(t, json.Unmarshal(raw, &state))
	if !slices.Equal(state.Unconfirmed[j.Spec.ID], []int{2}) {
		t.Fatal("wrong recipients")
	}
	j.OriginPin = "east"
	if b.queueFinal(j) {
		t.Fatal("receiver must not send controls")
	}
	j.OriginPin = ""
	j.Phase = "running"
	if b.queueFinal(j) {
		t.Fatal("stopped a live job")
	}
}
