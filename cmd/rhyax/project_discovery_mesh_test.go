//go:build mesh

package main

import (
	"context"
	"errors"
	"fmt"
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

type projectDirectoryFixture struct {
	link
	peers []localPeer
}

func (d projectDirectoryFixture) localPeers() localNetwork { return localNetwork{Peers: d.peers} }

func TestProjectScopeIncludesAllCompatibleCandidates(t *testing.T) {
	d := projectDirectoryFixture{}
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("lab/node%02d", i)
		r := &c.Resources{Slots: 1, Tools: []string{"node"}}
		if i == 19 {
			r.Slots = 3
			r.Tools = append(r.Tools, "python")
		}
		d.peers = append(d.peers, localPeer{Subject: "lab", VisiblePeer: c.VisiblePeer{Node: id}, Shares: []bridge.Share{
			{ID: id, Kind: "plan", Peer: "lab/boss", Project: true, Profile: r, Expires: time.Now().Add(time.Minute)},
		}})
	}
	s := station{link: d, host: &bridge.Host{Owner: "lab", Node: "lab/boss"}}
	ids, grants, err := s.projectScope(nil, "python")
	if err != nil || len(ids) != 1 || ids[0] != "lab/node19" || len(grants) != 1 || grants[ids[0]] != ids[0] {
		t.Fatal(ids, grants, err)
	}
	ids, grants, err = s.projectScope(nil, "node")
	if err != nil || len(ids) != 20 || ids[0] != "lab/node19" || len(grants) != 20 {
		t.Fatal(ids, grants, err)
	}
	if _, _, err = s.projectScope([]string{"lab/node00"}, "python"); !errors.Is(err, c.ErrDenied) || !strings.Contains(projectDiagnostic(err), "Python") {
		t.Fatal("scope widened or missing diagnostic", err)
	}
	if _, _, err = s.projectScope(nil, "go"); !errors.Is(err, c.ErrDenied) || !strings.Contains(projectDiagnostic(err), "Go") {
		t.Fatal("no compatible peer", err)
	}
}

func TestProjectDiscoverySpecialistBeyondBatch(t *testing.T) {
	pins, grants := map[string]string{}, map[string]string{}
	d := projectDirectoryFixture{}
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("lab/node%d", i)
		pins[id], grants[id] = id, id
		r := &c.Resources{Slots: 3, Tools: []string{"node"}}
		if i == 11 {
			r.Slots = 1
			r.Tags = []string{"寻路"}
		}
		d.peers = append(d.peers, localPeer{VisiblePeer: c.VisiblePeer{Node: id}, Shares: []bridge.Share{{ID: id, Project: true, Profile: r, Expires: time.Now().Add(time.Minute)}}})
	}
	s := station{link: d}
	v := &voyage{recovery: continuation{Grants: grants}, view: planProgress{Goal: "做一个寻路模块"}}
	got := s.projectShortlist(v, pins, nil, true)
	if len(got) != maxHints || got["lab/node11"] == "" {
		t.Fatal(got)
	}
	v.recovery.Explicit = true
	if n := len(s.projectShortlist(v, pins, nil, true)); n != len(pins) {
		t.Fatal("lost explicit selections", n)
	}
}

func TestProjectDiscoveryLoadChange(t *testing.T) {
	var busy atomic.Bool
	leader := projectStation(t, "lead", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		switch in.Role {
		case "navigator":
			busy.Store(true)
			return `{"steps":[{"id":"a","node":"lab/first","check":"build"},{"id":"b","node":"lab/first","check":"test","depends":["a"]}]}`, nil
		case "reschedule":
			if !strings.Contains(in.Goal, "lab/second") {
				return "", errors.New("no spare")
			}
			return `{"node":"lab/second","reason":"spare"}`, nil
		default:
			return `{"answer":"ok"}`, nil
		}
	}), t.TempDir())
	for _, name := range []string{"first", "second"} {
		var count atomic.Int32
		h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if count.Add(1) > 1 {
				replyProjectTool(w, 0, "", nil)
				return
			}
			path, body := "a.js", "module.exports=42"
			if name == "first" {
				path, body = "b.test.js", "require('node:test')('b',()=>require('node:assert').equal(require('./a.js'),42))"
			} else {
				busy.Store(false)
			}
			replyProjectTool(w, 1, "write_file", map[string]string{"path": path, "text": body})
		}))
		t.Cleanup(h.Close)
		m, err := rhyax.NewChatModel(h.URL, "local-test", "fixture")
		mustPlan(t, err)
		n := planNode(t, name, m)
		n.host.Profile = func() c.Resources {
			r := n.localResources()
			if name == "first" && busy.Load() {
				r.Slots = 0
			}
			return r
		}
		grantProject(t, leader, n, "build")
		mustPlan(t, leader.link.refresh(t.Context(), n.host.Node))
	}
	id, err := leader.startPlan(planInput{Project: true, Discover: true, Goal: "build"})
	mustPlan(t, err)
	v := leader.plans.get(id)
	defer v.cancel()
	select {
	case <-v.done:
	case <-time.After(40 * time.Second):
		t.Fatal("stalled", v.snapshot())
	}
	p := v.snapshot()
	if p.Phase != "completed" || len(p.Takeovers) != 1 || !p.Takeovers[0].Rebalanced || p.Steps[0].Node != "lab/second" || p.Steps[1].Node != "lab/first" {
		t.Fatal(p.Phase, p.Events, p.Takeovers)
	}
}

