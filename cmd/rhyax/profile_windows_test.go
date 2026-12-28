package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDesktopUpgradeAddsOnlyBundledToolsToUneditedDefaults(t *testing.T) {
	app := t.TempDir()
	goBin := filepath.Join(app, "Tools", "go", "bin")
	python := filepath.Join(app, "Tools", "python")
	for _, file := range []string{filepath.Join(goBin, "go.exe"), filepath.Join(python, "python.exe")} {
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", goBin+";"+python)
	base := profileReview{
		Draft: profileDraft{Version: 1, Name: "desktop", Tools: []string{"git", "node"}, Tags: []string{"node"}},
		Found: []string{"git", "node", "go", "python", "java"},
	}
	migrated := base
	if !migrated.addBundledTools("desktop", app) || !slices.Equal(migrated.Draft.Tools, []string{"git", "node", "go", "python"}) ||
		!slices.Equal(migrated.Draft.Tags, []string{"node", "go", "python"}) || migrated.addBundledTools("desktop", app) {
		t.Fatal(migrated)
	}
	for _, customize := range []func(*profileDraft){
		func(d *profileDraft) { d.Version++ },
		func(d *profileDraft) { d.Name = "different" },
		func(d *profileDraft) { d.Role = "QA" },
		func(d *profileDraft) { d.Tags = []string{"user"} },
	} {
		test := base
		customize(&test.Draft)
		if test.addBundledTools("desktop", app) {
			t.Fatal("custom profile overwritten", test)
		}
	}
	if base.addBundledTools("desktop", t.TempDir()) {
		t.Fatal("external tool surfaced automatically")
	}
}
