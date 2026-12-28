//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"fmt"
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

func TestSwarmDiscoverSensor(t *testing.T) {
	var turn atomic.Int32
	runSensorSwarm(t, modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		var w bridge.TextWork
		if json.Unmarshal([]byte(in.Goal), &w) != nil || w.Swarm == nil || !w.Swarm.Discover {
			return "", c.ErrInvalid
		}
		switch turn.Add(1) {
		case 1:
			if len(w.Swarm.Peers) > 0 {
				return "", c.ErrInvalid
			}
			return `{"action":"find","needs":["sensor.temperature"],"text":"找测温"}`, nil
		case 2:
			if len(w.Swarm.Peers) != 1 || w.Swarm.Peers[0].Node != "lab/source" {
				return "", c.ErrInvalid
			}
			return `{"action":"gather","text":"取值","requests":[{"kind":"consult","node":"lab/source","question":"S5","requires":{"sample":"lab07.S5"}}]}`, nil
		default:
			if !strings.Contains(in.Goal, "31.4") {
				return "", c.ErrInvalid
			}
			return `{"action":"complete","text":"模拟测温 31.4 °C，距 32.0 °C 还差 0.6 °C。"}`, nil
		}
	}))
}

func runSensorSwarm(t *testing.T, model rhyax.Model) {
	a := planNode(t, "issuer", offline{})
	b := planNode(t, "worker", model)
	r := planNode(t, "relay", offline{})
	d := planNode(t, "source", offline{})
	for _, edge := range [][2]*station{{a, r}, {a, d}, {a, b}, {b, d}, {d, r}} {
		pairPlan(t, edge[0], edge[1])
	}
	mustPlan(t, a.link.refresh(t.Context(), r.host.Node))
	sensor, err := d.registerPoint(t.Context(), "S5")
	mustPlan(t, err)
	go d.peripherals.watch(t.Context())
	_, err = d.action(t.Context(), request{Op: "allowIntro", Peer: r.host.Node, Tags: []string{"温度测量"}})
	mustPlan(t, err)
	mustPlan(t, r.link.refresh(t.Context(), d.host.Node))
	_, err = d.action(t.Context(), request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{"测温"}, Devices: []string{sensor.Ref}})
	mustPlan(t, err)
	_, err = b.action(t.Context(), request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{"记录员"}})
	mustPlan(t, err)
	trace := &swarmTrace{start: time.Now()}
	for _, n := range []*station{a, b, r, d} {
		n.link = &swarmLink{n.link, trace}
	}
	p := awaitSwarm(t, swarmStart(t, a, planInput{Goal: "帮我查一下 S5 最新的模拟测温，距 32.0 °C 还有多少度？请把读数和差值都告诉我。", Swarm: true, Entry: b.host.Node, Peers: []string{b.host.Node}, Discover: true}))
	fmt.Printf("sensor elapsed=%v steps=%d queries=%d introductions=%d direct=%d bytes=%d\n", time.Since(trace.start), len(p.Steps), a.link.localPeers().Stats.FindQueries, d.link.localPeers().Stats.Introductions, trace.reads, trace.bytes)
	if p.Phase != "completed" || !strings.Contains(p.Answer, "31.4") || !strings.Contains(p.Answer, "0.6") || !strings.Contains(p.Answer, "模拟") || trace.reads != 1 || trace.invalid || d.link.localPeers().Stats.Introductions == 0 {
		t.Fatal("incorrect measurement or path", p.Answer)
	}
}

