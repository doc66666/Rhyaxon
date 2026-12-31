//go:build mesh

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestServiceResumeFromComposer(t *testing.T) {
	a := planNode(t, "home", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		t.Error("unexpected extra call")
		return "", ctx.Err()
	}))
	v := &voyage{station: a, view: planProgress{ID: "S-continue", Phase: "running", Goal: "计算", planBinding: planBinding{Creator: a.host.Node, Coordinator: a.host.Node}}, done: make(chan struct{}), cancel: func() {}}
	a.plans.mu.Lock()
	a.plans.items = append(a.plans.items, v)
	a.plans.mu.Unlock()
	defer close(v.done)
	mustPlan(t, a.setPaused(v.view.ID, true))
	a.plans.mu.Lock()
	a.plans.items = append(a.plans.items, &voyage{station: a, view: planProgress{ID: "S-other", Phase: "completed", Goal: "另一个任务", planBinding: planBinding{Creator: a.host.Node, Coordinator: a.host.Node}}})
	a.plans.mu.Unlock()
	id, err := a.routePlan(t.Context(), planInput{Discover: true, Goal: "继续"}, "continue")
	if err != nil || id != v.view.ID || v.snapshot().Paused {
		t.Fatalf("returned %s without resuming, paused=%v err=%v", id, v.snapshot().Paused, err)
	}
}
func TestServiceNoStepQuota(t *testing.T) {
	for _, tool := range []string{"python", "go", "node"} {
		if strings.Contains(projectStagePrompt("navigator", tool), "八步") {
			t.Error(tool, "planner quota")
		}
	}
}

func TestServiceRecoverPublication(t *testing.T) {
	for _, persist := range []bool{false, true} {
		name := "lost-ack"
		if persist {
			name = "lost-terminal"
		}
		t.Run(name, func(t *testing.T) {
			a, b := deliveryPair(t)
			dir := t.TempDir()
			id := "S-0123456789abcdef01234567"
			me := a.host.Node
			files := rhyax.ProjectFiles{"lib/a.txt": "correct"}
			p := planProgress{ID: id, Goal: "完整交付", Revision: 1, Round: 1, Phase: "review", Project: true, State: map[string]string{"one": "completed"}, Required: map[string]uint64{"one": 1}, Applied: map[string]uint64{"one": 1}, Partial: map[string]string{"one": "done"}, Updated: time.Now().UnixMilli(), Steps: []c.PlanStep{{ID: "one", Node: me, Capability: "plan.project", Check: "one"}}}
			p.Home, p.Coordinator, p.Creator, p.Term, p.CoordinatorPin = b.host.Node, me, me, 1, a.fingerprint
			v := &voyage{view: p, station: a, root: a.engine.PlanRoot(), path: filepath.Join(dir, id+".json"), files: map[string]rhyax.ProjectFiles{"one": files}, recovery: continuation{Discover: true, Local: a.fingerprint, Pending: map[string]c.Request{}, Grants: map[string]string{me: localProjectGrant(a.fingerprint)}, Pins: map[string]string{me: a.fingerprint}, Fixes: map[string]string{}}}
			if !v.validRecord(me) {
				t.Fatal("invalid fixture")
			}
			var folder string
			if persist {
				_, err := a.finishPublication(t.Context(), v, files, "ready")
				mustPlan(t, err)
				folder = v.view.Folder
			} else {
				_, digest, err := (rhyax.StepFiles{"lib/a.txt": []byte("correct")}).Pack()
				mustPlan(t, err)
				v.recovery.Publication = &projectPublication{ID: "receipt", Digest: digest, Answer: "ready", Revision: 1, Term: 1, Serial: 1}
				mustPlan(t, v.saveLocalLocked())
				mustPlan(t, v.syncProjectLocked(true))
			}
			// The only copy the recovering publisher can see is the pre-ack file.
			mustPlan(t, a.restorePlans(dir))
			restored := a.plans.get(id)
			if restored == nil || !restored.snapshot().Resumable {
				t.Fatal("lost publication checkpoint")
			}
			mustPlan(t, a.resumePlan(id))
			select {
			case <-restored.done:
			case <-time.After(10 * time.Second):
				t.Fatal("stuck on recovery")
			}
			result := restored.snapshot()
			if result.Phase != "completed" || result.Folder == "" || !strings.HasPrefix(result.Answer, "ready") || persist && result.Folder != folder {
				t.Fatalf("%+v", result)
			}
			dirs, err := filepath.Glob(filepath.Join(v.root, "sinan-*"))
			mustPlan(t, err)
			if len(dirs) != 1 {
				t.Fatal("duplicate directories", dirs)
			}
			if body, err := os.ReadFile(filepath.Join(dirs[0], "lib", "a.txt")); err != nil || string(body) != "correct" {
				t.Fatal(err)
			}
			b.desk.mu.Lock()
			j := b.desk.state.Projects[id]
			b.desk.mu.Unlock()
			if j.Published != 1 || j.Record.View.Phase != "completed" || j.Record.Resume.Publication != nil {
				t.Fatalf("publication %#v", j.Published)
			}
			j.Record.View.Phase = "review"
			j.Record.Resume.Serial++
			if err := b.stageProject(me, id, deskJSON(j), true); !errors.Is(err, c.ErrConflict) {
				t.Fatal("second decision accepted", err)
			}
		})
	}
}

