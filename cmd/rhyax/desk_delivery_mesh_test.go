//go:build mesh

package main

import (
	"bytes"
	"crypto/rand"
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

// Exercise real desk deltas, branch transfers and import into a separate workspace.
// The fixture starts after a worker produced its result. No model is used here.
func TestDeskLargeDelivery(t *testing.T) {
	owner := freshID("u-") + "/"
	open := func() *station {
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
	a, b := open(), open()
	deskPair(t, a, b)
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
