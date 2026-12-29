//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestAutoPlanMissingEvidence(t *testing.T) {
	var drafted atomic.Int32
	a := planNode(t, "boss", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		switch in.Role {
		case "discovery":
			if strings.Contains(in.Goal, "lab/") {
				return "", errors.New("roster leaked")
			}
			return `{"needs":["document.archive","sensor.temperature"]}`, nil
		case "navigator":
			var job struct {
				Unmatched []string
				Devices   []c.Resources
			}
			if json.Unmarshal([]byte(in.Goal), &job) != nil || !slices.Equal(job.Unmatched, []string{"温度测量"}) || len(job.Devices) != 1 || job.Devices[0].Node != "lab/files" {
				return "", errors.New("unexpected selection")
			}
			drafted.Add(1)
			return `{"blocked":"缺少获准的温度读数"}`, nil
		}
		return "", errors.New("unexpected execution")
	}))
	b := planNode(t, "files", offline{})
	g := grantPlan(t, a, b, "文件归档", "温度补测")
	mustPlan(t, a.link.refresh(t.Context(), b.host.Node))
	for _, input := range []planInput{{Goal: "x", Discover: true, Peers: []string{b.host.Node}}, {Goal: "x", Discover: true, Swarm: true, Entry: b.host.Node}, {Goal: "x"}} {
		if _, err := a.startPlan(input); !errors.Is(err, c.ErrInvalid) {
			t.Fatal("mixed mode accepted")
		}
	}
	id, err := a.startPlan(planInput{Goal: "读取最新模拟温度并归档", Discover: true})
	mustPlan(t, err)
	v := a.plans.get(id)
	defer v.cancel()
	select {
	case <-v.done:
	case <-time.After(15 * time.Second):
		t.Fatal("no decision")
	}
	p := v.snapshot()
	if p.Phase != "blocked" || !strings.Contains(p.Answer, "缺少获准") || drafted.Load() != 1 || len(p.Steps) != 0 {
		t.Fatal(p)
	}
	if got := b.host.List(a.host.Node); len(got) != 1 || got[0].ID != g.ID || got[0].BoundTask != "" {
		t.Fatal("unnecessary dispatch")
	}
}

func TestAutoPlanNoArbitraryRelay(t *testing.T) {
	a := planNode(t, "first", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		return `{"needs":["sensor.temperature","private-project-91"]}`, nil
	}))
	pairPlan(t, a, planNode(t, "neighbor", offline{}))
	before := a.link.localPeers().Stats
	if _, err := a.planNeeds(t.Context(), "need a reading"); err == nil || a.link.localPeers().Stats != before {
		t.Fatal("unapproved search escaped")
	}
}
func TestAutoPlanIntroductionNeedsAuthority(t *testing.T) {
	ctx := t.Context()
	a := planNode(t, "a", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role != "discovery" {
			return "", errors.New("unexpected inference")
		}
		return `{"needs":["quality.incoming"]}`, nil
	}))
	b, cold := planNode(t, "b", offline{}), planNode(t, "cold", offline{})
	pairPlan(t, a, b)
	pairPlan(t, b, cold)
	_, err := cold.action(ctx, request{Op: "allowIntro", Peer: b.host.Node, Tags: []string{"值班质检"}})
	mustPlan(t, err)
	mustPlan(t, b.link.refresh(ctx, cold.host.Node))
	mustPlan(t, a.link.refresh(ctx, b.host.Node))
	check := func(awaiting bool) {
		t.Helper()
		id, err := a.startPlan(planInput{Discover: true, Goal: "请人验货"})
		mustPlan(t, err)
		v := a.plans.get(id)
		select {
		case <-v.done:
		case <-time.After(12 * time.Second):
			t.Fatal("no answer")
		}
		p := v.snapshot()
		if p.Phase != "blocked" || p.AwaitingAccess != awaiting || p.Resumable != awaiting || len(v.recovery.Pins) != 0 {
			t.Fatal(p)
		}
		if awaiting {
			if !v.recovery.Search.valid(a.host.Node) || !strings.Contains(p.Answer, errAwaitAccess.Error()) {
				t.Fatal(p)
			}
		} else if v.recovery.Search != nil || !strings.Contains(p.Answer, "没有空闲设备") {
			t.Fatal(p)
		}
	}
	check(true)
	if a.link.Pin(cold.host.Node) != "" || cold.link.localPeers().Stats.Introductions == 0 {
		t.Fatal("introduction scope")
	}
	pairPlan(t, a, cold)
	check(true)
	foreign := enrolledStation(t, "other/peer", offline{})
	grantPlan(t, a, foreign, "来料检验")
	mustPlan(t, a.link.refresh(ctx, foreign.host.Node))
	grant, err := cold.action(ctx, request{Op: "allowPlan", Peer: a.host.Node, Tags: []string{"进货检验"}})
	mustPlan(t, err)
	mustPlan(t, a.link.refresh(ctx, cold.host.Node))
	cold.host.Revoke(grant.(bridge.Share).ID)
	check(false)
}

func TestDraftStandardTag(t *testing.T) {
	b := planNode(t, "local", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		return `{"role":"归集","description":"整理","tags":["业务留存"],"capabilityIds":["document.archive"]}`, nil
	}))
	q, _ := json.Marshal(profileHints{Scan: b.reviewCard().Scan})
	d, err := b.suggestProfile(t.Context(), q)
	mustPlan(t, err)
	if !slices.Equal(d.Tags, []string{"业务留存", "document.archive"}) || b.card.version() != 0 {
		t.Fatal(d)
	}
}
