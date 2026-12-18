package rhyax

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func TestReworkSelectsOnlyCompletedDirectImports(t *testing.T) {
	g := &TaskGraph{Task: "t", Lead: "A"}
	g.bind("module/app", "A", "r", "module/dep", "module/stopped", "contract")
	g.bind("module/dep", "B", "b", "module/transitive")
	g.bind("module/second", "A", "r", "module/dep")
	r := Relay{Round: 2, Team: g, Members: []Contribution{
		{Worker: "B", Module: "dep", Revision: "b2"}, {Worker: "C", Module: "transitive", Revision: "c"},
		{Worker: "D", Module: "stopped", Failed: true, Revision: "d"},
	}}
	a := &Axon{ID: "A", Request: "r", Relay: "t", Parents: []string{"a"}}
	if got := r.dependencyHeads(a); !slices.Equal(got, []string{"b2"}) {
		t.Fatal(got)
	}
	for _, change := range []func(){func() { a.Request = "old" }, func() { a.Relay = "other" }, func() { r.Round = 1 }, func() { r.Fallback = "no sandbox" }} {
		change()
		if len(r.dependencyHeads(a)) != 0 {
			t.Fatal("unexpected merge")
		}
		a.Request, a.Relay, r.Round = "r", "t", 2
	}
}

func TestFastWriterOnlyForInitialCodeGeneration(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Thinking struct{ Type string }
			Effort   string `json:"reasoning_effort"`
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": wireMessage{Role: "assistant", Content: p.Thinking.Type + "-" + p.Effort}}}})
	}))
	defer server.Close()
	m, err := NewChatModel(server.URL, "fixture", "")
	auditOK(t, err)
	m.deep = true
	for _, role := range []string{"design", "spec-audit", "testgen", "update-tests", "challenge-cases"} {
		for _, fast := range []bool{true, false} {
			got, err := m.Generate(t.Context(), Input{Role: role, Goal: "test", fastWriter: fast})
			auditOK(t, err)
			want := "enabled-high"
			if fast && (role == "testgen" || role == "update-tests") {
				want = "disabled-"
			}
			if got != want {
				t.Fatal(role, fast, got)
			}
		}
	}
}

func TestGreenBuildCannotReleaseUncheckedChallenge(t *testing.T) {
	e, _ := start(t, "")
	e.mu.Lock()
	defer e.mu.Unlock()
	a := &Acceptance{Auto: true, Plan: &Blueprint{}, Locked: map[string]string{}}
	r := &Relay{Phase: "verify", Round: 1, History: []RoundReceipt{{}}, Acceptance: a}
	tm := &Timer{ID: "T04", Goal: "完成验收", Relay: r}
	e.state.Timers = []*Timer{tm}
	report := func(strength *workspace.Strength) *job {
		return &job{key: tm.ID, verify: &verificationJob{challenge: true, evidence: &workspace.Verification{
			Build: "pass", Test: "pass", Tests: []string{"TestOrdinary"}, Digest: "snap", Strength: strength,
		}}}
	}
	original := &workspace.Strength{Survived: []string{"field"}}
	e.verified(report(original), nil)
	if a.Probe != original || r.Paused || r.Phase != "verify" {
		t.Fatal("released before challenge")
	}
	a.ChallengeFor = len(e.requirements(tm))
	e.verified(report(&workspace.Strength{Inconclusive: []string{"timeout"}}), nil)
	if !r.Paused || r.Phase == "review" || a.Latest.Before != original || a.Probe != nil {
		t.Fatal("inconclusive probe was accepted")
	}
}

