//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Stop both the paired endpoint and its work. Closing a socket alone would
// allow a new dial, and dropping only Query would leave the peer reachable.
func stopProjectNode(t *testing.T, node *station, owner string) {
	t.Helper()
	mustPlan(t, node.link.Close())
	for _, g := range node.host.List(owner) {
		if g.Kind == "plan" {
			node.host.Revoke(g.ID)
		}
	}
	node.engine.Close()
}

func TestProjectTakeoverAfterParallelLoss(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	started := make(chan string, 4)
	release := make(chan struct{})
	promoted := make(chan struct{})
	var planner, session string
	var stages []string
	leader := projectStation(t, "boss", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if planner == "" {
			planner, session = in.Output, in.TaskID
		}
		if planner == "" || planner != in.Output || session != in.TaskID {
			return "", errors.New("changed coordinator")
		}
		stages = append(stages, in.Role)
		if in.Role == "navigator" {
			return `{"steps":[{"id":"core","node":"lab/origin","check":"core"},{"id":"other","node":"lab/side","check":"other"},{"id":"check","node":"lab/join","check":"merge","depends":["core","other"]}]}`, nil
		}
		if in.Role == "reschedule" {
			if !strings.Contains(in.Goal, `"currentDevices"`) || !strings.Contains(in.Goal, "独立配对探测确认离线") || !strings.Contains(in.Goal, "amended 40") {
				return "", errors.New("missing state")
			}
			return `{"node":"lab/warm","reason":"selected by planner"}`, nil
		}
		if !strings.Contains(in.Goal, `"runtimeTakeovers":[{"step":"core","from":"lab/origin","to":"lab/warm"`) || !strings.Contains(in.Goal, `"deliveredRevision":2`) {
			return "", errors.New("review did not see verified takeover")
		}
		return `{"answer":"done"}`, nil
	}), t.TempDir())
	var ids []string
	var origin *station
	var enabled atomic.Bool
	var sideCalls, backupCalls atomic.Int32
	for _, spec := range []struct{ name, tag string }{{"origin", "math"}, {"cold", "math"}, {"warm", "math"}, {"wrong", "misc"}, {"side", "independent"}, {"join", "join"}} {
		name := spec.name
		var calls atomic.Int32
		h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			n := calls.Add(1)
			if name == "side" {
				sideCalls.Add(1)
			}
			if name == "warm" {
				backupCalls.Add(1)
			}
			if name == "origin" {
				if n == 1 {
					started <- name
				}
				select {
				case <-r.Context().Done():
				case <-ctx.Done():
				}
				return
			}
			if n > 1 {
				replyProjectTool(w, 0, "", nil)
				return
			}
			path, source := name+".cjs", "module.exports=2"
			switch name {
			case "side":
				started <- name
				select {
				case <-ctx.Done():
					return
				case <-release:
				}
			case "warm":
				if !strings.Contains(string(raw), "amended 40") {
					t.Error("new ticket lost the guide")
				}
				close(promoted)
				path, source = "core.cjs", "module.exports=40"
			case "join":
				path, source = "all.test.cjs", "require('node:test')('integrated',()=>require('node:assert').equal(require('./core.cjs')+require('./side.cjs'),42))"
			default:
				t.Error("unauthorized substitution", name)
			}
			replyProjectTool(w, 1, "write_file", map[string]string{"path": path, "text": source})
		}))
		t.Cleanup(h.Close)
		m, err := rhyax.NewChatModel(h.URL, "local-test", "fixture")
		mustPlan(t, err)
		worker := planNode(t, name, m)
		if name == "origin" {
			origin = worker
		}
		if name == "warm" || name == "cold" {
			worker.host.Profile = func() c.Resources {
				p := worker.localResources()
				if !enabled.Load() {
					p.Slots = 0
				} else if name == "warm" {
					p.Slots = min(p.Slots, 1)
				}
				return p
			}
		}
		grantProject(t, leader, worker, spec.tag)
		ids = append(ids, worker.host.Node)
	}
	id, err := leader.startPlan(planInput{Project: true, Goal: "parallel", Peers: ids})
	mustPlan(t, err)
	v := leader.plans.get(id)
	defer v.cancel()
	for range 2 {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-v.done:
			t.Fatal(v.snapshot())
		}
	}
	for v.snapshot().Targets["core"] == "" {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(15 * time.Millisecond):
		}
	}
	v.mu.Lock()
	old := v.recovery.Pending["core"]
	v.mu.Unlock()
	mustPlan(t, leader.guidePlan(ctx, id, "core", "lab/origin", old.AttemptID, "amended 40"))
	stopProjectNode(t, origin, leader.host.Node)
	enabled.Store(true)
	close(release)
	select {
	case <-promoted:
	case <-ctx.Done():
		t.Fatal(v.snapshot())
	case <-v.done:
		t.Fatal(v.snapshot())
	}
	v.mu.Lock()
	current := v.recovery.Pending["core"]
	stale := v.ownsAttemptLocked(old)
	v.mu.Unlock()
	if stale || current.To != "lab/warm" || current.AttemptID == old.AttemptID || current.OperationID == old.OperationID {
		t.Fatal("old operation was reused", current.To)
	}
	if err = leader.guidePlan(ctx, id, "core", "lab/origin", old.AttemptID, "late"); !errors.Is(err, c.ErrConflict) {
		t.Fatal("accepted old guide", err)
	}
	select {
	case <-v.done:
	case <-ctx.Done():
		t.Fatal(v.snapshot())
	}
	p := v.snapshot()
	if p.Phase != "completed" || len(p.Takeovers) != 1 || p.Takeovers[0].To != "lab/warm" || p.Applied["other"] != 1 || p.Applied["core"] != 2 || p.Applied["check"] != 2 || sideCalls.Load() != 2 || backupCalls.Load() != 2 {
		t.Fatal(p, sideCalls.Load(), backupCalls.Load())
	}
	if strings.Join(stages, ",") != "navigator,reschedule,reconcile" || p.Takeovers[0].Reason != "selected by planner" || p.Takeovers[0].Slots != 1 {
		t.Fatal(stages, p.Takeovers)
	}
	seq := strings.Join(p.Events, "|")
	if i := strings.Index(seq, "other lab/side 已交付"); i < 0 || i > strings.Index(seq, "接管") {
		t.Fatal("sibling waited on failure", seq)
	}
	t.Log(seq)
}

