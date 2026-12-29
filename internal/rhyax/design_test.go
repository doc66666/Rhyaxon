package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/doc66666/Rhyaxon/internal/pool"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func TestDraftRepairFromChangedExpectations(t *testing.T) {
	const src = "package acceptance\nimport \"testing\"\nfunc TestLeft(t *testing.T){t.Fatal(7)}\nfunc TestRight(t *testing.T){t.Fatal(9)}"
	previous := []TestSpec{{Name: "TestLeft", Expect: "7"}, {Name: "TestRight", Expect: "9"}}
	p := &Blueprint{Cases: append([]TestSpec(nil), previous...)}
	if p.revisedDraft(src, previous) != nil {
		t.Fatal("unchanged case matrix")
	}
	p.Cases[0].Expect = "11"
	patch := p.revisedDraft(src, previous)
	if patch == nil || !patch.Revised || len(patch.Functions) != 1 || patch.Functions[0].Name != "TestLeft" || patch.Cases[0].Expect != "11" {
		t.Fatal(patch)
	}
	body := string(draftInput("repair-tests", patch, nil))
	if strings.Contains(body, "compiler") || strings.Contains(body, "TestRight") {
		t.Fatal(body)
	}
	out, err := patch.splice("func TestLeft(t *testing.T){t.Fatal(11)}")
	if err != nil || out != strings.Replace(src, "Fatal(7)", "Fatal(11)", 1) {
		t.Fatal(err, out)
	}
	p.SuiteHash = "locked"
	if p.revisedDraft(src, previous) != nil {
		t.Fatal("selected a locked case")
	}
	p.SuiteHash = ""
	if p.revisedDraft(src, previous[:1]) != nil || p.revisedDraft(strings.Replace(src, "TestLeft", "TestRenamed", 1), previous) != nil {
		t.Fatal("selected mismatched matrix")
	}
	for _, other := range []TestSpec{{Name: "TestRight", Expect: "10"}, {Name: "TestRight", Expect: "9", Covers: []string{"U1"}}, {Name: "TestRight", Expect: "9", Kind: "invalid"}, {Name: "TestNew", Expect: "9"}} {
		p.Cases[1] = other
		if p.revisedDraft(src, previous) != nil {
			t.Fatal("structural or extensive change", other)
		}
	}
}

func TestDraftRepairPreservesOtherTestsAndRejectsUnsafeScopes(t *testing.T) {
	const first = "func TestKeep(t *testing.T) { if api.X()!=1 { t.Fatal(1) } }"
	const bad = "func TestBroken(t *testing.T) { if api.Y==0 { t.Fatal(2) } }"
	const fixed = "func TestBroken(t *testing.T) { if api.Y()==0 { t.Fatal(2) } }"
	const input = "package acceptance\nimport \"testing\"\nimport \"project.local/api\"\n" + first + "\n" + bad + "\n"
	plan := Blueprint{Modules: []Module{{Name: "api", Contract: "package api"}}, Cases: []TestSpec{{Name: "TestKeep", Expect: "not part of correction"}, {Name: "TestBroken", Expect: "preserve this"}}}
	for _, prefix := range []string{"acceptance/", "acceptance\\", "./acceptance/"} {
		p := plan.draftRepair(input, prefix+"spec_test.go:5:37: mismatched type\n"+prefix+"spec_test.go:5:39: another")
		if p == nil || len(p.Functions) != 1 {
			t.Fatal("diagnostic selection", p)
		}
		body := string(draftInput("repair-tests", p, nil))
		if strings.Contains(body, "TestKeep") || !strings.Contains(body, "TestBroken") || !strings.Contains(body, "preserve this") {
			t.Fatal(body)
		}
		for _, response := range []string{first, fixed + "\n" + first, "import \"os\"\n" + fixed, "broken"} {
			if _, err := p.splice(response); err == nil {
				t.Fatal("accepted unexpected fragment")
			}
		}
		out, err := renderDraft(&p, "testgen", "all", func(role, stage string) (string, error) {
			if role != "repair-tests" {
				t.Fatal(role)
			}
			return fixed, nil
		})
		if err != nil || out != strings.Replace(input, bad, fixed, 1) || p != nil {
			t.Fatal(out, err)
		}
		if _, err := plan.validateTests(out); err != nil {
			t.Fatal(err)
		}
	}
	for _, diagnostic := range []string{"acceptance/spec_test.go:3:4: import", "other.go:5:30: x", "acceptance/spec_test.go:5:38: too many errors", "acceptance/spec_test.go:4:30: x\nacceptance/spec_test.go:5:31: y"} {
		if plan.draftRepair(input, diagnostic) != nil {
			t.Fatal(diagnostic)
		}
	}
	plan.SuiteHash = "locked"
	if plan.draftRepair(input, "acceptance/spec_test.go:5:34: x") != nil {
		t.Fatal("frozen test changed")
	}
}

func TestDesignSurvivesIdleUntilCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &Engine{changed: make(chan struct{})}
		e.state.Timers = []*Timer{{ID: "T1", Relay: &Relay{Acceptance: &Acceptance{}}}}
		j := &job{key: "T1"}
		j.ctx, j.cancel = context.WithCancel(t.Context())
		defer j.cancel()
		for i := 1; i <= 3; i++ {
			time.Sleep(8 * time.Minute)
			if err := e.designProgress(j, i, "review", ""); err != nil {
				t.Fatal("progress incorrectly timed out", err)
			}
		}
		time.Sleep(48 * time.Hour)
		if err := e.designProgress(j, 4, "after idle", ""); err != nil {
			t.Fatal(err)
		}
		j.cancel()
		synctest.Wait()
		if !errors.Is(context.Cause(j.ctx), context.Canceled) {
			t.Fatal("cancellation ignored")
		}
		if err := e.designProgress(j, 5, "late", ""); !errors.Is(err, context.Canceled) {
			t.Fatal("late progress revived cancelled job", err)
		}
	})
}

// These cover orchestration and structural checks, not the live project's
// generated business behavior. Keep the design model stalled deliberately.
func TestDesignConcurrentChatSteerPauseAndCancel(t *testing.T) {
	e, p := start(t, "")
	issue(t, e, Command{Op: "chat", Text: "请从零自主开发一个多模块 Go 项目，按需求设计。", Work: &WorkOptions{Strict: true}})
	if len(p) != 0 {
		t.Fatal("model called before confirmation")
	}
	issue(t, e, Command{Op: "answer", Target: cardID(t, e, "timer"), Text: "可以"})
	d := p.next(t, "design")
	project := byPhase(t, e, "verify")
	if d.TaskID != project.ID || d.Output == "" || d.Output != d.Lead || d.Lead != project.Relay.Team.Lead || !project.Relay.Acceptance.Auto || d.Tool != nil || d.Stream != nil || d.Context != "" || !strings.Contains(d.Goal, "R1") {
		t.Fatal(d.Input)
	}
	send(t, e, "chat", "聊点其他话题吧", "")
	p.next(t, "chat").output <- "前台仍可用"
	waitFor(t, e, func(x *Session) bool { return x.Messages[len(x.Messages)-1].Text == "前台仍可用" })
	issue(t, e, Command{Op: "steer", Request: project.ID, Text: "补充一个条件"})
	select {
	case <-d.ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("old plan still running")
	}
	fresh := p.next(t, "design")
	if !strings.Contains(fresh.Goal, "补充一个条件") || !strings.Contains(fresh.Goal, "U2") || strings.Contains(fresh.Goal, "其他话题") {
		t.Fatal(fresh.Goal)
	}
	issue(t, e, Command{Op: "pause", Target: project.ID})
	<-fresh.ctx.Done()
	issue(t, e, Command{Op: "resume", Target: project.ID})
	resumed := p.next(t, "design")
	if fresh.Output != d.Output || resumed.Output != d.Output || !strings.Contains(resumed.Goal, "U2") {
		t.Fatal("resume dropped new requirement")
	}
	issue(t, e, Command{Op: "cancel", Target: project.ID})
	<-resumed.ctx.Done()
	stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 })
}

func TestAutonomousRejectsInvalidPlanAndStops(t *testing.T) {
	e, p := start(t, "")
	issue(t, e, Command{Op: "chat", Text: "请从零开发一个多模块 Go 项目，生成接口。", Work: &WorkOptions{Strict: true}})
	issue(t, e, Command{Op: "answer", Target: cardID(t, e, "timer"), Text: "可以"})
	for i := 0; i < 6; i++ {
		c := p.next(t, "design")
		if i > 0 && !strings.Contains(c.Goal, "设计 JSON 无效") {
			t.Fatal("missing repair feedback")
		}
		c.output <- "invalid"
	}
	s := stateWith(t, e, func(s State) bool { return len(s.Timers) == 1 && s.Timers[0].Relay.Paused })
	lead := s.Sessions[0].axon(s.Timers[0].Relay.Owner)
	if s.Timers[0].Relay.Round != 0 || lead == nil || lead.Status != "reserved" || lead.Actions != 0 || s.Timers[0].Relay.Acceptance.Plan != nil {
		t.Fatal("invalid plan dispatched")
	}
}

