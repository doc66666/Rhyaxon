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

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func TestCaseAuditNoPriorVerdictOrImplementation(t *testing.T) {
	clauses := []Criterion{{ID: "R1", Text: "original rule", Evidence: "prior model verdict", VerifiedBy: []string{"secret test"}}, {ID: "U2", Text: "amendment"}}
	matrix := []TestSpec{{Name: "TestX", Expect: "proposed example", Covers: []string{"U2"}}}
	for _, bad := range []string{`{"ok":true,"problem":"wrong"}`, `{}`, `{"ok":true,"contract":true}`, `{"ok":true}{}`} {
		n := 0
		result, err := checkCaseRules(t.Context(), draftModel(func(in Input) (string, error) {
			n++
			if in.Role != "case-audit" || in.Preference != "" || in.Context != "" || in.Tool != nil || in.Lead != "" || !strings.Contains(in.Goal, "original rule") || !strings.Contains(in.Goal, "amendment") || !strings.Contains(in.Goal, "proposed example") || strings.Contains(in.Goal, "prior model") || strings.Contains(in.Goal, "secret test") {
				t.Fatal(in.Goal)
			}
			if n == 1 {
				return bad, nil
			}
			return `{"ok":false,"problem":"conflicts with R1"}`, nil
		}), clauses, matrix, nil)
		if err != nil || result.OK || n != 2 || result.Problem != "conflicts with R1" {
			t.Fatal(n, result, err)
		}
	}
}