func TestProjectBriefConditionalAndRevoke(t *testing.T) {
	a, b := planNode(t, "sinan", offline{}), planNode(t, "worker", offline{})
	pairPlan(t, a, b)
	m := &traffic{start: time.Now()}
	m.attach(b)
	cache := &bridge.ProjectCache{}
	for i, tc := range []struct {
		goal        string
		conditional bool
		bytes       int
	}{
		{floodGoal, true, len(floodGoal)}, {floodGoal, true, 0}, {"changed", true, 7}, {"changed", false, 7},
	} {
		reader := bridge.ProjectReader{Task: "project", Attempt: string(rune('a' + i)), Peer: b.host.Node}
		token, err := a.host.ExposeProject(reader, nil, tc.goal)
		mustPlan(t, err)
		idx := &bridge.ProjectIndex{Task: reader.Task, Attempt: reader.Attempt, Backup: token, ConditionalGoal: tc.conditional}
		read := func() (string, error) { return b.projectGoal(t.Context(), a.host.Node, idx, cache) }
		body, err := read()
		mustPlan(t, err)
		if body != tc.goal || m.events[len(m.events)-1].Bytes != tc.bytes {
			t.Fatal("wrong brief or size", m.events)
		}
		idx.Attempt = "stale"
		if _, err = read(); !errors.Is(err, c.ErrDenied) {
			t.Fatal("wrong attempt", err)
		}
		idx.Attempt = reader.Attempt
		a.host.Revoke(token)
		if _, err = read(); !errors.Is(err, c.ErrDenied) {
			t.Fatal("revoked cache", err)
		}
	}
	t.Log("conditional reads", m.events)
}
func TestProjectDiscoveryExpiredSnapshot(t *testing.T) {
	a, b, d := planNode(t, "lead", offline{}), planNode(t, "builder", offline{}), planNode(t, "other", offline{})
	pool := a.link.(*meshLink).pool
	expire := func(id string) {
		pool.mu.Lock()
		defer pool.mu.Unlock()
		r := pool.history[id]
		r.synced = time.Now().Add(-2 * directoryTTL)
		r.seen = r.synced
	}
	for _, node := range []*station{b, d} {
		grantProject(t, a, node, "builder")
		mustPlan(t, a.link.refresh(t.Context(), node.host.Node))
		expire(node.host.Node)
	}
	checks := func() int { return a.link.localPeers().Stats.DirectChecks }
	before := checks()
	if _, _, err := a.projectScope(nil, "node"); !errors.Is(err, c.ErrDenied) || checks() != before {
		t.Fatal("automatic selection probed expired peers or used a stale grant", err)
	}
	selected := []string{b.host.Node}
	_, grants, err := a.projectScope(selected, "node")
	mustPlan(t, err)
	if grants[b.host.Node] == "" || checks() <= before {
		t.Fatal("explicit selection did not renew")
	}
	after := checks()
	ids, _, err := a.projectScope(nil, "node")
	mustPlan(t, err)
	if len(ids) != 1 || ids[0] != b.host.Node {
		t.Fatal("renewed a peer outside of selection")
	}
	_, _, err = a.projectScope(selected, "node")
	mustPlan(t, err)
	if checks() != after {
		t.Fatal("re-probed fresh peer")
	}
	b.host.Revoke(grants[b.host.Node])
	expire(b.host.Node)
	if _, _, err = a.projectScope(selected, "node"); !errors.Is(err, c.ErrDenied) {
		t.Fatal("expired snapshot hid revocation", err)
	}
}

func TestProjectDiscoveryGrantBoundary(t *testing.T) {
	a := planNode(t, "boss", offline{})
	b, d := planNode(t, "builder", offline{}), planNode(t, "editor", offline{})
	pairPlan(t, a, b)
	pairPlan(t, a, d)
	for _, p := range []*station{b, d} {
		_, err := p.host.AllowProject(t.Context(), a.host.Node, []string{p.host.Node[4:]})
		mustPlan(t, err)
		mustPlan(t, a.link.refresh(t.Context(), p.host.Node))
	}
	ids, grants, err := a.projectScope([]string{b.host.Node}, "node")
	mustPlan(t, err)
	if len(ids) != 1 || grants[d.host.Node] != "" {
		t.Fatal(ids)
	}
	pins := map[string]string{b.host.Node: a.link.Pin(b.host.Node), d.host.Node: a.link.Pin(d.host.Node)}
	v := &voyage{recovery: continuation{Grants: grants}, view: planProgress{ID: "task"}}
	if len(a.projectShortlist(v, pins, nil, true)) != 1 {
		t.Fatal("outside scope")
	}
	needs := []c.PlanStep{{Requires: &c.Needs{Tags: []string{"editor"}}}}
	if len(a.projectShortlist(v, pins, needs, false)) != 0 {
		t.Fatal("ineligible option")
	}
	b.host.Revoke(grants[b.host.Node])
	_, err = b.host.AllowProject(t.Context(), a.host.Node, []string{"builder"})
	mustPlan(t, err)
	mustPlan(t, a.link.refresh(t.Context(), b.host.Node))
	if len(a.projectShortlist(v, pins, nil, true)) != 0 {
		t.Fatal("reissued grant replaced the original")
	}
}
