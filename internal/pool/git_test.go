package pool

import (
	"strings"
	"testing"
)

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
