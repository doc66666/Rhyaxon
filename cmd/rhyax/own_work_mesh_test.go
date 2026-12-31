//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestOwnAutomaticAdmission(t *testing.T) {
	ctx := t.Context()
	owner := freshID("u-")
	worker := owner + "/" + freshID("d-")
	var count atomic.Int32
	a := enrolledStation(t, owner+"/"+freshID("d-"), modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role == "navigator" {
			return `{"steps":[{"id":"first","node":"` + worker + `","check":"return ok"}]}`, nil
		}
		return `{"answer":"ok"}`, nil
	}))
	b := enrolledStation(t, worker, modelFunc(func(_ context.Context, in rhyax.Input) (string, error) { count.Add(1); return "ok", nil }))
	z := enrolledStation(t, freshID("u-")+"/"+freshID("d-"), offline{})
	pair := func(peer *station, op string) {
		inv, err := b.action(ctx, request{Op: op})
		mustPlan(t, err)
		raw, _ := json.Marshal(inv)
		acc, err := peer.action(ctx, request{Op: "accept", Payload: raw})
		mustPlan(t, err)
		ack, _ := json.Marshal(acc)
		_, err = b.action(ctx, request{Op: "complete", Payload: ack})
		mustPlan(t, err)
	}
	pair(a, "inviteOwn")
	pair(z, "invite")
	r := b.reviewCard()
	if !slices.Contains(r.Found, "node") {
		t.Skip("needs node")
	}
	r.Draft.Tools = []string{"node"}
	r.Draft.Role = "analysis"
	mustPlan(t, b.saveCard(r.Draft, r.Scan))
	pins := map[string]string{worker: b.fingerprint}
	list := func(peer *station) []bridge.Share {
		data, err := peer.action(ctx, request{Op: "list", Peer: worker})
		mustPlan(t, err)
		return data.([]bridge.Share)
	}
	if len(list(z)) != 0 {
		t.Fatal("shared with another user")
	}
	if len(a.available(ctx, "t", pins)) != 1 || len(a.availableKind(ctx, "s", pins, "swarm")) != 1 {
		t.Fatal("text/swarm not discoverable")
	}
	end := time.Now().Add(15 * time.Second)
	for len(a.availableFor(ctx, "t", pins, true)) == 0 && time.Now().Before(end) {
		time.Sleep(120 * time.Millisecond)
	}
	if len(a.availableFor(ctx, "t", pins, true)) == 0 {
		t.Fatal("sandbox auto discovery failed")
	}
	if items := list(a); len(items) != 3 {
		t.Fatal("wanted exactly 3 initial offers", len(items))
	} else {
		for _, g := range items {
			if !g.Automatic || g.Profile.Material != "" || len(g.Profile.MCP)+len(g.Profile.Skills)+len(g.Profile.Devices) > 0 {
				t.Fatal("scope")
			}
		}
	}
	for range 2 {
		id, err := a.startPlan(planInput{Goal: "group", Peers: []string{worker}})
		mustPlan(t, err)
		v := a.plans.get(id)
		select {
		case <-v.done:
		case <-time.After(15 * time.Second):
			v.cancel()
			t.Fatal("timeout")
		}
		if p := v.snapshot(); p.Phase != "completed" {
			t.Fatal(p.Phase, p.Events)
		}
	}
	if count.Load() < 2 {
		t.Fatal("missing execution")
	}
	_, err := b.action(ctx, request{Op: "work.pause"})
	mustPlan(t, err)
	for _, g := range list(a) {
		if g.BoundTask == "" {
			t.Fatal("still admitting")
		}
	}
	_, err = b.action(ctx, request{Op: "work.resume"})
	mustPlan(t, err)
	if len(a.available(ctx, "third", pins)) != 1 {
		t.Fatal("did not resume")
	}
	if len(list(z)) != 0 {
		t.Fatal("external leak")
	}
}

