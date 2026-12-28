package learning

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/contracts"
)

// Experiment 07 reading verification and correction (P1, issue #6).
//
// The host selects the current guide, its section and the student-confirmed
// threshold parameters, then passes original contracts.Reading rows. P1 checks
// the whole table (never a search top-3), produces a serializable report with
// row-level evidence, and applies confirmed revisions while retaining every
// earlier report. P1 does not parse natural language, assign persistent IDs,
// store the ledger, freeze outgoing steps, or authorize/transmit anything:
// those belong to the host (P4/P2/P3) according to docs/plan/handoff.md.

const (
	ConclusionTriggered   = "triggered"
	ConclusionNoTrigger   = "no-trigger"
	ConclusionNeedsReview = "needs-review"

	RowTrigger      = "trigger"
	RowNoTrigger    = "no-trigger"
	RowMissing      = "missing"
	RowGap          = "gap"
	RowUnitConflict = "unit-conflict"
	RowUnusable     = "unusable"

	BasisCurrent      = "current"
	BasisMismatch     = "mismatch"
	BasisNoCurrent    = "missing-current-guide"
	manualDevice      = "manual"
	manualSource      = "manual-entry"
	originalCSVSource = "readings.csv"
)

var (
	ErrInvalidRule          = errors.New("invalid experiment rule")
	ErrInvalidReading       = errors.New("invalid experiment reading")
	ErrExpiredConfirmation  = errors.New("confirmation expired")
	ErrConfirmationMismatch = errors.New("confirmation does not match task, guide or sample")
	ErrUnknownSample        = errors.New("unknown sample")
	ErrStaleReading         = errors.New("reading revision does not advance")
	ErrUnitConflict         = errors.New("unit conflict")
	ErrElapsedMismatch      = errors.New("correction elapsed time differs from the sample")
	ErrNoValue              = errors.New("correction has no value")
	ErrNonFinite            = errors.New("reading value is not finite")
	ErrQuality              = errors.New("correction quality is not valid")
	ErrSource               = errors.New("reading source or device is missing or inconsistent")
)

// Rule is the structured rule the host assembles from the current guide, an
// explicit section reference and the student's confirmation. LabRule returns
// the fixed G1/G2 fixtures for tests and the teaching samples only.
type Rule struct {
	GuideRevision      string  `json:"guideRevision"`
	Section            string  `json:"section"`
	Operator           string  `json:"operator"` // ">=", ">", "<=", "<"
	Threshold          float64 `json:"threshold"`
	Unit               string  `json:"unit"`
	Consecutive        int     `json:"consecutive"`
	MaxIntervalSeconds int64   `json:"maxIntervalSeconds"`
}

func (r Rule) validate() error {
	if strings.TrimSpace(r.GuideRevision) == "" || strings.TrimSpace(r.Section) == "" || strings.TrimSpace(r.Unit) == "" {
		return fmt.Errorf("%w: guide revision, section and unit are required", ErrInvalidRule)
	}
	switch r.Operator {
	case ">=", ">", "<=", "<":
	default:
		return fmt.Errorf("%w: unsupported operator %q", ErrInvalidRule, r.Operator)
	}
	if math.IsNaN(r.Threshold) || math.IsInf(r.Threshold, 0) {
		return fmt.Errorf("%w: threshold must be finite", ErrInvalidRule)
	}
	if r.Consecutive < 1 {
		return fmt.Errorf("%w: consecutive count must be at least 1", ErrInvalidRule)
	}
	if r.MaxIntervalSeconds <= 0 {
		return fmt.Errorf("%w: max interval must be positive", ErrInvalidRule)
	}
	return nil
}

func (r Rule) passes(v float64) bool {
	switch r.Operator {
	case ">=":
		return v >= r.Threshold
	case ">":
		return v > r.Threshold
	case "<=":
		return v <= r.Threshold
	case "<":
		return v < r.Threshold
	}
	return false
}