func TestProjectOwnerCannotChangeByRanking(t *testing.T) {
	st := c.PlanStep{ID: "work", Node: "lab/origin", Capability: bridge.ProjectCapability, Requires: &c.Needs{Tools: []string{"node"}}}
	p := candidate{Resources: c.Resources{Node: "lab/fast", Subject: "owner", Fingerprint: "private", Slots: 8, Tools: []string{"node"}, Online: true, Expires: time.Now().Add(time.Minute)}, grant: "private", project: true}
	if len(assignReady([]c.PlanStep{st}, []int{0}, []candidate{p}, nil, nil, nil, nil)) != 0 {
		t.Fatal("scheduler replaced planner")
	}
	for _, reply := range []string{`{"wait":true,"reason":"wait"}`, `{"node":"lab/unknown"}`, `{"node":"lab/origin"}`, `{"node":"lab/fast"}`} {
		leader, err := rhyax.New("", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
			if strings.Contains(in.Goal, "private") {
				t.Error("grant or fingerprint leaked")
			}
			return reply, nil
		}))
		mustPlan(t, err)
		v := &voyage{leader: leader.NewPlanLane(), view: planProgress{Project: true, Steps: []c.PlanStep{st}}}
		devices, _ := replacementOptions(st, []candidate{p}, map[string]bool{p.Node: true}, nil, nil)
		d := v.reassign(t.Context(), 0, st, devices, "offline")
		if !d.Wait && d.err == nil {
			t.Error("accepted unavailable peer", d)
		}
		v.leader.Close()
		leader.Close()
	}
}