func TestDesignCoverageFollowsRequirements(t *testing.T) {
	required := []Criterion{{ID: "R1"}, {ID: "U2"}}
	const one = `{"name":"TestAtLimit","kind":"boundary","covers":["R1","U2"],"expect":"exact capacity allowed"}`
	parse := func(cases string) error {
		_, err := parseCases(`{"cases":[`+cases+`]}`, required)
		return err
	}
	if err := parse(one); err != nil {
		t.Fatal("one behavior can cover several clauses", err)
	}
	for _, bad := range []string{"", one + "," + one, strings.Replace(one, "U2", "U3", 1), strings.Replace(one, "U2", "R1", 1), strings.Replace(one, "boundary", "invented", 1), strings.Replace(one, "exact capacity allowed", "", 1)} {
		if err := parse(bad); err == nil {
			t.Errorf("accepted invalid coverage %q", bad)
		}
	}
}

func TestProjectWorkerGetsOnePathAndOnlyDeliveryFailures(t *testing.T) {
	const failure = "missing packages before the first write"
	a := &Acceptance{
		Dir: "project-X", Auto: true,
		Plan:     &Blueprint{Modules: []Module{{Name: "catalog", Contract: "package catalog"}, {Name: "loan", Contract: "package loan"}}},
		Baseline: &workspace.Verification{Digest: "empty", Output: failure},
		Latest:   &workspace.Verification{Digest: "empty", Output: failure},
	}
	task := &taskSpace{Home: "A02/T01", Project: a.Dir, Source: map[string]string{"catalog": "A02/T01", "loan": "A01/T01"}}
	step := a.instructions()
	for _, path := range []string{"catalog/catalog.go", "loan/loan.go"} {
		if !strings.Contains(step, path) || strings.Contains(step, a.Dir+"/") || strings.Contains(step, failure) {
			t.Fatal("first delivery instructions conflict with the task mount", step)
		}
		if _, err := task.resolve("read_file", path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := task.resolve("write_file", "loan/loan.go"); err == nil {
		t.Fatal("cross-owner write")
	}
	in := Input{Role: "member", TaskID: "T01", Lead: "A01", Output: "A02", Space: task.describe(), MultiProject: true, Step: step, Goal: "登记图书", Guidance: "拒绝重复编号"}
	system, goal, _ := prompt(in)
	if goal != in.Goal || !strings.Contains(system, "go test -v ./catalog/...") || strings.Contains(system, "go test -v ./模块名") || strings.Contains(system, "分隔符") || !strings.Contains(system, "最新要求") {
		t.Fatal("expected task-specific instructions", system)
	}
	a.Latest = &workspace.Verification{Digest: "written", Test: "fail", Output: "TestDuplicateRegistration failed"}
	if repaired := a.instructions(); !strings.Contains(repaired, a.Latest.Output) || !strings.Contains(repaired, "edit_file") {
		t.Fatal("real failure hidden from owner", repaired)
	}
}

func TestSmallDesignRetriesCasesWithoutRedesigningAPI(t *testing.T) {
	// A public entry point may exercise another module transitively.
	const api = `{"modules":[{"name":"cost","purpose":"convert","contract":"package cost;type Units int"},{"name":"quote","purpose":"quote","contract":"package quote;import \"project.local/cost\";func Total(n int) cost.Units {panic(\"TODO\")}"}]}`
	const valid = `{"cases":[{"name":"TestUnits","kind":"normal","covers":["R1"],"expect":"twice the number of items"}]}`
	const src = `package acceptance
import ("testing";"project.local/quote")
func TestUnits(t *testing.T) { if quote.Total(3)!=6 { t.Fatal("incorrect total") } }`
	var calls []string
	model := draftModel(func(in Input) (string, error) {
		calls = append(calls, in.Role)
		switch in.Role {
		case "design":
			return api, nil
		case "cases":
			if len(calls) < 6 {
				return strings.Replace(valid, "R1", "U9", 1), nil
			}
			return valid, nil
		case "map-cases":
			if !strings.Contains(in.Goal, "U9") || strings.Contains(in.Goal, "func Total") {
				t.Fatal("expected only invalid rows and allowed clauses", in.Goal)
			}
			// Ambiguous links require a new matrix, never a new interface.
			return `{"mappings":[]}`, nil
		case "testgen":
			if !in.fastWriter || strings.Contains(in.Goal, "U9") {
				t.Fatal("stale planning feedback passed to test writer")
			}
			return src, nil
		case "spec-audit":
			return `{"ok":true}`, nil
		}
		return "", fmt.Errorf("unexpected role %s", in.Role)
	})
	e := &Engine{model: model, changed: make(chan struct{})}
	e.state.Timers = []*Timer{{ID: "T1", Relay: &Relay{Acceptance: &Acceptance{}}}}
	v := &verificationJob{required: []Criterion{{ID: "R1", Text: "Each item costs two units."}}}
	_, err := e.design(&job{key: "T1", ctx: t.Context(), verify: v}, &Usage{})
	if err != nil || strings.Join(calls, ",") != "design,cases,map-cases,cases,map-cases,cases,testgen,spec-audit" || v.plan == nil || v.plan.SuiteHash == "" || v.draft == "" {
		t.Fatal(err, calls)
	}
	a := &Acceptance{Dir: "project", Plan: v.plan}
	if instructions := a.instructions(); !strings.Contains(instructions, "func Total") || strings.Contains(instructions, "TestUnits") || strings.Contains(instructions, "twice the number") {
		t.Fatal("workers should receive the contract without the frozen answers", instructions)
	}
}

func TestDesignRejectsPlaceholderAssertionsAndScopeEscape(t *testing.T) {
	plan := &Blueprint{Modules: []Module{{Name: "first"}, {Name: "second"}}, Cases: []TestSpec{{Name: "TestCheck", Kind: "integration"}}}
	for _, body := range []string{"", "t.Skip()", "if first.Value()==0 { t.Fatal() }", "if first.Value()!=second.Value(){t.SkipNow();t.Errorf(\"failed\")}"} {
		src := "package acceptance\nimport (\"testing\";\"project.local/first\";\"project.local/second\")\nfunc TestCheck(t *testing.T){" + body + "}"
		if _, err := plan.validateTests(src); err == nil {
			t.Fatal("empty/skipped/incomplete test accepted", body)
		}
	}
	j := &job{goDir: "app", modules: plan.names()}
	for _, tool := range []string{"read_file", "write_file", "edit_file", "trash_file", "run_command", "search_text"} {
		_, err := (&Engine{}).tool(context.Background(), j, functionCall{Name: tool, Arguments: `{"path":"app/acceptance/spec_test.go"}`})
		if err == nil {
			t.Fatal("worker reached frozen file", tool)
		}
	}
}

func TestFirstWriteBatchChecksImmediatelyAndDoesNotReplay(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Tools []struct{ Function struct{ Name string } }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		for _, spec := range body.Tools {
			switch spec.Function.Name {
			case "read_file", "edit_file", "write_file":
			default:
				t.Errorf("unexpected %q", spec.Function.Name)
			}
		}
		n := calls.Add(1)
		if n == 2 {
			fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"role":"assistant","tool_calls":[{"id":"partial","type":"function","function":{"name":"write_file","arguments":"partial"}}]}}]}`)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"id":"call%d","type":"function","function":{"name":"write_file","arguments":"%d"}}]}}]}`, n, n)
	}))
	defer server.Close()
	model, err := NewChatModel(server.URL, "fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	j := &job{goDir: "app", modules: []string{"one", "two", "three"}, outputs: map[string]string{}}
	_, err = model.Generate(context.Background(), Input{Role: "execute", MultiProject: true, ReadyToVerify: j.initialSourcesWritten, Tool: func(ctx context.Context, f functionCall) (string, error) {
		name := map[string]string{"1": "one", "3": "two", "4": "three"}[f.Arguments]
		if name == "" || j.outputs[name] != "" {
			t.Fatal("incomplete or duplicate side effect", f)
		}
		j.outputs[name] = "app/" + name + "/file.go"
		return "saved", nil
	}})
	if err != nil || calls.Load() != 4 || len(j.outputs) != 3 {
		t.Fatal(err, calls.Load(), j.outputs)
	}
}

