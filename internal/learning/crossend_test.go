package learning

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

type crossEndFixture struct {
	Version int `json:"version"`
	CaseA   struct {
		Task     string   `json:"task"`
		ASources []string `json:"aSources"`
		AG2      struct {
			Conclusion   string   `json:"conclusion"`
			Triggers     []string `json:"triggers"`
			Evidence     []string `json:"evidence"`
			Missing      []string `json:"missing"`
			NotTriggered []string `json:"notTriggered"`
		} `json:"aG2"`
		AG1 struct {
			Conclusion string `json:"conclusion"`
		} `json:"aG1"`
		ExportRows []string `json:"exportRows"`
		BOnlyGuide string   `json:"bOnlyGuide"`
		BSources   []string `json:"bSources"`
		BSlice     []struct {
			SampleID string  `json:"sample_id"`
			Elapsed  int64   `json:"elapsed_s"`
			Value    float64 `json:"value"`
		} `json:"bSlice"`
		BG1 struct {
			Conclusion string `json:"conclusion"`
		} `json:"bG1"`
		BCannotRead []string `json:"bCannotRead"`
	} `json:"caseA"`
	CaseB struct {
		Correction struct {
			Sample            string  `json:"sample"`
			Before            float64 `json:"before"`
			After             float64 `json:"after"`
			Revision          int     `json:"revision"`
			PreviousRevision  int     `json:"previousRevision"`
			PreviousTriggered bool    `json:"previousTriggered"`
			CurrentConclusion string  `json:"currentConclusion"`
			PreviousS3        float64 `json:"previousS3"`
			CurrentS3         float64 `json:"currentS3"`
		} `json:"correction"`
		Reject struct {
			Revision   int `json:"revision"`
			Rejections int `json:"rejections"`
		} `json:"reject"`
		MissingGuide  string `json:"missingGuide"`
		GuideMismatch string `json:"guideMismatch"`
	} `json:"caseB"`
}