func TestParallelInterfaceScope(t *testing.T) {
	steps := []c.PlanStep{{ID: "contract"}, {ID: "seats", Check: "seat selection", Depends: []string{"contract"}}, {ID: "pricing", Check: "ticket discounts", Depends: []string{"contract"}}, {ID: "merge", Check: "join", Depends: []string{"contract", "seats", "pricing"}}}
	out := parallelConsumers(steps, "contract")
	if len(out) != 2 || out["pricing"] != "ticket discounts" || out["seats"] != "seat selection" || parallelConsumers(steps, "pricing") != nil {
		t.Fatal(out)
	}
}

func TestTakeoverCheckpointAndReview(t *testing.T) {
	dir := t.TempDir()
	v := &voyage{path: dir + "/S-test.json", files: map[string]rhyax.ProjectFiles{}, view: planProgress{
		ID: "S-test", Project: true, Phase: "running", Revision: 2, Round: 1,
		Steps: []c.PlanStep{{ID: "part", Node: "lab/new", Capability: bridge.ProjectCapability, Check: "write"}},
		State: map[string]string{"part": "running"}, Applied: map[string]uint64{}, Required: map[string]uint64{"part": 2}, Partial: map[string]string{},
		Takeovers: []takeover{{Step: "part", From: "lab/lost", To: "lab/new", Revision: 2, Slots: 1}},
	}, recovery: continuation{Local: "pinned", Until: time.Now().Add(time.Minute), Fixes: map[string]string{}, Pins: map[string]string{"lab/lost": "a", "lab/new": "b"}, Grants: map[string]string{"lab/lost": "g0", "lab/new": "g1"},
		Pending: map[string]c.Request{"part": {TaskID: "S-test", StepID: "part", From: "lab/leader", To: "lab/new", GrantRef: "g1", AttemptID: "new", OperationID: "plan/new", PlanVersion: 2, Capability: bridge.ProjectCapability}}}}
	mustPlan(t, v.saveLocked())
	s := &station{host: &bridge.Host{Node: "lab/leader"}, fingerprint: "pinned"}
	mustPlan(t, s.restorePlans(dir))
	saved := s.plans.get("S-test")
	if saved == nil {
		t.Fatal("missing checkpoint")
	}
	if pins := saved.candidatePins(nil); len(pins) != 1 || pins["lab/new"] != "b" {
		t.Fatal("retired peer returned", pins)
	}
	ticket := v.recovery.Pending["part"]
	if !saved.ownsAttemptLocked(ticket) {
		t.Fatal("replacement ticket lost")
	}
	ticket.AttemptID = "old"
	if saved.ownsAttemptLocked(ticket) {
		t.Fatal("old attempt accepted")
	}
	info := map[string]any{}
	saved.reviewAssignments(info)
	b, err := json.Marshal(info)
	mustPlan(t, err)
	if strings.Contains(string(b), "deliveredRevision") || !strings.Contains(string(b), "lab/new") {
		t.Fatal("unconfirmed work reported delivered", string(b))
	}
}

func TestProjectReachablePeerRetainsTicket(t *testing.T) {
	a, b := planNode(t, "boss", offline{}), planNode(t, "peer", offline{})
	pairPlan(t, a, b)
	v := &voyage{view: planProgress{Project: true}, recovery: continuation{Pins: map[string]string{b.host.Node: a.link.Pin(b.host.Node)}}}
	req := c.Request{To: b.host.Node, Capability: bridge.ProjectCapability}
	if a.offlineProjectPeer(t.Context(), v, req) {
		t.Fatal("healthy peer eligible for replacement")
	}
	mustPlan(t, b.link.Close())
	req.Capability = bridge.PlanCapability
	if a.offlineProjectPeer(t.Context(), v, req) {
		t.Fatal("non-project operation eligible for replacement")
	}
}
