package rhyax

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func TestStepRunEvidence(t *testing.T) {
	e := &StepRun{Kind: "files"}
	if _, err := e.Report("我会实现"); err == nil {
		t.Fatal("future intent was accepted")
	}
	if _, err := e.Report(`{"status":"done","result":"planned"}`); err == nil {
		t.Fatal("accepted absent file")
	}
	if _, _, err := (StepFiles{"empty": nil}).Pack(); err == nil {
		t.Fatal("empty files")
	}
	for _, kind := range []string{"action", "verify"} {
		e = &StepRun{Kind: kind}
		if _, err := e.Report(`{"status":"done","result":"ok"}`); err == nil {
			t.Fatal("no operation")
		}
		e.Checks = []string{"prior successful operation"}
		e.failed = true
		if _, err := e.Report(`{"status":"done","result":"ok"}`); err == nil {
			t.Fatal("masked failure")
		}
		if d, err := e.Report(`{"status":"blocked","result":"missing dependency"}`); err != nil || d.Status != "blocked" {
			t.Fatal(err)
		}
	}
}

func TestCommittedActionCollectsOnlyRealAttachments(t *testing.T) {
	root := t.TempDir()
	w, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	run := &StepRun{Kind: "action", Space: w, Checks: []string{"service started"}}
	name := filepath.Join(root, "unit.service")
	if err := os.WriteFile(name, []byte("enabled"), 0600); err != nil {
		t.Fatal(err)
	}
	items := []string{name, "~/unit.service (already installed)", "../outside"}
	files, miss, err := run.CollectDelivery(items)
	if err != nil || len(miss) != 2 || len(files) != 1 || string(files["unit.service"]) != "enabled" {
		t.Fatal(files, miss, err)
	}
	run.Kind = "files"
	if _, _, err := run.CollectDelivery(items); err == nil {
		t.Fatal("mandatory acceptance bypassed")
	}
}

func TestStepHandoffBinaryAndTampering(t *testing.T) {
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	e, err := NewLocalAt(filepath.Join(t.TempDir(), "state.json"), &ChatModel{}, w, true)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	run, err := e.NewStepRun("files")
	if err != nil {
		t.Fatal(err)
	}
	defer run.Space.Close()
	src := StepFiles{"index.html": []byte("<h1>Hello</h1>"), "资源/photo.bin": {0xff, 0, 1, 0}}
	raw, digest, err := src.Pack()
	if err != nil {
		t.Fatal(err)
	}
	if err = run.Import("", raw, digest); err != nil {
		t.Fatal(err)
	}
	run.Node, run.DisplayName = "device-id", "审查设备"
	if env := run.Environment(); !strings.Contains(env, "审查设备") || !strings.Contains(env, "device-id") {
		t.Fatal("missing executing device")
	}
	history := filepath.Join(run.Space.Path(), ".rhyax-history")
	if err := os.Mkdir(history, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(history, "prior-version.txt"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	all, err := run.Collect([]string{"."})
	if err != nil || len(all) != len(src) {
		t.Fatal("internal history exported", err, len(all))
	}
	if err = e.RecordStepFiles("plan", run.Space.Path(), src.Names(), digest); err != nil {
		t.Fatal(err)
	}
	if len(e.state.Deliveries) != len(src) {
		t.Fatal("missing registered outputs")
	}
	for _, d := range e.state.Deliveries {
		data, err := e.Delivery(d.ID)
		if err != nil || !bytes.Equal(data, src[filepath.ToSlash(d.Path)[len(filepath.Base(run.Space.Path()))+1:]]) {
			t.Fatal("delivery changed", err)
		}
	}
	recv, err := e.NewStepRun("verify")
	if err != nil {
		t.Fatal(err)
	}
	defer recv.Space.Close()
	if err = recv.Import("dev", raw, digest); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(recv.Space.Path(), recv.Inputs["dev"], "资源/photo.bin")); err != nil || !bytes.Equal(data, src["资源/photo.bin"]) {
		t.Fatal("dependency lost", err)
	}
	if _, err = run.Collect([]string{"../escape"}); err == nil {
		t.Fatal("traversal")
	}
	if err = recv.Import("bad", append(raw, 0), digest); err == nil {
		t.Fatal("digest ignored")
	}
	bad, hash, _ := StepFiles{"../escape": {1}}.Pack()
	if err = recv.Import("bad", bad, hash); err == nil {
		t.Fatal("path ignored")
	}
	if err = os.WriteFile(filepath.Join(run.Space.Path(), "index.html"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = e.ReadStepFiles(run.Space.Path(), src.Names(), digest); err == nil {
		t.Fatal("modified package")
	}
}