func TestDesignPersistenceAndBaselineDispatch(t *testing.T) {
	store, err := pool.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{pool: store}
	e.state.newSession()
	p := &Blueprint{Modules: []Module{{Name: "sample", Contract: "private-stub"}}, SuiteHash: "hash"}
	a := &Acceptance{Auto: true, Dir: "app", Plan: p, Draft: "private-source"}
	r := &Relay{Phase: "verify", Released: true, Acceptance: a}
	e.state.Timers = []*Timer{{ID: "T1", Relay: r}}
	if data := string(e.Console()); strings.Contains(data, "private-") || !strings.Contains(data, "hash") || a.Draft == "" || p.Modules[0].Contract == "" {
		t.Fatal("queue draft exposed or destroyed")
	}
	v := &workspace.Verification{Digest: "start", Build: "fail", Test: "pending"}
	e.verified(&job{key: "T1", verify: &verificationJob{locked: map[string]string{"test": "hash"}, evidence: v}}, nil)
	if r.Phase != "ready" || r.Round != 0 || r.Step == "" || a.Baseline != v || a.Latest != v || a.Draft != "" {
		t.Fatal("empty project needs direct first dispatch", r)
	}
}

func TestTruncatedAuditNeedsEveryBatch(t *testing.T) {
	src := "package acceptance\n"
	for i := 1; i <= 19; i++ {
		src += fmt.Sprintf("func TestItem%d(){}\n", i)
	}
	for _, reject := range []int{0, 2} {
		data := map[string]any{"tests": src, "requirements": "original", "design": "full matrix"}
		batch := -1
		seen := ""
		v, err := auditSuite(data, func(role, stage string) (string, error) {
			batch++
			if batch == 0 {
				return "", errTruncated
			}
			if role != "spec-audit" || data["design"] != "full matrix" || data["requirements"] != "original" || data["batch"] == nil {
				t.Fatal(data)
			}
			seen += strings.TrimPrefix(data["tests"].(string), "package acceptance\n")
			if batch == reject {
				return `{"ok":false,"problem":"wrong"}`, nil
			}
			return `{"ok":true}`, nil
		})
		if err != nil || v.OK != (reject == 0) || data["tests"] != src || data["batch"] != nil {
			t.Fatal(err, v)
		}
		if reject == 0 && (batch != 2 || "package acceptance\n"+seen != src) {
			t.Fatal("function missing from review", seen)
		}
		if reject != 0 && batch != reject {
			t.Fatal("ignored batch rejection")
		}
	}
}

