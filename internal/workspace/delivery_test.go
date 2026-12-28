package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeliveryOnlyExactVersion(t *testing.T) {
	w, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	a, err := w.Prepare("write_file", Args{Path: "index.html", Text: "<h1>hello</h1>"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Execute(t.Context(), a, true); err != nil {
		t.Fatal(err)
	}
	b, err := w.Delivery(a.Args.Path, a.DeliveryDigest())
	if err != nil || string(b) != a.Args.Text {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(w.Path(), a.Args.Path), []byte("edited externally"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Delivery(a.Args.Path, a.DeliveryDigest()); err == nil {
		t.Fatal("changed file still accepted")
	}
	if (Action{Tool: "run_command"}).DeliveryDigest() != "" {
		t.Fatal("unverified command became a delivery")
	}
}
