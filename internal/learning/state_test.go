package learning_test

import (
	"encoding/json"
	"testing"

	l "github.com/doc66666/Rhyaxon/internal/learning"
)

// TestExperiment07StateRoundTrip covers the P1 side of report continuation:
// the whole Experiment (original rows, report chain, changes, confirmations
// and rejections) survives JSON persistence (host ledger/restart) and can be
// corrected further after restore.
func TestExperiment07StateRoundTrip(t *testing.T) {
	lab, exp, now, task := expG2(t)
	corr := l.Correction{Reading: lab.Reading, Confirmation: expConfirmation(task, "G2", "S3", now), Note: "confirm S3=29.9"}
	if _, err := exp.Correct(corr, now); err != nil {
		t.Fatal(err)
	}
	exp.Reject(l.Correction{Reading: lab.Reading, Confirmation: l.Confirmation{}}, now, "declined later")

	raw, err := json.Marshal(exp)
	if err != nil {
		t.Fatal(err)
	}
	var restored l.Experiment
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.TaskID != task || restored.OriginalRef != "readings.csv@r1" || len(restored.Original) != 6 || len(restored.Reports) != 2 || len(restored.Rejected) != 1 {
		t.Fatalf("restored header = task:%q ref:%q orig:%d reports:%d rejected:%d", restored.TaskID, restored.OriginalRef, len(restored.Original), len(restored.Reports), len(restored.Rejected))
	}
	cur := restored.Current()
	if cur.Revision != 2 || len(cur.Evaluation.Triggers) != 0 || len(cur.Changes) != 1 || len(cur.Corrections) != 1 || cur.Evaluation.Conclusion != l.ConclusionNoTrigger {
		t.Fatalf("restored current = %+v", cur)
	}
	old := restored.Reports[0]
	if old.SupersededBy != 2 || len(old.Evaluation.Triggers) != 1 || old.Evaluation.Triggers[0].SampleID != "S3" {
		t.Fatalf("restored old report lost evidence: %+v", old.Evaluation.Triggers)
	}
	if old.Readings[2].Value == nil || *old.Readings[2].Value != 30.2 || restored.Original[2].Value == nil || *restored.Original[2].Value != 30.2 {
		t.Fatalf("restored original/old S3 changed")
	}
	if restored.Rejected[0].Reason != "declined later" {
		t.Fatalf("restored rejection = %+v", restored.Rejected[0])
	}

	// Continue from the restored state: a probe revision 3 with 30.3 triggers S3 again.
	again := lab.Reading
	again.Revision = 3
	again.Value = expFloat(30.3)
	rep3, err := restored.Correct(l.Correction{Reading: again, Confirmation: expConfirmation(task, "G2", "S3", now)}, now)
	if err != nil {
		t.Fatal(err)
	}
	if rep3.Revision != 3 || len(rep3.Evaluation.Triggers) != 1 || rep3.Evaluation.Triggers[0].SampleID != "S3" || len(rep3.Changes) != 2 || len(rep3.Corrections) != 2 {
		t.Fatalf("continued report = %+v", rep3)
	}
	if len(restored.Reports) != 3 || restored.Reports[1].SupersededBy != 3 || restored.Original[2].Value == nil || *restored.Original[2].Value != 30.2 {
		t.Fatalf("continued state = reports:%d original:%+v", len(restored.Reports), restored.Original[2])
	}
	if _, err := json.Marshal(restored); err != nil {
		t.Fatalf("continued state not serializable: %v", err)
	}
}
