package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/sandbox"
)

func countFallback(x *Session) int {
	n := 0
	for _, m := range x.Messages {
		if m.Notice && strings.Contains(m.Text, "已关闭并行处理") {
			n++
		}
	}
	return n
}
func TestSandboxPreflightFallsBackOnlyForThisTask(t *testing.T) {
	dir := t.TempDir()
	e, p := start(t, "")
	issue(t, e, Command{Op: "workspace", Text: dir})
	var n atomic.Int32
	e.mu.Lock()
	e.probeSandbox = func(context.Context) error {
		if n.Add(1) == 1 {
			return fmt.Errorf("%w: missing isolation provider", sandbox.ErrUnavailable)
		}
		return nil
	}
	e.mu.Unlock()
	id := confirmRelay(t, e, "紧急拆分，整理报表")
	plan := p.next(t, "review")
	if plan.PlanningTeam || !plan.Unsandboxed || countFallback(snapshot(t, e)) != 1 {
		t.Fatal("preflight notice/role", plan.Input)
	}
	plan.output <- firstDispatch
	w := p.next(t, "execute")
	if !w.Unsandboxed || w.Coordinate != nil || w.TaskID != id || w.Output != plan.Output || len(p) > 0 {
		t.Fatal("failed to pin owner")
	}
	if _, err := artifact(w, "write_file", "owned.txt", "report"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		out, err := w.Tool(w.ctx, functionCall{Name: "run_command", Arguments: `{"command":"echo fallback-ok"}`})
		if err == nil && !strings.Contains(out, "fallback-ok") {
			err = errors.New("missing native output")
		}
		done <- err
	}()
	s := waitFor(t, e, func(s *Session) bool { return s.axon(w.Output).Approval != nil })
	app := s.axon(w.Output).Approval
	if app.Preview != "echo fallback-ok" || !strings.Contains(app.Reason, w.Home) {
		t.Fatal("missing confirmation", app)
	}
	issue(t, e, Command{Op: "approve", Target: w.Output, Confirm: app.ID})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	w.output <- "done"
	review := p.next(t, "review")
	tools, _ := json.Marshal(workerTools(review.Input, false))
	if strings.Contains(string(tools), "run_command") {
		t.Fatal("unapproved host command on review")
	}
	review.output <- finishReview
	s = stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 }).Sessions[0]
	if countFallback(s) != 1 || len(s.Axons) != 1 || s.Messages[len(s.Messages)-1].Rounds[0].Fallback == "" {
		t.Fatal("missing persistent fallback")
	}
	if b, err := os.ReadFile(filepath.Join(dir, w.Home, "owned.txt")); err != nil || string(b) != "report" {
		t.Fatal(string(b), err)
	}
	_, lead, member := startPair(t, e, p)
	if lead.Unsandboxed || member.Unsandboxed || n.Load() != 2 {
		t.Fatal("fallback leaked to next task")
	}
}
func TestLateSandboxLossDrainsBeforeLeadResumes(t *testing.T) {
	dir := t.TempDir()
	e, p := start(t, "")
	issue(t, e, Command{Op: "workspace", Text: dir})
	id, w, h := startPair(t, e, p)
	if _, err := artifact(h, "write_file", "owned.txt", "member content"); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	j := e.running[h.Output]
	e.mu.Unlock()
	if err := e.lostSandbox(j, sandbox.ErrUnavailable); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	interruptObserved(t, h)
	interruptObserved(t, w)
	solo := p.next(t, "execute")
	if !solo.Unsandboxed || solo.Output != w.Output || solo.TaskID != id || len(p) != 0 || solo.Coordinate != nil {
		t.Fatal("incorrect handoff", solo.Input)
	}
	if out, err := artifact(solo, "read_file", h.Home+"/owned.txt", ""); err != nil || out != "member content" {
		t.Fatal(out, err)
	}
	if _, err := artifact(solo, "write_file", h.Home+"/owned.txt", "changed"); err == nil {
		t.Fatal("changed retired output")
	}
	if _, err := artifact(h, "write_file", "ghost.txt", "stale"); err == nil {
		t.Fatal("stale member still allowed")
	}
	solo.output <- "done"
	p.next(t, "review").output <- finishReview
	s := stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 }).Sessions[0]
	if countFallback(s) != 1 || len(s.Messages[len(s.Messages)-1].Rounds) != 1 {
		t.Fatal("lost round")
	}
}
func TestResumeAndCompactRebasesTranscript(t *testing.T) {
	var step atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []wireMessage }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		n := step.Add(1)
		if n == 1 {
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"compact","type":"function","function":{"name":"compress_context","arguments":"{\"text\":\"keep\"}"}}]}}]}`)
			return
		}
		if len(body.Messages) < 2 || !strings.Contains(body.Messages[1].Content, "retained") || !strings.Contains(body.Messages[1].Content, "updated") {
			t.Error("lost instruction after compression")
		}
		if n == 2 {
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"read","type":"function","function":{"name":"read_file","arguments":"{}"}}]}}]}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
	}))
	defer srv.Close()
	model, err := NewChatModel(srv.URL, "fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	c := &continuation{messages: []wireMessage{{Role: "system"}, {Role: "user"}, {Role: "assistant"}, {Role: "user"}, {Role: "assistant"}}}
	out, err := model.Generate(t.Context(), Input{Role: "execute", Goal: "first", Guidance: "updated, compact the context", continuation: c, Compact: func(string) (string, error) { return "retained", nil }, Tool: func(context.Context, functionCall) (string, error) { return "seen", nil }})
	if err != nil || out != "ok" || step.Load() != 3 {
		t.Fatal(out, err)
	}
}

func TestSingleWorkerCannotReplayCommandAfterRealStagingFailure(t *testing.T) {
	dir := t.TempDir()
	unusable := filepath.Join(dir, "file-not-directory")
	if err := os.WriteFile(unusable, []byte("occupied"), 0600); err != nil {
		t.Fatal(err)
	}
	e, p := start(t, "")
	issue(t, e, Command{Op: "workspace", Text: dir})
	send(t, e, "chat", "后台处理，调试程序", "")
	worker := p.next(t, "execute")
	t.Run("cannot stage", func(t *testing.T) {
		for _, name := range []string{"TMP", "TEMP", "TMPDIR"} {
			t.Setenv(name, unusable)
		}
		if err := sandbox.Probe(t.Context()); !errors.Is(err, sandbox.ErrUnavailable) {
			t.Fatal("incorrect probe classification", err)
		}
		_, err := worker.Tool(worker.ctx, functionCall{Name: "run_command", Arguments: `{"command":"echo not-run"}`})
		if !errors.Is(err, context.Canceled) {
			t.Fatal("old turn did not stop", err)
		}
	})
	interruptObserved(t, worker)
	retry := p.next(t, "execute")
	x := snapshot(t, e)
	if retry.Output != worker.Output || retry.Home != worker.Home || !retry.Unsandboxed || countFallback(x) != 1 || x.axon(worker.Output).Approval != nil {
		t.Fatal("expected one explicit mode change, no automatic command replay")
	}
	retry.output <- "complete"
	waitFor(t, e, func(s *Session) bool { return !s.axon(worker.Output).active() })
}

func TestToolBatchCompletesPastOldLimitAndReturnsEvidence(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []wireMessage
			Tools    []any
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		var msg wireMessage
		msg.Role = "assistant"
		switch requests.Add(1) {
		case 1:
			for i := range 25 {
				msg.Calls = append(msg.Calls, toolCall{ID: fmt.Sprint(i), Type: "function", Function: functionCall{Name: "read_file", Arguments: "{}"}})
			}
		case 2:
			n := len(body.Messages)
			if len(body.Tools) == 0 || n < 27 || body.Messages[n-1].ToolID != "24" || body.Messages[n-1].Content != "read 25" || body.Messages[n-2].Content != "read 24" {
				t.Error("lost tool replies")
			}
			msg.Content = "finished"
		default:
			t.Error("unexpected retry")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": msg}}})
	}))
	defer srv.Close()
	model, err := NewChatModel(srv.URL, "fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	result, err := model.Generate(t.Context(), Input{Role: "execute", MultiProject: true, Goal: "read", Tool: func(context.Context, functionCall) (string, error) {
		calls++
		return fmt.Sprintf("read %d", calls), nil
	}})
	if err != nil || calls != 25 || result != "finished" {
		t.Fatal(calls, result, err)
	}
}
