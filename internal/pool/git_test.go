package pool

import (
	"slices"
	"strings"
	"testing"
)

func TestReworkImportsReceiptsAndLazyEvidenceOnce(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	head := func(scope, actor, stage string) *Turn {
		x, err := s.BeginManaged(scope, actor, "private "+actor, nil, nil)
		must(err)
		must(x.RecordTool("read_file "+actor, strings.Repeat("v", 800)+"-detail-"+actor))
		if actor == "B" {
			must(x.Compact("dependency summary"))
		}
		must(x.Finish(stage, "delivery "+actor))
		return x
	}
	a, b, c := head("s", "A", "end"), head("s", "B", "end"), head("s", "C", "end")
	outside, stopped := head("other", "D", "end"), head("s", "E", "interrupted")
	deps := []string{outside.Head(), b.Head(), b.Head(), stopped.Head(), c.Head(), a.Head()}
	parents := s.ReworkParents("s", a.Head(), deps)
	if !slices.Equal(parents, []string{a.Head(), b.Head(), c.Head()}) {
		t.Fatal(parents)
	}
	merged, err := s.BeginRework("s", "A", "repair", nil, parents)
	must(err)
	for _, branch := range []*Turn{b, c} {
		h := merged.History()
		actor := branch.version.Actor
		if !strings.Contains(h, "delivery "+actor) || strings.Contains(h, "private "+actor) || strings.Contains(h, "-detail-"+actor) || !strings.Contains(h, branch.Head()) {
			t.Fatal("wrong receipt projection")
		}
	}
	if !strings.Contains(merged.History(), "private A") {
		t.Fatal("own history missing")
	}
	must(merged.Compact("repaired"))
	must(merged.Finish("end", "fixed"))
	s, err = Open(dir)
	must(err)
	if got := s.ReworkParents("s", merged.Head(), deps); !slices.Equal(got, []string{merged.Head()}) {
		t.Fatal("duplicate ancestry", got)
	}
	next, err := s.BeginManaged("s", "A", "follow-up", nil, []string{merged.Head()})
	must(err)
	for _, branch := range []*Turn{b, c} {
		body, err := next.Evidence(branch.version.Run+"-2", 0)
		must(err)
		if !strings.Contains(body, "-detail-"+branch.version.Actor) {
			t.Fatal("lost evidence")
		}
	}
	if _, err := next.Evidence(outside.version.Run+"-2", 0); err == nil {
		t.Fatal("foreign evidence")
	}
}

