package rhyax

import (
	"crypto/rand"
	"slices"
	"testing"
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
