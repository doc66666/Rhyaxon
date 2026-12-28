package learning_test

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ct "github.com/doc66666/Rhyaxon/internal/contracts/contracttest"
	l "github.com/doc66666/Rhyaxon/internal/learning"
)

func expFloat(v float64) *float64 { return &v }

// expLabInputs builds the original reading rows from docs/plan/lab/readings.csv
// with the conventions P3/P4 confirmed: revision 1, source readings.csv,
// temp_c -> °C, missing S4 empty; private_note never enters the rows.
func expLabInputs(t *testing.T) (ct.Lab, []c.Reading) {
	t.Helper()
	lab := ct.Load(t)
	f, err := os.Open(filepath.Join(lab.Dir, "readings.csv"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rd := csv.NewReader(f)
	header, err := rd.Read()
	if err != nil {
		t.Fatal(err)
	}
	idx := map[string]int{}
	for i, name := range header {
		idx[strings.TrimSpace(name)] = i
	}
	var out []c.Reading
	for {
		rec, err := rd.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		id := strings.TrimSpace(rec[idx["sample_id"]])
		elapsed, err := strconv.ParseInt(strings.TrimSpace(rec[idx["elapsed_s"]]), 10, 64)
		if err != nil {
			t.Fatalf("%s elapsed_s: %v", id, err)
		}
		in := c.Reading{
			SampleID: id, ElapsedSeconds: elapsed, Unit: "°C",
			Source: "readings.csv", Revision: 1, Quality: "missing",
		}
		if raw := strings.TrimSpace(rec[idx["temp_c"]]); raw != "" {
			v, err := strconv.ParseFloat(raw, 64)
			if err != nil {
				t.Fatalf("%s temp_c: %v", id, err)
			}
			in.Value = &v
			in.Quality = "valid"
		}
		out = append(out, in)
	}
	if len(out) != 6 {
		t.Fatalf("lab readings = %d, want 6", len(out))
	}
	return lab, out
}

func expG2(t *testing.T) (ct.Lab, *l.Experiment, time.Time, string) {
	t.Helper()
	lab, orig := expLabInputs(t)
	rule, err := l.LabRule("G2")
	if err != nil {
		t.Fatal(err)
	}
	exp, err := l.NewExperiment(lab.Owner.TaskID, rule, "readings.csv@r1", orig, lab.Clock)
	if err != nil {
		t.Fatal(err)
	}
	return lab, exp, lab.Clock, lab.Owner.TaskID
}

func expConfirmation(task, guide, sample string, now time.Time) l.Confirmation {
	return l.Confirmation{TaskID: task, GuideRevision: guide, SampleID: sample, ConfirmedUntil: now.Add(5 * time.Minute)}
}

func expStates(eval l.Evaluation) map[string]string {
	out := map[string]string{}
	for _, row := range eval.Rows {
		out[row.Reading.SampleID] = row.State
	}
	return out
}

func expTriggerIDs(eval l.Evaluation) []string {
	out := make([]string, 0, len(eval.Triggers))
	for _, tr := range eval.Triggers {
		out = append(out, tr.SampleID)
	}
	return out
}

func expFindRow(t *testing.T, eval l.Evaluation, id string) l.RowResult {
	t.Helper()
	for _, row := range eval.Rows {
		if row.Reading.SampleID == id {
			return row
		}
	}
	t.Fatalf("row %q not found", id)
	return l.RowResult{}
}

func TestExperiment07LabG2AndBasis(t *testing.T) {
	lab, exp, now, task := expG2(t)
	rep := exp.Current()
	if rep.TaskID != task || rep.Revision != 1 || rep.OriginalRef != "readings.csv@r1" {
		t.Fatalf("report header = %+v", rep)
	}
	if rep.Rule.GuideRevision != "G2" || rep.Rule.Section != "2.1" || rep.Rule.Operator != ">=" || rep.Rule.Consecutive != 2 {
		t.Fatalf("rule = %+v", rep.Rule)
	}
	if len(rep.Readings) != 6 || len(rep.Evaluation.Rows) != 6 {
		t.Fatalf("full table not evaluated: readings=%d rows=%d", len(rep.Readings), len(rep.Evaluation.Rows))
	}
	if got := expTriggerIDs(rep.Evaluation); len(got) != 1 || got[0] != "S3" {
		t.Fatalf("triggers = %v", got)
	}
	tr := rep.Evaluation.Triggers[0]
	if tr.ElapsedSeconds != 20 || len(tr.Evidence) != 2 || tr.Evidence[0] != "S2" || tr.Evidence[1] != "S3" {
		t.Fatalf("trigger evidence = %+v", tr)
	}
	if len(rep.Evaluation.Missing) != 1 || rep.Evaluation.Missing[0] != "S4" {
		t.Fatalf("missing = %v", rep.Evaluation.Missing)
	}
	if len(rep.Evaluation.Gaps) != 0 || len(rep.Evaluation.Blocking) != 0 {
		t.Fatalf("unexpected gaps/blocking: %+v %+v", rep.Evaluation.Gaps, rep.Evaluation.Blocking)
	}
	if rep.Evaluation.Conclusion != l.ConclusionTriggered {
		t.Fatalf("conclusion = %q", rep.Evaluation.Conclusion)
	}
	wantStates := map[string]string{"S1": l.RowNoTrigger, "S2": l.RowNoTrigger, "S3": l.RowTrigger, "S4": l.RowMissing, "S5": l.RowNoTrigger, "S6": l.RowNoTrigger}
	gotStates := expStates(rep.Evaluation)
	for id, want := range wantStates {
		if gotStates[id] != want {
			t.Fatalf("%s state = %q, want %q (all=%v)", id, gotStates[id], want, gotStates)
		}
	}
	if exp.Current().Revision != 1 || len(exp.Reports) != 1 {
		t.Fatalf("unexpected revision history")
	}
	// Basis: current, mismatch, missing current guide (never falls back to G1).
	if b := exp.Basis("G2"); b.State != l.BasisCurrent || b.ReportGuide != "G2" {
		t.Fatalf("basis G2 = %+v", b)
	}
	if b := exp.Basis("G1"); b.State != l.BasisMismatch || b.CurrentGuide != "G1" {
		t.Fatalf("basis G1 = %+v", b)
	}
	if b := exp.Basis(""); b.State != l.BasisNoCurrent || !strings.Contains(b.Message, "do not use archived") {
		t.Fatalf("basis empty = %+v", b)
	}
	// Fixture sanity: S4 is missing (nil), S3 is 30.2, units/source/revision follow P3/P4 conventions.
	if lab.Reading.SampleID != "S3" {
		t.Fatalf("lab sensor = %+v", lab.Reading)
	}
	var s4, s3 c.Reading
	for _, r := range exp.Original {
		switch r.SampleID {
		case "S4":
			s4 = r
		case "S3":
			s3 = r
		}
	}
	if s4.Value != nil || s4.Quality != "missing" || s4.Source != "readings.csv" || s4.Revision != 1 || s4.Unit != "°C" {
		t.Fatalf("original S4 = %+v", s4)
	}
	if s3.Value == nil || *s3.Value != 30.2 || s3.SampledAt != nil {
		t.Fatalf("original S3 = %+v", s3)
	}
	_ = now
}

func TestExperiment07LabG1StrictThreshold(t *testing.T) {
	lab, orig := expLabInputs(t)
	rule, err := l.LabRule("G1")
	if err != nil {
		t.Fatal(err)
	}
	exp, err := l.NewExperiment(lab.Owner.TaskID, rule, "readings.csv@r1", orig, lab.Clock)
	if err != nil {
		t.Fatal(err)
	}
	rep := exp.Current()
	if len(rep.Evaluation.Triggers) != 0 || rep.Evaluation.Conclusion != l.ConclusionNoTrigger {
		t.Fatalf("G1 triggers=%v conclusion=%q", rep.Evaluation.Triggers, rep.Evaluation.Conclusion)
	}
	st := expStates(rep.Evaluation)
	for _, id := range []string{"S2", "S3", "S5", "S6"} {
		if st[id] != l.RowNoTrigger {
			t.Fatalf("G1 %s state = %q", id, st[id])
		}
	}
	if st["S4"] != l.RowMissing || len(rep.Evaluation.Missing) != 1 || rep.Evaluation.Missing[0] != "S4" {
		t.Fatalf("G1 missing = %v states=%v", rep.Evaluation.Missing, st)
	}
}

func TestExperiment07CorrectionAcceptedKeepsTwoVersions(t *testing.T) {
	lab, exp, now, task := expG2(t)
	corr := l.Correction{
		Reading:      lab.Reading,
		Confirmation: expConfirmation(task, "G2", "S3", now),
		Note:         "student confirms probe S3=29.9",
	}
	rep2, err := exp.Correct(corr, now)
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Revision != 2 || rep2.Supersedes != 1 || rep2.SupersededBy != 0 {
		t.Fatalf("new report header = %+v", rep2)
	}
	if len(rep2.Evaluation.Triggers) != 0 || rep2.Evaluation.Conclusion != l.ConclusionNoTrigger {
		t.Fatalf("corrected triggers=%v conclusion=%q", rep2.Evaluation.Triggers, rep2.Evaluation.Conclusion)
	}
	if st := expStates(rep2.Evaluation); st["S3"] != l.RowNoTrigger || st["S2"] != l.RowNoTrigger || st["S4"] != l.RowMissing {
		t.Fatalf("corrected states = %v", st)
	}
	if len(rep2.Evaluation.Missing) != 1 || rep2.Evaluation.Missing[0] != "S4" {
		t.Fatalf("corrected missing = %v", rep2.Evaluation.Missing)
	}
	s3 := expFindRow(t, rep2.Evaluation, "S3").Reading
	if s3.Value == nil || *s3.Value != 29.9 || s3.Revision != 2 || s3.Source != "simulated" || s3.Device != "probe-07" || s3.Quality != "valid" {
		t.Fatalf("effective S3 = %+v", s3)
	}
	if len(rep2.Changes) != 1 || len(rep2.Corrections) != 1 {
		t.Fatalf("changes=%d corrections=%d", len(rep2.Changes), len(rep2.Corrections))
	}
	ch := rep2.Changes[0]
	if ch.SampleID != "S3" || ch.Before.Value == nil || *ch.Before.Value != 30.2 || ch.After.Value == nil || *ch.After.Value != 29.9 {
		t.Fatalf("change evidence = %+v", ch)
	}
	if ch.Before.Revision != 1 || ch.After.Revision != 2 || rep2.Corrections[0].Confirmation.SampleID != "S3" {
		t.Fatalf("change provenance = %+v / %+v", ch, rep2.Corrections[0])
	}

	// Old report retains the original value, trigger evidence and evidence rows.
	old := exp.Reports[0]
	if old.SupersededBy != 2 {
		t.Fatalf("old SupersededBy = %d", old.SupersededBy)
	}
	if len(old.Evaluation.Triggers) != 1 || old.Evaluation.Triggers[0].SampleID != "S3" || old.Evaluation.Conclusion != l.ConclusionTriggered {
		t.Fatalf("old evidence lost: %+v", old.Evaluation.Triggers)
	}
	oldS3 := expFindRow(t, old.Evaluation, "S3").Reading
	if oldS3.Value == nil || *oldS3.Value != 30.2 || oldS3.Revision != 1 || old.Evaluation.Rows[2].State != l.RowTrigger {
		t.Fatalf("old S3 changed: %+v", oldS3)
	}
	if len(old.Changes) != 0 || len(old.Corrections) != 0 {
		t.Fatalf("old report unexpectedly has changes")
	}
	// Original table is untouched.
	if exp.Original[2].Value == nil || *exp.Original[2].Value != 30.2 || exp.Original[2].Revision != 1 {
		t.Fatalf("original mutated: %+v", exp.Original[2])
	}
	if len(exp.Reports) != 2 || exp.Current().Revision != 2 {
		t.Fatalf("history = %d current=%d", len(exp.Reports), exp.Current().Revision)
	}
	// A returned report is a deep copy: mutating it must not change the experiment.
	*rep2.Readings[2].Value = 99
	*rep2.Changes[0].After.Value = 88
	if got := exp.Current().Readings[2].Value; got == nil || *got != 29.9 {
		t.Fatalf("returned report aliases experiment: %v", got)
	}
}

func TestExperiment07RefusalAndExpiryKeepReport(t *testing.T) {
	lab, exp, now, task := expG2(t)
	corr := l.Correction{Reading: lab.Reading, Confirmation: expConfirmation(task, "G2", "S3", now)}

	exp.Reject(corr, now, "student declined the probe value")
	if len(exp.Rejected) != 1 || exp.Rejected[0].Reason != "student declined the probe value" || !exp.Rejected[0].At.Equal(now) {
		t.Fatalf("rejected = %+v", exp.Rejected)
	}
	rep := exp.Current()
	if len(exp.Reports) != 1 || rep.Revision != 1 || len(rep.Evaluation.Triggers) != 1 || rep.SupersededBy != 0 {
		t.Fatalf("refusal changed report: reports=%d rev=%d triggers=%v", len(exp.Reports), rep.Revision, rep.Evaluation.Triggers)
	}
	if len(rep.Corrections) != 0 || len(rep.Changes) != 0 {
		t.Fatal("refused correction was applied")
	}

	// Zero, equal-to-now and past deadlines are all rejected; old report stays valid.
	for _, deadline := range []time.Time{{}, now, now.Add(-time.Second)} {
		_, exp2, now2, task2 := expG2(t)
		bad := l.Correction{Reading: lab.Reading, Confirmation: l.Confirmation{
			TaskID: task2, GuideRevision: "G2", SampleID: "S3", ConfirmedUntil: deadline,
		}}
		if _, err := exp2.Correct(bad, now2); !errors.Is(err, l.ErrExpiredConfirmation) {
			t.Fatalf("deadline %v: err=%v, want ErrExpiredConfirmation", deadline, err)
		}
		if len(exp2.Reports) != 1 || exp2.Current().Revision != 1 || len(exp2.Current().Evaluation.Triggers) != 1 || exp2.Reports[0].SupersededBy != 0 {
			t.Fatalf("expired correction changed report (deadline %v)", deadline)
		}
	}

	// A declined correction after an accepted one must not undo or replace the current revision.
	_, exp3, now3, task3 := expG2(t)
	accepted := l.Correction{Reading: lab.Reading, Confirmation: expConfirmation(task3, "G2", "S3", now3)}
	if _, err := exp3.Correct(accepted, now3); err != nil {
		t.Fatal(err)
	}
	exp3.Reject(accepted, now3, "declined later")
	if len(exp3.Reports) != 2 || exp3.Current().Revision != 2 || len(exp3.Current().Evaluation.Triggers) != 0 || len(exp3.Rejected) != 1 {
		t.Fatalf("reject after accept changed current: reports=%d rev=%d rejected=%d", len(exp3.Reports), exp3.Current().Revision, len(exp3.Rejected))
	}
}

func TestExperiment07ConfirmationAndCorrectionValidation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*l.Correction)
		want   error
	}{
		{"task mismatch", func(corr *l.Correction) { corr.Confirmation.TaskID = "T99" }, l.ErrConfirmationMismatch},
		{"guide mismatch", func(corr *l.Correction) { corr.Confirmation.GuideRevision = "G1" }, l.ErrConfirmationMismatch},
		{"sample binding mismatch", func(corr *l.Correction) { corr.Confirmation.SampleID = "S2" }, l.ErrConfirmationMismatch},
		{"stale revision", func(corr *l.Correction) { corr.Reading.Revision = 1 }, l.ErrStaleReading},
		{"elapsed mismatch", func(corr *l.Correction) { corr.Reading.ElapsedSeconds = 21 }, l.ErrElapsedMismatch},
		{"unit conflict", func(corr *l.Correction) { corr.Reading.Unit = "°F" }, l.ErrUnitConflict},
		{"unknown sample", func(corr *l.Correction) {
			corr.Reading.SampleID = "S9"
			corr.Confirmation.SampleID = "S9"
		}, l.ErrUnknownSample},
		{"missing value", func(corr *l.Correction) { corr.Reading.Value = nil }, l.ErrNoValue},
		{"NaN value", func(corr *l.Correction) { corr.Reading.Value = expFloat(math.NaN()) }, l.ErrNonFinite},
		{"Inf value", func(corr *l.Correction) { corr.Reading.Value = expFloat(math.Inf(1)) }, l.ErrNonFinite},
		{"invalid quality", func(corr *l.Correction) { corr.Reading.Quality = "suspect" }, l.ErrQuality},
		{"no source", func(corr *l.Correction) { corr.Reading.Source = "" }, l.ErrSource},
		{"no device", func(corr *l.Correction) { corr.Reading.Device = "" }, l.ErrSource},
		{"manual pair mismatch", func(corr *l.Correction) {
			corr.Reading.Source = "manual-entry"
			corr.Reading.Device = "probe-07"
		}, l.ErrSource},
		{"original file as correction", func(corr *l.Correction) { corr.Reading.Source = "readings.csv" }, l.ErrSource},
		{"empty sample id", func(corr *l.Correction) {
			corr.Reading.SampleID = ""
			corr.Confirmation.SampleID = ""
		}, l.ErrInvalidReading},
		{"empty unit", func(corr *l.Correction) { corr.Reading.Unit = "" }, l.ErrInvalidReading},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lab, exp, now, task := expG2(t)
			corr := l.Correction{Reading: lab.Reading, Confirmation: expConfirmation(task, "G2", "S3", now)}
			tc.mutate(&corr)
			if _, err := exp.Correct(corr, now); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if len(exp.Reports) != 1 || exp.Current().Revision != 1 || exp.Reports[0].SupersededBy != 0 {
				t.Fatalf("rejected correction changed history: reports=%d", len(exp.Reports))
			}
			if len(exp.Reports[0].Evaluation.Triggers) != 1 || exp.Reports[0].Evaluation.Triggers[0].SampleID != "S3" {
				t.Fatalf("rejected correction changed old report evidence")
			}
			if len(exp.Reports[0].Changes) != 0 || len(exp.Reports[0].Corrections) != 0 {
				t.Fatalf("rejected correction left changes")
			}
		})
	}
}