func TestManagedSummaryExcludesFrozenGoal(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	turn, err := s.BeginManaged("s", "a", strings.Repeat("需求", 6000), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if turn.History() != "" {
		t.Error("nothing to compress before the first tool")
	}
	for i := 0; i < 40; i++ {
		if err := turn.RecordTool("read_file x", strings.Repeat("证", 700)); err != nil {
			t.Fatal(err)
		}
	}
	if err := turn.Finish("end", "done"); err != nil {
		t.Fatal(err)
	}
	if strings.Count(turn.History(), strings.Repeat("证", 700)) != 40 || strings.Contains(turn.History(), "需求 · ") {
		t.Error("archival compacted evidence or repeated the frozen goal")
	}
	next, err := s.BeginManaged("s", "a", "next", nil, []string{turn.Head()})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(next.History(), strings.Repeat("需求", 6000)) || strings.Count(next.History(), strings.Repeat("证", 700)) != 40 {
		t.Error("missing raw parent history")
	}
}

func TestForkMergeCompressAndReload(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.Begin("s", "A", "old #ocean", Tags("#ocean"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = first.Record("first tool"); err != nil {
		t.Fatal(err)
	}
	if err = first.Compact("old summary"); err != nil {
		t.Fatal(err)
	}
	old := first.Head()
	before, err := s.read("s", s.versions[old].Parents[0])
	if err != nil || before[len(before)-1].Text != "first tool" {
		t.Fatal("uncompressed record lost", err, before)
	}
	if err = first.Finish("end", "later content"); err != nil {
		t.Fatal(err)
	}
	latest := first.Head()
	second, err := s.Begin("s", "B", "other #wind", Tags("#wind"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = second.Finish("end", "wind data"); err != nil {
		t.Fatal(err)
	}
	selected, err := s.Candidates("s", "合并 #"+old[:10]+" #"+second.Head()[:10])
	if err != nil || len(selected) != 2 {
		t.Fatal(err, selected)
	}
	third, err := s.Begin("s", "A", "join", Tags("join"), []string{selected[0].ID, selected[1].ID})
	if err != nil {
		t.Fatal(err)
	}
	branch := third.Head()
	for id, result := range map[string]string{old: "上下文摘要 · old summary", second.Head(): "结果 · wind data"} {
		if !strings.Contains(third.History(), "【所选版本 "+id+" 的末条记录】\n"+result) || strings.Contains(third.Text(), "【所选版本") {
			t.Fatal("missing or persisted branch label", third.History())
		}
	}
	if !strings.Contains(third.Text(), "old summary") || strings.Contains(third.Text(), "later content") || !strings.Contains(third.Text(), "wind data") {
		t.Fatal(third.Text())
	}
	if err = third.Record("new piece"); err != nil {
		t.Fatal(err)
	}
	if err = third.Finish("end", "ok"); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.versions[branch].Parents) != 2 || s.versions[branch].Parents[0] != old {
		t.Fatal("not a real merge commit")
	}
	bs, err := s.read("s", latest)
	if err != nil || bs[len(bs)-1].Text != "结果 · later content" {
		t.Fatal(err, bs)
	}
	if _, err = s.read("other", old); err == nil {
		t.Fatal("scope leak")
	}
	if _, err = s.Candidates("other", "#"+old[:10]); err == nil {
		t.Fatal("cross scope selection")
	}
	candidates, err := s.Candidates("s", "#wind")
	if err != nil || len(candidates) == 0 || candidates[0].Actor != "B" {
		t.Fatal("tag index lost")
	}
}

func TestIndexSelectsOneTipPerLabel(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, tag := range []string{"#海潮", "#wind", "#wind", "#wind", "#wind"} {
		turn, err := s.Begin("s", "a", tag, Tags(tag), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = turn.Finish("end", tag); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, turn.Head())
	}
	choices, err := s.Candidates("s", "合并 #wind 和 #海潮")
	if err != nil || len(choices) != 2 || choices[0].ID != ids[4] || choices[1].ID != ids[0] {
		t.Fatal(err, choices)
	}
	selected, err := s.Candidates("s", "版本 "+ids[1][:7])
	if err != nil || len(selected) != 1 || selected[0].ID != ids[1] {
		t.Fatal(err, selected)
	}
}
func TestCleanupProtectsMergedParentsAndRestoresAliases(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Begin("old", "A", "alpha", Tags("alpha"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Finish("end", "first"); err != nil {
		t.Fatal(err)
	}
	s.Join("main", []string{"old"})
	b, err := s.Begin("main", "B", "beta", Tags("beta"), []string{a.Head()})
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Finish("end", "second"); err != nil {
		t.Fatal(err)
	}
	first, second := s.Invocation(a.Head()), s.Invocation(b.Head())
	if err = s.Remove("main", []string{first}); err == nil {
		t.Fatal("parent removed")
	}
	n := s.Bytes()
	if err = s.Remove("main", []string{second}); err != nil {
		t.Fatal(err)
	}
	if s.Bytes() >= n || s.Bytes() == 0 {
		t.Fatal("capacity not reclaimed")
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Join("main", []string{"old"})
	if _, err = s.read("main", b.Head()); err == nil {
		t.Fatal("removed history reappeared")
	}
	if _, err = s.read("main", a.Head()); err != nil {
		t.Fatal(err)
	}
}
