package workspace

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Offline diagnostic for an unchanged paused delivery. Negating a comparison
// and omitting it are different faults. This test never authorizes release,
// credits a detection to the original mutant or modifies the owner's files.
func TestProbeControls(t *testing.T) {
	root := os.Getenv("RHYAX_PROBE_DIR")
	if root == "" {
		t.Skip("requires a paused trial directory")
	}
	var state struct {
		Timers []struct {
			Relay struct {
				Paused     bool
				Acceptance struct {
					Dir    string
					Plan   struct{ Modules []struct{ Name string } }
					Latest *Verification
				}
			}
		}
	}
	b, err := os.ReadFile(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &state); err != nil || len(state.Timers) != 1 || !state.Timers[0].Relay.Paused {
		t.Fatal("expected a paused checkpoint", err)
	}
	a := state.Timers[0].Relay.Acceptance
	v := a.Latest
	if !v.Passed() || v.Strength == nil || len(v.Strength.Survived) == 0 {
		t.Fatal("no surviving probes")
	}
	w, err := Open(filepath.Join(root, "work"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var names []string
	for _, m := range a.Plan.Modules {
		names = append(names, m.Name)
	}
	s, err := w.SnapshotProject(a.Dir, names)
	if err != nil || s.Digest != v.Digest {
		t.Fatal("delivery changed", err)
	}
	base, err := s.Run(t.Context())
	if err != nil || !base.Passed() || !slices.Equal(base.Tests, v.Tests) {
		t.Fatal("baseline not reproducible", err)
	}
	found := 0
	active, replaced := s.mutationPlan()
	for _, m := range append(active, replaced...) {
		if !slices.Contains(v.Strength.Survived, m.label) {
			continue
		}
		found++
		if m.replacement != "true" && m.replacement != "false" {
			t.Log("other probe", m.label)
			continue
		}
		source := string(s.src[m.name])
		orig := source[m.start:m.end]
		for _, change := range []string{m.replacement, "!(" + orig + ")"} {
			files := maps.Clone(s.src)
			files[m.name] = []byte(source[:m.start] + change + source[m.end:])
			copy, err := projectSnapshot(s.modules, files)
			if err != nil || !maps.Equal(s.Tests, copy.Tests) {
				t.Fatal("changed tests", err)
			}
			got, err := copy.Run(t.Context())
			if err != nil || got.Build != "pass" || got.crashed {
				t.Fatal("control failed to execute", err)
			}
			if change == m.replacement {
				if !got.Passed() || !slices.Equal(base.Tests, got.Tests) {
					t.Fatal("unreproducible survival", m.label)
				}
				t.Log("omission survived", m.label)
			} else if got.Test == "fail" && len(got.FailedTests) > 0 && slices.Contains(base.Tests, got.FailedTests[0]) {
				t.Log("inversion detected", m.label, got.FailedTests[0])
			} else if got.Passed() && slices.Equal(base.Tests, got.Tests) {
				t.Log("inversion survived", m.label)
			} else {
				t.Fatal("inconclusive control", m.label)
			}
		}
	}
	if found != len(v.Strength.Survived) {
		t.Fatal("probe set changed")
	}
}