func TestLateDeliveryReviewCannotReleaseOrDesignAgainstStaleAPI(t *testing.T) {
	e, _ := start(t, "")
	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.owner()
	lead := &Axon{ID: "A07", Request: "F10", Relay: "T04", Status: "completed", Applied: 1}
	x.Axons = append(x.Axons, lead)
	g := &TaskGraph{Task: lead.Relay, Lead: lead.ID}
	g.bind("implementation", lead.ID, lead.Request)
	a := &Acceptance{Auto: true, ByClause: true, Plan: &Blueprint{Modules: []Module{{Name: "lib", Contract: "package lib"}}}, Latest: &workspace.Verification{Build: "pass", Test: "pass", Tests: []string{"TestOld"}, Digest: "old"}}
	r := &Relay{Phase: "review", Round: 1, Limit: 8, Owner: lead.ID, Team: g, Urgent: true, Released: true, History: []RoundReceipt{{Worker: lead.ID, Request: lead.Request}}, Acceptance: a}
	tm := &Timer{ID: lead.Relay, Goal: "原始要求", Relay: r}
	e.state.Timers = []*Timer{tm}
	for _, note := range []string{"执行时追加", "交付后追加。第二项"} {
		m := e.state.message(x, "user", note)
		m.UpdateFor = tm.ID
		r.Inbox = append(r.Inbox, m.ID)
	}
	before := e.requirementsThrough(tm, e.deliveredThrough(tm))
	if len(before) != 2 || before[1].ID != "U2" || len(e.requirements(tm)) != 4 {
		t.Fatal(before)
	}
	data := map[string]any{}
	e.acceptanceContext(tm, data)
	if got := data["postDelivery"].([]Criterion); len(got) != 2 || got[0].ID != "U3" || data["contract"] == nil {
		t.Fatal(data)
	}
	tooLong, _ := json.Marshal(map[string]string{"action": "dispatch", "step": "new API", "ruling": strings.Repeat("文", 801)})
	e.reviewed(&job{key: tm.ID, input: Input{Output: lead.ID}}, string(tooLong), nil)
	if r.Paused || r.Phase != "review" || a.RulingRetries != 1 || len(g.Decisions) != 0 {
		t.Fatal("truncated or lost ruling")
	}
	e.reviewed(&job{key: tm.ID, input: Input{Output: lead.ID}}, `{"action":"done","summary":"old result","ruling":"lib.Request 增加 Code string"}`, nil)
	if r.Phase != "ready" || r.MemberOnly || r.Paused || len(g.Decisions) != 1 || r.Step == "" || e.project(tm.ID) == nil || a.RulingRetries != 0 {
		t.Fatal(r.Phase, r.Reason, r.Step, g.Decisions)
	}
	lead.Applied = len(r.Inbox)
	if e.deliveredThrough(tm) != 2 || len(uncoveredUpdates(a.Plan, e.requirements(tm))) != 3 {
		t.Fatal("lost pending additions")
	}
	r.Phase = "verify"
	a.Locked = map[string]string{"suite": "fixed"}
	a.Probe = &workspace.Strength{Survived: []string{"probe"}}
	a.ChallengeFor = 4
	first := a.Plan
	e.verified(&job{key: tm.ID, verify: &verificationJob{design: true, contractGap: "missing input", draft: "rejected", plan: &Blueprint{}}}, nil)
	if !e.needsDelivery(tm) || a.Plan != first || a.Locked["suite"] != "fixed" || a.Draft != "" || a.Probe != nil || a.ChallengeFor != 0 || r.Phase != "verify" {
		t.Fatal("lost or replaced frozen scope")
	}
	j := &job{key: tm.ID, verify: &verificationJob{evidence: a.Latest}}
	e.verified(j, nil)
	if r.Phase != "review" || !e.needsDelivery(tm) {
		t.Fatal("contract gap bypassed review")
	}
	data = map[string]any{}
	e.acceptanceContext(tm, data)
	if data["unobservable"] != "missing input" || data["contract"] == nil {
		t.Fatal(data)
	}
}

func TestFocusedFollowupRequiresDecreasingBlindSpots(t *testing.T) {
	e, _ := start(t, "")
	e.mu.Lock()
	defer e.mu.Unlock()
	a := &Acceptance{Auto: true, Plan: &Blueprint{}, Locked: map[string]string{}}
	r := &Relay{Phase: "verify", Round: 1, History: []RoundReceipt{{}}, Acceptance: a}
	tm := &Timer{ID: "T04", Goal: "完成验收", Relay: r}
	e.state.Timers = []*Timer{tm}
	for n, missing := range [][]string{{"a", "b"}, {"b"}, {"b"}} {
		a.ChallengeFor = len(e.requirements(tm))
		res := &workspace.Verification{Build: "pass", Test: "pass", Tests: []string{"TestA"}, Digest: "snap", Strength: &workspace.Strength{Survived: missing}}
		e.verified(&job{key: tm.ID, verify: &verificationJob{evidence: res}}, nil)
		if n < 2 && (r.Paused || a.Probe != res.Strength || a.ChallengeFor != 0) {
			t.Fatal("did not request targeted checks", n)
		}
	}
	if !r.Paused || len(r.History[0].RiskPasses) != 2 || narrowerRisks([]string{"a", "b"}, []string{"x"}) {
		t.Fatal("repeated or unrelated gaps treated as progress")
	}
}

