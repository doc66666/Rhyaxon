package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func local(t *testing.T) *Workspace {
	t.Helper()
	w, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	return w
}
func TestWriteAndEditReportDocumentLength(t *testing.T) {
	w := local(t)
	for _, tc := range []struct{ op, old, text, want string }{
		{"write_file", "", "潮 生\n🌀abc", "全文 8 字符，非空白 6，汉字 2"},
		{"edit_file", "a", "测试", "全文 9 字符，非空白 7，汉字 4"},
	} {
		a, err := w.Prepare(tc.op, Args{Path: "note.md", Old: tc.old, Text: tc.text})
		if err != nil {
			t.Fatal(err)
		}
		got, err := w.Execute(t.Context(), a, false)
		if err != nil || !strings.Contains(got, tc.want) {
			t.Fatal(err, got)
		}
	}
}
func TestOwnRevisionRetainsProtection(t *testing.T) {
	w := local(t)
	a, err := w.Prepare("write_file", Args{Path: "A07/T04/report.md", Text: "one"})
	if err != nil {
		t.Fatal(err)
	}
	id, ok := a.Revision("")
	if !ok || id == "" {
		t.Fatal("new document not tracked")
	}
	if _, err := w.Execute(t.Context(), a, false); err != nil {
		t.Fatal(err)
	}
	a, err = w.Prepare("write_file", Args{Path: a.Args.Path, Text: "two"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := a.Revision(id); !ok {
		t.Fatal("expected unchanged task-owned file")
	}
	// Simulate an executable permission bit even on platforms without chmod.
	a.restricted = true
	if _, ok := a.Revision(id); ok {
		t.Fatal("executable permission bypassed approval")
	}
	if _, err := w.Execute(t.Context(), a, true); err == nil {
		t.Fatal("protection changed after preview")
	}
}

func TestEditBackupAndRollbackBoundary(t *testing.T) {
	w := local(t)
	ctx := context.Background()
	path := "reports/潮生.md"
	original := "project draft\nThis is a long line.\n"
	action, err := w.Prepare("write_file", Args{Path: path, Text: original})
	if err != nil || action.Reason != "" {
		t.Fatal(err, action)
	}
	if _, err = w.Execute(ctx, action, false); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Execute(ctx, action, false); err == nil {
		t.Fatal("stale create allowed")
	}
	action, err = w.Prepare("edit_file", Args{Path: path, Old: "draft", Text: "final"})
	if err != nil || action.Reason != "" {
		t.Fatal(err, action)
	}
	if _, err = w.Execute(ctx, action, false); err != nil {
		t.Fatal(err)
	}
	saved, err := filepath.Glob(filepath.Join(w.Path(), ".rhyax-history", "*", path))
	if err != nil || len(saved) != 1 {
		t.Fatal(saved, err)
	}
	prev, err := os.ReadFile(saved[0])
	if err != nil || string(prev) != original {
		t.Fatal(err, "backup mismatch")
	}
	action, err = w.Prepare("search_text", Args{Query: "final"})
	if err != nil {
		t.Fatal(err)
	}
	text, err := w.Execute(ctx, action, false)
	if err != nil || !strings.Contains(text, "潮生.md:1") || strings.Contains(text, "history") {
		t.Fatal(text, err)
	}
	action, err = w.Prepare("write_file", Args{Path: path, Text: "replacement"})
	if err != nil || action.Reason == "" {
		t.Fatal("unapproved overwrite")
	}
	if _, err = w.Execute(ctx, action, false); err == nil {
		t.Fatal("missing approval")
	}
	if err = os.WriteFile(filepath.Join(w.Path(), path), []byte("user edit"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Execute(ctx, action, true); err == nil {
		t.Fatal("stale approval")
	}
	action, err = w.Prepare("trash_file", Args{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Execute(ctx, action, true); err != nil {
		t.Fatal(err)
	}
	if _, err = w.root.Stat(path); !os.IsNotExist(err) {
		t.Fatal("trash failed")
	}
}

func TestDuplicateWriteIsReadOnly(t *testing.T) {
	w := local(t)
	ctx := context.Background()
	args := Args{Path: "table.csv", Text: "A,13\n"}
	first, err := w.Prepare("write_file", args)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Execute(ctx, first, false); err != nil {
		t.Fatal(err)
	}
	again, err := w.Prepare("write_file", args)
	if err != nil || again.Reason != "" {
		t.Fatal(err, again.Reason)
	}
	if result, err := w.Execute(ctx, again, false); err != nil || !strings.Contains(result, "未重复写入") {
		t.Fatal(err, result)
	}
	if _, err = w.root.Stat(".rhyax-history"); !os.IsNotExist(err) {
		t.Fatal("unexpected backup", err)
	}
	different, err := w.Prepare("write_file", Args{Path: args.Path, Text: "A,13"})
	if err != nil || different.Reason == "" {
		t.Fatal("missing newline should still require approval", err)
	}
	if err = w.root.WriteFile(args.Path, []byte("external"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Execute(ctx, again, false); err == nil {
		t.Fatal("stale no-op must fail")
	}
	if got, err := w.root.ReadFile(args.Path); err != nil || string(got) != "external" {
		t.Fatal(err, string(got))
	}
}

func TestWorkspaceGuard(t *testing.T) {
	w := local(t)
	for _, p := range []string{".git/config", "../elsewhere", "C:/private", "sub/../file", "sub/.env", "private.pem", "a:ads", "./hidden", "x/credentials.json", "a\\..\\b", ".local/state.json"} {
		if _, err := w.Prepare("read_file", Args{Path: p}); err == nil {
			t.Error("accepted", p)
		}
	}
	if os.Symlink(t.TempDir(), filepath.Join(w.Path(), "link")) == nil {
		if _, err := w.Prepare("write_file", Args{Path: "link/foo.md", Text: "hello"}); err == nil {
			t.Fatal("accepted symlink")
		}
	}
	for _, p := range []string{"web/src/app.ts", "helper.ps1", "package.json", "index.html"} {
		a, err := w.Prepare("write_file", Args{Path: p, Text: "test"})
		if err != nil || a.Reason == "" {
			t.Fatal("unguarded startup file", p, err)
		}
	}
	loc, err := w.Prepare("run_command", Args{Command: "Get-Location"})
	if err != nil || loc.Reason != "" {
		t.Fatal("routine location needs approval")
	}
	if got, err := w.Execute(context.Background(), loc, false); err != nil || got != w.Path() {
		t.Fatal(got, err)
	}
	chained, err := w.Prepare("run_command", Args{Command: "Get-Location; echo hello"})
	if err != nil || chained.Reason == "" {
		t.Fatal("unexpected shell approval")
	}
	a, err := w.Prepare("run_command", Args{Command: "echo hello"})
	if err != nil || a.Reason == "" {
		t.Fatal(err)
	}
	if _, err = w.Execute(context.Background(), a, false); err == nil {
		t.Fatal("unapproved command")
	}
	if s := Redact("password=0123456789"); strings.Contains(s, "0123456789") {
		t.Fatal("redaction")
	}
}
