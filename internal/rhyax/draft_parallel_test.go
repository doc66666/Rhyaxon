package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func TestMalformedProgressRetriesOnlyJudgement(t *testing.T) {
	var calls, tools atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var r struct {
			Tools    []json.RawMessage
			Messages []wireMessage
		}
		if err := json.NewDecoder(req.Body).Decode(&r); err != nil {
			t.Error(err)
		}
		switch calls.Add(1) {
		case 1:
			fmt.Fprint(w, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"one","type":"function","function":{"name":"read_file","arguments":"{}"}}]}}]}`)
		case 2:
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": wireMessage{Role: "assistant", Content: `{"action":"done","criteria":"not an array"}`}}}})
		case 3:
			evidence := 0
			for _, m := range r.Messages {
				if m.Role == "tool" && m.Content == "recorded" {
					evidence++
				}
			}
			if len(r.Tools) != 0 || evidence != 1 {
				t.Error("tools or evidence repeated", len(r.Tools), evidence)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": wireMessage{Role: "assistant", Content: `{"action":"dispatch","step":"check remaining requirement"}`}}}})
		default:
			t.Error("unexpected retry")
		}
	}))
	defer srv.Close()
	m, err := NewChatModel(srv.URL, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	msg, err := m.Generate(t.Context(), Input{Role: "review", Acceptance: true, Inspect: true, Tool: func(context.Context, functionCall) (string, error) {
		tools.Add(1)
		return "recorded", nil
	}})
	d, ok := parseProgress(msg)
	if err != nil || !ok || d.Action != "dispatch" || calls.Load() != 3 || tools.Load() != 1 {
		t.Fatal(msg, err, calls.Load(), tools.Load())
	}
}

func TestRepeatedAssertionReviewNeverOverridesLock(t *testing.T) {
	e, _ := start(t, "")
	e.mu.Lock()
	defer e.mu.Unlock()
	bad := &workspace.Verification{Build: "pass", Test: "fail", FailedTests: []string{"TestEqual"}, Output: "hidden debug log"}
	a := &Acceptance{Auto: true, Latest: bad, Plan: &Blueprint{SuiteHash: "fixed", Cases: []TestSpec{{Name: "TestEqual", Expect: "reject equal"}, {Name: "TestOther"}}}}
	r := &Relay{Phase: "review", Round: 2, Acceptance: a, History: []RoundReceipt{{Check: bad}, {Check: bad}}}
	tm := &Timer{ID: "T1", Goal: "equality is allowed", Relay: r}
	e.state.Timers = []*Timer{tm}
	rows := r.repeatedFailedCases()
	if len(rows) != 1 || rows[0].Name != "TestEqual" {
		t.Fatal(rows)
	}
	r.History[0].Check = &workspace.Verification{Build: "fail", Test: "compile-fail", FailedTests: bad.FailedTests}
	if len(r.repeatedFailedCases()) != 0 {
		t.Fatal("counted a build failure as a failed assertion")
	}
	r.History[0].Check = bad
	j := &job{ctx: t.Context(), review: true, key: tm.ID, reviewRules: e.requirements(tm), repeatedCases: rows}
	actor := &Engine{model: draftModel(func(in Input) (string, error) {
		if in.Role != "case-audit" || strings.Contains(in.Goal, "hidden debug") || strings.Contains(in.Goal, "TestOther") {
			t.Fatal(in.Role, in.Goal)
		}
		return `{"ok":false,"problem":"contradicts original boundary"}`, nil
	})}
	out, err := actor.infer(j, Input{Role: "review"})
	if err != nil || j.contradiction == "" || out != j.contradiction {
		t.Fatal(j.contradiction, out, err)
	}
	e.reviewed(j, out, err)
	if !r.Paused || !strings.Contains(r.Reason, "contradicts original boundary") || a.Plan.SuiteHash != "fixed" || a.Latest.Passed() || len(r.Assignments) > 0 {
		t.Fatal(r.Reason)
	}
}

type draftModel func(Input) (string, error)

func TestOnlyBrokenContractIsReissued(t *testing.T) {
	const slot = `package slot;type Remaining struct{ Count int };func Remaining()Remaining{panic("TODO")}`
	const quote = `package quote;import "project.local/slot";func Current()slot.Remaining{panic("TODO")}`
	const fixed = `package slot;type Remaining struct{ Count int };func Available()Remaining{panic("TODO")}`
	initial := &Blueprint{Modules: []Module{{Name: "slot", Purpose: "capacity", Contract: slot}, {Name: "quote", Purpose: "quote", Contract: quote}}}
	diagnostic := "slot\\stub.go:3:6: Remaining redeclared in this block\n\tslot\\stub.go:2:6: other declaration of Remaining"
	if initial.localContractError(diagnostic) != "slot" {
		t.Fatal("failed to isolate Windows diagnostic")
	}
	for _, problem := range []string{"slot/stub.go:2:3: undefined: other", "other/stub.go:1:1: A redeclared", diagnostic + "\nquote/stub.go:1:1: B redeclared", "import cycle not allowed"} {
		if initial.localContractError(problem) != "" {
			t.Fatalf("accepted %q", problem)
		}
	}
	var stages []string
	model := draftModel(func(in Input) (string, error) {
		stages = append(stages, in.Role)
		switch in.Role {
		case "design":
			b, err := json.Marshal(initial)
			return string(b), err
		case "repair-contract":
			var req struct {
				RepairModule   string
				PreviousDesign Blueprint
			}
			if err := json.Unmarshal([]byte(in.Goal), &req); err != nil || req.RepairModule != "slot" || len(req.PreviousDesign.Modules) != 2 {
				t.Fatal(in.Goal)
			}
			b, err := json.Marshal(Module{Name: "slot", Purpose: "unexpected", Contract: fixed})
			return string(b), err
		case "cases":
			var req struct{ Design Blueprint }
			if err := json.Unmarshal([]byte(in.Goal), &req); err != nil || len(req.Design.Modules) != 2 || req.Design.Modules[0].Purpose != "capacity" || req.Design.Modules[0].Contract != fixed || req.Design.Modules[1] != initial.Modules[1] || strings.Contains(in.Goal, "redeclared") {
				t.Fatal(in.Goal)
			}
			return `{"cases":[{"name":"TestCurrent","kind":"integration","covers":["R1"],"expect":"same capacity"}]}`, nil
		case "testgen":
			if !in.fastWriter {
				t.Fatal("contract repair incorrectly disabled fast first render")
			}
			return `package acceptance;import ("testing";"project.local/slot";"project.local/quote");func TestCurrent(t *testing.T){if slot.Available()!=quote.Current(){t.Fatal()}}`, nil
		case "spec-audit":
			return `{"ok":true}`, nil
		default:
			return "", fmt.Errorf("unexpected %s", in.Role)
		}
	})
	e := &Engine{model: model, changed: make(chan struct{})}
	e.state.Timers = []*Timer{{ID: "T1", Relay: &Relay{Acceptance: &Acceptance{}}}}
	v := &verificationJob{required: []Criterion{{ID: "R1", Text: "same remaining capacity"}}}
	_, err := e.design(&job{key: "T1", ctx: t.Context(), verify: v}, &Usage{})
	if err != nil || strings.Join(stages, ",") != "design,repair-contract,cases,testgen,spec-audit" || v.plan == nil || v.plan.SuiteHash == "" {
		t.Fatal(err, stages)
	}
	for _, bad := range []string{`{"name":"quote","contract":"package quote"}`, `{"name":"slot","contract":"package slot;func Extra(){return}"}`} {
		if _, err := initial.repairedContract("slot", bad); err == nil {
			t.Fatal("unexpected contract accepted")
		}
	}
	initial.SuiteHash = "frozen"
	if _, err := initial.repairedContract("slot", `{"name":"slot","contract":"package slot"}`); err == nil {
		t.Fatal("frozen plan edited")
	}
}

func (draftModel) Name() string                                           { return "draft-fixture" }
func (f draftModel) Generate(_ context.Context, in Input) (string, error) { return f(in) }

// The first planner rejects an incomplete skeleton before writing any test.
// A later compatible expansion must recompile and be reviewed afresh, even
// after the raw source is reused. No external model is called by this test.
func TestDraftContractReplanStillRequiresNewAudit(t *testing.T) {
	modules := []Module{
		{Name: "left", Purpose: "fixture", Contract: `package left;func Value()int{panic("stub")}`},
		{Name: "right", Purpose: "fixture", Contract: `package right;func Value()int{panic("stub")}`},
		{Name: "total", Purpose: "fixture", Contract: `package total;func Value()int{panic("stub")}`},
	}
	src := `package acceptance
	import ("testing";"project.local/left";"project.local/right";"project.local/total")
