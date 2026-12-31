package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestCoopOutputVersions(t *testing.T) {
	s := new(station)
	s.coop.dir = t.TempDir()
	s.host = &bridge.Host{Node: "origin"}
	j := &coopJob{Spec: coopSpec{ID: "C-abcdefghijklmnop", Origin: "origin", Mode: "joint"}}
	// The optional replay files are the previous iteration's actual user downloads.
	first, second := []byte("two venues: 55n-2800 vs 54n-2500"), []byte("300 break-even, east above 300")
	if dir := os.Getenv("RHYAXON_VERSION_FIXTURE"); dir != "" {
		var err error
		first, err = os.ReadFile(filepath.Join(dir, "download-两场地利润比较.md"))
		if err != nil {
			t.Fatal(err)
		}
		second, err = os.ReadFile(filepath.Join(dir, "download-活动方案收支比较.md"))
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, files := range []rhyax.StepFiles{{"两场地利润比较.md": first}, {"活动方案收支比较.md": second}, {"alias.md": first}, {"利润.csv": []byte("40,-600,-340")}, {"one.js": []byte("x"), "two.js": []byte("x")}} {
		data, h, err := files.Pack()
		if err != nil {
			t.Fatal(err)
		}
		if err = s.cacheOutput(j.Spec.ID, h, data); err != nil {
			t.Fatal(err)
		}
		j.Reports = append(j.Reports, coopReport{State: "done", Outputs: []string{h}})
	}
	v, err := s.reconcileDocuments(j)
	if err != nil || len(v.Documents) != 3 {
		t.Fatal(v, err)
	}
	if err = s.publishOutputs(j); err != nil {
		t.Fatal(err)
	}
	if len(j.Files) != 5 {
		t.Fatal("incorrect exact duplicate handling", j.Files)
	}
	for _, invalid := range [][][]int{{{2, 0}}, {{1, 3}}, {{2, 1}, {1, 2}}, {{1, 6}}, {{1, 1}}, nil} {
		v.Versions = invalid
		v.apply(j)
		if len(j.Files) != 5 || len(j.Versions) > 0 {
			t.Fatal("invalid group lost an artifact", invalid)
		}
	}
	v.Versions = [][]int{{2, 1}}
	v.apply(j)
	if len(j.Files) != 4 || len(j.Versions) != 1 || j.Files[0].Name != "活动方案收支比较.md" || j.Versions[0].Name != "两场地利润比较.md" {
		t.Fatal(j.Files, j.Versions)
	}
	s.coop.state.Jobs = map[string]*coopJob{j.Spec.ID: j}
	for _, row := range append(j.Files, j.Versions...) {
		dir, entry, err := s.coopPath(j.Spec.ID, row.Name)
		if err != nil || entry != row {
			t.Fatal(row, err)
		}
		st, err := os.Stat(filepath.Join(dir, row.Name))
		if err != nil || st.Size() != int64(row.Size) {
			t.Fatal(row, err)
		}
	}
	t.Logf("verified %d and %d bytes; primary=%v alternate=%v", len(first), len(second), j.Files, j.Versions)
}

func TestCoopDependencyScope(t *testing.T) {
	data, h, err := (rhyax.StepFiles{"upstream.csv": []byte("month,total\n1,32")}).Pack()
	if err != nil || len(data) == 0 {
		t.Fatal(err)
	}
	j := coopJob{Spec: coopSpec{Origin: "origin", Mode: "joint", Parties: []coopParty{{Peer: "origin"}, {Peer: "review", Depends: []int{0}}, {Peer: "other"}}}, Bound: true, Phase: "running", Pins: []string{"p", "r", "o"}, Reports: []coopReport{{State: "done", Outputs: []string{h}}, {State: "running"}, {State: "running"}}}
	if !j.canReceiveDependency("review", "r", h) || j.canReceiveDependency("other", "o", h) || j.canReceiveDependency("review", "stale", h) || j.canReceiveDependency("review", "r", "invalid") {
		t.Fatal("wrong dependency scope")
	}
	items := j.dependencyFiles(1)
	if !validDependencies([]int{0}, items) || validDependencies([]int{2}, items) || validDependencies([]int{0}, map[int][]string{0: {"?"}}) {
		t.Fatal("invalid dependency manifest")
	}
	j.Notes = []string{"revise"}
	if j.canReceiveDependency("review", "r", h) {
		t.Fatal("stale source")
	}
	j.Reports[0].Version++
	if !j.canReceiveDependency("review", "r", h) {
		t.Fatal("fresh revision not accessible")
	}
	j.Phase = "done"
	if j.canReceiveDependency("review", "r", h) {
		t.Fatal("grants live past completion")
	}
}

func TestCoopOutputVersionsBundledRevision(t *testing.T) {
	s := new(station)
	s.coop.dir = t.TempDir()
	s.host = &bridge.Host{Node: "origin"}
	j := &coopJob{Spec: coopSpec{ID: "C-abcdefghijklmnop", Origin: "origin", Mode: "joint", Parties: []coopParty{{}, {Depends: []int{0, 2}}, {Depends: []int{0}}, {}}}}
	for _, files := range []rhyax.StepFiles{
		{"data.csv": []byte("unchanged")},
		{"data.csv": []byte("unchanged"), "receipt.md": []byte("final")},
		{"receipt.md": []byte("original")},
		{"receipt.md": []byte("independent")},
	} {
		data, h, err := files.Pack()
		if err != nil {
			t.Fatal(err)
		}
		if err = s.cacheOutput(j.Spec.ID, h, data); err != nil {
			t.Fatal(err)
		}
		j.Reports = append(j.Reports, coopReport{State: "done", Outputs: []string{h}})
	}
	for range 2 {
		if err := s.publishOutputs(j); err != nil {
			t.Fatal(err)
		}
		if len(j.Files) != 3 || len(j.Versions) != 1 {
			t.Fatal(j.Files, j.Versions)
		}
		for _, item := range append(j.Files, j.Versions...) {
			raw, err := os.ReadFile(filepath.Join(s.coop.dir, "deliveries", j.Spec.ID, item.Name))
			if err != nil {
				t.Fatal(err)
			}
			if want := map[string]string{"data.csv": "unchanged", "receipt.md": "final", "receipt (2).md": "original", "receipt (3).md": "independent"}[item.Name]; string(raw) != want {
				t.Fatal(item, string(raw))
			}
		}
		if j.Versions[0].Name != "receipt (2).md" {
			t.Fatal(j.Versions)
		}
	}
}

// Replay the exact original and revised receipts from the three-party
// client run when available. No live client or model is needed.
func TestCoopOutputVersionsReplayReceipts(t *testing.T) {
	dir := os.Getenv("RHYAXON_RECEIPT_FIXTURE")
	if dir == "" {
		t.Skip("requires prior UI download fixture")
	}
	read := func(name string) []byte {
		buf, err := os.ReadFile(filepath.Join(dir, "download-"+name))
		if err != nil {
			t.Fatal(err)
		}
		return buf
	}
	const original = "月末库存结算.csv"
	const name = "月末库存结算验收单.md"
	content, first, last := read(original), read(name), read("月末库存结算验收单 (2).md")
	s := new(station)
	s.host = &bridge.Host{Node: "origin"}
	s.coop.dir = t.TempDir()
	j := &coopJob{Spec: coopSpec{ID: "C-abcdefghijklmnop", Origin: "origin", Mode: "joint", Parties: []coopParty{{}, {Depends: []int{0}}, {Depends: []int{0, 1}}}}}
	for _, files := range []rhyax.StepFiles{{original: content}, {name: first}, {original: content, name: last}} {
		raw, h, err := files.Pack()
		if err != nil {
			t.Fatal(err)
		}
		if err = s.cacheOutput(j.Spec.ID, h, raw); err != nil {
			t.Fatal(err)
		}
		j.Reports = append(j.Reports, coopReport{State: "done", Outputs: []string{h}})
	}
	if err := s.publishOutputs(j); err != nil {
		t.Fatal(err)
	}
	if len(j.Files) != 2 || len(j.Versions) != 1 {
		t.Fatal(j.Files, j.Versions)
	}
	for _, row := range append(j.Files, j.Versions...) {
		buf, err := os.ReadFile(filepath.Join(s.coop.dir, "deliveries", j.Spec.ID, row.Name))
		if err != nil {
			t.Fatal(err)
		}
		if want := map[string][]byte{original: content, name: last, j.Versions[0].Name: first}[row.Name]; string(want) != string(buf) {
			t.Fatal(row)
		}
	}
	t.Logf("verified %v, archived %v", j.Files, j.Versions)
}

func TestCoopDependencyReexport(t *testing.T) {
	s := new(station)
	s.host = &bridge.Host{Node: "origin"}
	s.coop.dir = t.TempDir()
	j := &coopJob{Spec: coopSpec{ID: "C-abcdefghijklmnop", Origin: "origin", Mode: "joint", Parties: []coopParty{{}, {}, {Depends: []int{0, 1}}}}}
	const filename = "月末结算.csv"
	const review = "月末结算验收单.md"
	original, receipt := []byte("csv"), []byte("md")
	if dir := os.Getenv("RHYAXON_REEXPORT_FIXTURE"); dir != "" {
		var err error
		original, err = os.ReadFile(filepath.Join(dir, filename))
		if err != nil {
			t.Fatal(err)
		}
		receipt, err = os.ReadFile(filepath.Join(dir, review))
		if err != nil {
			t.Fatal(err)
		}
	}
	stage := "input-" + rand.Text() + "/" + filename
	for _, files := range []rhyax.StepFiles{{filename: original}, {stage: original, review: receipt}} {
		raw, h, err := files.Pack()
		if err != nil {
			t.Fatal(err)
		}
		if err = s.cacheOutput(j.Spec.ID, h, raw); err != nil {
			t.Fatal(err)
		}
		j.Reports = append(j.Reports, coopReport{State: "done", Outputs: []string{h}})
		if len(j.Reports) == 1 {
			j.Reports = append(j.Reports, coopReport{State: "done"})
		}
	}
	if err := s.publishOutputs(j); err != nil {
		t.Fatal(err)
	}
	if len(j.Files) != 2 || j.Files[0].Name != review || j.Files[1].Name != filename || len(j.Versions) != 0 {
		t.Fatal(j.Files)
	}
	t.Log(j.Files)
	keep := rhyax.StepFiles{stage: []byte("modified"), "assets/" + filename: original, "input-testing/" + filename: original}
	if err := s.omitReturnedInputs(j, 2, keep); err != nil || len(keep) != 3 {
		t.Fatal(err, keep)
	}
}

func TestCoopDependencyDisconnect(t *testing.T) {
	n := 0
	err := awaitDependency(t.Context(), func() error {
		n++
		if n == 1 {
			return c.ErrOffline
		}
		return nil
	})
	if err != nil || n != 2 {
		t.Fatal(n, err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	if err = awaitDependency(ctx, func() error { stop(); return c.ErrOffline }); err != context.Canceled {
		t.Fatal(err)
	}
	if err = awaitDependency(t.Context(), func() error { return c.ErrDenied }); err != c.ErrDenied {
		t.Fatal(err)
	}
}

func TestCoopHandoffPublishedOnly(t *testing.T) {
	s := &station{}
	s.coop.dir = t.TempDir()
	old := &coopJob{Spec: coopSpec{ID: "C-" + rand.Text()}, Phase: "done"}
	dir := filepath.Join(s.coop.dir, "deliveries", old.Spec.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	add := func(name string, data []byte) coopFile {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
		return coopFile{name, fmt.Sprintf("%x", sha256.Sum256(data)), len(data)}
	}
	old.Files = []coopFile{add("确认单.csv", []byte("item,total\n甲,124")), add("凭证.bin", []byte{0xff, 0, 1, 2}), add("私发材料", []byte("attachment"))}
	old.Attachments = []coopAttachment{{Local: "私发材料"}}
	old.Versions = []coopFile{add("确认单 (2).csv", []byte("other"))}
	add("临时笔记", []byte("draft"))
	next := &coopJob{Spec: coopSpec{ID: "C-" + rand.Text(), Round: 2, Mode: "simple", Parties: []coopParty{{Peer: "west/desk"}}}, Pins: []string{"peer"}, Reports: []coopReport{{State: "running"}}, Bound: true, Phase: "running"}
	if err := s.inheritOutputs(next, old); err != nil {
		t.Fatal(err)
	}
	if len(next.Inherited) != 2 || !slices.Equal(next.HandoffNames, []string{"确认单.csv", "凭证.bin"}) {
		t.Fatal(next)
	}
	h := next.Inherited[0]
	if !next.canReceiveDependency("west/desk", "peer", h) || next.canReceiveDependency("west/desk", "old", h) || next.canReceiveDependency("north/desk", "peer", h) || next.canReceiveDependency("west/desk", "peer", old.Versions[0].Hash) {
		t.Fatal("wrong audience")
	}
	if !validInheritance(next.Spec, next.Inherited) || validInheritance(old.Spec, next.Inherited) || validInheritance(next.Spec, []string{h, h}) || validInheritance(next.Spec, []string{"invalid"}) {
		t.Fatal("bad manifest check")
	}
	next.Bound = false
	if next.canReceiveDependency("west/desk", "peer", h) {
		t.Fatal("not bound")
	}
	next.Bound = true
	next.Phase = "hung"
	if next.canReceiveDependency("west/desk", "peer", h) {
		t.Fatal("grant outlived task")
	}
	add("确认单.csv", []byte("changed"))
	retry := &coopJob{Spec: coopSpec{ID: "C-" + rand.Text(), Round: 3}}
	if s.inheritOutputs(retry, old) == nil {
		t.Fatal("exported modified file")
	}
	if err := s.inheritOutputs(retry, next); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(retry.Inherited, next.Inherited) {
		t.Fatal("retry dropped files")
	}
	for i, key := range retry.Inherited {
		data, err := s.output(retry.Spec.ID, key)
		if err != nil {
			t.Fatal(err)
		}
		files, err := checkOutput(data, key)
		if err != nil || len(files) != 1 || fmt.Sprintf("%x", sha256.Sum256(files[old.Files[i].Name])) != old.Files[i].Hash {
			t.Fatal(err, "mismatched inherited content")
		}
	}
}
