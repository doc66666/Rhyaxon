package main

import (
	"encoding/json"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestProjectStandbyValidatesMirroredFiles(t *testing.T) {
	files := rhyax.ProjectFiles{"main.js": "ok", "data.bin": "\x00\xff"}
	b, _ := json.Marshal(files)
	j := projectJournal{Automatic: true, Digests: map[string]string{"code": projectDigest(string(b))}}
	j.Record.Resume.Discover = true
	j.Record.View.Partial = map[string]string{"code": "done"}
	j.Record.Files = map[string]rhyax.ProjectFiles{"code": files}
	if !validMirror(coopCopy(j)) {
		t.Fatal("mirror rejected")
	}
	for _, change := range []func(*projectJournal){
		func(m *projectJournal) { m.Record.Resume.Explicit = true },
		func(m *projectJournal) { m.Record.View.Parent = "other" },
		func(m *projectJournal) { delete(m.Record.Files, "code") },
		func(m *projectJournal) { m.Record.Files["code"]["main.js"] = "changed" },
		func(m *projectJournal) { m.Record.Files["unexpected"] = files },
		func(m *projectJournal) { m.Record.View.Partial = nil },
		func(m *projectJournal) { m.Automatic = false },
	} {
		m := coopCopy(j)
		change(&m)
		if validMirror(m) {
			t.Fatal("invalid mirror accepted")
		}
	}
}
