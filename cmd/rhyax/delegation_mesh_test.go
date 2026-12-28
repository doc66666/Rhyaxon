//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func fixtureBook(t *testing.T, n *station, grant *request) {
	dir := t.TempDir()
	path := filepath.Join(dir, "guides.json")
	mustPlan(t, os.WriteFile(path, []byte(`{"collection":"保管规程","current":"W5","guides":{"W5":"rules.md"}}`), 0600))
	mustPlan(t, os.WriteFile(filepath.Join(dir, "rules.md"), []byte("# 保管规程\n\n## 1.1 保管规程\n\n保管规程 W5：专用存储。\n"), 0600))
	stop, err := n.mountGuides(t.Context(), path)
	mustPlan(t, err)
	t.Cleanup(stop)
	grant.Material = n.localResources().Material
}
func TestSwarmDiscoverRelatedDocument(t *testing.T) {
	a := planNode(t, "entry", offline{})
	var rounds atomic.Int32
	b := planNode(t, "reader", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		var w bridge.TextWork
		if json.Unmarshal([]byte(in.Goal), &w) != nil {
			return "", c.ErrInvalid
		}
		switch rounds.Add(1) {
		case 1:
			return `{"action":"find","text":"查规程","needs":["warehouse.intake.rules"]}`, nil
		case 2:
			if len(w.Swarm.Peers) != 1 || w.Swarm.Peers[0].Material != "保管规程.w5" || strings.Contains(in.Goal, "专用存储") {
				return "", c.ErrInvalid
			}
			return `{"action":"gather","text":"查规程","requests":[{"kind":"consult","node":"lab/rules","question":"保管规程 W5 存储要求","requires":{"material":"保管规程.w5"}}]}`, nil
		default:
			if !strings.Contains(in.Goal, "专用存储") {
				t.Errorf("missing document passage: %v", w.Inputs)
				return "", c.ErrInvalid
			}
			return `{"action":"complete","text":"专用存储"}`, nil
		}
	}))
	d := planNode(t, "rules", offline{})
	pairPlan(t, a, b)
	pairPlan(t, a, d)
	pairPlan(t, b, d)
	deskDo(t, b, request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{"值班"}}, nil)
	grant := request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{"资料检索"}}
	fixtureBook(t, d, &grant)
	deskDo(t, d, grant, nil)
	mustPlan(t, a.link.refresh(t.Context(), d.host.Node))
	p := awaitSwarm(t, swarmStart(t, a, planInput{Goal: "查保管规程", Swarm: true, Entry: b.host.Node, Discover: true, Peers: []string{b.host.Node}}))
	if p.Phase != "completed" || d.engine.Delegations().Completed != 1 || b.engine.Delegations().Reused != 2 {
		t.Fatal(p.Answer, p.Phase)
	}
}

func TestTextBlockNeedsWorkerReceipt(t *testing.T) {
	var workerCalls, reviews atomic.Int32
	a := planNode(t, "lead", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role == "navigator" {
			return `{"steps":[{"id":"lookup","node":"lab/store","check":"查数量"}]}`, nil
		}
		if reviews.Add(1) == 1 {
			if !strings.Contains(in.Goal, "workerBlock") {
				t.Error("missing business blocker")
			}
			return `{"answer":"private coordinator draft"}`, nil
		}
		if !strings.Contains(in.Goal, "confirmed pieces") {
			t.Error("no receipt")
		}
		return `{"answer":"confirmed"}`, nil
	}))
	b := planNode(t, "store", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if workerCalls.Add(1) == 1 {
			return "BLOCKED: 我只能核对数量", nil
		}
		if strings.Contains(in.Goal, "private coordinator") || !strings.Contains(in.Goal, "feedback") {
			t.Error("wrong repair scope")
		}
		return "confirmed pieces", nil
	}))
	grantPlan(t, a, b, "库存")
	p := runPlan(t, a, b.host.Node)
	if p.Phase != "completed" || p.Answer != "confirmed" || workerCalls.Load() != 2 || reviews.Load() != 2 {
		t.Fatal(p)
	}
}

func TestTaskDeskSteering(t *testing.T) {
	a := planNode(t, "entry", offline{})
	const amendment = "补充跨设备任务，复查第二份样本"
	started := make(chan struct{})
	var calls atomic.Int32
	b := planNode(t, "holder", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-ctx.Done()
			return "", ctx.Err()
		}
		if !strings.Contains(in.Guidance, amendment) {
			return "", c.ErrInvalid
		}
		return `{"action":"complete","text":"已复查"}`, nil
	}))
	pairPlan(t, a, b)
	deskDo(t, b, request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{"值班"}}, nil)
	v := swarmStart(t, a, planInput{Goal: "查样本", Swarm: true, Entry: b.host.Node, Peers: []string{b.host.Node}})
	defer v.cancel()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("did not start")
	}
	for v.snapshot().Targets["1"] == "" && ctx.Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	desk := a.taskDesk(amendment)
	list, err := desk(ctx, "list_network_tasks", json.RawMessage("{}"))
	mustPlan(t, err)
	var parsed struct {
		Tasks []struct{ Steps []struct{ Select string } }
	}
	mustPlan(t, json.Unmarshal([]byte(list), &parsed))
	token := parsed.Tasks[0].Steps[0].Select
	if token == "" || strings.Contains(list, v.snapshot().Targets["1"]) || strings.Contains(list, v.snapshot().ID) {
		t.Fatal(list)
	}
	raw, _ := json.Marshal(map[string]string{"select": token})
	if _, err = a.taskDesk(amendment)(ctx, "guide_network_step", raw); err == nil {
		t.Fatal("cross-turn edit")
	}
	_, err = desk(ctx, "guide_network_step", raw)
	mustPlan(t, err)
	if _, err = desk(ctx, "guide_network_step", raw); err == nil {
		t.Fatal("duplicate edit")
	}
	select {
	case <-v.done:
	case <-ctx.Done():
		t.Fatal("timeout")
	}
	if p := v.snapshot(); p.Phase != "completed" || p.Answer != "已复查" || len(p.Changes) != 1 {
		t.Fatal(p)
	}
}

func TestDelegationSkillGrant(t *testing.T) {
	a := planNode(t, "entry", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role == "navigator" {
			return `{"steps":[{"id":"a","node":"lab/worker","check":"check","requires":{"tags":["skill.count.v1"]}}]}`, nil
		}
		if !strings.Contains(in.Goal, "confirmed") {
			return "", c.ErrInvalid
		}
		return `{"answer":"ok"}`, nil
	}))
	b := planNode(t, "worker", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if in.Capabilities == nil || !strings.Contains(in.Goal, "do not project") {
			return "", c.ErrInvalid
		}
		value, err := in.Capabilities(ctx, "load_skill", json.RawMessage(`{"id":"count"}`))
		if err != nil || value != "do not project" {
			return "", c.ErrInvalid
		}
		if _, err = in.Capabilities(ctx, "list_peers", json.RawMessage("{}")); err == nil {
			return "", c.ErrInvalid
		}
		return "confirmed", nil
	}))
	b.skills = skillSet{"count": {body: "do not project", revision: "v1", delegated: true}}
	grantPlan(t, a, b, "skill.count.v1")
	v := swarmStart(t, a, planInput{Goal: "请核实", Peers: []string{b.host.Node}})
	select {
	case <-v.done:
	case <-time.After(20 * time.Second):
		v.cancel()
		t.Fatal("stalled")
	}
	if p := v.snapshot(); p.Phase != "completed" || p.Answer != "ok" {
		t.Fatal(p)
	}
}