// LabRule returns the fixed G1/G2 parameters used by the teaching fixtures.
// Production callers pass the Rule assembled by the host; no natural language
// is parsed here.
func LabRule(revision string) (Rule, error) {
	base := Rule{Section: "2.1", Threshold: 30.0, Unit: "°C", Consecutive: 2, MaxIntervalSeconds: 10}
	switch revision {
	case "G1":
		base.GuideRevision, base.Operator = "G1", ">"
		return base, nil
	case "G2":
		base.GuideRevision, base.Operator = "G2", ">="
		return base, nil
	default:
		return Rule{}, fmt.Errorf("%w: no fixture rule for guide %q", ErrInvalidRule, revision)
	}
}

// RowResult is one row of the full-table check with its effective reading.
type RowResult struct {
	Reading contracts.Reading `json:"reading"`
	State   string            `json:"state"`
	Reason  string            `json:"reason,omitempty"`
}

// Trigger records a rule hit with the evidence sample IDs (the trailing
// Consecutive samples that satisfy the rule).
type Trigger struct {
	SampleID       string   `json:"sampleId"`
	ElapsedSeconds int64    `json:"elapsedSeconds"`
	Evidence       []string `json:"evidence"`
}

// Gap records a continuity break (non-increasing time or interval > rule).
type Gap struct {
	After         string `json:"after"`
	Before        string `json:"before"`
	AfterElapsed  int64  `json:"afterElapsed"`
	BeforeElapsed int64  `json:"beforeElapsed"`
	Reason        string `json:"reason"`
}

// BlockingIssue records a row that must be reviewed (unit conflict, unusable
// quality or a non-finite value). Values are never silently converted.
type BlockingIssue struct {
	SampleID string `json:"sampleId"`
	Reason   string `json:"reason"`
}

// Evaluation is the serializable full-table result.
type Evaluation struct {
	Rule       Rule            `json:"rule"`
	Rows       []RowResult     `json:"rows"`
	Triggers   []Trigger       `json:"triggers"`
	Missing    []string        `json:"missing"`
	Gaps       []Gap           `json:"gaps"`
	Blocking   []BlockingIssue `json:"blocking"`
	Conclusion string          `json:"conclusion"`
}