func TestAuditBisectsRepeatedTruncationWithoutLosingScope(t *testing.T) {
	const scope = "只复核追加条件。"
	const header = "package acceptance\n"
	source := header
	for i := 1; i <= 9; i++ {
		source += fmt.Sprintf("func Test%d(){}\n", i)
	}
	for _, failSingle := range []bool{false, true} {
		data := map[string]any{"tests": source, "batch": scope}
		checked := header
		v, err := auditSuite(data, func(role, stage string) (string, error) {
			s := data["tests"].(string)
			if role != "spec-audit" || !strings.HasPrefix(data["batch"].(string), scope) {
				t.Fatal("lost supplement scope", stage)
			}
			if strings.Count(s, "func Test") > 1 || failSingle {
				return `{"ok":true}`, errTruncated
			}
			checked += strings.TrimPrefix(s, header)
			return `{"ok":true}`, nil
		})
		if data["tests"] != source || data["batch"] != scope {
			t.Fatal("caller context was modified")
		}
		if failSingle {
			if v.OK || !errors.Is(err, errTruncated) {
				t.Fatal("single truncated function was accepted")
			}
		} else if err != nil || !v.OK || checked != source {
			t.Fatal("coverage changed during retry", checked, err)
		}
	}
}

func TestReadOnlyRecoveryDoesNotReplayActions(t *testing.T) {
	for _, role := range []string{"review", "update-tests", "challenge-cases"} {
		t.Run(role, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Tools []json.RawMessage }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				if calls.Add(1) == 1 {
					if role == "review" {
						fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":" "}}]}`)
					} else {
						fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":"partial"}}]}`)
					}
					return
				}
				if len(req.Tools) != 0 {
					t.Error("retry could invoke tools")
				}
				fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"complete"}}]}`)
			}))
			defer srv.Close()
			model, err := NewChatModel(srv.URL, "test", "")
			if err != nil {
				t.Fatal(err)
			}
			in := Input{Role: role, Goal: "original", Usage: &Usage{}, Inspect: true, Tool: func(context.Context, functionCall) (string, error) {
				t.Fatal("unexpected tool")
				return "", nil
			}}
			var got string
			retried := false
			if role == "review" {
				got, err = model.Generate(t.Context(), in)
			} else {
				e := &Engine{model: model}
				got, err = e.generateArtifact(&job{ctx: t.Context()}, in, func() error { retried = true; return nil })
			}
			if err != nil || got != "complete" || calls.Load() != 2 || in.Usage.Calls != 2 || retried != (role != "review") {
				t.Fatal(got, err, calls.Load(), in.Usage, retried)
			}
		})
	}
}