`
	var cases []TestSpec
	for i, kind := range []string{"normal", "normal", "boundary", "boundary", "invalid", "invalid", "integration", "integration"} {
		name := fmt.Sprintf("TestSum%d", i)
		cases = append(cases, TestSpec{Name: name, Kind: kind, Covers: []string{"R1"}, Expect: "equal totals"})
		src += "func " + name + "(t *testing.T){if left.Value()+right.Value()!=total.Value(){t.Fatal()}}\n"
	}
	var stages []string
	var first string
	var designs, matrices, audits int
	model := draftModel(func(in Input) (string, error) {
		stages = append(stages, in.Role)
		switch in.Role {
		case "design":
			designs++
			if designs == 2 && !strings.Contains(in.Goal, "missing data") {
				t.Fatal(in.Goal)
			}
			if designs > 1 {
				modules[0].Contract += fmt.Sprintf("\nfunc Extra%d()int{panic(\"stub\")}", designs)
			}
			raw, err := json.Marshal(Blueprint{Modules: modules})
			return string(raw), err
		case "cases":
			matrices++
			if matrices == 1 {
				return `{"contractGap":"missing data"}`, nil
			}
			raw, err := json.Marshal(Blueprint{Cases: cases})
			return string(raw), err
		case "testgen":
			return src, nil
		case "spec-audit":
			audits++
			var data struct {
				Tests  string
				Design Blueprint
			}
			if err := json.Unmarshal([]byte(in.Goal), &data); err != nil || data.Tests == "" {
				t.Fatal(err)
			}
			if audits == 1 {
				first = data.Tests
				return `{"ok":false,"contract":true,"problem":"missing public observer"}`, nil
			}
			if data.Tests != first || !strings.Contains(data.Design.Modules[0].Contract, "Extra3") {
				t.Fatal("audit lost source or new signature")
			}
			return `{"ok":true}`, nil
		default:
			return "", fmt.Errorf("unexpected call %s", in.Role)
		}
	})
	e := &Engine{model: model, changed: make(chan struct{})}
	e.state.Timers = []*Timer{{ID: "T1", Relay: &Relay{Acceptance: &Acceptance{}}}}
	v := &verificationJob{required: []Criterion{{ID: "R1", Text: "sum"}}}
	_, err := e.design(&job{key: "T1", ctx: t.Context(), verify: v}, &Usage{})
	if err != nil || strings.Join(stages, ",") != "design,cases,design,cases,testgen,spec-audit,design,spec-audit" || v.plan == nil || v.plan.SuiteHash == "" || v.draft != first {
		t.Fatal(err, stages)
	}
}

func TestParallelDraftDeterministicAndMetered(t *testing.T) {
	plan := &Blueprint{Modules: []Module{{Name: "left"}, {Name: "right"}}, Cases: []TestSpec{{Name: "TestLeft"}, {Name: "TestRight"}}}
	parts := map[string]string{
		"TestLeft": `package acceptance
		import ("testing";"project.local/left")
		func TestLeft(t *testing.T){if left.X()!=1 {t.Fatal()}}`,
		"TestRight": `package acceptance
		import ("project.local/right"; "testing")
		func TestRight(t *testing.T){if right.Y()!=2 {t.Fatal()}}`,
	}
	for _, mode := range []string{"success", "missing", "repair", "truncated", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p := make(probe, 2)
			var cost Usage
			var body string
			end := make(chan error, 1)
			go func() {
				var err error
				model := contextModelFunc(func(ctx context.Context, in Input) (string, error) {
					reply, err := p.Generate(ctx, in)
					if reply == "truncated" {
						return "", errTruncated
					}
					return reply, err
				})
				body, err = parallelDraft(ctx, model, Input{Role: "testgen", Usage: &cost, fastWriter: true}, plan, []Criterion{{ID: "R1"}})
				end <- err
			}()
			// Neither request is answered until both are in flight.
			pending := map[string]call{}
			for range 2 {
				c := p.next(t, "testgen")
				var req struct {
					Design       Blueprint
					Requirements []Criterion
					Part         int
				}
				if err := json.Unmarshal([]byte(c.Goal), &req); err != nil || len(req.Design.Cases) != 1 || len(req.Requirements) != 1 || len(req.Design.Modules) != 2 || req.Part < 1 || req.Part > 2 || !c.fastWriter {
					t.Fatal(err, c.Goal)
				}
				pending[req.Design.Cases[0].Name] = c
				c.Usage.Calls++
				c.Usage.record(providerUsage{Total: 100, Hit: 30, Miss: 60})
			}
			if len(pending) != 2 || pending["TestLeft"].Usage == pending["TestRight"].Usage {
				t.Fatal("missing lane or shared counter")
			}
			calls := 2
			if mode == "cancel" {
				cancel()
			} else {
				pending["TestRight"].output <- parts["TestRight"]
				if mode == "missing" || mode == "repair" || mode == "truncated" {
					if mode == "truncated" {
						pending["TestLeft"].output <- "truncated"
					} else {
						pending["TestLeft"].output <- parts["TestRight"]
					}
					retry := p.next(t, "testgen")
					if retry.fastWriter || !strings.Contains(retry.Goal, `"feedback"`) || !strings.Contains(retry.Goal, `"testFunctions":["TestLeft"]`) {
						t.Fatal(retry.Goal)
					}
					retry.Usage.Calls++
					retry.Usage.record(providerUsage{Total: 100, Hit: 30, Miss: 60})
					calls++
					if mode == "repair" || mode == "truncated" {
						retry.output <- parts["TestLeft"]
					} else {
						retry.output <- parts["TestRight"]
					}
				} else {
					pending["TestLeft"].output <- parts["TestLeft"]
				}
			}
			err := <-end
			if cost.Tokens != calls*100 || cost.Reported != calls || cost.Calls != calls || cost.CacheHit != calls*30 || cost.CacheMiss != calls*60 {
				t.Fatal(cost)
			}
			switch mode {
			case "cancel":
				if !errors.Is(err, context.Canceled) || body != "" {
					t.Fatal(err, body)
				}
			case "missing":
				if !errors.Is(err, errDraftAssembly) || body != "" {
					t.Fatal(err, body)
				}
			default:
				if err != nil || strings.Count(body, `"testing"`) != 1 || strings.Index(body, "TestLeft") >= strings.Index(body, "TestRight") {
					t.Fatal(err, body)
				}
			}
		})
	}
}

func TestAuditLocalCorrectionIsAtomic(t *testing.T) {
	const src = "package acceptance\nfunc TestOne(){}\nfunc TestTwo(){}\nfunc TestThree(){}\nfunc TestFour(){}"
	p := Blueprint{Cases: []TestSpec{{Name: "TestOne", Kind: "boundary", Expect: "old", Covers: []string{"R1"}}, {Name: "TestTwo"}, {Name: "TestThree"}, {Name: "TestFour"}}}
	previous := p.Cases
	valid := verdict{Problem: "wrong expected total", Redesign: true, Corrections: []caseCorrection{{"TestOne", "recalculated"}}}
	for _, mode := range []string{"locked", "unknown", "unchanged", "empty", "duplicate", "contract", "wide", "accepted", "incomplete"} {
		bad := valid
		switch mode {
		case "locked":
			p.SuiteHash = "frozen"
		case "unknown":
			bad.Corrections = append(bad.Corrections, caseCorrection{"TestMissing", "x"})
		case "unchanged":
			bad.Corrections = []caseCorrection{{"TestOne", "old"}}
		case "empty":
			bad.Corrections = []caseCorrection{{"TestOne", " "}}
		case "duplicate":
			bad.Corrections = append(bad.Corrections, bad.Corrections[0])
		case "contract":
			bad.Contract = true
		case "wide":
			bad.Corrections = append(bad.Corrections, caseCorrection{"TestTwo", "2"}, caseCorrection{"TestThree", "3"})
		case "accepted":
			bad.OK = true
		case "incomplete":
			bad.Redesign = false
		}
		if p.correctDraft(src, bad) != nil || p.Cases[0].Expect != "old" {
			t.Fatal(mode, p)
		}
		p.SuiteHash = ""
	}
	patch := p.correctDraft(src, valid)
	if patch == nil || !patch.Revised || len(patch.Functions) != 1 || patch.Cases[0].Expect != "recalculated" || p.Cases[0].Kind != "boundary" || p.Cases[0].Covers[0] != "R1" || previous[0].Expect != "old" {
		t.Fatal(patch, p)
	}
}

func TestAuditContradictoryVerdictCannotPass(t *testing.T) {
	for _, bad := range []string{`{"ok":true,"problem":"wrong"}`, `{"ok":true,"contract":true}`, `{"ok":true,"redesign":true}`, `{"ok":true,"corrections":[{"name":"TestWrong"}]}`, `{}`, `{"ok":true`} {
		n := 0
		v, err := auditSuite(map[string]any{}, func(role, stage string) (string, error) {
			if role != "spec-audit" {
				t.Fatal(role)
			}
			n++
			return bad, nil
		})
		if err == nil || v.OK || n != 2 {
			t.Fatal(v, err, n)
		}
	}
}

func TestParallelAuditRequiresAllFunctionsAndAllVerdicts(t *testing.T) {
	const header = "package acceptance\n//line file.go:990\n"
	src := header + "func TestLeft(){}\nfunc TestMiddle(){}\nfunc TestRight(){}\n"
	plan := &Blueprint{Cases: []TestSpec{{Name: "TestLeft"}, {Name: "TestMiddle"}, {Name: "TestRight"}}}
	data := map[string]any{"requirements": "scope", "design": plan, "tests": src, "batch": "extra"}
	for _, mode := range []string{"both", "mixed", "ok", "one", "error", "contract"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p := make(probe, 2)
			var v verdict
			var cost Usage
			done := make(chan error, 1)
			go func() {
				var err error
				v, err = parallelAudit(ctx, p, Input{}, data, &cost)
				done <- err
			}()
			seen := map[string]int{}
			var waiting []call
			for range 2 {
				c := p.next(t, "spec-audit")
				waiting = append(waiting, c)
				var row struct {
					Tests, Batch, Requirements string
					Design                     Blueprint
					OtherCases                 []TestSpec
				}
				if err := json.Unmarshal([]byte(c.Goal), &row); err != nil || !strings.HasPrefix(row.Tests, header) || row.Batch != "extra"+auditBatchScope || row.Requirements != "scope" || len(row.Design.Cases)+len(row.OtherCases) != 3 || len(row.OtherCases) == 0 {
					t.Fatal(err, row)
				}
				for _, spec := range plan.Cases {
					seen[spec.Name] += strings.Count(row.Tests, spec.Name)
					if strings.Contains(row.Tests, spec.Name) != slices.ContainsFunc(row.Design.Cases, func(c TestSpec) bool { return c.Name == spec.Name }) {
						t.Fatal("wrong audit scope", spec.Name)
					}
				}
				c.Usage.Calls++
			}
			for _, n := range seen {
				if n != 1 {
					t.Fatal(seen)
				}
			}
			left, right := waiting[0], waiting[1]
			if !strings.Contains(left.Goal, "func TestLeft") {
				left, right = right, left
			}
			switch mode {
			case "error":
				cancel()
			case "both":
				right.output <- `{"ok":false,"problem":"B","redesign":true,"corrections":[{"name":"TestMiddle","expect":"3"}]}`
			case "mixed":
				right.output <- `{"ok":false,"problem":"B","redesign":true}`
			case "contract":
				right.output <- `{"ok":false,"problem":"B","contract":true}`
			default:
				right.output <- `{"ok":true}`
			}
			if mode == "ok" {
				left.output <- `{"ok":true}`
			} else if mode != "error" {
				left.output <- `{"ok":false,"problem":"A","redesign":true,"corrections":[{"name":"TestLeft","expect":"2"}]}`
			}
			err := <-done
			if (mode == "error") != errors.Is(err, context.Canceled) || (mode != "error" && err != nil) || v.OK != (mode == "ok") || cost.Calls != 2 || data["tests"] != src || data["batch"] != "extra" {
				t.Fatal(v, err, cost)
			}
			if len(v.Corrections) != map[string]int{"one": 1, "both": 2}[mode] || v.Contract != (mode == "contract") || mode == "both" && v.Problem != "A\nB" {
				t.Fatal(v)
			}
		})
	}
}

func TestAuditSplitBalancesSourceAndPreservesNestedScope(t *testing.T) {
	for _, tc := range []struct {
		offsets []int
		want    int
	}{
		{[]int{1000, 1050, 1060, 1070, 1080, 1090}, 1},
		{[]int{500, 510, 520, 530, 540, 600}, 4},
		{[]int{10, 90, 100}, 1},
	} {
		if got := auditSplit(tc.offsets); got != tc.want {
			t.Fatal(tc, got)
		}
	}
	src := "package acceptance\nfunc TestC(){}\nfunc TestB(){}\nfunc TestA(){}\n"
	plan := &Blueprint{Cases: []TestSpec{{Name: "TestA"}, {Name: "TestB"}, {Name: "TestC"}}}
	data := map[string]any{"batch": "only additions", "design": plan, "tests": src, "testFunctions": []string{"TestA", "TestB", "TestC"}}
	var approved []string
	v, err := auditSuite(data, func(role, stage string) (string, error) {
		view := data["design"].(*Blueprint)
		if len(view.Cases) > 1 {
			return "", errTruncated
		}
		names := data["testFunctions"].([]string)
		others := data["otherCases"].([]TestSpec)
		if len(names) != 1 || len(others) != 2 || names[0] != view.Cases[0].Name || !strings.Contains(data["tests"].(string), names[0]) || data["batch"] != "only additions"+auditBatchScope {
			t.Fatal("mixed scope", data)
		}
		approved = append(approved, names[0])
		return `{"ok":true}`, nil
	})
	if err != nil || !v.OK || strings.Join(approved, ",") != "TestC,TestB,TestA" || data["design"] != plan || data["tests"] != src || data["otherCases"] != nil || len(data["testFunctions"].([]string)) != 3 {
		t.Fatal(err, v, approved, data)
	}
	plan.Cases[1].Name = "Unknown"
	if _, err := auditParts(data); err == nil {
		t.Fatal("missing test accepted")
	}
}

func TestTruncatedDispatchRetriesReasoningWithoutTools(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Max      int `json:"max_tokens"`
			Thinking struct{ Type string }
			Tools    []json.RawMessage
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Thinking.Type != "enabled" {
			t.Error("lost lead reasoning")
		}
		if calls.Add(1) == 1 {
			if body.Max != 16384 || len(body.Tools) == 0 {
				t.Error("unexpected initial review", body.Max)
			}
			fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":"truncated"}}]}`)
			return
		}
		if body.Max != 32768 || len(body.Tools) != 0 {
			t.Error("retry must have room for reasoning and no tools", body.Max)
		}
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"action\":\"dispatch\",\"step\":\"fix\"}"}}]}`)
	}))
	defer srv.Close()
	model, err := NewChatModel(srv.URL, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	model.deep = true
	raw, err := model.Generate(t.Context(), Input{Role: "review", Acceptance: true, Inspect: true, dispatchOnly: true, Tool: func(context.Context, functionCall) (string, error) { t.Fatal("unexpected tool"); return "", nil }})
	d, ok := parseProgress(raw)
	if err != nil || !ok || d.Action != "dispatch" || calls.Load() != 2 {
		t.Fatal(raw, err, calls.Load())
	}
}

func TestDraftCompletesOnlyMissingFunctions(t *testing.T) {
	const left = `package acceptance