func TestServiceDeskBacklog(t *testing.T) {
	s := planNode(t, "author", modelFunc(func(context.Context, rhyax.Input) (string, error) { return "", errors.New("no model") }))
	st := &s.desk.state
	st.Ack = map[string]map[string]string{"peer": {}}
	st.Remote = map[string]planProgress{}
	var runs []rhyax.TimerRun
	var plans []planProgress
	for i := range 610 {
		id := fmt.Sprint(i)
		runs = append(runs, rhyax.TimerRun{ID: id})
		st.Ack["peer"]["run:gone-"+id] = "sent"
		if i < 147 {
			p := planProgress{ID: id, Phase: "completed"}
			p.Coordinator, p.CoordinatorPin = s.host.Node, "pin"
			plans = append(plans, p)
		}
	}
	notices, removed := map[string]bool{}, map[string]bool{}
	for i := range 15 {
		if i < 8 {
			plans[0].Updated++
		}
		m, cur, dirty := s.deltaLocked("peer", runs, plans)
		if !dirty {
			break
		}
		if len(m.Plans) > 16 || len(m.Notices) > 256 || len(m.Removed) > 256 {
			t.Fatal("oversize frame")
		}
		for _, p := range m.Plans {
			st.remember(p)
		}
		for _, n := range m.Notices {
			notices[n.ID] = true
		}
		for _, id := range m.Removed {
			removed[id] = true
		}
		if i > 0 {
			st.Ack["peer"] = cur
		} // lose first receipt
	}
	if _, _, dirty := s.deltaLocked("peer", runs, plans); dirty || len(notices) != 610 || len(removed) != 610 || len(st.Remote) != 147 || st.Remote["0"].Updated != 8 {
		t.Fatalf("notices=%d removed=%d plans=%d stamp=%d dirty=%t", len(notices), len(removed), len(st.Remote), st.Remote["0"].Updated, dirty)
	}
}

func TestServiceRetiredLeaderDoesNotPollOrResume(t *testing.T) {
	s := planNode(t, "prior", modelFunc(func(context.Context, rhyax.Input) (string, error) { t.Error("unexpected task"); return "", nil }))
	p := planProgress{ID: "S-old", Project: true, Resumable: true, Phase: "blocked", planBinding: planBinding{Creator: s.host.Node, Home: "mirror", Coordinator: s.host.Node, Term: 1}}
	v := &voyage{station: s, view: p, recovery: continuation{Local: s.fingerprint, Pending: map[string]c.Request{"branch": {OperationID: "inflight"}}}}
	s.plans.items = []*voyage{v}
	if !s.canProbeLocked(v, time.Now()) {
		t.Fatal("recovery should be available before handoff")
	}
	p.Term, p.Coordinator, p.Phase = 2, "mirror", "completed"
	s.desk.state.Remote = map[string]planProgress{p.ID: p}
	if s.canProbeLocked(v, time.Now()) {
		t.Fatal("old leader is still polling")
	}
	if err := s.resumeChecked(p.ID, nil, "", nil); !errors.Is(err, c.ErrConflict) {
		t.Fatalf("old leader attempted remote recovery: %v", err)
	}
	v.recovery.Pending = nil
	v.recovery.WaitNode, v.recovery.WaitPin = "worker", "worker-pin"
	if s.queuedRecovery(v) {
		t.Fatal("stale queue reactivated")
	}
}

// Hold the same lock used by the disk-backed desk while observing the real
// maintenance loop. No network/timer behavior is patched in production.
type heartbeatSample struct {
	link
	ticks chan time.Time
}

func (h *heartbeatSample) maintain(ctx context.Context) {
	select {
	case h.ticks <- time.Now():
	case <-ctx.Done():
	}
}
func TestServiceNetworkWhileDeskBusy(t *testing.T) {
	s := planNode(t, "sample", modelFunc(func(context.Context, rhyax.Input) (string, error) { return "", nil }))
	l := &heartbeatSample{link: s.link, ticks: make(chan time.Time, 16)}
	s.link = l
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	s.desk.mu.Lock()
	go func() { defer close(done); s.watch(ctx) }()
	defer func() {
		cancel()
		s.desk.mu.Unlock()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("watch did not exit")
		}
	}()
	timeout := time.After(3600 * time.Millisecond)
	start := time.Now()
	for i := 0; i < 3; i++ {
		select {
		case at := <-l.ticks:
			t.Logf("tick %d after %v", i, at.Sub(start))
		case <-timeout:
			t.Fatalf("desk write stalled networking after %d ticks", i)
		}
	}
}

func TestServiceDeskRevisionClockSkew(t *testing.T) {
	d := deskState{Remote: map[string]planProgress{}}
	p := planProgress{ID: "item", Phase: "running", Revision: 5, Updated: 2000}
	d.remember(p)
	old := p
	p.Phase, p.Revision, p.Updated = "completed", 6, 500
	d.remember(p)
	d.remember(old)
	p.Phase = "running"
	d.remember(p)
	if d.Remote[p.ID].Phase != "completed" {
		t.Fatal("stale update replaced newer completion")
	}
}
