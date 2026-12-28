package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAssemblePreservesOwnersAndForeignChanges(t *testing.T) {
	w := local(t)
	modules := []string{"items", "rules", "api"}
	owners := map[string]string{"items": "A10/T01", "rules": "A11/T01", "api": "A12/T01"}
	if err := w.InstallProject("delivery", modules, "package acceptance\n"); err != nil {
		t.Fatal(err)
	}
	put := func(p, b string) {
		where := filepath.Join(w.Path(), p)
		if err := os.MkdirAll(filepath.Dir(where), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(where, []byte(b), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for m, owner := range owners {
		put(owner+"/"+m+"/lib.go", "package "+m+"\n")
	}
	put("A10/T01/items/debug_test.go", "package items\n")
	published, err := w.Assemble(t.Context(), "delivery", modules, owners, nil)
	if err != nil || len(published) != 3 {
		t.Fatal(published, err)
	}
	before, err := w.SnapshotProject("delivery", modules)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(w.Path(), "delivery/items/debug_test.go")); !os.IsNotExist(err) {
		t.Fatal("private debug file published", err)
	}
	const extra = "acceptance/update_1_test.go"
	const body = "package acceptance\n// new case\n"
	for range 2 {
		if err := w.InstallSupplement(t.Context(), "delivery", extra, body); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{extra, SuitePath, "../update_1_test.go", "items/update_1_test.go"} {
		if err := w.InstallSupplement(t.Context(), "delivery", name, body+"// rewritten"); err == nil {
			t.Fatal("replaced frozen suite or misplaced update", name)
		}
	}
	updated, err := w.SnapshotProject("delivery", modules)
	if err != nil || updated.Tests[extra] == "" || updated.Digest == before.Digest || updated.Tests[SuitePath] != before.Tests[SuitePath] {
		t.Fatal("invalid supplement snapshot", err)
	}
	put("A10/T01/items/lib.go", "package items\nconst Count=24\n")
	published, err = w.Assemble(t.Context(), "delivery", modules, owners, published)
	if err != nil {
		t.Fatal(err)
	}
	after, err := w.SnapshotProject("delivery", modules)
	if err != nil || after.Digest == before.Digest || after.Tests[SuitePath] != before.Tests[SuitePath] {
		t.Fatal("missing update or changed frozen test", err)
	}
	put("delivery/api/lib.go", "package api\n// outside change")
	put("A11/T01/rules/lib.go", "package rules\nconst Next=3\n")
	if _, err = w.Assemble(t.Context(), "delivery", modules, owners, published); err == nil {
		t.Fatal("external change overwritten")
	}
	for p, want := range map[string]string{"delivery/api/lib.go": "package api\n// outside change", "delivery/rules/lib.go": "package rules\n", "A12/T01/api/lib.go": "package api\n"} {
		data, err := os.ReadFile(filepath.Join(w.Path(), p))
		if err != nil || string(data) != want {
			t.Fatal("ownership lost or partial update", err, p, string(data))
		}
	}
}

func TestModuleCountFollowsProjectSize(t *testing.T) {
	modules := []string{"first", "second", "third", "fourth", "fifth", "sixth", "seventh"}
	for _, n := range []int{2, 7} {
		files, err := projectFiles(modules[:n])
		if err != nil || len(files) != n+2 {
			t.Fatal(n, err)
		}
	}
	if _, err := projectFiles(modules[:1]); err == nil {
		t.Fatal("single package passed as a multi-module project")
	}
	if _, err := projectFiles(make([]string, maxProjectFiles)); err == nil {
		t.Fatal("accepted a project beyond the file limit")
	}
}

func TestGeneratedWorkspaceIntegrity(t *testing.T) {
	root := t.TempDir()
	w, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	mods := []string{"first", "second", "third"}
	suite := "package acceptance\n"
	for _, m := range []string{"../outside", "internal", "acceptance", "first", "go", "vendor", "main", "Foo"} {
		if _, err := projectFiles([]string{"first", "second", m}); err == nil {
			t.Fatalf("accepted %q", m)
		}
	}
	for _, path := range []string{"first/../file.go", "other/file.go", "first/sub/file.go", "first/go.mod", "first/mock_test.go", "first/../../third/out.go", "first/.hidden.go"} {
		if ProjectSource(mods, path) {
			t.Fatal(path)
		}
	}
	if !ProjectSource(mods, "second/ok.go") {
		t.Fatal("declared source denied")
	}
	if err = w.InstallProject(".", mods, suite); err == nil {
		t.Fatal("root accepted")
	}
	for i := 0; i < 2; i++ {
		if err = w.InstallProject("project", mods, suite); err != nil {
			t.Fatal(err)
		}
	}
	if err = w.InstallProject("project", mods, "changed"); err == nil {
		t.Fatal("overwrote locked test")
	}
	before, err := w.SnapshotProject("project", mods)
	if err != nil {
		t.Fatal(err)
	}
	write := func(path, text string) {
		if err := os.WriteFile(filepath.Join(root, "project", path), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("first/first.go", "package first")
	after, err := w.SnapshotProject("project", mods)
	if err != nil || before.Digest == after.Digest || before.Tests[SuitePath] != after.Tests[SuitePath] {
		t.Fatal("snapshot or suite hash incorrect", err)
	}
	if err = w.InstallProject("project", mods, suite); err == nil {
		t.Fatal("adopted nonempty project")
	}
	write("first/go.mod", "module somewhere.invalid")
	if _, err = w.SnapshotProject("project", mods); err == nil {
		t.Fatal("changed manifest accepted")
	}
}
