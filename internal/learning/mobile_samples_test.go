package learning

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

type mobileView struct {
	Ready      bool           `json:"ready"`
	Sources    []c.Citation   `json:"sources,omitempty"`
	Task       string         `json:"task"`
	Digest     string         `json:"digest"`
	Current    Report         `json:"current"`
	Previous   *Report        `json:"previous,omitempty"`
	Comparison Evaluation     `json:"comparison"`
	Pending    *mobilePending `json:"pending,omitempty"`
	Rejections int            `json:"rejections"`
}

type mobilePending struct {
	ID        string     `json:"id"`
	Base      string     `json:"base"`
	Candidate Correction `json:"candidate"`
}

type mobilePreview struct {
	ID        string    `json:"id"`
	Recipient string    `json:"recipient"`
	CSV       string    `json:"csv"`
	SHA256    string    `json:"sha256"`
	Until     time.Time `json:"until"`
}

type mobileSampleFixture struct {
	Version int `json:"version"`
	Samples []struct {
		Name    string         `json:"name"`
		Note    string         `json:"note"`
		View    *mobileView    `json:"view,omitempty"`
		Preview *mobilePreview `json:"preview,omitempty"`
	} `json:"samples"`
}

// TestMobileLab07Samples validates the L3 mobile/Android field samples against
// the actual P1 evaluation/version rules and the reviewed lab fixtures.
func TestMobileLab07Samples(t *testing.T) {
	raw, err := os.ReadFile("testdata/mobile_lab07_samples.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc mobileSampleFixture
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != 1 || len(doc.Samples) != 7 {
		t.Fatalf("mobile samples version=%d count=%d", doc.Version, len(doc.Samples))
	}
	g2, _ := LabRule("G2")
	g1, _ := LabRule("G1")
	byName := map[string]int{}
	for i, s := range doc.Samples {
		byName[s.Name] = i
	}
	sample := func(name string) int {
		t.Helper()
		i, ok := byName[name]
		if !ok {
			t.Fatalf("missing sample %q", name)
		}
		return i
	}
	sameJSON := func(label string, got, want any) {
		t.Helper()
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		if string(g) != string(w) {
			t.Fatalf("%s mismatch:\n got %s\nwant %s", label, g, w)
		}
	}

	for _, i := range []int{sample("no-current-guide")} {
		v := doc.Samples[i].View
		if v == nil || v.Ready || v.Task != "" || v.Digest != "" || v.Current.Revision != 0 {
			t.Fatalf("%s: %+v", doc.Samples[i].Name, v)
		}
	}

	for _, name := range []string{"baseline-g2", "accepted-s3-29.9", "pending-s3-29.9", "rejected", "abnormal-unit-conflict-trigger-kept"} {
		s := doc.Samples[sample(name)]
		v := s.View
		if v == nil || !v.Ready || v.Task != "T07" || v.Current.Revision == 0 {
			t.Fatalf("%s: bad view", name)
		}
		if v.Current.Rule != g2 {
			t.Fatalf("%s: rule = %+v", name, v.Current.Rule)
		}
		curEval, err := Evaluate(g2, v.Current.Readings)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		sameJSON(name+"/current-evaluation", v.Current.Evaluation, curEval)
		cmp, err := Evaluate(g1, v.Current.Readings)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		sameJSON(name+"/comparison", v.Comparison, cmp)
		if raw, _ := json.Marshal(v.Current); len(raw) == 0 {
			t.Fatalf("%s: current not serializable", name)
		} else {
			sum := sha256.Sum256(raw)
			if got := hex.EncodeToString(sum[:]); got != v.Digest {
				t.Fatalf("%s: digest = %s, want %s", name, v.Digest, got)
			}
		}
		if len(v.Sources) < 2 || v.Sources[0].Source != "G2/2.1" || v.Sources[1].Source != "G1/2.1" {
			t.Fatalf("%s: sources = %+v", name, v.Sources)
		}
		if v.Previous != nil {
			prevEval, err := Evaluate(g2, v.Previous.Readings)
			if err != nil {
				t.Fatalf("%s previous: %v", name, err)
			}
			sameJSON(name+"/previous-evaluation", v.Previous.Evaluation, prevEval)
		}
	}

	base := doc.Samples[sample("baseline-g2")].View
	if base.Current.Revision != 1 || len(base.Current.Evaluation.Triggers) != 1 ||
		base.Current.Evaluation.Triggers[0].SampleID != "S3" ||
		strings.Join(base.Current.Evaluation.Triggers[0].Evidence, ",") != "S2,S3" ||
		len(base.Current.Evaluation.Missing) != 1 || base.Current.Evaluation.Missing[0] != "S4" ||
		base.Comparison.Conclusion != ConclusionNoTrigger {
		t.Fatalf("baseline triggers/missing/comparison = %+v / %+v", base.Current.Evaluation, base.Comparison)
	}
	states := map[string]RowResult{}
	for _, row := range base.Current.Evaluation.Rows {
		states[row.Reading.SampleID] = row
	}
	if states["S5"].State != RowNoTrigger || !strings.Contains(states["S5"].Reason, "need 2") ||
		states["S6"].State != RowNoTrigger || !strings.Contains(states["S6"].Reason, "does not satisfy") ||
		states["S4"].State != RowMissing {
		t.Fatalf("baseline S4/S5/S6 reasons = %+v %+v %+v", states["S4"], states["S5"], states["S6"])
	}

	accepted := doc.Samples[sample("accepted-s3-29.9")].View
	if accepted.Current.Revision != 2 || accepted.Current.Supersedes != 1 || accepted.Previous == nil ||
		accepted.Previous.Revision != 1 || accepted.Previous.SupersededBy != 2 ||
		len(accepted.Previous.Evaluation.Triggers) != 1 ||
		len(accepted.Current.Evaluation.Triggers) != 0 || len(accepted.Current.Changes) != 1 ||
		len(accepted.Current.Corrections) != 1 || accepted.Current.Readings[2].Value == nil ||
		*accepted.Current.Readings[2].Value != 29.9 || accepted.Previous.Readings[2].Value == nil ||
		*accepted.Previous.Readings[2].Value != 30.2 {
		t.Fatalf("accepted sample = rev %d prev %+v triggers %+v", accepted.Current.Revision, accepted.Previous, accepted.Current.Evaluation.Triggers)
	}

	pending := doc.Samples[sample("pending-s3-29.9")].View
	if pending.Pending == nil || pending.Pending.ID == "" || pending.Pending.Base != pending.Digest ||
		pending.Current.Revision != 1 || pending.Pending.Candidate.Reading.SampleID != "S3" ||
		pending.Pending.Candidate.Reading.Value == nil || *pending.Pending.Candidate.Reading.Value != 29.9 ||
		pending.Pending.Candidate.Confirmation.TaskID != "T07" ||
		pending.Pending.Candidate.Confirmation.GuideRevision != "G2" ||
		pending.Pending.Candidate.Confirmation.SampleID != "S3" ||
		!pending.Pending.Candidate.Confirmation.ConfirmedUntil.After(time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("pending sample = %+v", pending.Pending)
	}
	if len(pending.Current.Changes) != 0 || len(pending.Current.Corrections) != 0 {
		t.Fatal("pending candidate must not be adopted into current")
	}

	rejected := doc.Samples[sample("rejected")].View
	if rejected.Rejections != 1 || rejected.Pending != nil || rejected.Current.Revision != 1 ||
		len(rejected.Current.Changes) != 0 {
		t.Fatalf("rejected sample = %+v", rejected)
	}

	abnormal := doc.Samples[sample("abnormal-unit-conflict-trigger-kept")].View
	ae := abnormal.Current.Evaluation
	if ae.Conclusion != ConclusionTriggered || len(ae.Triggers) != 1 || ae.Triggers[0].SampleID != "S3" ||
		strings.Join(ae.Triggers[0].Evidence, ",") != "S2,S3" || len(ae.Blocking) != 1 ||
		ae.Blocking[0].SampleID != "S5" || !strings.Contains(ae.Blocking[0].Reason, "no conversion") {
		t.Fatalf("abnormal evaluation = %+v", ae)
	}
	for _, e := range ae.Triggers[0].Evidence {
		if e == "S5" || e == "S6" {
			t.Fatalf("abnormal/S6 in evidence: %v", ae.Triggers[0].Evidence)
		}
	}
	astates := map[string]RowResult{}
	for _, row := range ae.Rows {
		astates[row.Reading.SampleID] = row
	}
	if astates["S5"].State != RowUnitConflict || astates["S6"].State != RowNoTrigger ||
		!strings.Contains(astates["S6"].Reason, "need 2") {
		t.Fatalf("abnormal S5/S6 rows = %+v / %+v", astates["S5"], astates["S6"])
	}

	preview := doc.Samples[sample("preview-s2-s3")].Preview
	if preview == nil || preview.ID == "" || preview.Recipient == "" || preview.CSV == "" ||
		!preview.Until.After(time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("preview sample = %+v", preview)
	}
	csvSum := sha256.Sum256([]byte(preview.CSV))
	if hex.EncodeToString(csvSum[:]) != preview.SHA256 ||
		!strings.Contains(preview.CSV, "S2,10,30.0") || !strings.Contains(preview.CSV, "S3,20,30.2") {
		t.Fatalf("preview csv/sha = %q / %s", preview.CSV, preview.SHA256)
	}
	// The baseline preview is the reviewed approved.csv projection.
	approved, err := os.ReadFile(filepath.Join("..", "..", "docs", "plan", "lab", "approved.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if preview.CSV != string(approved) {
		t.Fatalf("baseline preview csv = %q, want approved.csv", preview.CSV)
	}
}
