package learning

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// TestLab07Helpers covers the reviewed teaching-skill entry and sample helpers
// added with the experiment 07 integration (P4, internal/learning/lab07.go).
func TestLab07Helpers(t *testing.T) {
	_, lab := fixtureStore(t)
	raw, err := os.ReadFile(filepath.Join(lab.Dir, "readings.csv"))
	if err != nil {
		t.Fatal(err)
	}
	table, err := parseTable(raw)
	if err != nil {
		t.Fatal(err)
	}
	exp, err := NewLab07(lab.Owner.TaskID, table, lab.Clock)
	if err != nil {
		t.Fatal(err)
	}
	rep := exp.Current()
	if rep.TaskID != "T07" || rep.OriginalRef != "readings.csv@1" || len(rep.Readings) != 6 || len(rep.Evaluation.Rows) != 6 {
		t.Fatalf("lab07 report = %+v", rep)
	}
	if rep.Evaluation.Conclusion != ConclusionTriggered || len(rep.Evaluation.Triggers) != 1 || rep.Evaluation.Triggers[0].SampleID != "S3" {
		t.Fatalf("lab07 evaluation = %+v", rep.Evaluation)
	}
	if len(rep.Evaluation.Missing) != 1 || rep.Evaluation.Missing[0] != "S4" {
		t.Fatalf("lab07 missing = %v", rep.Evaluation.Missing)
	}
	if rep.OriginalRef != "readings.csv@1" || exp.Original[2].Value == nil || *exp.Original[2].Value != 30.2 || exp.Original[3].Value != nil {
		t.Fatalf("lab07 original = %+v", exp.Original)
	}
	for _, row := range exp.Original {
		if row.Source != "readings.csv" || row.Revision != 1 || row.Unit != "°C" {
			t.Fatalf("lab07 row provenance = %+v", row)
		}
	}
	if exp.Basis("G2").State != BasisCurrent || exp.Basis("").State != BasisNoCurrent {
		t.Fatalf("lab07 basis = %+v / %+v", exp.Basis("G2"), exp.Basis(""))
	}

	sample := Sample07()
	if sample.Device != "probe-07" || sample.Source != "simulated" || sample.SampleID != "S3" || sample.ElapsedSeconds != 20 ||
		sample.Value == nil || *sample.Value != 29.9 || sample.Unit != "°C" || sample.Quality != "valid" || sample.Revision != 2 {
		t.Fatalf("Sample07 = %+v", sample)
	}
	*sample.Value = 99
	if again := Sample07(); again.Value == nil || *again.Value != 29.9 {
		t.Fatal("Sample07 did not return an independent value")
	}

	skill := ReviewSkill07()
	for _, want := range []string{"lab07-review", "lab07_report", "G1", "G2", "30.0", "禁止自动发送", "人工录入"} {
		if !strings.Contains(skill, want) {
			t.Fatalf("reviewed skill missing %q", want)
		}
	}

	// Malformed tables or rows are rejected without touching the store.
	if _, err := NewLab07("T07", nil, lab.Clock); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("nil table err = %v", err)
	}
	if _, err := NewLab07("T07", &Table{Rows: []Row{{ID: "S1", Values: []string{"S1", "0", "29.5"}}}}, lab.Clock); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("short table err = %v", err)
	}
	bad := *table
	bad.Rows = append([]Row(nil), table.Rows...)
	bad.Rows[0] = Row{ID: "S1", Values: []string{"S1"}}
	if _, err := NewLab07("T07", &bad, lab.Clock); !errors.Is(err, c.ErrInvalid) {
		t.Fatalf("short row err = %v", err)
	}
	bad.Rows[0] = Row{ID: "S1", Values: []string{"S1", "x", "29.5"}}
	if _, err := NewLab07("T07", &bad, lab.Clock); err == nil {
		t.Fatal("bad elapsed accepted")
	}
	bad.Rows[0] = Row{ID: "S1", Values: []string{"S1", "0", "x"}}
	if _, err := NewLab07("T07", &bad, lab.Clock); err == nil {
		t.Fatal("bad temperature accepted")
	}
}