// Evaluate checks every reading in elapsed order. A nil Value or quality
// "missing" is a missing measurement (never interpolated); a zero value is a
// real measurement. Unit conflicts and unusable rows are reported in Blocking
// and reset continuity; nothing is converted. Triggers use the trailing
// Consecutive samples of a run of passing readings, so G2's two-point rule
// triggers at the second sample and again at a third consecutive passing one.
func Evaluate(rule Rule, readings []contracts.Reading) (Evaluation, error) {
	if err := rule.validate(); err != nil {
		return Evaluation{}, err
	}
	eval := Evaluation{
		Rule: rule, Rows: []RowResult{}, Triggers: []Trigger{},
		Missing: []string{}, Gaps: []Gap{}, Blocking: []BlockingIssue{},
	}
	if len(readings) == 0 {
		return Evaluation{}, fmt.Errorf("%w: no readings", ErrInvalidReading)
	}
	seen := make(map[string]bool, len(readings))
	for _, r := range readings {
		if strings.TrimSpace(r.SampleID) == "" {
			return Evaluation{}, fmt.Errorf("%w: empty sample id", ErrInvalidReading)
		}
		if seen[r.SampleID] {
			return Evaluation{}, fmt.Errorf("%w: duplicate sample id %q", ErrInvalidReading, r.SampleID)
		}
		seen[r.SampleID] = true
		if r.SampledAt != nil {
			if _, err := r.SampledAt.MarshalJSON(); err != nil {
				return Evaluation{}, fmt.Errorf("%w: invalid sample timestamp", ErrInvalidReading)
			}
		}
		if r.ElapsedSeconds < 0 {
			return Evaluation{}, fmt.Errorf("%w: %s has negative elapsed seconds", ErrInvalidReading, r.SampleID)
		}
		if r.Revision == 0 {
			return Evaluation{}, fmt.Errorf("%w: %s has no revision", ErrInvalidReading, r.SampleID)
		}
	}
	ordered := cloneReadings(readings)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].ElapsedSeconds < ordered[j].ElapsedSeconds
	})

	// Keep the fixture's 30.0 spelling without rounding more precise rules.
	threshold := strconv.FormatFloat(rule.Threshold, 'f', -1, 64)
	if !strings.Contains(threshold, ".") {
		threshold += ".0"
	}
	var prev contracts.Reading
	hasPrev := false
	var run []contracts.Reading // consecutive usable passing readings
	for _, r := range ordered {
		row := RowResult{Reading: cloneReading(r)}
		// Keep the original quality classification, but never hand a non-JSON
		// float to the report ledger (including missing and suspect samples).
		if r.Value != nil && (math.IsNaN(*r.Value) || math.IsInf(*r.Value, 0)) {
			row.Reading.Value = nil
		}
		switch {
		case r.Value == nil || r.Quality == "missing":
			row.State = RowMissing
			row.Reason = "missing value; continuity reset; no interpolation"
			eval.Missing = append(eval.Missing, r.SampleID)
			run = nil
			hasPrev = false
		case r.Quality != "" && r.Quality != "valid":
			row.State = RowUnusable
			row.Reason = fmt.Sprintf("quality %q is not valid; continuity reset", r.Quality)
			eval.Blocking = append(eval.Blocking, BlockingIssue{SampleID: r.SampleID, Reason: row.Reason})
			run = nil
			hasPrev = false
		case math.IsNaN(*r.Value) || math.IsInf(*r.Value, 0):
			row.State = RowUnusable
			row.Reason = "non-finite value; continuity reset"
			eval.Blocking = append(eval.Blocking, BlockingIssue{SampleID: r.SampleID, Reason: row.Reason})
			run = nil
			hasPrev = false
		case r.Unit != rule.Unit:
			row.State = RowUnitConflict
			row.Reason = fmt.Sprintf("unit %q != rule unit %q; no conversion, review required", r.Unit, rule.Unit)
			eval.Blocking = append(eval.Blocking, BlockingIssue{SampleID: r.SampleID, Reason: row.Reason})
			run = nil
			hasPrev = false
		default:
			pass := rule.passes(*r.Value)
			gapReason := ""
			if hasPrev {
				diff := r.ElapsedSeconds - prev.ElapsedSeconds
				switch {
				case diff <= 0:
					gapReason = "elapsed time does not advance; continuity reset"
					eval.Gaps = append(eval.Gaps, Gap{After: prev.SampleID, Before: r.SampleID, AfterElapsed: prev.ElapsedSeconds, BeforeElapsed: r.ElapsedSeconds, Reason: "non-increasing elapsed"})
					run = nil
				case diff > rule.MaxIntervalSeconds:
					gapReason = fmt.Sprintf("interval %ds > %ds; continuity reset", diff, rule.MaxIntervalSeconds)
					eval.Gaps = append(eval.Gaps, Gap{After: prev.SampleID, Before: r.SampleID, AfterElapsed: prev.ElapsedSeconds, BeforeElapsed: r.ElapsedSeconds, Reason: gapReason})
					run = nil
				}
			}
			switch {
			case !pass:
				run = nil
				row.State = RowNoTrigger
				row.Reason = fmt.Sprintf("value does not satisfy %s %s", rule.Operator, threshold)
				if gapReason != "" {
					row.State, row.Reason = RowGap, gapReason
				}
			default:
				run = append(run, cloneReading(r))
				if len(run) >= rule.Consecutive {
					ids := make([]string, 0, rule.Consecutive)
					for _, item := range run[len(run)-rule.Consecutive:] {
						ids = append(ids, item.SampleID)
					}
					row.State = RowTrigger
					row.Reason = fmt.Sprintf("%d consecutive samples satisfy %s %s", rule.Consecutive, rule.Operator, threshold)
					if gapReason != "" {
						row.Reason += "; continuity reset before this run"
					}
					eval.Triggers = append(eval.Triggers, Trigger{SampleID: r.SampleID, ElapsedSeconds: r.ElapsedSeconds, Evidence: ids})
				} else if gapReason != "" {
					row.State, row.Reason = RowGap, gapReason
				} else {
					row.State = RowNoTrigger
					row.Reason = fmt.Sprintf("run of %d passing samples, need %d", len(run), rule.Consecutive)
				}
			}
			prev = cloneReading(r)
			hasPrev = true
		}
		eval.Rows = append(eval.Rows, row)
	}

	switch {
	case len(eval.Triggers) > 0:
		eval.Conclusion = ConclusionTriggered
	case len(eval.Blocking) > 0:
		eval.Conclusion = ConclusionNeedsReview
	default:
		eval.Conclusion = ConclusionNoTrigger
	}
	return eval, nil
}