func TestProjectBudgetRequiresProgressAndBoundsDuplicateReads(t *testing.T) {
	for _, progress := range []bool{false, true} {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var p struct {
				Tools    []json.RawMessage
				Messages []wireMessage
			}
			if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
				t.Error(err)
				return
			}
			n := requests.Add(1)
			if len(p.Tools) == 0 {
				if !strings.Contains(p.Messages[len(p.Messages)-1].Content, "未产生新进展") {
					t.Error("no read-only wrapup")
				}
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"report"}}]}`)
				return
			}
			msg := wireMessage{Role: "assistant"}
			for i := 0; i < 34; i++ {
				op := "read_file"
				args := `{"path":"lib.go"}`
				if progress && i < 2 {
					op = "write_file"
					args = fmt.Sprintf(`{"path":"%d.go","text":"package x"}`, i)
				}
				msg.Calls = append(msg.Calls, toolCall{ID: fmt.Sprintf("%d-%d", n, i), Type: "function", Function: functionCall{Name: op, Arguments: args}})
			}
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}})
		}))
		m, err := NewChatModel(server.URL, "fixture", "")
		auditOK(t, err)
		calls := 0
		answer, err := m.Generate(t.Context(), Input{Role: "member", MultiProject: true, evidence: true, Goal: "test", Tool: func(context.Context, functionCall) (string, error) { calls++; return "ok", nil }})
		server.Close()
		auditOK(t, err)
		want := 2
		if progress {
			want = 4
		}
		if answer != "report" || calls != want || requests.Load() != 2 {
			t.Fatal(answer, calls, requests.Load())
		}
	}
}

func TestProductiveModuleCanContinuePastOldToolCeiling(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Tools []json.RawMessage }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		n := int(requests.Add(1))
		if len(body.Tools) == 0 {
			t.Error("stopped despite new edits")
		}
		if n >= 37 {
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"finished"}}]}`)
			return
		}
		op := functionCall{Name: "edit_file", Arguments: fmt.Sprintf(`{"path":"model.go","old":"const N=%d","new":"const N=%d"}`, n, n+1)}
		msg := wireMessage{Role: "assistant", Calls: []toolCall{{ID: fmt.Sprint(n), Type: "function", Function: op}}}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}})
	}))
	defer server.Close()
	m, err := NewChatModel(server.URL, "fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	e, err := New("", m)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e.mu.Lock()
	x := e.owner()
	a := &Axon{ID: "A99", Status: "running"}
	x.Axons = append(x.Axons, a)
	j := &job{key: a.ID, session: x.ID, ctx: ctx, cancel: cancel, input: Input{Role: "execute", MultiProject: true, Goal: "test"}}
	e.running[j.key] = j
	e.mu.Unlock()
	in := j.input
	in.Tool = func(_ context.Context, op functionCall) (string, error) {
		var args workspace.Args
		if err := json.Unmarshal([]byte(op.Arguments), &args); err != nil {
			return "", err
		}
		gate, err := e.authorize(j, workspace.Action{Args: args})
		if err != nil || gate != nil {
			t.Errorf("unexpected stop: %v %v", gate, err)
		}
		return "ok", err
	}
	got, err := m.Generate(ctx, in)
	e.mu.Lock()
	calls := a.Actions
	e.mu.Unlock()
	if err != nil || calls != 36 || got != "finished" {
		t.Fatal(err, calls, got)
	}
	gate, err := e.authorize(j, workspace.Action{Reason: "仍需用户确认"})
	if err != nil || gate == nil {
		t.Fatal("approval boundary lost", err)
	}
}