func TestSwarmBestEffortRevoked(t *testing.T) {
	a := planNode(t, "root", offline{})
	d := planNode(t, "gone", offline{})
	var grant bridge.Share
	var turn atomic.Int32
	b := planNode(t, "lead", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if turn.Add(1) == 1 {
			d.host.Revoke(grant.ID)
			return `{"action":"gather","text":"并行查询","requests":[{"kind":"consult","node":"lab/gone","question":"参考读数"},{"kind":"consult","node":"lab/ready","question":"主读数"}]}`, nil
		}
		if !strings.Contains(in.Goal, "未接单") || !strings.Contains(in.Goal, "43") {
			return "", c.ErrInvalid
		}
		return `{"action":"complete","text":"主读数 43，参考读数缺失。"}`, nil
	}))
	e := planNode(t, "ready", modelFunc(func(context.Context, rhyax.Input) (string, error) { return "43", nil }))
	pairPlan(t, e, b)
	for _, n := range []*station{b, d, e} {
		pairPlan(t, a, n)
		g, err := n.action(t.Context(), request{Op: "allowSwarm", Peer: a.host.Node})
		mustPlan(t, err)
		if n == d {
			grant = g.(bridge.Share)
		}
	}
	p := awaitSwarm(t, swarmStart(t, a, planInput{Goal: "对照两读数", Swarm: true, Entry: b.host.Node, Peers: []string{b.host.Node, d.host.Node, e.host.Node}}))
	if p.Phase != "completed" || !strings.Contains(p.Answer, "参考读数缺失") || len(p.Steps) != 3 {
		t.Fatal(p.Phase, p.Answer, p.Events)
	}
}

func TestSwarmSharedDocument(t *testing.T)     { sharedDocument(t, false) }
func TestSwarmSharedReadRecovery(t *testing.T) { sharedDocument(t, true) }
func sharedDocument(t *testing.T, recoverRead bool) {
	a := planNode(t, "issuer", offline{})
	b := planNode(t, "lead", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if strings.Count(in.Goal, "取到42") == 2 {
			return `{"action":"complete","text":"两端一致"}`, nil
		}
		return `{"action":"gather","text":"校对","requests":[{"kind":"delegate","node":"lab/one","question":"核对甲"},{"kind":"delegate","node":"lab/two","question":"核对乙"}]}`, nil
	}))
	worker := modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if strings.Contains(in.Goal, "库存 42") {
			return `{"action":"complete","text":"取到42"}`, nil
		}
		return `{"action":"gather","text":"核对条款","requests":[{"kind":"consult","node":"lab/primary","question":"备件清单","requires":{"material":"备件清单.v1"}}]}`, nil
	})
	x, y, d := planNode(t, "one", worker), planNode(t, "two", worker), planNode(t, "primary", offline{})
	dir := t.TempDir()
	mustPlan(t, os.WriteFile(filepath.Join(dir, "book.md"), []byte("# 备件清单\n\n## 1.1 备件清单\n\n备件清单：库存 42 节电池。\n"), 0600))
	path := filepath.Join(dir, "guides.json")
	mustPlan(t, os.WriteFile(path, []byte(`{"collection":"备件清单","current":"V1","guides":{"V1":"book.md"}}`), 0600))
	stop, err := d.mountGuides(t.Context(), path)
	mustPlan(t, err)
	t.Cleanup(stop)
	for _, pair := range [][2]*station{{b, x}, {b, y}, {x, d}, {y, d}} {
		pairPlan(t, pair[0], pair[1])
	}
	var names []string
	for _, n := range []*station{b, d, x, y} {
		pairPlan(t, a, n)
		grant := request{Op: "allowSwarm", Peer: a.host.Node}
		if n == d {
			grant.Material = n.localResources().Material
		}
		_, err := n.action(t.Context(), grant)
		mustPlan(t, err)
		names = append(names, n.host.Node)
	}
	if recoverRead {
		a.link = &missingResult{link: a.link}
	}
	v := swarmStart(t, a, planInput{Goal: "校对", Swarm: true, Entry: b.host.Node, Peers: names})
	p := awaitSwarm(t, v)
	if recoverRead {
		if !p.Resumable || len(v.recovery.Pending) != 1 || len(v.recovery.Swarm.Reads) != 1 {
			t.Fatal("lost original ticket", p.Phase, p.Events)
		}
		mustPlan(t, a.link.Close())
		a = planNodeAt(t, "issuer", offline{}, filepath.Dir(a.plans.dir))
		mustPlan(t, a.resumePlan(p.ID))
		p = awaitSwarm(t, a.plans.get(p.ID))
	}
	reads := 0
	for _, st := range p.Steps {
		if st.Node == d.host.Node {
			reads++
		}
	}
	if p.Phase != "completed" || reads != 1 || p.Answer != "两端一致" {
		t.Fatal(p.Phase, p.Answer, p.Events)
	}
}
