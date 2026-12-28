package rhyax

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Offline replay of the exact artifacts from a live evaluation. No model
// calls, agent-supplied host commands, test scaffolding or source edits.
func TestReplayAutonomy(t *testing.T) {
	dir := os.Getenv("RHYAX_REPLAY_DIR")
	if dir == "" {
		t.Skip("set RHYAX_REPLAY_DIR to a completed live run")
	}
	var report struct {
		Dir    string
		Frozen string
		Plan   *Blueprint
		Rounds []RoundReceipt
	}
	data, err := os.ReadFile(filepath.Join(dir, "autonomy.json"))
	recovery := os.IsNotExist(err)
	if recovery {
		data, err = os.ReadFile(filepath.Join(dir, "result.json"))
	}
	if err != nil {
		t.Fatal(err)
	}
	if recovery {
		var rec struct{ Rounds []RoundReceipt }
		err = json.Unmarshal(data, &rec)
		report.Rounds = rec.Rounds
	} else {
		err = json.Unmarshal(data, &report)
	}
	if err != nil {
		t.Fatal(err)
	}
	if recovery && len(report.Rounds) > 0 {
		// The paid recovery runner preserves the updated plan on each receipt.
		report.Dir = "project-M02"
		for _, round := range report.Rounds {
			if round.Plan != nil {
				report.Plan = round.Plan
			}
		}
		if report.Plan != nil {
			report.Frozen = report.Plan.SuiteHash
		}
	}
	if report.Plan == nil || len(report.Rounds) == 0 || report.Frozen == "" {
		t.Fatal("no plan or reference suite")
	}
	want := report.Rounds[len(report.Rounds)-1].Check
	if !want.Passed() {
		t.Fatal("reference run incomplete")
	}
	w, err := workspace.Open(filepath.Join(dir, "work"))
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	snap, err := w.SnapshotProject(report.Dir, report.Plan.names())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Digest != want.Digest || snap.Tests[workspace.SuitePath] != report.Frozen {
		t.Fatal("changed deliverable or initial tests")
	}
	for name, hash := range report.Plan.Supplements {
		if snap.Tests[name] != hash {
			t.Fatal("changed supplement", name)
		}
	}
	got, err := snap.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !got.Passed() || !slices.Equal(want.Tests, got.Tests) {
		t.Fatalf("could not reproduce acceptance: %s", got.Output)
	}
	for _, c := range report.Plan.Cases {
		if !slices.Contains(got.Tests, c.Name) {
			t.Fatal("missing", c.Name)
		}
	}
	t.Logf("replayed %d cases in %d modules, digest %s", len(got.Tests), len(report.Plan.Modules), got.Digest)
	last := report.Rounds[len(report.Rounds)-1]
	if len(last.Debug) > 0 || os.Getenv("RHYAX_RETEST_LEGACY") == "1" {
		first := report.Rounds[0]
		if first.Team == nil || (len(last.Debug) > 0 && len(last.Debug) != len(report.Plan.Modules)) {
			t.Fatal("incomplete module evidence")
		}
		task := &Timer{ID: first.Team.Task, Relay: &Relay{Owner: first.Worker, Members: first.Members, Acceptance: &Acceptance{Auto: true, Dir: report.Dir, Plan: report.Plan}}}
		job := &verificationJob{owners: scopeFor(task, first.Worker).Source, plan: report.Plan}
		if err := job.retest(t.Context(), w, snap); err != nil {
			t.Fatal(err)
		}
		count := 0
		for i, actual := range job.modules {
			t.Log("selftest", actual.Owner, actual.Module, actual.Status, len(actual.Tests))
			changed := false
			if len(last.Debug) > 0 {
				want := last.Debug[i]
				changed = actual.Status != want.Status || actual.Owner != want.Owner || actual.Module != want.Module || actual.Digest != want.Digest || !slices.Equal(actual.Tests, want.Tests)
			}
			if actual.Status != "pass" || changed {
				t.Fatalf("module verification changed: %s %s %v", actual.Module, actual.Status, actual.Tests)
			}
			count += len(actual.Tests)
		}
		t.Logf("replayed %d owner tests in %d modules", count, len(job.modules))
	}
	if want.Strength != nil {
		probes, err := snap.ReplayChallenge(t.Context(), got, want.Strength.ProbeVersion)
		if err != nil {
			t.Fatal(err)
		}
		for _, label := range probes.Killed {
			t.Log(label, probes.DetectedBy[label])
		}
		if !slices.Equal(want.Strength.Killed, probes.Killed) || want.Strength.Truncated != probes.Truncated || len(probes.Survived)+len(probes.Inconclusive) > 0 {
			t.Fatal("counterexample result changed or incomplete", probes)
		}
		t.Logf("confirmed %d detected faults, sample limited=%v", len(probes.Killed), probes.Truncated)
		if os.Getenv("RHYAX_EXPANDED_PROBES") == "1" && want.Strength.ProbeVersion != workspace.CurrentProbeVersion {
			latest, err := snap.Challenge(t.Context(), got)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("expanded v%d detected=%v survived=%v inconclusive=%v truncated=%t", latest.ProbeVersion, latest.DetectedBy, latest.Survived, latest.Inconclusive, latest.Truncated)
			if len(latest.Survived)+len(latest.Inconclusive) > 0 {
				t.Error("expanded probe set exposed an acceptance gap")
			}
		}
	}
}