func TestMatchedOwnReferral(t *testing.T) {
	ctx := t.Context()
	owner := freshID("u-")
	node := func() *station {
		s := enrolledStation(t, owner+"/"+freshID("d-"), offline{})
		mustPlan(t, s.defaultCard())
		return s
	}
	a, b, d := node(), node(), node()
	for _, peer := range []*station{b, d} {
		inv, err := a.action(ctx, request{Op: "inviteOwn"})
		mustPlan(t, err)
		data, _ := json.Marshal(inv)
		receipt, err := peer.action(ctx, request{Op: "accept", Payload: data})
		mustPlan(t, err)
		data, _ = json.Marshal(receipt)
		_, err = a.action(ctx, request{Op: "complete", Payload: data})
		mustPlan(t, err)
	}
	if len(d.ownerEpochs()) != 1 {
		t.Fatal("eager pairing")
	}
	ln := d.link.(*meshLink)
	if err := ln.introduceOwn(ctx, a.host.Node, freshID("u-")+"/"+freshID("d-")); err == nil {
		t.Fatal("foreign identity accepted")
	}
	mustPlan(t, ln.introduceOwn(ctx, a.host.Node, b.host.Node))
	if b.ownerEpochs()[d.host.Node] == "" || d.ownerEpochs()[b.host.Node] == "" {
		t.Fatal("missing mutual membership")
	}
	if _, err := d.callDesk(ctx, b.host.Node, deskRequest{Action: "schedule"}); err != nil {
		t.Fatal(err)
	}
	mustPlan(t, ln.RevokePeer(b.host.Node))
	if err := ln.introduceOwn(ctx, a.host.Node, b.host.Node); err == nil {
		t.Fatal("revoked device was restored")
	}
}

func TestLeaderChoiceUsesPinnedIntroduction(t *testing.T) {
	ctx := t.Context()
	owner := freshID("u-")
	node := func() *station {
		s := enrolledStation(t, owner+"/"+freshID("d-"), offline{})
		mustPlan(t, s.defaultCard())
		return s
	}
	a, b, d := node(), node(), node()
	for _, peer := range []*station{b, d} {
		inv, err := a.action(ctx, request{Op: "inviteOwn"})
		mustPlan(t, err)
		data, _ := json.Marshal(inv)
		receipt, err := peer.action(ctx, request{Op: "accept", Payload: data})
		mustPlan(t, err)
		data, _ = json.Marshal(receipt)
		_, err = a.action(ctx, request{Op: "complete", Payload: data})
		mustPlan(t, err)
	}
	if len(d.ownerEpochs()) != 1 {
		t.Fatal("eager pairing")
	}
	d.networkSetup = true
	choice := deskChoice{Node: b.host.Node, Writer: b.host.Node, Version: 2, Pin: a.fingerprint}
	send := func() error {
		_, err := a.callDesk(ctx, d.host.Node, deskRequest{Action: "sync", Delta: &deskDelta{Choice: &choice}})
		return err
	}
	if err := send(); err == nil || d.link.Pin(b.host.Node) != "" || b.link.Pin(d.host.Node) != "" {
		t.Fatal("mismatched fingerprint acknowledged or paired")
	}
	choice.Pin = b.fingerprint
	mustPlan(t, send())
	if d.deskIndex().Choice != choice || d.link.Pin(b.host.Node) != choice.Pin || b.link.Pin(d.host.Node) != d.fingerprint {
		t.Fatal("leader did not converge through a common owner device")
	}
	old := d.ownerEpochs()[b.host.Node]
	mustPlan(t, send())
	if old == "" || d.ownerEpochs()[b.host.Node] != old {
		t.Fatal("repeated choice replaced the pairing")
	}
	choice = deskChoice{Node: a.host.Node, Writer: a.host.Node, Version: 1, Pin: a.fingerprint}
	mustPlan(t, send())
	if d.deskIndex().Choice.Node != b.host.Node {
		t.Fatal("stale choice displaced the leader")
	}
}
