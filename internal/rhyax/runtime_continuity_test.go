package rhyax

import (
	"github.com/doc66666/Rhyaxon/internal/workspace"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMountedDirectoriesKeepNamesAndDuplicateInputs(t *testing.T) {
	root := t.TempDir()
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	e := &Engine{space: w}
	j := &job{ctx: t.Context(), input: Input{Home: "A01/M01", localFiles: true}}
	paths := []string{}
	for _, dir := range []string{"甲", "乙"} {
		sub := filepath.Join(root, dir, "数据")
		if err = os.MkdirAll(sub, 0700); err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(sub, "报表.xlsx")
		if err = os.WriteFile(name, []byte(dir), 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, name)
	}
	files, _, err := e.stageInputs(j, append(paths, root), "", "node")
	if err != nil || string(files["inputs/报表.xlsx"]) != "甲" || string(files["inputs/2/报表.xlsx"]) != "乙" || string(files["inputs/"+filepath.Base(root)+"/甲/数据/报表.xlsx"]) != "甲" {
		t.Fatal(err, files)
	}
}
func TestSummaryCountsDoNotPauseWork(t *testing.T) {
	for _, s := range []string{"未完成：2 项", "未完成：2 项\n已完成：4 项", "## 未完成：2 项"} {
		if declaresIncomplete(s) {
			t.Fatal(s)
		}
	}
}

func TestLocalOutcomeReservationAndReadback(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	e := &Engine{space: w}
	a := &job{input: Input{Home: "A01/M01", localFiles: true}}
	b := &job{}
	p := filepath.Join(dir, "外部 图.png")
	other := filepath.Join(dir, "示意图.png")
	rel, watch := watchOutputs("文件名用 示意图.png。交付目录为 "+dir+"，请核对", "save('示意图.png')", []string{"报告.md", p})
	if len(rel) != 1 || len(watch) != 2 {
		t.Fatal(rel, watch)
	}
	release, err := e.claimOutputs(a, []string{p})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.claimOutputs(b, []string{p}); err == nil {
		t.Fatal("same path not protected")
	}
	unlock, err := e.claimOutputs(b, []string{other})
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	release()
	unlock, err = e.claimOutputs(b, []string{p})
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	if err = os.WriteFile(other, []byte{1, 255}, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := e.verifyExternal(a, watch)
	if err == nil || len(got) != 1 || got[other] == "" || len(a.unpublished) != 1 {
		t.Fatal(err, got, a.unpublished)
	}
	if err = os.WriteFile(p, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err = e.verifyExternal(a, watch)
	if err != nil || len(got) != 2 || len(a.unpublished) != 0 {
		t.Fatal(err, got, a.unpublished)
	}
	_, unchanged := watchOutputs("", "", []string{p})
	if _, err = e.verifyExternal(a, unchanged); err == nil || !strings.Contains(err.Error(), "未更新") {
		t.Fatal(err)
	}
}