// Confirmation is the host's bounded confirmation record. The host binds the
// task, guide revision, target sample and correction content, and invalidates
// old confirmations when any binding changes; P1 checks the stated fields and
// requires the deadline to be strictly after the injected now.
type Confirmation struct {
	TaskID         string    `json:"taskId"`
	GuideRevision  string    `json:"guideRevision"`
	SampleID       string    `json:"sampleId"`
	ConfirmedUntil time.Time `json:"confirmedUntil"`
}

// Correction is one confirmed reading revision.
type Correction struct {
	Reading      contracts.Reading `json:"reading"`
	Confirmation Confirmation      `json:"confirmation"`
	Note         string            `json:"note,omitempty"`
}

// Change records the before/after evidence for one accepted correction.
type Change struct {
	SampleID string            `json:"sampleId"`
	Before   contracts.Reading `json:"before"`
	After    contracts.Reading `json:"after"`
}

// Rejection records a declined correction for audit; it never creates a new
// effective report revision.
type Rejection struct {
	Correction Correction `json:"correction"`
	Reason     string     `json:"reason"`
	At         time.Time  `json:"at"`
}

// Report is one immutable, JSON-serializable report revision. The host assigns
// a persistent ID, digest, ledger entries and receipts; P1 supplies the local
// revision, previous-version reference, rule/source references, conclusion,
// row-level evidence, gaps and changes.
type Report struct {
	TaskID       string              `json:"taskId"`
	OriginalRef  string              `json:"originalRef"`
	Rule         Rule                `json:"rule"`
	Revision     int                 `json:"revision"`
	Supersedes   int                 `json:"supersedes,omitempty"`
	SupersededBy int                 `json:"supersededBy,omitempty"`
	Readings     []contracts.Reading `json:"readings"`
	Changes      []Change            `json:"changes"`
	Corrections  []Correction        `json:"corrections"`
	Evaluation   Evaluation          `json:"evaluation"`
	CreatedAt    time.Time           `json:"createdAt"`
}

// Basis reports whether the report's guide is still the current guide.
type Basis struct {
	State        string `json:"state"`
	ReportGuide  string `json:"reportGuide"`
	CurrentGuide string `json:"currentGuide,omitempty"`
	Message      string `json:"message,omitempty"`
}

// Experiment retains the original readings, every report revision and declined
// corrections. Host callers serialize access to one task's experiment.
type Experiment struct {
	TaskID      string              `json:"taskId"`
	OriginalRef string              `json:"originalRef"`
	Original    []contracts.Reading `json:"original"`
	Reports     []Report            `json:"reports"`
	Rejected    []Rejection         `json:"rejected"`
}

