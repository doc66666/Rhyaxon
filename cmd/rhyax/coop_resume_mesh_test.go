//go:build mesh

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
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

func TestCoopReconnectBoundGraph(t *testing.T) {
	s := coopNode(t, "team/desk", offline{})
	s.resumeCommitted = true
	dir := t.TempDir()
	id, child, node := "C-"+rand.Text(), "S-"+rand.Text(), s.host.Node
	spec := coopSpec{ID: id, Mode: "joint", Origin: node, Round: 1, Goal: "清点", Until: time.Now().Add(-time.Hour).UnixMilli(), Parties: []coopParty{{Peer: node, Role: "统计"}, {Peer: "shop/desk", Role: "复核"}}}
	steps := []c.PlanStep{{ID: "count", Node: node, Capability: bridge.PlanCapability, Check: "统计"}}
	j := &coopJob{Spec: spec, Child: child, Bound: true, Phase: "running", Reports: []coopReport{{State: "bound", Graph: coopGraph(steps)}, {State: "bound"}}}
	v := &voyage{station: s, root: s.engine.PlanRoot(), path: filepath.Join(dir, child+".json"), files: map[string]rhyax.ProjectFiles{}, view: planProgress{
		ID: child, Parent: id, Goal: "清点", planBinding: planBinding{Coordinator: node}, Revision: 1, Steps: steps, State: map[string]string{"count": "queued"}, Required: map[string]uint64{"count": 1}, Applied: map[string]uint64{}, Partial: map[string]string{}},
		recovery: continuation{Local: s.fingerprint, Pins: map[string]string{node: s.fingerprint}, Grants: map[string]string{node: "local"}, Fixes: map[string]string{}, Pending: map[string]c.Request{}}}
	g := &coopGate{id, make(chan []coopStep, 1), make(chan string, 1)}
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { done <- g.barrier(ctx, v, steps) }()
	select {
	case <-g.ready:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(4 * time.Second):
		t.Fatal("no checkpoint")
	}
	cancel()
	<-done
	mustPlan(t, s.restorePlans(dir))
	if len(s.plans.items) != 0 || !s.canAttachChild(j) {
		t.Fatal("bound child did not remain inert for its original parent", v.validRecord(node))
	}
	r := s.plans.children[child]
	r.recovery.Pins[node] = "different-key"
	if s.canAttachChild(j) {
		t.Fatal("identity changed")
	}
	r.recovery.Pins[node] = s.fingerprint
	j.Reports[0].Graph[0].Name = "unapproved"
	if s.canAttachChild(j) {
		t.Fatal("graph changed")
	}
	j.Reports[0].Graph = coopGraph(steps)
	r.view.Parent = "C-" + rand.Text()
	if s.canAttachChild(j) {
		t.Fatal("wrong parent")
	}
	r.view.Parent = id
	r.recovery.AwaitCoop = false
	if s.canAttachChild(j) {
		t.Fatal("bound parent adopted a post-dispatch child")
	}
	j.Reports[0].State = "running"
	if !s.canAttachChild(j) {
		t.Fatal("matching active child")
	}
	v.view.Phase = "completed"
	v.view.Answer = "counted"
	mustPlan(t, v.archiveLocked())
	mustPlan(t, s.restorePlans(dir))
	if !s.canAttachChild(j) || !s.plans.children[child].archived || len(s.plans.items) != 0 {
		t.Fatal("lost completion between staging and parent checkpoint")
	}
	select {
	case <-s.plans.children[child].done:
	default:
		t.Fatal("terminal child is runnable")
	}
}

func TestCoopHaltDoesNotLeakOriginErrors(t *testing.T) {
	s := coopNode(t, "team/desk", offline{})
	b := &s.coop
	b.Lock()
	defer b.Unlock()
	for _, state := range []string{"hung", "stopped"} {
		j := &coopJob{Spec: coopSpec{ID: "C-" + rand.Text()}, Phase: "running", Reports: []coopReport{{State: "bound"}}}
		b.state.Jobs[j.Spec.ID] = j
		b.run(j)
		_, err := s.coopControlLocked(j, coopWire{Action: "stop", Known: state})
		mustPlan(t, err)
		if j.Phase != state || !j.terminal() {
			t.Fatal("phase mismatch", j.Phase)
		}
	}
}

func TestCoopHandoffRestart(t *testing.T) {
	a, b := coopNode(t, "east/main", offline{}), coopNode(t, "west/main", offline{})
	pairPlan(t, a, b)
	b.resumeCommitted = true
	_, h, err := (rhyax.StepFiles{"复核.csv": []byte("abc")}).Pack()
	mustPlan(t, err)
	j := &coopJob{Spec: coopSpec{ID: "C-" + rand.Text(), Mode: "simple", Origin: a.host.Node, Round: 2, Goal: "复核", Until: time.Now().Add(-time.Second).UnixMilli(), Parties: []coopParty{{Peer: b.host.Node, Role: "复核"}}}, Phase: "running", OriginPin: b.coopEpoch(a.host.Node), Bound: true, Reports: []coopReport{{State: "running"}}, Receiving: true, Inherited: []string{h}}
	if !b.resumeCollaboration(j) {
		t.Fatal("file transfer aborted after a restart")
	}
	for _, bad := range []func(*coopJob){
		func(x *coopJob) { x.Bound = false }, func(x *coopJob) { x.Receiving = false },
		func(x *coopJob) { x.OriginPin += "changed" }, func(x *coopJob) { x.Reports[0].Version = 1 },
		func(x *coopJob) { x.Inherited = nil }, func(x *coopJob) { x.Child = "unknown" },
		func(x *coopJob) { x.Spec.Round = 1 }, func(x *coopJob) { x.Spec.Parties[0].Peer = "elsewhere/desk" },
	} {
		x := coopCopy(j)
		bad(x)
		if b.resumeCollaboration(x) {
			t.Fatal("unsafe replay", x)
		}
	}
	j.Reports[0].State = "failed"
	j.Reason = "本地执行详情"
	b.coop.Lock()
	defer b.coop.Unlock()
	_, err = b.coopControlLocked(j, coopWire{Action: "stop", Known: "hung"})
	mustPlan(t, err)
	if j.Reason != "本地执行详情" || j.Phase != "hung" {
		t.Fatal("lost local failure reason", j)
	}
}