// TestCrossEndLab07Acceptance covers the P1-owned semantics of the cross-end
// lab script in docs/plan/lab/README.md (case A: A holds G2+G1, B only G1 and
// the approved S2/S3 slice; case B: S3 correction, rejection, expiry, guide
// removal). It deliberately does NOT claim host transport/pairing/workbench
// (P4/P2): those remain to be wired and verified in the backend integration.
func TestCrossEndLab07Acceptance(t *testing.T) {
	rawFixture, err := os.ReadFile("testdata/crossend_lab07.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx crossEndFixture
	if err := json.Unmarshal(rawFixture, &fx); err != nil {
		t.Fatal(err)
	}
	if fx.Version != 1 || fx.CaseA.Task != "T07" || fx.CaseA.BOnlyGuide != "G1" {
		t.Fatalf("fixture = %+v", fx)
	}
	ctx := t.Context()
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)

	// ---- A end: G2+G1 + original readings ----
	aStore, lab := fixtureStore(t)
	rawCSV, err := os.ReadFile(filepath.Join(lab.Dir, "readings.csv"))
	if err != nil {
		t.Fatal(err)
	}
	table, err := parseTable(rawCSV)
	if err != nil {
		t.Fatal(err)
	}
	exp, err := NewLab07(fx.CaseA.Task, table, now)
	if err != nil {
		t.Fatal(err)
	}
	rev1 := exp.Current()
	if rev1.Revision != 1 || rev1.TaskID != fx.CaseA.Task || rev1.OriginalRef != "readings.csv@1" {
		t.Fatalf("A rev1 = %+v", rev1)
	}
	sources, err := aStore.Search(ctx, lab.Owner, c.SearchQuery{Collection: "lab-07", Current: "G2", Compare: []string{"G1"}, Text: "触发条件"})
	if err != nil || len(sources) != 2 || sources[0].Source != fx.CaseA.ASources[0] || sources[1].Source != fx.CaseA.ASources[1] {
		t.Fatalf("A sources = %+v err=%v", sources, err)
	}
	g1Rule, err := LabRule("G1")
	if err != nil {
		t.Fatal(err)
	}
	g1Eval, err := Evaluate(g1Rule, rev1.Readings)
	if err != nil {
		t.Fatal(err)
	}
	if len(g1Eval.Triggers) != 0 || g1Eval.Conclusion != fx.CaseA.AG1.Conclusion {
		t.Fatalf("A G1 comparison = %+v", g1Eval)
	}
	evG2 := rev1.Evaluation
	if evG2.Conclusion != fx.CaseA.AG2.Conclusion || len(evG2.Triggers) != 1 ||
		evG2.Triggers[0].SampleID != fx.CaseA.AG2.Triggers[0] ||
		strings.Join(evG2.Triggers[0].Evidence, ",") != strings.Join(fx.CaseA.AG2.Evidence, ",") ||
		strings.Join(evG2.Missing, ",") != strings.Join(fx.CaseA.AG2.Missing, ",") {
		t.Fatalf("A G2 evaluation = %+v", evG2)
	}
	aStates := map[string]RowResult{}
	for _, row := range evG2.Rows {
		aStates[row.Reading.SampleID] = row
	}
	for _, id := range fx.CaseA.AG2.NotTriggered {
		if aStates[id].State != RowNoTrigger {
			t.Fatalf("A %s state = %q, want no-trigger", id, aStates[id].State)
		}
	}
	if aStates["S4"].State != RowMissing {
		t.Fatalf("A S4 = %+v", aStates["S4"])
	}
	// A's approved slice is exactly the reviewed export, no private columns or other rows.
	exportSel := exportSelection()
	if strings.Join(fx.CaseA.ExportRows, ",") != "S2,S3" {
		t.Fatalf("fixture export rows = %v", fx.CaseA.ExportRows)
	}
	exportSel.Rows = fx.CaseA.ExportRows
	exported, err := aStore.Export(ctx, lab.Owner, exportSel)
	if err != nil {
		t.Fatalf("A export: %v", err)
	}
	if !bytes.Equal(exported.Content, lab.Approved) {
		t.Fatalf("A export = %q, want approved.csv", exported.Content)
	}
	for _, secret := range []string{"LOCAL_ONLY_", "private_note", "S1", "S4", "S5", "S6"} {
		if bytes.Contains(exported.Content, []byte(secret)) {
			t.Fatalf("A export leaked %q: %q", secret, exported.Content)
		}
	}

	// ---- B end: only G1, no original table; reviews the approved S2/S3 slice ----
	bStore := NewStore(Config{ID: "lab-07", Owner: "B"})
	bOwner := c.Principal{Subject: "B", Node: "B/reviewer", TaskID: "T-B", Audience: Audience}
	g1Bytes, err := os.ReadFile(filepath.Join(lab.Dir, "guide-v1.md"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bStore.Index(ctx, bOwner, IndexSpec{DocID: "guide", Revision: "G1", Kind: KindGuide, Content: g1Bytes, MakeCurrent: true}); err != nil {
		t.Fatalf("B index G1: %v", err)
	}
	bSources, err := bStore.Search(ctx, bOwner, c.SearchQuery{Collection: "lab-07", Current: "G1", Text: "触发条件"})
	if err != nil || len(bSources) != 1 || bSources[0].Source != fx.CaseA.BSources[0] {
		t.Fatalf("B sources = %+v err=%v", bSources, err)
	}
	// B cannot use G2 or A's full table; A's G2 citation does not resolve on B.
	if _, err := bStore.Search(ctx, bOwner, c.SearchQuery{Collection: "lab-07", Current: "G2", Text: "触发条件"}); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("B G2 search err = %v, want ErrNotFound", err)
	}
	aG2Citation := sources[0]
	if _, err := bStore.ResolveCitation(ctx, bOwner, aG2Citation); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("B resolved A's G2 citation: %v", err)
	}
	if _, err := bStore.Export(ctx, bOwner, exportSelection()); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("B exported without readings: %v", err)
	}
	// B receives only the approved slice bytes (S2/S3) and evaluates with G1.
	sliceTable, err := parseTable(lab.Approved)
	if err != nil {
		t.Fatal(err)
	}
	if len(sliceTable.Rows) != len(fx.CaseA.BSlice) {
		t.Fatalf("B slice rows = %d, want %d", len(sliceTable.Rows), len(fx.CaseA.BSlice))
	}
	bReadings := make([]c.Reading, 0, len(sliceTable.Rows))
	for i, row := range sliceTable.Rows {
		want := fx.CaseA.BSlice[i]
		if row.ID != want.SampleID || len(row.Values) < 3 {
			t.Fatalf("B slice row %d = %+v, want %s", i, row, want.SampleID)
		}
		elapsed, err := strconv.ParseInt(row.Values[1], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		value, err := strconv.ParseFloat(row.Values[2], 64)
		if err != nil {
			t.Fatal(err)
		}
		if elapsed != want.Elapsed || value != want.Value {
			t.Fatalf("B slice row %d = %d/%v, want %d/%v", i, elapsed, value, want.Elapsed, want.Value)
		}
		v := value
		bReadings = append(bReadings, c.Reading{Source: "approved.csv", SampleID: row.ID, ElapsedSeconds: elapsed, Value: &v, Unit: "°C", Quality: "valid", Revision: 1})
	}
	bEval, err := Evaluate(g1Rule, bReadings)
	if err != nil {
		t.Fatal(err)
	}
	if bEval.Conclusion != fx.CaseA.BG1.Conclusion || len(bEval.Triggers) != 0 || len(bEval.Missing) != 0 {
		t.Fatalf("B G1 slice = %+v", bEval)
	}
	bExp, err := NewExperiment("T-B", g1Rule, "approved.csv@1", bReadings, now)
	if err != nil {
		t.Fatal(err)
	}
	if bExp.Current().Revision != 1 || bExp.Current().Evaluation.Conclusion != fx.CaseA.BG1.Conclusion || bExp.Basis("G1").State != BasisCurrent {
		t.Fatalf("B report = %+v basis=%+v", bExp.Current(), bExp.Basis("G1"))
	}
	if bExp.Basis("G2").State != BasisMismatch {
		t.Fatalf("B basis for G2 = %+v, want mismatch", bExp.Basis("G2"))
	}

	// ---- Case B: A accepts S3=29.9 with a fresh confirmation ----
	conf := Confirmation{TaskID: fx.CaseA.Task, GuideRevision: "G2", SampleID: "S3", ConfirmedUntil: now.Add(5 * time.Minute)}
	corr := Correction{Reading: Sample07(), Confirmation: conf, Note: "用户确认 S3=29.9 °C"}
	rev2, err := exp.Correct(corr, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("A correct: %v", err)
	}
	cb := fx.CaseB.Correction
	if rev2.Revision != cb.Revision || rev2.Supersedes != cb.PreviousRevision || rev2.Evaluation.Conclusion != cb.CurrentConclusion ||
		len(rev2.Evaluation.Triggers) != 0 || len(rev2.Changes) != 1 || len(rev2.Corrections) != 1 {
		t.Fatalf("A rev2 = %+v", rev2)
	}
	if rev2.Readings[2].SampleID != cb.Sample || rev2.Readings[2].Value == nil || *rev2.Readings[2].Value != cb.CurrentS3 ||
		rev2.Changes[0].Before.Value == nil || *rev2.Changes[0].Before.Value != cb.Before ||
		rev2.Changes[0].After.Value == nil || *rev2.Changes[0].After.Value != cb.After {
		t.Fatalf("A rev2 S3 change = %+v rows=%+v", rev2.Changes, rev2.Readings[2])
	}
	old := exp.Reports[0]
	if old.Revision != cb.PreviousRevision || old.SupersededBy != rev2.Revision || len(old.Evaluation.Triggers) != 1 ||
		(old.Evaluation.Triggers[0].SampleID == "S3") != cb.PreviousTriggered || old.Readings[2].Value == nil ||
		*old.Readings[2].Value != cb.PreviousS3 {
		t.Fatalf("A old report = %+v", old)
	}
	if exp.Current().Revision != rev2.Revision || exp.Basis("G2").State != BasisCurrent {
		t.Fatalf("A current/basis = %+v / %+v", exp.Current().Revision, exp.Basis("G2"))
	}

	// Reject branch: audit only, original report stays effective.
	rejExp, err := NewLab07(fx.CaseA.Task, table, now)
	if err != nil {
		t.Fatal(err)
	}
	rejExp.Reject(corr, now.Add(time.Minute), "用户拒绝")
	if cur := rejExp.Current(); cur.Revision != fx.CaseB.Reject.Revision || len(rejExp.Rejected) != fx.CaseB.Reject.Rejections ||
		len(cur.Changes) != 0 || len(cur.Corrections) != 0 || len(cur.Evaluation.Triggers) != 1 {
		t.Fatalf("reject branch = current %+v rejected=%d", cur, len(rejExp.Rejected))
	}

	// Expired, mismatched and stale confirmations/readings leave the report untouched.
	for _, tc := range []struct {
		name string
		now  time.Time
		corr Correction
		want error
	}{
		{"expired-equal-deadline", now.Add(5 * time.Minute), corr, ErrExpiredConfirmation},
		{"expired-past-deadline", now.Add(6 * time.Minute), corr, ErrExpiredConfirmation},
		{"wrong-task", now.Add(time.Minute), Correction{Reading: Sample07(), Confirmation: Confirmation{TaskID: "T-other", GuideRevision: "G2", SampleID: "S3", ConfirmedUntil: now.Add(5 * time.Minute)}}, ErrConfirmationMismatch},
		{"wrong-guide", now.Add(time.Minute), Correction{Reading: Sample07(), Confirmation: Confirmation{TaskID: fx.CaseA.Task, GuideRevision: "G1", SampleID: "S3", ConfirmedUntil: now.Add(5 * time.Minute)}}, ErrConfirmationMismatch},
		{"wrong-sample", now.Add(time.Minute), Correction{Reading: Sample07(), Confirmation: Confirmation{TaskID: fx.CaseA.Task, GuideRevision: "G2", SampleID: "S2", ConfirmedUntil: now.Add(5 * time.Minute)}}, ErrConfirmationMismatch},
		{"stale-revision", now.Add(time.Minute), corr, ErrStaleReading},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh, err := NewLab07(fx.CaseA.Task, table, now)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == ErrStaleReading {
				// The accepted experiment is already at rev2; the old revision 2 sample is stale.
				if _, err := exp.Correct(tc.corr, tc.now); !errors.Is(err, tc.want) {
					t.Fatalf("err = %v, want %v", err, tc.want)
				}
				if exp.Current().Revision != rev2.Revision {
					t.Fatalf("stale correction changed current revision: %d", exp.Current().Revision)
				}
				return
			}
			if _, err := fresh.Correct(tc.corr, tc.now); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if fresh.Current().Revision != 1 || len(fresh.Reports) != 1 || len(fresh.Rejected) != 0 {
				t.Fatalf("failed correction changed report: rev=%d reports=%d", fresh.Current().Revision, len(fresh.Reports))
			}
		})
	}

	// ---- A/B copies: JSON survives transfer/restart; only the authorized A copy continues ----
	rawExp, err := json.Marshal(exp)
	if err != nil {
		t.Fatal(err)
	}
	var copied Experiment
	if err := json.Unmarshal(rawExp, &copied); err != nil {
		t.Fatal(err)
	}
	if copied.TaskID != exp.TaskID || len(copied.Reports) != 2 || copied.Current().Revision != rev2.Revision ||
		copied.Reports[0].SupersededBy != rev2.Revision || len(copied.Rejected) != 0 {
		t.Fatalf("copied experiment = %+v", copied.Current())
	}
	next := Sample07()
	next.Revision = 3
	v := 30.3
	next.Value = &v
	nextConf := Confirmation{TaskID: fx.CaseA.Task, GuideRevision: "G2", SampleID: "S3", ConfirmedUntil: now.Add(10 * time.Minute)}
	if _, err := copied.Correct(Correction{Reading: next, Confirmation: nextConf}, now.Add(2*time.Minute)); err != nil {
		t.Fatalf("copied end continue: %v", err)
	}
	if copied.Current().Revision != 3 || len(copied.Current().Evaluation.Triggers) != 1 ||
		exp.Current().Revision != rev2.Revision {
		t.Fatalf("copy continuation leaked into source: copy=%d source=%d", copied.Current().Revision, exp.Current().Revision)
	}

	// Removing G2 leaves A without a current basis; G1/cache must not be used as fallback.
	if err := aStore.Remove(ctx, lab.Owner, "G2"); err != nil {
		t.Fatal(err)
	}
	if _, err := aStore.Search(ctx, lab.Owner, c.SearchQuery{Collection: "lab-07", Current: "G2", Text: "触发条件"}); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("A G2 after removal err = %v, want ErrNotFound", err)
	}
	if basis := exp.Basis(""); basis.State != fx.CaseB.MissingGuide {
		t.Fatalf("A missing basis = %+v, want %s", basis, fx.CaseB.MissingGuide)
	}
	if basis := exp.Basis("G1"); basis.State != fx.CaseB.GuideMismatch {
		t.Fatalf("A G1 basis = %+v, want %s", basis, fx.CaseB.GuideMismatch)
	}
	// B's own G1 remains available locally, but that does not give A a fallback or B G2 access.
	if _, err := bStore.Search(ctx, bOwner, c.SearchQuery{Collection: "lab-07", Current: "G1", Text: "触发条件"}); err != nil {
		t.Fatalf("B G1 after A removal: %v", err)
	}
	if _, err := bStore.Search(ctx, bOwner, c.SearchQuery{Collection: "lab-07", Current: "G2", Text: "触发条件"}); !errors.Is(err, c.ErrNotFound) {
		t.Fatalf("B G2 after A removal err = %v, want ErrNotFound", err)
	}
}