// NewExperiment validates the original table and confirmed rule, then builds
// report revision 1. Original rows must have unique non-empty sample IDs,
// revision >= 1, finite values and non-negative relative seconds; missing
// values use a nil Value (or quality "missing"). Original rows normally use
// source "readings.csv", unit "°C" from temp_c and revision 1 (docs/plan/lab).
func NewExperiment(taskID string, rule Rule, originalRef string, readings []contracts.Reading, now time.Time) (*Experiment, error) {
	if err := rule.validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(taskID) == "" || strings.TrimSpace(originalRef) == "" {
		return nil, fmt.Errorf("%w: task id and original file reference are required", ErrInvalidReading)
	}
	if len(readings) == 0 {
		return nil, fmt.Errorf("%w: no readings", ErrInvalidReading)
	}
	seen := make(map[string]bool, len(readings))
	for _, r := range readings {
		if strings.TrimSpace(r.SampleID) == "" {
			return nil, fmt.Errorf("%w: empty sample id", ErrInvalidReading)
		}
		if seen[r.SampleID] {
			return nil, fmt.Errorf("%w: duplicate sample id %q", ErrInvalidReading, r.SampleID)
		}
		seen[r.SampleID] = true
		if strings.TrimSpace(r.Source) == "" {
			return nil, fmt.Errorf("%w: %s has no source reference", ErrInvalidReading, r.SampleID)
		}
		if r.ElapsedSeconds < 0 {
			return nil, fmt.Errorf("%w: %s has negative elapsed seconds", ErrInvalidReading, r.SampleID)
		}
		if r.Revision == 0 {
			return nil, fmt.Errorf("%w: %s has no revision", ErrInvalidReading, r.SampleID)
		}
		if r.Value != nil && (math.IsNaN(*r.Value) || math.IsInf(*r.Value, 0)) {
			return nil, fmt.Errorf("%w: %s has a non-finite value", ErrNonFinite, r.SampleID)
		}
	}
	original := cloneReadings(readings)
	eval, err := Evaluate(rule, original)
	if err != nil {
		return nil, err
	}
	report := Report{
		TaskID: taskID, OriginalRef: originalRef, Rule: rule, Revision: 1,
		Readings: cloneReadings(original), Changes: []Change{}, Corrections: []Correction{},
		Evaluation: cloneEvaluation(eval), CreatedAt: now,
	}
	e := &Experiment{TaskID: taskID, OriginalRef: originalRef, Original: original, Rejected: []Rejection{}}
	e.Reports = append(e.Reports, report)
	return e, nil
}

// Current returns a deep copy of the latest report revision.
func (e *Experiment) Current() Report { return cloneReport(e.Reports[len(e.Reports)-1]) }

// Correct validates a confirmed correction and, only on success, appends a new
// report revision and marks the previous one superseded. Every error leaves the
// current report and history untouched. The previous report keeps its original
// readings and trigger evidence; the new report records before/after Changes.
func (e *Experiment) Correct(c Correction, now time.Time) (Report, error) {
	if !c.Confirmation.ConfirmedUntil.After(now) {
		return Report{}, ErrExpiredConfirmation
	}
	cur := e.Reports[len(e.Reports)-1]
	if c.Confirmation.TaskID != e.TaskID || c.Confirmation.GuideRevision != cur.Rule.GuideRevision || c.Confirmation.SampleID != c.Reading.SampleID {
		return Report{}, ErrConfirmationMismatch
	}
	r := cloneReading(c.Reading)
	if err := validateCorrection(r); err != nil {
		return Report{}, err
	}
	if r.Unit != cur.Rule.Unit {
		return Report{}, ErrUnitConflict
	}
	idx := -1
	for i := range cur.Readings {
		if cur.Readings[i].SampleID == r.SampleID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Report{}, ErrUnknownSample
	}
	old := cur.Readings[idx]
	if r.ElapsedSeconds != old.ElapsedSeconds {
		return Report{}, ErrElapsedMismatch
	}
	if r.Revision <= old.Revision {
		return Report{}, ErrStaleReading
	}

	eff := cloneReadings(cur.Readings)
	eff[idx] = cloneReading(r)
	eval, err := Evaluate(cur.Rule, eff)
	if err != nil {
		return Report{}, err
	}
	newRevision := cur.Revision + 1
	changes := append([]Change{}, cloneChanges(cur.Changes)...)
	changes = append(changes, Change{SampleID: r.SampleID, Before: cloneReading(old), After: cloneReading(r)})
	corrections := append([]Correction{}, cloneCorrections(cur.Corrections)...)
	c.Reading = cloneReading(c.Reading)
	corrections = append(corrections, c)

	rep := Report{
		TaskID: e.TaskID, OriginalRef: e.OriginalRef, Rule: cur.Rule,
		Revision: newRevision, Supersedes: cur.Revision,
		Readings: eff, Changes: changes, Corrections: corrections,
		Evaluation: cloneEvaluation(eval), CreatedAt: now,
	}
	e.Reports[len(e.Reports)-1].SupersededBy = newRevision
	e.Reports = append(e.Reports, rep)
	return cloneReport(rep), nil
}

// Reject records a declined correction for audit without changing the current
// report or producing an effective new revision.
func (e *Experiment) Reject(c Correction, now time.Time, reason string) {
	e.Rejected = append(e.Rejected, Rejection{Correction: cloneCorrection(c), Reason: reason, At: now})
}