import ("testing";"project.local/left")
func TestLeft(t *testing.T) { if left.Value()!=1 {t.Fatal("original")} }`
	const right = `package acceptance
import ("testing";"project.local/right")
func TestRight(t *testing.T){if right.Value()!=2 {t.Fatal("extra")}}`
	p := &Blueprint{Modules: []Module{{Name: "left"}, {Name: "right"}}, Cases: []TestSpec{{Name: "TestLeft"}, {Name: "TestRight"}}}
	_, missing := p.validateTests(left)
	for _, role := range []string{"testgen", "update-tests"} {
		patch := p.fillDraft(missing)
		if patch == nil {
			t.Fatal("missing partial patch")
		}
		data := map[string]any{"design": p, "requirements": "both", "feedback": "stale", "tests": left}
		calls := 0
		src, err := renderDraft(&patch, role, "full", func(r, stage string) (string, error) {
			calls++
			b := draftInput(r, patch, data)
			var q struct {
				Design        Blueprint
				TestFunctions []string
				Requirements  string
			}
			if r != role || json.Unmarshal(b, &q) != nil || len(q.Design.Cases) != 1 || q.Design.Cases[0].Name != "TestRight" ||
				len(q.Design.Modules) != 2 || q.Requirements != "both" || strings.Join(q.TestFunctions, ",") != "TestRight" ||
				strings.Contains(string(b), "TestLeft") || strings.Contains(string(b), "stale") {
				t.Fatal(r, string(b))
			}
			return right, nil
		})
		if err != nil || calls != 1 || patch != nil || data["tests"] != left || data["design"] != p || !strings.Contains(src, "original") || !strings.Contains(src, "extra") || strings.Count(src, `"testing"`) != 1 {
			t.Fatal(src, calls, err)
		}
		if _, err := p.validateTests(src); err != nil {
			t.Fatal(err)
		}
	}
	for _, src := range []string{"package acceptance", strings.Replace(left, "t.Fatal", "t.Skip", 1), strings.Replace(left, "TestLeft", "TestUnplanned", 1)} {
		_, err := p.validateTests(src)
		if err == nil || p.fillDraft(err) != nil {
			t.Fatal("preserved an unusable fragment", src)
		}
	}
	patch := p.fillDraft(missing)
	calls := 0
	_, err := renderDraft(&patch, "testgen", "full", func(role, stage string) (string, error) {
		calls++
		if calls == 1 {
			return left, nil
		}
		if patch != nil || stage != "full" {
			t.Fatal("expected full retry")
		}
		return "", context.Canceled
	})
	if !errors.Is(err, context.Canceled) || calls != 2 {
		t.Fatal("accepted duplicate fragment", err, calls)
	}
	p.SuiteHash = "frozen"
	if p.fillDraft(missing) != nil {
		t.Fatal("patch against locked suite")
	}
}
