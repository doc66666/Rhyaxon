package rhyax

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestServiceLargeDeliveryKeepsEarlierFiles(t *testing.T) {
	e, dir := patrolEngine(t, make(probe))
	items := ProjectFiles{}
	for i := range 300 {
		items[fmt.Sprintf("items/item-%03d.txt", i)] = "item"
	}
	folder, err := e.DeliverProject("bulk", dir, items)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.DeliverProject("one", dir, ProjectFiles{"a.md": "hello"}); err != nil {
		t.Fatal(err)
	}
	list := e.visibleDeliveries()
	if len(list) != 301 {
		t.Fatalf("retained only %d of 301", len(list))
	}
	first, group := e.ProjectFiles(list[0].ID)
	if first.Path != folder+"/items/item-000.txt" || len(group) != 300 {
		t.Fatal(first, len(group))
	}
	if b, err := e.Delivery(first.ID); err != nil || string(b) != "item" {
		t.Fatal(err)
	}
}

func TestServiceDuplicatePublication(t *testing.T) {
	e, dir := patrolEngine(t, make(probe))
	tree := ProjectFiles{"src/a.js": "module.exports=42", "README.md": "ok"}
	var wg sync.WaitGroup
	out := make(chan string, 6)
	for range cap(out) {
		wg.Go(func() {
			f, err := e.DeliverProject("alpha", dir, tree)
			if err != nil {
				t.Error(err)
			}
			out <- f
		})
	}
	wg.Wait()
	close(out)
	name := <-out
	for x := range out {
		if x != name {
			t.Fatalf("same receipt installed in %s and %s", name, x)
		}
	}
	if len(e.state.Deliveries) != 2 {
		t.Fatal(len(e.state.Deliveries))
	}
	id := e.state.Deliveries[0].ID
	if f, err := e.DeliverProject("alpha", dir, tree); err != nil || name != f || id != e.state.Deliveries[0].ID {
		t.Fatal(f, err)
	}
	other, err := e.DeliverProject("beta", dir, tree)
	if err != nil || name == other {
		t.Fatal(other, err)
	}
	if err = os.WriteFile(filepath.Join(dir, name, "README.md"), []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	next, err := e.DeliverProject("alpha", dir, tree)
	if err != nil || name == next {
		t.Fatal(next, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, name, "README.md")); string(b) != "edited" {
		t.Fatal("overwrote user file")
	}
	if f, err := e.DeliverProject("alpha", dir, ProjectFiles{"README.md": "ok"}); err != nil || f == next {
		t.Fatal("partial set reused", f, err)
	}
}

func TestServiceProjectDependencyClosure(t *testing.T) {
	for _, tc := range []struct {
		own, src ProjectFiles
		args     []string
	}{
		{ProjectFiles{"demo.js": "const lib=require('./pkg')"}, ProjectFiles{"pkg/package.json": `{"main":"lib/run.cjs"}`, "pkg/lib/run.cjs": "module.exports=1"}, []string{"node", "demo.js"}},
		{ProjectFiles{"main.go": "package main\nimport _ \"embed\"\n//go:embed data/*.txt\nvar s string\nfunc main(){}"}, ProjectFiles{"go.mod": "module test\ngo 1.22", "data/in.txt": "abc"}, []string{"go", "test", "./..."}},
		{ProjectFiles{"test_api.py": "from lib import (\n    calc,\n    util,\n)\n"}, ProjectFiles{"lib/__init__.py": "", "lib/calc.py": "x=1", "lib/util.py": "x=2"}, []string{"python", "-m", "unittest", "discover"}},
	} {
		t.Run(tc.args[0], func(t *testing.T) {
			p := &ProjectTurn{Own: tc.own, upstream: ProjectFiles{"private.md": ""}, Fetch: func(_ context.Context, n string) (string, error) {
				if n == "private.md" {
					t.Error("fetched unrelated file")
				}
				return tc.src[n], nil
			}}
			for n := range tc.src {
				p.upstream[n] = ""
			}
			all, err := p.tree()
			if err != nil {
				t.Fatal(err)
			}
			if err = p.stage(t.Context(), all, tc.args); err != nil {
				t.Fatal(err)
			}
			for n, content := range tc.src {
				if val, ok := all[n]; !ok || val != content {
					t.Error("missing", n)
				}
			}
		})
	}
}

func TestServiceConversationAfterClockSkew(t *testing.T) {
	e, _ := patrolEngine(t, make(probe))
	p := PlanTurn{ID: "project", Goal: "build", Term: 1, Revision: 5, Updated: 8000, Phase: "blocked", Answer: "old leader"}
	send := func(p PlanTurn) {
		if err := e.SyncPlanTurn(p); err != nil {
			t.Fatal(err)
		}
	}
	send(p)
	old := p
	p.Term, p.Revision, p.Updated, p.Phase, p.Answer = 2, 1, 500, "running", ""
	send(p)
	p.Revision, p.Updated, p.Phase, p.Answer = 2, 400, "completed", "receipt"
	send(p)
	send(old)
	p.Revision, p.Updated, p.Phase, p.Answer = 1, 9000, "blocked", "old version"
	send(p)
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, m := range e.owner().Messages {
		if m.PlanID != p.ID {
			continue
		}
		n++
		if m.PlanTerm != 2 || m.PlanRevision != 2 || m.PlanPhase != "completed" || m.Role == "assistant" && (m.Text != "receipt" || m.Failed) {
			t.Fatalf("%+v", m)
		}
	}
	if n != 2 {
		t.Fatal(n)
	}
}

func TestServiceParallelImport(t *testing.T) {
	e, root := patrolEngine(t, make(probe))
	bundle := StepFiles{"report/data.bin": {0, 255, 10, 45}, "report/info.md": []byte("info")}
	data, digest, err := bundle.Pack()
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var dirs [10]string
	start := make(chan struct{})
	for i := range dirs {
		wg.Go(func() {
			<-start
			dir, _, err := e.ImportStepCopy("unit", data, digest)
			if err != nil {
				t.Error(err)
			}
			dirs[i] = dir
		})
	}
	close(start)
	wg.Wait()
	for _, dir := range dirs {
		if dirs[0] != dir {
			t.Fatalf("multiple copies %v", dirs)
		}
	}
	if ds, err := os.ReadDir(root); err != nil || len(ds) != 1 {
		t.Fatalf("on disk %v err=%v", ds, err)
	}
	if err = os.WriteFile(filepath.Join(dirs[0], "report", "info.md"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	next, _, err := e.ImportStepCopy("unit", data, digest)
	if err != nil || next == dirs[0] {
		t.Fatalf("missed edit: %s %v", next, err)
	}
	if b, err := os.ReadFile(filepath.Join(dirs[0], "report", "info.md")); err != nil || string(b) != "keep" {
		t.Fatal("overwrote user changes")
	}
}

func TestServiceFailedInstallLeavesNoPartialDirectory(t *testing.T) {
	e, root := patrolEngine(t, make(probe))
	if _, err := e.DeliverProject("conflict", root, ProjectFiles{"asset": "a", "asset/icon": "b"}); err == nil {
		t.Fatal("file-directory conflict accepted")
	}
	if ds, err := os.ReadDir(root); err != nil || len(ds) != 0 || len(e.visibleDeliveries()) != 0 {
		t.Fatalf("partial install %v err=%v", ds, err)
	}
}