// Basis compares the report's guide revision with the host's current guide.
// An absent current guide yields missing-current-guide; a different guide
// yields mismatch. P1 never falls back to archived G1 or cached values.
func (e *Experiment) Basis(currentGuide string) Basis {
	rev := e.Reports[len(e.Reports)-1].Rule.GuideRevision
	switch {
	case strings.TrimSpace(currentGuide) == "":
		return Basis{State: BasisNoCurrent, ReportGuide: rev, Message: "no current guide; ask the student to import/select one; do not use archived G1 or cached values"}
	case currentGuide != rev:
		return Basis{State: BasisMismatch, ReportGuide: rev, CurrentGuide: currentGuide, Message: fmt.Sprintf("report uses %s, current guide is %s", rev, currentGuide)}
	default:
		return Basis{State: BasisCurrent, ReportGuide: rev, CurrentGuide: currentGuide}
	}
}

func validateCorrection(r contracts.Reading) error {
	if strings.TrimSpace(r.SampleID) == "" || strings.TrimSpace(r.Unit) == "" {
		return fmt.Errorf("%w: sample id and unit are required", ErrInvalidReading)
	}
	src, dev := strings.TrimSpace(r.Source), strings.TrimSpace(r.Device)
	if src == "" || dev == "" {
		return fmt.Errorf("%w: source and device are required", ErrSource)
	}
	if src == manualSource || dev == manualDevice {
		if src != manualSource || dev != manualDevice {
			return fmt.Errorf("%w: manual corrections require device=%q and source=%q", ErrSource, manualDevice, manualSource)
		}
	}
	if src == originalCSVSource {
		return fmt.Errorf("%w: the original readings file is not a correction source", ErrSource)
	}
	if r.Quality != "valid" {
		return fmt.Errorf("%w: quality is %q", ErrQuality, r.Quality)
	}
	if r.Value == nil {
		return ErrNoValue
	}
	if math.IsNaN(*r.Value) || math.IsInf(*r.Value, 0) {
		return ErrNonFinite
	}
	return nil
}

func cloneReading(r contracts.Reading) contracts.Reading {
	if r.Value != nil {
		v := *r.Value
		r.Value = &v
	}
	if r.SampledAt != nil {
		t := *r.SampledAt
		r.SampledAt = &t
	}
	return r
}

func cloneReadings(in []contracts.Reading) []contracts.Reading {
	out := make([]contracts.Reading, len(in))
	for i, r := range in {
		out[i] = cloneReading(r)
	}
	return out
}

func cloneTriggers(in []Trigger) []Trigger {
	out := make([]Trigger, len(in))
	for i, tr := range in {
		tr.Evidence = append([]string(nil), tr.Evidence...)
		out[i] = tr
	}
	return out
}

func cloneEvaluation(in Evaluation) Evaluation {
	out := in
	out.Rows = make([]RowResult, len(in.Rows))
	for i, row := range in.Rows {
		row.Reading = cloneReading(row.Reading)
		out.Rows[i] = row
	}
	out.Triggers = cloneTriggers(in.Triggers)
	out.Missing = append([]string{}, in.Missing...)
	out.Gaps = append([]Gap{}, in.Gaps...)
	out.Blocking = append([]BlockingIssue{}, in.Blocking...)
	return out
}

func cloneChanges(in []Change) []Change {
	out := make([]Change, len(in))
	for i, ch := range in {
		ch.Before = cloneReading(ch.Before)
		ch.After = cloneReading(ch.After)
		out[i] = ch
	}
	return out
}

func cloneCorrection(c Correction) Correction {
	c.Reading = cloneReading(c.Reading)
	return c
}

func cloneCorrections(in []Correction) []Correction {
	out := make([]Correction, len(in))
	for i, c := range in {
		out[i] = cloneCorrection(c)
	}
	return out
}

func cloneReport(r Report) Report {
	r.Readings = cloneReadings(r.Readings)
	r.Changes = cloneChanges(r.Changes)
	r.Corrections = cloneCorrections(r.Corrections)
	r.Evaluation = cloneEvaluation(r.Evaluation)
	return r
}
