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
	for _, want := range []string{"lab07-review", "lab07_report", "G1", "G2", "30.0", "禁止自动发送", "人工录入",
		"采样周期", "推断", "G2 才明确", "S5", "S6", "异常", "不自动换算", "从报告读取", "过期操作"} {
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

// TestLab07TeachingEvidence locks the P1 side of the five teaching decisions
// (P4 #6, 2026-12-26): report-driven guide/point/unit, S5/S6 reasons, retained
// triggers with abnormal rows, and abnormal rows never stitching evidence.
func TestLab07TeachingEvidence(t *testing.T) {
	_, lab := fixtureStore(t)
	raw, err := os.ReadFile(filepath.Join(lab.Dir, "readings.csv"))
	if err != nil {
		t.Fatal(err)
	}
	table, err := parseTable(raw)
	if err != nil {
		t.Fatal(err)
	}
	exp, err := NewLab07("T07", table, lab.Clock)
	if err != nil {
		t.Fatal(err)
	}
	rep := exp.Current()
	if rep.Rule.GuideRevision != "G2" || rep.Rule.Section != "2.1" || rep.Rule.Unit != "°C" {
		t.Fatalf("report rule fields = %+v", rep.Rule)
	}
	byID := map[string]RowResult{}
	for _, row := range rep.Evaluation.Rows {
		byID[row.Reading.SampleID] = row
	}
	if byID["S4"].State != RowMissing || !strings.Contains(byID["S4"].Reason, "no interpolation") {
		t.Fatalf("S4 row = %+v", byID["S4"])
	}
	if byID["S5"].State != RowNoTrigger || !strings.Contains(byID["S5"].Reason, "need 2") {
		t.Fatalf("S5 requires the second consecutive point: %+v", byID["S5"])
	}
	if byID["S6"].State != RowNoTrigger || !strings.Contains(byID["S6"].Reason, "does not satisfy") {
		t.Fatalf("S6 row = %+v", byID["S6"])
	}
	if len(rep.Evaluation.Triggers) != 1 || rep.Evaluation.Triggers[0].SampleID != "S3" ||
		strings.Join(rep.Evaluation.Triggers[0].Evidence, ",") != "S2,S3" {
		t.Fatalf("baseline triggers = %+v", rep.Evaluation.Triggers)
	}

	// S5 becomes a unit-conflict (blocking) row and S6 alone passes the
	// threshold: the S3 trigger must remain, S5 must not enter evidence, and S6
	// must not be stitched across the abnormal row.
	rule, err := LabRule("G2")
	if err != nil {
		t.Fatal(err)
	}
	readings := append([]c.Reading(nil), exp.Original...)
	readings[4].Unit = "°F"
	v := 31.0
	readings[5].Value = &v
	eval, err := Evaluate(rule, readings)
	if err != nil {
		t.Fatal(err)
	}
	if len(eval.Triggers) != 1 || eval.Triggers[0].SampleID != "S3" || strings.Join(eval.Triggers[0].Evidence, ",") != "S2,S3" {
		t.Fatalf("trigger lost with abnormal row: %+v", eval.Triggers)
	}
	if eval.Conclusion != ConclusionTriggered {
		t.Fatalf("conclusion with trigger+blocking = %q", eval.Conclusion)
	}
	if len(eval.Blocking) != 1 || eval.Blocking[0].SampleID != "S5" || !strings.Contains(eval.Blocking[0].Reason, "no conversion") {
		t.Fatalf("blocking = %+v", eval.Blocking)
	}
	if len(eval.Missing) != 1 || eval.Missing[0] != "S4" {
		t.Fatalf("missing = %v", eval.Missing)
	}
	got := map[string]RowResult{}
	for _, row := range eval.Rows {
		got[row.Reading.SampleID] = row
	}
	if got["S5"].State != RowUnitConflict || !strings.Contains(got["S5"].Reason, "°F") {
		t.Fatalf("S5 row = %+v", got["S5"])
	}
	if got["S6"].State != RowNoTrigger || !strings.Contains(got["S6"].Reason, "need 2") {
		t.Fatalf("S6 must not stitch across abnormal S5: %+v", got["S6"])
	}
	for _, evidence := range eval.Triggers[0].Evidence {
		if evidence == "S5" || evidence == "S6" {
			t.Fatalf("abnormal/S6 sample in trigger evidence: %v", eval.Triggers[0].Evidence)
		}
	}

	// The G1 comparison uses the same table and stays strict.
	g1, err := LabRule("G1")
	if err != nil {
		t.Fatal(err)
	}
	cmp, err := Evaluate(g1, exp.Original)
	if err != nil || len(cmp.Triggers) != 0 || cmp.Conclusion != ConclusionNoTrigger {
		t.Fatalf("G1 comparison = %+v err=%v", cmp, err)
	}
}