func TestExperiment07ManualCorrectionAndSecondRevision(t *testing.T) {
	lab, exp, now, task := expG2(t)
	manual := lab.Reading
	manual.Device = "manual"
	manual.Source = "manual-entry"
	manual.Revision = 2
	manual.Value = expFloat(29.9)
	sampled := now.Add(-time.Hour)
	manual.SampledAt = &sampled
	manualConf := expConfirmation(task, "G2", "S3", now)
	rep2, err := exp.Correct(l.Correction{Reading: manual, Confirmation: manualConf, Note: "manual entry while probe offline"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Revision != 2 || len(rep2.Evaluation.Triggers) != 0 {
		t.Fatalf("manual 29.9 rev=%d triggers=%+v", rep2.Revision, rep2.Evaluation.Triggers)
	}
	eff := expFindRow(t, rep2.Evaluation, "S3").Reading
	if eff.Source != "manual-entry" || eff.Device != "manual" || eff.SampledAt == nil || !eff.SampledAt.Equal(sampled) {
		t.Fatalf("manual provenance = %+v", eff)
	}

	// A later probe revision 3 with 30.3 restores the S2+S3 trigger.
	again := lab.Reading
	again.Revision = 3
	again.Value = expFloat(30.3)
	rep3, err := exp.Correct(l.Correction{Reading: again, Confirmation: expConfirmation(task, "G2", "S3", now)}, now)
	if err != nil {
		t.Fatal(err)
	}
	if rep3.Revision != 3 || len(rep3.Evaluation.Triggers) != 1 || rep3.Evaluation.Triggers[0].SampleID != "S3" {
		t.Fatalf("rev3 triggers = %+v", rep3.Evaluation.Triggers)
	}
	if len(rep3.Changes) != 2 || len(rep3.Corrections) != 2 {
		t.Fatalf("rev3 history: changes=%d corrections=%d", len(rep3.Changes), len(rep3.Corrections))
	}
	if rep3.Changes[0].Before.Value == nil || *rep3.Changes[0].Before.Value != 30.2 || rep3.Changes[1].Before.Value == nil || *rep3.Changes[1].Before.Value != 29.9 || *rep3.Changes[1].After.Value != 30.3 {
		t.Fatalf("rev3 change chain = %+v", rep3.Changes)
	}
	if exp.Reports[0].SupersededBy != 2 || exp.Reports[1].SupersededBy != 3 {
		t.Fatalf("version chain = %d/%d", exp.Reports[0].SupersededBy, exp.Reports[1].SupersededBy)
	}
	// The superseded manual revision still carries its own evidence.
	if oldS3 := expFindRow(t, exp.Reports[1].Evaluation, "S3").Reading; oldS3.Source != "manual-entry" || oldS3.Value == nil || *oldS3.Value != 29.9 {
		t.Fatalf("rev2 evidence lost: %+v", oldS3)
	}
	if exp.Original[2].Value == nil || *exp.Original[2].Value != 30.2 {
		t.Fatal("original S3 mutated")
	}
}

func TestExperiment07IntervalsGapsMissingAndConsecutive(t *testing.T) {
	g2, err := l.LabRule("G2")
	if err != nil {
		t.Fatal(err)
	}
	row := func(id string, elapsed int64, v *float64) c.Reading {
		quality := "missing"
		if v != nil {
			quality = "valid"
		}
		return c.Reading{SampleID: id, ElapsedSeconds: elapsed, Value: v, Unit: "°C", Source: "readings.csv", Revision: 1, Quality: quality}
	}

	// Interval > 10s and missing values reset continuity; later adjacent pairs trigger again.
	eval, err := l.Evaluate(g2, []c.Reading{
		row("A", 0, expFloat(30.1)), row("B", 10, expFloat(30.2)), row("C", 20, expFloat(30.3)),
		row("D", 40, expFloat(30.4)), row("E", 50, nil), row("F", 60, expFloat(30.5)), row("G", 70, expFloat(30.6)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(expTriggerIDs(eval), ","); got != "B,C,G" {
		t.Fatalf("triggers = %s, want B,C,G", got)
	}
	if len(eval.Gaps) != 1 || eval.Gaps[0].After != "C" || eval.Gaps[0].Before != "D" || !strings.Contains(eval.Gaps[0].Reason, "> 10s") {
		t.Fatalf("gaps = %+v", eval.Gaps)
	}
	if len(eval.Missing) != 1 || eval.Missing[0] != "E" {
		t.Fatalf("missing = %v", eval.Missing)
	}
	st := expStates(eval)
	if st["D"] != l.RowGap || st["E"] != l.RowMissing || st["F"] != l.RowNoTrigger || st["G"] != l.RowTrigger {
		t.Fatalf("states = %v", st)
	}
	if !strings.Contains(expFindRow(t, eval, "D").Reason, "interval 20s > 10s") {
		t.Fatalf("D reason = %q", expFindRow(t, eval, "D").Reason)
	}

	// Non-increasing elapsed time also breaks continuity; the next adjacent pair may trigger.
	eval, err = l.Evaluate(g2, []c.Reading{
		row("A", 0, expFloat(30.1)), row("B", 0, expFloat(30.2)), row("C", 10, expFloat(30.3)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(expTriggerIDs(eval), ","); got != "C" {
		t.Fatalf("non-increasing triggers = %s", got)
	}
	if len(eval.Gaps) != 1 || eval.Gaps[0].After != "A" || eval.Gaps[0].Before != "B" || !strings.Contains(eval.Gaps[0].Reason, "non-increasing") {
		t.Fatalf("non-increasing gaps = %+v", eval.Gaps)
	}
	if expStates(eval)["B"] != l.RowGap {
		t.Fatalf("B state = %q", expStates(eval)["B"])
	}

	// Consecutive is honoured: a 3-sample rule triggers at the 3rd, and again at the 4th if contiguous.
	three := g2
	three.Consecutive = 3
	eval, err = l.Evaluate(three, []c.Reading{
		row("A", 0, expFloat(30.1)), row("B", 10, expFloat(30.2)), row("C", 20, expFloat(30.3)),
		row("D", 40, expFloat(30.4)), row("E", 50, expFloat(30.5)), row("F", 60, expFloat(30.6)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(expTriggerIDs(eval), ","); got != "C,F" {
		t.Fatalf("consecutive=3 triggers = %s, want C,F", got)
	}
	if got := strings.Join(eval.Triggers[0].Evidence, ","); got != "A,B,C" {
		t.Fatalf("C evidence = %s", got)
	}
	if got := strings.Join(eval.Triggers[1].Evidence, ","); got != "D,E,F" {
		t.Fatalf("F evidence = %s", got)
	}

	// An interval break on a non-passing sample is still a gap (not a threshold miss).
	eval, err = l.Evaluate(g2, []c.Reading{
		row("A", 0, expFloat(30.1)), row("B", 15, expFloat(29.0)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(eval.Triggers) != 0 || len(eval.Gaps) != 1 || expStates(eval)["B"] != l.RowGap || expStates(eval)["A"] != l.RowNoTrigger {
		t.Fatalf("gap+below eval = %+v", eval)
	}

	// Consecutive=1: a single passing sample triggers even when the previous interval broke.
	one := g2
	one.Consecutive = 1
	eval, err = l.Evaluate(one, []c.Reading{
		row("A", 0, expFloat(30.1)), row("B", 15, expFloat(30.2)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(expTriggerIDs(eval), ","); got != "A,B" {
		t.Fatalf("consecutive=1 triggers = %s, want A,B", got)
	}
	if !strings.Contains(expFindRow(t, eval, "B").Reason, "continuity reset before this run") {
		t.Fatalf("consecutive=1 B reason = %q", expFindRow(t, eval, "B").Reason)
	}

	// A real zero is a valid measurement, not missing.
	eval, err = l.Evaluate(g2, []c.Reading{
		row("Z", 0, expFloat(0)), row("B", 10, expFloat(30.1)), row("C", 20, expFloat(30.2)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(eval.Missing) != 0 {
		t.Fatalf("zero treated as missing: %v", eval.Missing)
	}
	if expStates(eval)["Z"] != l.RowNoTrigger || strings.Join(expTriggerIDs(eval), ",") != "C" {
		t.Fatalf("zero states=%v triggers=%v", expStates(eval), expTriggerIDs(eval))
	}
}

func TestExperiment07UnitConflictAndBlocking(t *testing.T) {
	g2, err := l.LabRule("G2")
	if err != nil {
		t.Fatal(err)
	}
	row := func(id string, elapsed int64, value float64) c.Reading {
		return c.Reading{SampleID: id, ElapsedSeconds: elapsed, Value: expFloat(value), Unit: "°C", Source: "readings.csv", Revision: 1, Quality: "valid"}
	}

	// Unit conflict row is blocking; surrounding valid pairs still evaluate.
	bad := row("C", 20, 30.3)
	bad.Unit = "°F"
	eval, err := l.Evaluate(g2, []c.Reading{row("A", 0, 30.1), row("B", 10, 30.2), bad, row("D", 30, 30.4)})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(expTriggerIDs(eval), ","); got != "B" {
		t.Fatalf("triggers = %s, want B", got)
	}
	if len(eval.Blocking) != 1 || eval.Blocking[0].SampleID != "C" || !strings.Contains(eval.Blocking[0].Reason, "no conversion") {
		t.Fatalf("blocking = %+v", eval.Blocking)
	}
	cRow := expFindRow(t, eval, "C")
	if cRow.State != l.RowUnitConflict || !strings.Contains(cRow.Reason, "°F") {
		t.Fatalf("C row = %+v", cRow)
	}
	if eval.Conclusion != l.ConclusionTriggered {
		t.Fatalf("conclusion with trigger+blocking = %q", eval.Conclusion)
	}

	// Unit conflict as the only problem: no trigger, conclusion needs review.
	bad2 := row("B", 10, 30.2)
	bad2.Unit = "°F"
	eval, err = l.Evaluate(g2, []c.Reading{row("A", 0, 30.1), bad2})
	if err != nil {
		t.Fatal(err)
	}
	if len(eval.Triggers) != 0 || eval.Conclusion != l.ConclusionNeedsReview || len(eval.Blocking) != 1 || expStates(eval)["B"] != l.RowUnitConflict {
		t.Fatalf("blocking-only eval = %+v", eval)
	}

	// A non-valid quality is unusable, blocking and never counts as a passing sample.
	suspect := row("B", 10, 30.2)
	suspect.Quality = "suspect"
	eval, err = l.Evaluate(g2, []c.Reading{row("A", 0, 30.1), suspect, row("C", 20, 30.3), row("D", 30, 30.4)})
	if err != nil {
		t.Fatal(err)
	}
	if expStates(eval)["B"] != l.RowUnusable || len(eval.Blocking) != 1 || eval.Blocking[0].SampleID != "B" {
		t.Fatalf("suspect row = %+v blocking=%+v", expStates(eval), eval.Blocking)
	}
	if got := strings.Join(expTriggerIDs(eval), ","); got != "D" {
		t.Fatalf("suspect triggers = %s, want D (C,D)", got)
	}
}

func TestExperiment07RuleAndInputValidation(t *testing.T) {
	g2, _ := l.LabRule("G2")
	if _, err := l.LabRule("G3"); !errors.Is(err, l.ErrInvalidRule) {
		t.Fatalf("LabRule(G3) err = %v", err)
	}
	badRules := []struct {
		name   string
		mutate func(*l.Rule)
	}{
		{"empty guide", func(r *l.Rule) { r.GuideRevision = "" }},
		{"empty section", func(r *l.Rule) { r.Section = "" }},
		{"empty unit", func(r *l.Rule) { r.Unit = "" }},
		{"bad operator", func(r *l.Rule) { r.Operator = "==" }},
		{"zero consecutive", func(r *l.Rule) { r.Consecutive = 0 }},
		{"zero interval", func(r *l.Rule) { r.MaxIntervalSeconds = 0 }},
		{"NaN threshold", func(r *l.Rule) { r.Threshold = math.NaN() }},
		{"Inf threshold", func(r *l.Rule) { r.Threshold = math.Inf(-1) }},
	}
	for _, tc := range badRules {
		t.Run(tc.name, func(t *testing.T) {
			r := g2
			tc.mutate(&r)
			if _, err := l.Evaluate(r, nil); !errors.Is(err, l.ErrInvalidRule) {
				t.Fatalf("Evaluate err = %v, want ErrInvalidRule", err)
			}
		})
	}

	lab, orig := expLabInputs(t)
	now := lab.Clock
	task := lab.Owner.TaskID
	if _, err := l.NewExperiment("", g2, "readings.csv@r1", orig, now); !errors.Is(err, l.ErrInvalidReading) {
		t.Fatalf("empty task err = %v", err)
	}
	if _, err := l.NewExperiment(task, g2, "", orig, now); !errors.Is(err, l.ErrInvalidReading) {
		t.Fatalf("empty originalRef err = %v", err)
	}
	if _, err := l.NewExperiment(task, g2, "readings.csv@r1", nil, now); !errors.Is(err, l.ErrInvalidReading) {
		t.Fatalf("no readings err = %v", err)
	}

	cloneOrig := func() []c.Reading {
		out := make([]c.Reading, len(orig))
		for i, r := range orig {
			cp := r
			if r.Value != nil {
				v := *r.Value
				cp.Value = &v
			}
			out[i] = cp
		}
		return out
	}
	badInputs := []struct {
		name   string
		mutate func([]c.Reading) []c.Reading
		want   error
	}{
		{"duplicate sample id", func(in []c.Reading) []c.Reading { return append(in, in[0]) }, l.ErrInvalidReading},
		{"empty sample id", func(in []c.Reading) []c.Reading { in[0].SampleID = " "; return in }, l.ErrInvalidReading},
		{"empty source", func(in []c.Reading) []c.Reading { in[0].Source = " "; return in }, l.ErrInvalidReading},
		{"negative elapsed", func(in []c.Reading) []c.Reading { in[0].ElapsedSeconds = -1; return in }, l.ErrInvalidReading},
		{"zero revision", func(in []c.Reading) []c.Reading { in[0].Revision = 0; return in }, l.ErrInvalidReading},
		{"non-finite value", func(in []c.Reading) []c.Reading { in[0].Value = expFloat(math.Inf(1)); return in }, l.ErrNonFinite},
	}
	for _, tc := range badInputs {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := l.NewExperiment(task, g2, "readings.csv@r1", tc.mutate(cloneOrig()), now); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
	// Evaluate itself rejects ambiguous row identity when called directly.
	if _, err := l.Evaluate(g2, []c.Reading{
		{SampleID: "A", ElapsedSeconds: 0, Value: expFloat(30.1), Unit: "°C", Source: "readings.csv", Revision: 1, Quality: "valid"},
		{SampleID: "A", ElapsedSeconds: 10, Value: expFloat(30.2), Unit: "°C", Source: "readings.csv", Revision: 1, Quality: "valid"},
	}); !errors.Is(err, l.ErrInvalidReading) {
		t.Fatalf("duplicate Evaluate err = %v", err)
	}
	if _, err := l.Evaluate(g2, []c.Reading{
		{SampleID: " ", ElapsedSeconds: 0, Value: expFloat(30.1), Unit: "°C", Source: "readings.csv", Revision: 1, Quality: "valid"},
	}); !errors.Is(err, l.ErrInvalidReading) {
		t.Fatalf("empty-id Evaluate err = %v", err)
	}
	if _, err := l.Evaluate(g2, nil); !errors.Is(err, l.ErrInvalidReading) {
		t.Fatalf("empty Evaluate err = %v", err)
	}
	for _, bad := range []c.Reading{
		{SampleID: "A", ElapsedSeconds: -1, Value: expFloat(30.1), Unit: "°C", Source: "readings.csv", Revision: 1, Quality: "valid"},
		{SampleID: "A", ElapsedSeconds: 0, Value: expFloat(30.1), Unit: "°C", Source: "readings.csv", Revision: 0, Quality: "valid"},
	} {
		if _, err := l.Evaluate(g2, []c.Reading{bad}); !errors.Is(err, l.ErrInvalidReading) {
			t.Fatalf("bad Evaluate row %+v err = %v", bad, err)
		}
	}
	// NewExperiment propagates an invalid rule.
	badRule := g2
	badRule.Operator = "=="
	if _, err := l.NewExperiment(task, badRule, "readings.csv@r1", orig, now); !errors.Is(err, l.ErrInvalidRule) {
		t.Fatalf("NewExperiment bad rule err = %v", err)
	}

	// Direct Evaluate treats a non-finite row as unusable/blocking, never as a passing value.
	eval, err := l.Evaluate(g2, []c.Reading{
		{SampleID: "A", ElapsedSeconds: 0, Value: expFloat(math.NaN()), Unit: "°C", Source: "readings.csv", Revision: 1, Quality: "valid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if expStates(eval)["A"] != l.RowUnusable || len(eval.Blocking) != 1 || eval.Conclusion != l.ConclusionNeedsReview {
		t.Fatalf("non-finite eval = %+v", eval)
	}

	// Operators "<=" and "<" are supported (G1/G2 use ">" / ">=").
	mk := func(id string, elapsed int64, v float64) c.Reading {
		return c.Reading{SampleID: id, ElapsedSeconds: elapsed, Value: expFloat(v), Unit: "°C", Source: "readings.csv", Revision: 1, Quality: "valid"}
	}
	for _, tc := range []struct {
		op      string
		values  [2]float64
		trigger bool
	}{
		{"<=", [2]float64{30.0, 30.0}, true},
		{"<", [2]float64{29.9, 29.9}, true},
		{"<", [2]float64{29.9, 30.0}, false},
	} {
		r := g2
		r.Operator = tc.op
		eval, err := l.Evaluate(r, []c.Reading{mk("A", 0, tc.values[0]), mk("B", 10, tc.values[1])})
		if err != nil {
			t.Fatalf("operator %s: %v", tc.op, err)
		}
		if got := len(eval.Triggers) == 1; got != tc.trigger {
			t.Fatalf("operator %s values %v: triggered=%v, want %v", tc.op, tc.values, got, tc.trigger)
		}
	}
}

func TestExperiment07ImmutabilityAndSerialization(t *testing.T) {
	lab, orig := expLabInputs(t)
	rule, _ := l.LabRule("G2")
	now := lab.Clock
	task := lab.Owner.TaskID
	exp, err := l.NewExperiment(task, rule, "readings.csv@r1", orig, now)
	if err != nil {
		t.Fatal(err)
	}
	// Mutating caller inputs after construction must not change the experiment.
	*orig[2].Value = 99
	orig[3].Quality = "suspect"
	if exp.Original[2].Value == nil || *exp.Original[2].Value != 30.2 {
		t.Fatalf("NewExperiment aliases caller readings: %+v", exp.Original[2])
	}
	if exp.Current().OriginalRef != "readings.csv@r1" || exp.Current().Evaluation.Conclusion != l.ConclusionTriggered {
		t.Fatalf("report after caller mutation = %+v", exp.Current())
	}

	corr := l.Correction{Reading: lab.Reading, Confirmation: expConfirmation(task, "G2", "S3", now), Note: "confirm S3=29.9"}
	if _, err := exp.Correct(corr, now); err != nil {
		t.Fatal(err)
	}
	// Mutating the correction input after acceptance must not change stored history.
	*corr.Reading.Value = 55
	foundS3 := false
	for _, r := range exp.Current().Readings {
		if r.SampleID == "S3" {
			foundS3 = true
			if r.Value == nil || *r.Value != 29.9 {
				t.Fatalf("stored correction aliases caller input: %+v", r)
			}
		}
	}
	if !foundS3 {
		t.Fatal("S3 missing from current readings")
	}

	oldJSON, err := json.Marshal(exp.Reports[0])
	if err != nil {
		t.Fatal(err)
	}
	newJSON, err := json.Marshal(exp.Current())
	if err != nil {
		t.Fatal(err)
	}
	oldText, newText := string(oldJSON), string(newJSON)
	for _, want := range []string{`"taskId":"T07"`, `"originalRef":"readings.csv@r1"`, `"revision":1`, `"sampleId":"S3"`, `"value":30.2`, `"triggered"`} {
		if !strings.Contains(oldText, want) {
			t.Fatalf("old report JSON missing %s: %s", want, oldText)
		}
	}
	for _, want := range []string{`"revision":2`, `"supersedes":1`, `"value":29.9`, `"no-trigger"`, `"probe-07"`, `"simulated"`, `"before"`, `"after"`, `"value":30.2`, `"confirmedUntil"`} {
		if !strings.Contains(newText, want) {
			t.Fatalf("new report JSON missing %s: %s", want, newText)
		}
	}
	var roundTrip l.Report
	if err := json.Unmarshal(newJSON, &roundTrip); err != nil {
		t.Fatal(err)
	}
	if roundTrip.Revision != 2 || roundTrip.TaskID != "T07" || len(roundTrip.Readings) != 6 || roundTrip.Evaluation.Conclusion != l.ConclusionNoTrigger || len(roundTrip.Changes) != 1 {
		t.Fatalf("round-trip report = %+v", roundTrip)
	}
	var generic map[string]any
	if err := json.Unmarshal(oldJSON, &generic); err != nil {
		t.Fatal(err)
	}
	if _, ok := generic["evaluation"]; !ok {
		t.Fatalf("generic report missing evaluation: %v", generic)
	}
}

func TestExperiment07ZeroCorrectionAccepted(t *testing.T) {
	lab, exp, now, task := expG2(t)
	zero := lab.Reading
	zero.Revision = 2
	zero.Value = expFloat(0)
	rep, err := exp.Correct(l.Correction{Reading: zero, Confirmation: expConfirmation(task, "G2", "S3", now)}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Evaluation.Triggers) != 0 {
		t.Fatalf("zero correction triggers = %+v", rep.Evaluation.Triggers)
	}
	s3 := expFindRow(t, rep.Evaluation, "S3")
	if s3.Reading.Value == nil || *s3.Reading.Value != 0 || s3.State != l.RowNoTrigger {
		t.Fatalf("zero correction row = %+v", s3)
	}
	if len(rep.Evaluation.Missing) != 1 || rep.Evaluation.Missing[0] != "S4" {
		t.Fatalf("zero correction treated as missing: %v", rep.Evaluation.Missing)
	}
	if rep.Changes[0].After.Value == nil || *rep.Changes[0].After.Value != 0 {
		t.Fatalf("zero change evidence = %+v", rep.Changes[0])
	}
}
