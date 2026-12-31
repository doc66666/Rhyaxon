//go:build mesh

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestDeskCopyOutOfOrder(t *testing.T) {
	a, b := deliveryPair(t)
	z := deliveryStation(t, a.host.Owner+"/")
	deskPair(t, b, z)
	if z.link.Pin(a.host.Node) != "" {
		t.Fatal("test requires an unpaired second hop")
	}
	p := planProgress{ID: "S-0123456789abcdef01234567", Goal: "目录", Revision: 1, Updated: 1, Phase: "running"}
	p.Coordinator = a.host.Node
	p.Creator = b.host.Node
	p.CoordinatorPin = a.fingerprint
	sign := func(p planProgress) planCopy {
		key, sig := a.link.(planSealer).SealPlan(copyHash(p))
		return planCopy{View: p, Key: key, Signature: sig, Path: []string{a.host.Node, b.host.Node}}
	}
	recv := func(m planCopy) error {
		raw, err := json.Marshal(m)
		mustPlan(t, err)
		return z.receivePlanCopy(b.host.Node, raw)
	}
	original := sign(p)
	forged := original
	forged.View.Answer = "fake"
	loop := original
	loop.Path = []string{a.host.Node, z.host.Node, b.host.Node}
	foreign := p
	foreign.Creator = freshID("u-") + "/" + freshID("d-")
	private := p
	private.Parent = "child"
	for _, bad := range []planCopy{forged, loop, sign(private), sign(foreign)} {
		if !errors.Is(recv(bad), c.ErrInvalid) {
			t.Fatal("accepted forged, cyclic, private or foreign projection")
		}
	}
	mustPlan(t, recv(original))
	p.Updated++
	p.Phase = "completed"
	p.Answer = "final"
	mustPlan(t, recv(sign(p)))
	mustPlan(t, recv(original))
	mustPlan(t, recv(sign(p)))
	if v := z.allPlans(); len(v) != 1 || v[0].Answer != "final" {
		t.Fatal("failed monotonic merge", v)
	}
	mustPlan(t, z.grantDesk(b.host.Node, false))
	if len(z.allPlans()) > 0 || !errors.Is(recv(sign(p)), c.ErrDenied) {
		t.Fatal("revoked source usable")
	}
}

func TestDeskCopyLargeChain(t *testing.T) {
	a, b := deliveryPair(t)
	z := deliveryStation(t, a.host.Owner+"/")
	deskPair(t, b, z)
	run, err := a.engine.NewStepRun("files")
	mustPlan(t, err)
	dir := run.Space.Path()
	run.Space.Close()
	body := bytes.Repeat([]byte{0, 255, 24, 81}, 33000)
	const name = "跨跳.bin"
	mustPlan(t, os.WriteFile(filepath.Join(dir, name), body, 0600))
	_, h, err := (rhyax.StepFiles{name: body}).Pack()
	mustPlan(t, err)
	p := planProgress{ID: "S-889988998899889988998899", Phase: "completed", Updated: time.Now().UnixMilli(), Revision: 2, Answer: strings.Repeat("跨跳归档", 5000) + dir,
		Required: map[string]uint64{"a": 2}, Applied: map[string]uint64{"a": 2},
		Deliveries: map[string]bridge.Delivery{"a": {Kind: "files", Digest: h, Folder: dir, Files: []string{name}}}}
	p.Creator = a.host.Node
	p.Coordinator = a.host.Node
	p.CoordinatorPin = a.fingerprint
	a.plans.items = append(a.plans.items, &voyage{station: a, view: p})
	drainDesk(t, a)
	for _, s := range []*station{b, z} {
		if v := s.allPlans(); len(v) != 1 || v[0].Phase != "receiving" {
			t.Fatalf("premature presentation %v", len(v))
		}
		drainDesk(t, s)
		v := s.allPlans()[0]
		local := v.Deliveries["a"]
		if local.Folder == "" || local.Folder == dir || v.Phase != "completed" || strings.Contains(v.Answer, dir) || !strings.HasSuffix(v.Answer, local.Folder) {
			t.Fatalf("bad transfer %v %v %s", local, v.Phase, v.Detail)
		}
		data, err := os.ReadFile(filepath.Join(local.Folder, name))
		mustPlan(t, err)
		if !bytes.Equal(data, body) {
			t.Fatal("bytes changed")
		}
		// Relay restart or lost acknowledgement: repeat the original offer.
		m := s.desk.state.Copies[p.ID]
		raw, _ := json.Marshal(m)
		mustPlan(t, s.receivePlanCopy(m.via(), raw))
		if s.allPlans()[0].Deliveries["a"].Folder != local.Folder {
			t.Fatal("duplicate import")
		}
		drainDesk(t, s)
	}
	if z.link.Pin(a.host.Node) != "" || a.link.Pin(z.host.Node) != "" {
		t.Fatal("created a shortcut")
	}
}

