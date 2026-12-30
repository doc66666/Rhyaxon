//go:build mesh

package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestWakePlanOnlyOnEligibleCandidate(t *testing.T) {
	m := modelFunc(func(context.Context, rhyax.Input) (string, error) {
		t.Error("capacity check called model")
		return "", nil
	})
	a, b := planNode(t, "origin", m), planNode(t, "check", m)
	v := &voyage{view: planProgress{ID: "S-check", Phase: "blocked", AwaitingAccess: true, Resumable: true},
		recovery: continuation{Local: a.fingerprint, Search: &pendingSearch{Needs: []string{"quality.incoming"}, Targets: map[string][]string{b.host.Node: {"quality.incoming"}}}}}
	ctx := t.Context()
	if !a.queuedRecovery(v) || a.readyForResume(ctx, v) {
		t.Fatal("unpaired target")
	}
	grantPlan(t, a, b, "来料检验")
	mustPlan(t, a.link.refresh(ctx, b.host.Node))
	if !a.readyForResume(ctx, v) {
		t.Fatal("did not wake after candidate became eligible")
	}
	v.view.Paused = true
	if a.queuedRecovery(v) {
		t.Fatal("resumed manual pause")
	}
	v.view.Paused = false
	v.userStopped = true
	if a.queuedRecovery(v) {
		t.Fatal("resumed stop")
	}
}
func TestProjectOnlyMaterializedCreatorTurn(t *testing.T) {
	a := planNode(t, "client", offline{})
	p := planProgress{ID: "S-recover", Goal: "original requirement", Phase: "completed", Answer: "complete answer", Updated: time.Now().UnixMilli(), planBinding: planBinding{Creator: "lab/other"}}
	if a.projectChatTurn(p, true) {
		t.Fatal("not creator")
	}
	p.Creator = a.host.Node
	p.Detail = "outstanding"
	if a.projectChatTurn(p, true) {
		t.Fatal("clipped answer")
	}
	p.Detail = ""
	p.Parent = "parent"
	if a.projectChatTurn(p, true) {
		t.Fatal("nested plan")
	}
	p.Parent = ""
	if !a.projectChatTurn(p, true) || !a.projectChatTurn(p, true) {
		t.Fatal("cannot restore")
	}
	if ctx := a.engine.PlanContext("recent"); !strings.Contains(ctx, "original requirement") || strings.Count(ctx, "complete answer") != 1 {
		t.Fatal(ctx)
	}
}
