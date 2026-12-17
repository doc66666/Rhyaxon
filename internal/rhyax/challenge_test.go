package rhyax

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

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