func TestCaseAuditWireFormat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []wireMessage
			Format   map[string]string `json:"response_format"`
			Tools    []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) != 2 || !strings.Contains(req.Messages[0].Content, "JSON") || req.Format["type"] != "json_object" || len(req.Tools) > 0 {
			t.Error("bad audit request", err)
		}
		fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"{\"ok\":true}"}}]}`)
	}))
	defer server.Close()
	m, err := NewChatModel(server.URL, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	v, err := checkCaseRules(t.Context(), m, nil, nil, nil)
	if err != nil || !v.OK {
		t.Fatal(v, err)
	}
}

func TestRemapCaseIDsOnlyTouchesInvalidLinks(t *testing.T) {
	v := &verificationJob{plan: &Blueprint{}, gaps: &workspace.Strength{}, added: []Criterion{{ID: "R4"}, {ID: "R14"}, {ID: "U18"}}}
	const raw = `{"cases":[{"name":"TestChallengeA","kind":"integration","covers":["R4","U14"],"expect":"original"},{"name":"TestChallengeB","kind":"boundary","covers":["U18"],"expect":"untouched"}]}`
	if _, err := v.extraCases(raw); !errors.Is(err, errUnknownClause) {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		reply string
		ok    bool
	}{
		{`{"mappings":[{"name":"TestChallengeA","covers":["R4","R14"],"expect":"changed"}]}`, true},
		{`{"mappings":[{"name":"TestChallengeA","covers":["R14"]}]}`, false},
		{`{"mappings":[{"name":"TestChallengeB","covers":["R4","R14"]}]}`, false},
		{`{"mappings":[{"name":"TestChallengeA","covers":["R4","U14"]}]}`, false},
		{`{"mappings":[]}`, false},
	} {
		got, err := v.remapCases(raw, func(rows []TestSpec) (string, error) {
			if len(rows) != 1 || rows[0].Name != "TestChallengeA" {
				t.Fatal(rows)
			}
			var input map[string]any
			raw := draftInput("map-cases", nil, map[string]any{"mapAllowed": v.added, "mapCases": rows, "tests": "no source", "risks": "no prior findings"})
			if err := json.Unmarshal(raw, &input); err != nil {
				t.Fatal(err)
			}
			if len(input) != 2 || input["cases"] == nil || input["allowed"] == nil {
				t.Fatal(input)
			}
			return tc.reply, nil
		})
		if (err == nil) != tc.ok {
			t.Fatal(tc, err)
		}
		if tc.ok && (got[0].Expect != "original" || got[1].Expect != "untouched" || strings.Join(got[0].Covers, ",") != "R4,R14" || got[1].Covers[0] != "U18") {
			t.Fatal(got)
		}
	}
}

func TestSupplementSeparatesPlanningWritingAndAudit(t *testing.T) {
	frozen := &Blueprint{
		Modules:   []Module{{Name: "api", Contract: "func Measure() int"}},
		Cases:     []TestSpec{{Name: "TestLocked", Expect: "frozen expectation"}},
		SuiteHash: "old digest",
	}
	delta := &Blueprint{Modules: frozen.Modules, Cases: []TestSpec{{Name: "TestChanged", Expect: "current expectation"}}}
	data := map[string]any{
		"requirements": "original", "updates": "new user requirement", "publicAdditions": "Measure",
		"design": delta, "batch": "audit only", "feedback": "rejected plan", "previousCases": "rejected cases",
		"revision": "planner only", "testFunctions": []string{"TestChanged"},
	}
	for _, role := range []string{"update-cases", "challenge-cases"} {
		p := supplementInput(role, data, frozen)
		buf, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		body := string(buf)
		for _, key := range []string{"original", "new user requirement", "TestLocked", "func Measure", "rejected plan", "rejected cases"} {
			if !strings.Contains(body, key) {
				t.Fatalf("%s missing %s", role, key)
			}
		}
		for _, key := range []string{"frozen expectation", "old digest", "audit only", "TestChanged"} {
			if strings.Contains(body, key) {
				t.Fatalf("%s leaked %s", role, key)
			}
		}
	}
	fresh := supplementInput("update-tests", data, frozen)
	if fresh["design"] != delta || fresh["feedback"] != nil || fresh["previousCases"] != nil || fresh["batch"] != nil || fresh["testFunctions"] == nil {
		t.Fatal(fresh)
	}
	data["tests"] = "source to correct"
	data["feedback"] = "compiler error"
	retry := supplementInput("update-tests", data, frozen)
	if retry["feedback"] != "compiler error" || retry["tests"] != "source to correct" || retry["batch"] != nil {
		t.Fatal(retry)
	}
	review := supplementInput("spec-audit", data, frozen)
	if review["batch"] != "audit only" || review["tests"] != "source to correct" || review["feedback"] != nil || review["design"] != delta {
		t.Fatal(review)
	}
	data["risks"] = []string{"boundary"}
	data["otherCases"] = frozen.Cases
	blind := supplementInput("spec-audit", data, frozen)
	seen := blind["design"].(*Blueprint)
	if seen.Cases[0].Name != "TestChanged" || seen.Cases[0].Expect != "" || blind["otherCases"].([]TestSpec)[0].Expect != "" ||
		blind["tests"] != "source to correct" || seen.Modules[0].Contract != "func Measure() int" || delta.Cases[0].Expect != "current expectation" || supplementInput("update-tests", data, frozen)["design"] != delta {
		t.Fatal("challenge review must rederive expectations without changing the author or source", blind)
	}
	if data["revision"] != "planner only" || data["feedback"] != "compiler error" || frozen.Cases[0].Expect != "frozen expectation" {
		t.Fatal("mutated shared plan")
	}
}

func TestIncrementRequiresIndependentCoverage(t *testing.T) {
	p := &Blueprint{Cases: []TestSpec{{Name: "TestOld", Covers: []string{"U1"}}}}
	missing := uncoveredUpdates(p, []Criterion{{ID: "R1"}, {ID: "U1"}, {ID: "U2"}, {ID: "U3"}})
	if len(missing) != 2 || missing[0].ID != "U2" {
		t.Fatal(missing)
	}
	v := &verificationJob{plan: p, added: missing}
	const spec = `{"cases":[{"name":"TestNew","kind":"integration","covers":["U2","U3"],"expect":"assert updated total"}]}`
	for _, broken := range []string{strings.ReplaceAll(spec, "TestNew", "TestOld"), strings.ReplaceAll(spec, "U3", "U1"), strings.ReplaceAll(spec, "U3", "U2"), strings.ReplaceAll(spec, "integration", "unknown")} {
		if _, err := v.extraCases(broken); err == nil {
			t.Fatal("invalid coverage accepted", broken)
		}
	}
	if _, err := v.extraCases(strings.ReplaceAll(spec, "integration", "boundary")); err != nil {
		t.Fatal("a local change should not require an unrelated integration case", err)
	}
	cases, err := v.extraCases(spec)
	if err != nil {
		t.Fatal(err)
	}
	p.Cases = append(p.Cases, cases...)
	if len(uncoveredUpdates(p, missing)) != 0 {
		t.Fatal("duplicate amendment")
	}
}

func TestModuleNudgedOnceIfItReportsWithoutRunningPrivateCases(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var in struct{ Messages []wireMessage }
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		switch calls.Add(1) {
		case 1:
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"已完成"}}]}`)
		case 2:
			last := in.Messages[len(in.Messages)-1]
			if !strings.Contains(last.Content, "core/debug_test.go") || !strings.Contains(last.Content, "go test -v ./core/...") {
				t.Error("missing actionable check")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"test","type":"function","function":{"name":"run_command","arguments":"{\"command\":\"go test -v ./core/...\"}"}}]}}]}`)
		case 3:
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"已通过"}}]}`)
		default:
			t.Error("unbounded reminder")
		}
	}))
	defer server.Close()
	model, err := NewChatModel(server.URL, "fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := model.Generate(t.Context(), Input{Role: "member", MultiProject: true, Home: "A1/T2", DebugModule: "core", Goal: "测试", Tool: func(context.Context, functionCall) (string, error) { return "exit 0\n--- PASS: TestCase", nil }})
	if got != "已通过" || err != nil || calls.Load() != 3 {
		t.Fatal(got, err, calls.Load())
	}
}

