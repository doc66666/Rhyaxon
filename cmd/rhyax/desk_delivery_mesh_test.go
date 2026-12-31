//go:build mesh

package main

import (
	"bytes"
	"crypto/rand"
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
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func deliveryPair(t *testing.T) (*station, *station) {
	t.Helper()
	owner := freshID("u-") + "/"
	a, b := deliveryStation(t, owner), deliveryStation(t, owner)
	deskPair(t, a, b)
	return a, b
}
func deliveryStation(t *testing.T, owner string) *station {
	t.Helper()

	w, err := workspace.Open(t.TempDir())
	mustPlan(t, err)
	t.Cleanup(func() { w.Close() })
	e, err := rhyax.NewLocalAt("", offline{}, w, true)
	mustPlan(t, err)
	t.Cleanup(e.Close)
	s := localStation(e, owner+freshID("d-"))
	mustPlan(t, s.connect(t.TempDir(), "127.0.0.1:0"))
	t.Cleanup(func() { s.link.Close() })
	return s
}

// Exercise real desk deltas, branch transfers and import into a separate workspace.
// The fixture starts after a worker produced its result. No model is used here.
func TestDeskLargeDelivery(t *testing.T) {
	a, b := deliveryPair(t)
	run, err := b.engine.NewStepRun("files")
	mustPlan(t, err)
	defer run.Space.Close()
	content := make([]byte, 128<<10)
	_, err = rand.Read(content)
	mustPlan(t, err)
	dir := run.Space.Path()
	const name = "真文件.bin"
	mustPlan(t, os.WriteFile(filepath.Join(dir, name), content, 0600))
	_, digest, err := (rhyax.StepFiles{name: content}).Pack()
	mustPlan(t, err)
	p := planProgress{ID: rand.Text(), Phase: "completed", Revision: 1, Updated: time.Now().UnixMilli(), Answer: strings.Repeat("长答复", 4500),
		Partial: map[string]string{"x": "实测"}, Events: []string{"检查"},
		Required: map[string]uint64{"x": 1}, Applied: map[string]uint64{"x": 1},
		Deliveries: map[string]bridge.Delivery{"x": {Kind: "files", Folder: dir, Files: []string{name}, Digest: digest}},
	}
	peer := b.host.Node
	p.Creator, p.Coordinator, p.CoordinatorPin = a.host.Node, peer, a.link.Pin(peer)
	b.plans.mu.Lock()
	b.plans.items = append(b.plans.items, &voyage{station: b, view: p})
	b.plans.mu.Unlock()
	if compactPlan(p).Detail == "" {
		t.Fatal("did not exercise detail branch")
	}
	q := deskRequest{Action: "plan.output", ID: p.ID, Step: "x", Worker: digest}
	if _, err := b.planOutput(t.Context(), peer, q); !errors.Is(err, c.ErrDenied) {
		t.Fatal("non-creator access", err)
	}
	q.Worker = "obsolete"
	if _, err := b.planOutput(t.Context(), p.Creator, q); !errors.Is(err, c.ErrDenied) {
		t.Fatal("stale output", err)
	}
	drainDesk(t, b)
	drainDesk(t, a)
	a.desk.mu.Lock()
	got := a.desk.state.Remote[p.ID]
	a.desk.mu.Unlock()
	local := got.Deliveries["x"]
	if got.Detail != "" || got.Answer != p.Answer || got.Partial["x"] != "实测" || len(got.Events) != 1 || local.Folder == "" || local.Folder == dir || local.Digest != digest {
		t.Fatalf("answer bytes=%d pending=%s files=%v", len(got.Answer), got.Detail, local)
	}
	data, err := os.ReadFile(filepath.Join(local.Folder, name))
	mustPlan(t, err)
	if !bytes.Equal(content, data) {
		t.Fatal("replica mismatch")
	}
}

func TestStepBlockedAmendment(t *testing.T) {
	s := &station{}
	v := &voyage{station: s, next: 1, view: planProgress{
		ID: "test", Phase: "blocked", Revision: 1, Resumable: true,
		Steps:   []c.PlanStep{{ID: "source", Delivery: "files"}, {ID: "deploy", Delivery: "action", Depends: []string{"source"}}, {ID: "review", Delivery: "verify", Depends: []string{"deploy"}}},
		State:   map[string]string{"source": "completed", "deploy": "failed", "review": "blocked"},
		Applied: map[string]uint64{"source": 1}, Required: map[string]uint64{"source": 1, "deploy": 1, "review": 1},
		Partial:    map[string]string{"source": "ready"},
		Deliveries: map[string]bridge.Delivery{"source": {Kind: "files", Digest: "verified"}, "review": {Kind: "verify", Digest: "stale"}},
	}}
	if !v.snapshot().Editable {
		t.Fatal("missing amendment path")
	}
	v.view.Resumable = false
	if v.snapshot().Editable {
		t.Fatal("nonresumable plan")
	}
	v.view.Phase = "running"
	edit := &recordedEdit{Actor: "issuer", Edit: bridge.PlanEdit{ID: "new", Step: "deploy", Kind: "redo", Revision: 1, Text: "adjust bind address"}}
	v.recovery.Edit = edit
	mustPlan(t, s.applyEdit(t.Context(), v, edit, v.view.Partial))
	p := v.snapshot()
	if p.Revision != 2 || p.Partial["source"] != "ready" || p.Required["source"] != 1 || p.Deliveries["source"].Digest != "verified" || p.Deliveries["review"].Digest != "" || p.Required["deploy"] != 2 || p.Required["review"] != 2 || p.State["deploy"] != "queued" || p.State["review"] != "queued" {
		t.Fatalf("incorrect revision %+v", p)
	}
}

// The accepting client owns a byte-verified copy. Send a new revision to
// another device without publishing stale versions or copying other steps.
func TestStepRepairCarryAndDownload(t *testing.T) {
	a, b := deliveryPair(t)
	ctx := t.Context()
	r, err := a.engine.NewStepRun("files")
	mustPlan(t, err)
	defer r.Space.Close()
	old := rhyax.StepFiles{"ledger.bin": {0, 1, 0xff}, "summary.txt": []byte("draft")}
	raw, digest, err := old.Pack()
	mustPlan(t, err)
	mustPlan(t, r.Import("", raw, digest))
	folder := r.Space.Path()
	mustPlan(t, os.WriteFile(filepath.Join(folder, "notes.txt"), []byte("internal"), 0600))
	d := bridge.Delivery{Kind: "files", Folder: folder, Files: old.Names(), Digest: digest}
	st := c.PlanStep{ID: "assemble", Delivery: "files"}
	v := &voyage{view: planProgress{ID: "plan-repair", Deliveries: map[string]bridge.Delivery{st.ID: d, "stale": d}, Required: map[string]uint64{st.ID: 1, "stale": 2}, Applied: map[string]uint64{"stale": 1}}}
	if len(v.view.currentDeliveries()) != 0 {
		t.Fatal("outdated version visible")
	}
	first := bridge.TextWork{}
	mustPlan(t, a.sendDependencies(ctx, v, b.host.Node, st, &first))
	if len(first.Handoffs) != 0 {
		t.Fatal("fresh run inherited files")
	}
	work := bridge.TextWork{Feedback: "revise summary", Proof: &bridge.Delivery{}}
	mustPlan(t, a.sendDependencies(ctx, v, b.host.Node, st, &work))
	if len(work.Handoffs) != 1 || work.Handoffs[""].Ticket == nil || work.Handoffs[""].Local != "" {
		t.Fatal("not an isolated transfer")
	}
	rerun, err := b.prepareStep(ctx, a.host.Node, work)
	mustPlan(t, err)
	defer rerun.Space.Close()
	env := rerun.Environment()
	if !strings.Contains(env, "previousVersionInCwd") || !strings.Contains(env, digest) || !strings.Contains(env, "ledger.bin") {
		t.Fatal("missing receipt")
	}
	files, err := rerun.Collect([]string{"."})
	mustPlan(t, err)
	if len(files) != 2 || !bytes.Equal(files["ledger.bin"], old["ledger.bin"]) {
		t.Fatal("lost binary or copied internal files")
	}
	mustPlan(t, os.WriteFile(filepath.Join(rerun.Space.Path(), "summary.txt"), []byte("final"), 0600))
	next, err := rerun.Collect(old.Names())
	mustPlan(t, err)
	data, key, err := next.Pack()
	mustPlan(t, err)
	transfer, err := b.host.ShareBranch(ctx, a.host.Node, data)
	mustPlan(t, err)
	proof, err := a.acceptStepDelivery(ctx, b.host.Node, "files", bridge.WorkResult{Proof: &bridge.Delivery{Kind: "files", Digest: key}, Output: &transfer})
	mustPlan(t, err)
	v.view.Deliveries[st.ID] = proof
	v.view.Applied[st.ID] = 1
	ds := v.view.currentDeliveries()
	if len(ds) != 1 || ds[st.ID].Folder != "" || ds[st.ID].Digest != key || key == digest {
		t.Fatal("wrong revision")
	}
	verify := bridge.TextWork{Proof: &bridge.Delivery{}}
	mustPlan(t, a.sendDependencies(ctx, v, b.host.Node, c.PlanStep{ID: "review", Delivery: "verify", Depends: []string{st.ID}}, &verify))
	review, err := b.prepareStep(ctx, a.host.Node, verify)
	mustPlan(t, err)
	defer review.Space.Close()
	if len(review.Inputs) != 1 || !strings.Contains(review.Environment(), key) || !strings.Contains(review.Environment(), "verifiedInputs") {
		t.Fatal("verification receipt missing")
	}
	mustPlan(t, a.publishSteps(v.view))
	snapshot, _, _ := a.engine.Snapshot()
	var state rhyax.State
	mustPlan(t, json.Unmarshal(snapshot, &state))
	if len(state.Deliveries) != 2 {
		t.Fatal("wrong number of attachments", len(state.Deliveries))
	}
	for _, file := range state.Deliveries {
		saved, err := a.engine.Delivery(file.ID)
		mustPlan(t, err)
		if file.Task != v.view.ID || !bytes.Equal(saved, next[filepath.Base(file.Path)]) {
			t.Fatal("wrong bytes after revision", file.Path)
		}
	}
	_, err = a.engine.ReadStepFiles(folder, d.Files, d.Digest)
	mustPlan(t, err)
	mustPlan(t, os.WriteFile(filepath.Join(folder, "summary.txt"), []byte("changed"), 0600))
	v.view.Deliveries[st.ID] = d
	delete(v.view.Applied, st.ID)
	changed := bridge.TextWork{Feedback: "repair"}
	mustPlan(t, a.sendDependencies(ctx, v, a.host.Node, st, &changed))
	if len(changed.Handoffs) != 0 {
		t.Fatal("modified prior version imported")
	}
}
