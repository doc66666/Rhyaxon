package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOwnerExternalDocuments(t *testing.T) {
	base := t.TempDir()
	w, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	inside := filepath.Join(w.Path(), "A01", "M03", "page.html")
	if x, rel, err := w.LocalTarget(inside); err != nil || x != w || rel != "A01/M03/page.html" {
		t.Fatal("lost workspace binding", rel, err)
	}
	dir := filepath.Join(base, "notes", ".obsidian")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "app.json")
	if err = os.WriteFile(file, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	x, name, err := w.LocalTarget(file)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	action, err := x.Prepare("read_file", Args{Path: name})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = x.Execute(t.Context(), action, false); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Prepare("read_file", Args{Path: file}); err == nil {
		t.Fatal("absolute paths leaked into ordinary tools")
	}
	for _, bad := range []string{"../x", filepath.Join(base, ".ssh", "id_ed25519"), "//share/folder/x"} {
		if v, _, err := w.LocalTarget(bad); err == nil {
			if v != w {
				v.Close()
			}
			t.Error("private or non-local path accepted")
		}
	}
	dest := filepath.Join(base, "output", "site", "index.html")
	out, rel, err := w.LocalTarget(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	a, err := out.Prepare("write_file", Args{Path: rel, Text: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = out.Execute(t.Context(), a, true); err != nil {
		t.Fatal(err)
	}
	if _, err = out.Delivery(rel, a.DeliveryDigest()); err != nil {
		t.Fatal(err)
	}
	b, err := out.Prepare("write_file", Args{Path: rel, Text: "second"})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(dest, []byte("user edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = out.Execute(t.Context(), b, true); err == nil {
		t.Fatal("overwrote concurrent edit")
	}
	if _, err = out.Delivery(rel, a.DeliveryDigest()); err == nil {
		t.Fatal("out-of-date preview")
	}
}