func TestImporterWaitsWithoutOccupyingWorker(t *testing.T) {
	up := &Axon{ID: "A1", Relay: "T1", Request: "F1", Status: "queued"}
	down := &Axon{ID: "A2", Relay: "T1", Request: "F2", Status: "queued"}
	x := &Session{Axons: []*Axon{down, up}}
	g := &TaskGraph{Task: "T1", Lead: down.ID}
	g.bind("module/base", up.ID, up.Request, "contract")
	g.bind("module/app", down.ID, down.Request, "contract", "module/base")
	task := &Timer{ID: "T1", Relay: &Relay{Team: g, Members: []Contribution{{Worker: up.ID}}}}
	e := &Engine{}
	e.state.Timers = append(e.state.Timers, task)
	for _, status := range []string{"queued", "running", "paused"} {
		up.Status = status
		if e.waitingForImports(x, up) || !e.waitingForImports(x, down) {
			t.Fatal("invalid import order", status)
		}
	}
	up.Status = "completed"
	if e.waitingForImports(x, down) {
		t.Fatal("importer never resumed")
	}
	g.Pending = &Dispute{}
	if !e.waitingForImports(x, down) {
		t.Fatal("stale contract during arbitration")
	}
}

func TestInitialMatrixRemapsOnlyUnknownClause(t *testing.T) {
	v := &verificationJob{required: []Criterion{{ID: "R1"}, {ID: "U7"}}}
	const raw = `{"cases":[{"name":"TestOne","kind":"normal","covers":["R1"],"expect":"first"},{"name":"TestTwo","kind":"boundary","covers":["7"],"expect":"second"}]}`
	for _, mode := range []string{"ok", "uncovered", "transport", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			data := map[string]any{"requirements": v.required, "design": "private"}
			calls := 0
			rows, invalid, requestErr := v.readMatrix(raw, data, func(role, _ string) (string, error) {
				calls++
				b := draftInput(role, nil, data)
				var req struct {
					Allowed []Criterion
					Cases   []TestSpec
				}
				if err := json.Unmarshal(b, &req); err != nil || role != "map-cases" || len(req.Allowed) != 2 || len(req.Cases) != 1 || req.Cases[0].Name != "TestTwo" || strings.Contains(string(b), "private") {
					t.Fatal(err, string(b))
				}
				switch mode {
				case "uncovered":
					return `{"mappings":[{"name":"TestTwo","covers":["R1"]}]}`, nil
				case "transport":
					return "", context.Canceled
				case "invalid":
					return `{"mappings":[{"name":"TestTwo","covers":["R7"]}]}`, nil
				}
				return `{"mappings":[{"name":"TestTwo","covers":["U7"]}]}`, nil
			})
			if calls != 1 || len(data) != 2 {
				t.Fatal(calls, data)
			}
			switch mode {
			case "transport":
				if !errors.Is(requestErr, context.Canceled) || invalid != nil || rows != nil {
					t.Fatal(rows, invalid, requestErr)
				}
			case "ok":
				if requestErr != nil || invalid != nil || len(rows) != 2 || rows[0].Covers[0] != "R1" || rows[1].Covers[0] != "U7" || rows[1].Expect != "second" {
					t.Fatal(rows, invalid, requestErr)
				}
			default:
				if requestErr != nil || invalid == nil || rows != nil {
					t.Fatal(rows, invalid, requestErr)
				}
			}
		})
	}
}

func TestChallengeNamesNormalizedBeforeWritingAndCheckedForCollisions(t *testing.T) {
	v := &verificationJob{plan: &Blueprint{Cases: []TestSpec{{Name: "TestChallengeUsed"}}}, added: []Criterion{{ID: "U2"}}, gaps: &workspace.Strength{}}
	const one = `{"name":"TestDistinct","kind":"normal","covers":["U2"],"expect":"must reject"}`
	parse := func(rows string) ([]TestSpec, error) { return v.extraCases(`{"cases":[` + rows + `]}`) }
	rows, err := parse(one)
	if err != nil || len(rows) != 1 || rows[0].Name != "TestChallengeDistinct" || rows[0].Expect != "must reject" || rows[0].Covers[0] != "U2" {
		t.Fatal(rows, err)
	}
	for _, name := range []string{"TestUsed", "TestMain", "bad"} {
		if _, err := parse(strings.Replace(one, "TestDistinct", name, 1)); err == nil {
			t.Fatal(name)
		}
	}
	if _, err := parse(one + "," + strings.Replace(one, "TestDistinct", "TestChallengeDistinct", 1)); err == nil {
		t.Fatal("duplicate normalized name")
	}
	v.gaps = nil
	rows, err = parse(one)
	if err != nil || rows[0].Name != "TestDistinct" {
		t.Fatal(rows, err)
	}
}
