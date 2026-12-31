package rhyax

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestVisibleDeliveriesKeepSourcesAndDistinctOutputs(t *testing.T) {
	e := new(Engine)
	e.state.Workspace = "current"
	add := func(id, task, path, digest string) {
		e.state.Deliveries = append(e.state.Deliveries, Delivery{ID: id, Root: "current", Task: task, Path: path, Digest: digest})
	}
	input := "axon-343/input-" + rand.Text() + "/"
	add("review", "plan", input+"a/book.xlsx", "abc")
	add("only", "plan", input+"only.txt", "ghi")
	add("different", "plan", input+"report.md", "def")
	add("changed", "plan", "axon-242/report.md", "ghi")
	add("other folder", "plan", "axon-242/b/book.xlsx", "abc")
	add("other task", "else", "axon-242/a/book.xlsx", "abc")
	add("nested", "M04", "A01/M04/A01/M04/example.csv", "abc")
	add("peer", "M04", "A01/M04/else/example.csv", "abc")
	add("custom", "M04", "A01/M04/custom/example.csv", "abc")
	add("legacy", "M04", "A01/M04/A01/M04/other.csv", "")
	if len(e.visibleDeliveries()) != 10 {
		t.Fatal("copies without a matching original must stay visible")
	}
	add("original", "plan", "axon-145/a/book.xlsx", "abc")
	add("flat", "M04", "A01/M04/example.csv", "abc")
	var ids []string
	for _, d := range e.visibleDeliveries() {
		if d.Digest != "" || d.Root != "" {
			t.Fatal("internal metadata exposed")
		}
		ids = append(ids, d.ID)
	}
	if !slices.Equal(ids, []string{"only", "different", "changed", "other folder", "other task", "peer", "custom", "legacy", "original", "flat"}) {
		t.Fatal(ids)
	}
	if len(e.state.Deliveries) != 12 || e.state.Deliveries[0].Digest != "abc" {
		t.Fatal("modified the original receipts")
	}
}

func TestVisibleDeliveriesCoalesceReviewerExport(t *testing.T) {
	e := new(Engine)
	e.state.Workspace = "here"
	for _, f := range []Delivery{
		{ID: "source", Path: "axon-123/assets/result.xlsx", Task: "one", Digest: "same"},
		{ID: "copy", Path: "axon-456/assets/result.xlsx", Task: "one", Digest: "same"},
		{ID: "edit", Path: "axon-789/assets/result.xlsx", Task: "one", Digest: "changed"},
		{ID: "separate", Path: "axon-912/assets/result.xlsx", Task: "two", Digest: "same"},
		{ID: "ordinary", Path: "axon-design/assets/result.xlsx", Task: "one", Digest: "same"},
		{ID: "raw", Path: "assets/result.xlsx", Task: "one", Digest: "same"},
		{ID: "different directory", Path: "axon-123/other/result.xlsx", Task: "one", Digest: "same"},
	} {
		f.Root = e.state.Workspace
		e.state.Deliveries = append(e.state.Deliveries, f)
	}
	var ids []string
	for _, d := range e.visibleDeliveries() {
		ids = append(ids, d.ID)
	}
	if !slices.Equal(ids, []string{"source", "edit", "separate", "ordinary", "raw", "different directory"}) || len(e.state.Deliveries) != 7 {
		t.Fatal(ids)
	}
}

func TestVisibleDeliveriesSurvivingReplica(t *testing.T) {
	e := new(Engine)
	root := t.TempDir()
	e.state.Workspace = root
	for _, dir := range []string{"axon-1", "axon-2"} {
		rel := filepath.Join(dir, "a.txt")
		if err := os.Mkdir(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, rel), []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
		e.state.Deliveries = append(e.state.Deliveries, Delivery{ID: dir, Root: root, Path: rel, Task: "one", Digest: "same"})
	}
	for _, id := range []string{"axon-1", "axon-2"} {
		if ds := e.visibleDeliveries(); len(ds) != 1 || ds[0].ID != id {
			t.Fatal(ds)
		}
		if err := os.Remove(filepath.Join(root, id, "a.txt")); err != nil {
			t.Fatal(err)
		}
	}
	if len(e.visibleDeliveries()) != 0 || len(e.state.Deliveries) != 2 {
		t.Fatal("missing file or lost receipt")
	}
}

func TestVisibleDeliveriesExternalChangeNotifiesConsole(t *testing.T) {
	root := t.TempDir()
	e, err := New(filepath.Join(t.TempDir(), "state.json"), contextModelFunc(func(context.Context, Input) (string, error) { t.Error("model ran"); return "", nil }))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	file := filepath.Join(root, "file.md")
	put := func() {
		if err := os.WriteFile(file, []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put()
	e.mu.Lock()
	e.state.Workspace = root
	e.state.Deliveries = []Delivery{{ID: "original-id", Task: "one", Root: root, Path: "file.md", Digest: "same"}}
	err = e.commit()
	e.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	hasFile := func() bool { return bytes.Contains(e.Console(), []byte("original-id")) }
	if err = e.SyncPlanTurn(PlanTurn{ID: "one", Goal: "my blog", Answer: "delivered", Updated: time.Now().UnixMilli(), Phase: "completed"}); err != nil {
		t.Fatal(err)
	}
	if !hasFile() || !strings.Contains(e.PlanContext("my blog"), "仍列有 1 个交付文件") {
		t.Fatal("source not listed")
	}
	_, v, changed := e.Snapshot()
	refresh := func() {
		if err := e.RefreshDeliveries(); err != nil {
			t.Fatal(err)
		}
	}
	refresh()
	if _, w, _ := e.Snapshot(); w != v {
		t.Fatal("spurious refresh")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	refresh()
	select {
	case <-changed:
	default:
		t.Fatal("no notification")
	}
	if hasFile() || strings.Contains(e.PlanContext("my blog"), "仍列有") {
		t.Fatal("stale attachment")
	}
	put()
	refresh()
	if !hasFile() {
		t.Fatal("lost receipt")
	}
}