func TestDeskCopyHandoffOrder(t *testing.T) {
	a, b := deliveryPair(t)
	z := deliveryStation(t, a.host.Owner+"/")
	deskPair(t, b, z)
	p := planProgress{ID: "S-0123456789abcdef01234567", Goal: "handoff", Project: true, Revision: 1, Updated: 201, Phase: "running"}
	p.Home = z.host.Node
	p.Creator = z.host.Node
	send := func(s *station, term uint64, phase string) {
		p.Term = term
		p.Coordinator = s.host.Node
		p.CoordinatorPin = s.fingerprint
		p.Phase = phase
		key, sig := s.link.(planSealer).SealPlan(copyHash(p))
		path := []string{s.host.Node}
		if s != b {
			path = append(path, b.host.Node)
		}
		raw, _ := json.Marshal(planCopy{View: p, Path: path, Key: key, Signature: sig})
		mustPlan(t, z.receivePlanCopy(b.host.Node, raw))
	}
	send(a, 1, "running")
	p.Updated = 110
	send(b, 2, "completed")
	p.Updated = 304
	send(a, 1, "failed")
	if v := z.allPlans(); len(v) != 1 || v[0].Phase != "completed" || v[0].Term != 2 || v[0].Coordinator != b.host.Node {
		t.Fatal("retired term won", v)
	}
}

func TestCoopDependencyAxonImport(t *testing.T) {
	a, _ := deliveryPair(t)
	if a.coop.dir == "" {
		a.coop.dir = t.TempDir()
	}
	const id = "C-abcdefghijklmnop"
	const name = "核算.csv"
	payload := []byte("amount\n27.50")
	data, digest, err := (rhyax.StepFiles{name: payload}).Pack()
	mustPlan(t, err)
	mustPlan(t, a.cacheOutput(id, digest, data))
	j := &coopJob{Spec: coopSpec{ID: id, Origin: a.host.Node, Mode: "joint", Parties: []coopParty{{Peer: "writer"}, {Peer: a.host.Node, Depends: []int{0}}}}, Bound: true, Phase: "running", Index: 1, Reports: []coopReport{{State: "done", Outputs: []string{digest}}, {State: "running"}}}
	a.coop.state.Jobs = map[string]*coopJob{id: j}
	upstream, err := a.coopDependencies(t.Context(), id, 1)
	mustPlan(t, err)
	v := &voyage{station: a, upstream: upstream}
	w := bridge.TextWork{Proof: &bridge.Delivery{}}
	mustPlan(t, a.sendDependencies(t.Context(), v, a.host.Node, c.PlanStep{ID: "audit"}, &w))
	step, err := a.prepareStep(t.Context(), a.host.Node, w)
	mustPlan(t, err)
	defer step.Space.Close()
	folder := step.Inputs["branch-1-1"]
	if folder == "" {
		t.Fatal("no original file")
	}
	if !filepath.IsAbs(folder) {
		folder = filepath.Join(step.Space.Path(), folder)
	}
	b, err := os.ReadFile(filepath.Join(folder, name))
	mustPlan(t, err)
	if !bytes.Equal(b, payload) {
		t.Fatal("artifact was regenerated")
	}
}
