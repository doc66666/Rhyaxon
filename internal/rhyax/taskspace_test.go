package rhyax

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func artifact(c call, op, path, text string) (string, error) {
	arg, _ := json.Marshal(map[string]string{"path": path, "text": text})
	return c.Tool(c.ctx, functionCall{Name: op, Arguments: string(arg)})
}

func TestSharedReadsPrivateWritesBarrierAndTargetedCorrection(t *testing.T) {
	dir := t.TempDir()
	e, p := start(t, "")
	issue(t, e, Command{Op: "workspace", Text: dir})
	id, lead, worker := startPair(t, e, p)
	left, right := lead.Output+"/"+id+"/v.txt", worker.Output+"/"+id+"/v.txt"
	for _, c := range []call{lead, worker} {
		if _, err := artifact(c, "write_file", "v.txt", "owner "+c.Output); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		c           call
		file, owner string
	}{{lead, right, worker.Output}, {worker, left, lead.Output}} {
		if got, err := artifact(tc.c, "read_file", tc.file, ""); err != nil || got != "owner "+tc.owner {
			t.Fatal(got, err)
		}
		for _, op := range []string{"write_file", "edit_file", "make_dir", "trash_file", "run_command"} {
			if _, err := artifact(tc.c, op, tc.file, "changed"); err == nil {
				t.Fatal("peer modification", op)
			}
		}
		for _, file := range []string{"../v.txt", tc.owner + "/T999/v.txt", tc.c.Output + "/T999/v.txt", "C:/v.txt", strings.ToLower(tc.file)} {
			if _, err := artifact(tc.c, "read_file", file, ""); err == nil {
				t.Fatal("scope leaked", file)
			}
		}
	}
	steer := func(c call, target string) error {
		return c.Coordinate(c.ctx, functionCall{Name: "guide_member", Arguments: fmt.Sprintf(`{"worker":"%s","text":"补充接口精度"}`, target)})
	}
	if steer(worker, lead.Output) == nil || steer(lead, "A999") == nil {
		t.Fatal("invalid guide accepted")
	}
	if err := steer(lead, worker.Output); err != nil {
		t.Fatal(err)
	}
	interruptObserved(t, worker)
	old := worker
	worker = p.next(t, "member")
	if !strings.Contains(worker.Coordination, "接口精度") || worker.Guidance != "" || lead.ctx.Err() != nil || old.Output != worker.Output || !strings.Contains(worker.Context, "v.txt") {
		t.Fatal(worker.Input)
	}
	worker.output <- "draft supplied"
	waitFor(t, e, func(x *Session) bool { return !x.axon(worker.Output).active() })
	if lead.ctx.Err() != nil || len(p) > 0 || steer(lead, worker.Output) == nil {
		t.Fatal("completion preempted active lead or guide accepted too late")
	}
	lead.output <- "lead ready"
	review := p.next(t, "review")
	if review.Tool == nil || !strings.Contains(review.Context, "owner "+worker.Output) || !strings.Contains(review.Context, "owner "+lead.Output) {
		t.Fatal("no actual artifacts", review.Context)
	}
	if _, err := artifact(review, "write_file", right, "bad"); err == nil {
		t.Fatal("review wrote file")
	}
	if _, err := artifact(review, "read_file", right, ""); err != nil {
		t.Fatal(err)
	}
	review.output <- fmt.Sprintf(`{"action":"dispatch","assignments":[{"worker":"%s","step":"补充精度"}]}`, worker.Output)
	redo := p.next(t, "member")
	if redo.Output != worker.Output || len(redo.Snapshots) != 1 || !strings.Contains(redo.Step, "补充精度") || !strings.Contains(redo.Context, "draft supplied") {
		t.Fatal("lost member context", redo.Input)
	}
	if _, err := artifact(redo, "write_file", "v.txt", "precision=2"); err != nil {
		t.Fatal(err)
	}
	redo.output <- "revised"
	second := p.next(t, "review")
	if !strings.Contains(second.Context, "precision=2") || second.Output != lead.Output {
		t.Fatal(second.Input)
	}
	second.output <- finishReview
	s := stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 })
	msgs := s.Sessions[0].Messages
	last := msgs[len(msgs)-1]
	if len(last.Rounds) != 2 || len(last.Rounds[0].Members) != 1 || !strings.Contains(last.Text, "接下来") || last.Rounds[0].Members[0].Request == last.Rounds[1].Members[0].Request {
		t.Fatal(last)
	}
	for file, want := range map[string]string{left: "owner " + lead.Output, right: "precision=2"} {
		got, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil || string(got) != want {
			t.Fatal(err, string(got))
		}
	}
}

func TestQueuedMembersDoNotTriggerEarlyReview(t *testing.T) {
	e, p := start(t, "")
	// Exercise a queue deliberately. With unlimited slots two members may start first.
	limit := 2
	issue(t, e, Command{Op: "axonLimit", AxonLimit: &limit})
	confirmRelay(t, e, "紧急拆分，开发三端")
	p.next(t, "review").output <- `{"action":"dispatch","step":"管理端","assignments":[{"step":"桌面端"},{"step":"移动端"}]}`
	lead, w := pair(t, p)
	lead.output <- "manager"
	next := p.next(t, "member")
	if next.Output == w.Output || next.Output == lead.Output {
		t.Fatal("duplicate owner")
	}
	w.output <- "desktop"
	waitFor(t, e, func(x *Session) bool { return !x.axon(w.Output).active() })
	if len(p) != 0 || next.ctx.Err() != nil {
		t.Fatal("early notification")
	}
	next.output <- "mobile"
	r := p.next(t, "review")
	if !strings.Contains(r.Context, "desktop") || !strings.Contains(r.Context, "mobile") {
		t.Fatal(r.Context)
	}
	r.output <- finishReview
	stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 })
}

func TestUserChangeToMemberOutputRequiresApproval(t *testing.T) {
	dir := t.TempDir()
	e, p := start(t, "")
	issue(t, e, Command{Op: "workspace", Text: dir})
	id, w, h := startPair(t, e, p)
	if _, err := artifact(h, "write_file", "note.txt", "generated"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, h.Output, id, "note.txt")
	if err := os.WriteFile(file, []byte("user edit"), 0644); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := artifact(h, "write_file", "note.txt", "overwritten"); done <- err }()
	waitFor(t, e, func(x *Session) bool { return x.axon(h.Output).Approval != nil })
	if w.ctx.Err() != nil {
		t.Fatal("lead cancelled by member approval")
	}
	issue(t, e, Command{Op: "cancel", Target: id})
	if err := <-done; err == nil {
		t.Fatal("foreign revision accepted")
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "user edit" {
		t.Fatal(err, string(data))
	}
}

func TestExistingProjectKeepsMemberFilesSeparate(t *testing.T) {
	s := &taskSpace{Home: "A12/T03", Roots: []string{"A07/T03", "A12/T03"}, Existing: true, Project: "ledger"}
	for _, tool := range []string{"write_file", "edit_file", "trash_file"} {
		if _, err := s.resolve(tool, "ledger/money.go"); err == nil {
			t.Fatal("member can change or shadow authorized source", tool)
		}
	}
	for _, tool := range []string{"read_file", "write_file"} {
		if p, err := s.resolve(tool, "money.go"); err != nil || p != "A12/T03/money.go" {
			t.Fatal(tool, p, err)
		}
	}
	if p, err := s.resolve("read_file", "ledger/money.go"); err != nil || p != "ledger/money.go" {
		t.Fatal(p, err)
	}
	s.Home = s.Roots[0]
	if p, err := s.resolve("edit_file", "ledger/money.go"); err != nil || p != "ledger/money.go" {
		t.Fatal(p, err)
	}
}

func TestReuseDoesNotBorrowOldTaskHome(t *testing.T) {
	dir := t.TempDir()
	e, p := start(t, "")
	issue(t, e, Command{Op: "workspace", Text: dir})
	first := confirmRelay(t, e, "每分钟持续推进开发接口")
	p.next(t, "review").output <- firstDispatch
	w := p.next(t, "execute")
	if _, err := artifact(w, "write_file", "out.md", "first"); err != nil {
		t.Fatal(err)
	}
	w.output <- "complete"
	p.next(t, "review").output <- finishReview
	stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 })
	second := confirmRelay(t, e, "每分钟持续推进开发另一套接口")
	p.next(t, "review").output <- firstDispatch
	next := p.next(t, "execute")
	if next.Output != w.Output || first == second || next.Home == w.Home {
		t.Fatal("wrong reuse", next.Input)
	}
	if _, err := artifact(next, "write_file", w.Home+"/out.md", "bad"); err == nil {
		t.Fatal("reused actor modified old task")
	}
	if _, err := artifact(next, "write_file", "out.md", "second"); err != nil {
		t.Fatal(err)
	}
	for home, want := range map[string]string{w.Home: "first", next.Home: "second"} {
		b, err := os.ReadFile(filepath.Join(dir, home, "out.md"))
		if err != nil || string(b) != want {
			t.Fatal(err, home, string(b))
		}
	}
	issue(t, e, Command{Op: "cancel", Target: second})
}

// The HTTP server is held inside the second inference. After steering, the
// third call must see the entire original response, not a 700-character log.
func TestWireGuidanceContinuesOriginalToolTranscript(t *testing.T) {
	var step atomic.Int32
	held := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []wireMessage }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		switch step.Add(1) {
		case 1:
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"read1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"original.txt\"}"}}]}}]}`)
		case 2:
			close(held)
			select {
			case <-r.Context().Done():
			case <-release:
			}
		case 3:
			n := len(body.Messages)
			if n < 5 || body.Messages[n-1].Role != "user" || !strings.Contains(body.Messages[n-1].Content, "补充数量") ||
				body.Messages[n-2].ToolID != "read1" || !strings.Contains(body.Messages[n-2].Content, "END-946") || len(body.Messages[n-3].Calls) != 1 || !strings.Contains(body.Messages[n-4].Content, "original.txt") {
				t.Error("tool exchange or original task was replaced")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
		default:
			t.Error("unexpected replay")
		}
	}))
	defer srv.Close()
	defer close(release)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "original.txt"), []byte(strings.Repeat("a", 1200)+"END-946"), 0644); err != nil {
		t.Fatal(err)
	}
	model, err := NewChatModel(srv.URL, "fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	e, err := New("", model)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	issue(t, e, Command{Op: "workspace", Text: dir})
	send(t, e, "chat", "后台处理，读取 original.txt 并汇总", "")
	select {
	case <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("wire stalled")
	}
	a := snapshot(t, e).Axons[0]
	issue(t, e, Command{Op: "steer", Request: a.Request, Text: "补充数量"})
	x := waitFor(t, e, func(x *Session) bool { return !x.axon(a.ID).active() })
	if x.axon(a.ID).Result != "ok" || step.Load() != 3 || x.axon(a.ID).Actions != 1 {
		t.Fatal(x.axon(a.ID), step.Load())
	}
	raw, _, _ := e.Snapshot()
	if strings.Contains(string(raw), "END-946") {
		t.Fatal("private exchange persisted")
	}
}

func TestCompletionScopeRejectsStaleCallbacks(t *testing.T) {
	s := taskSpace{Home: "A01/T03", Roots: []string{"A01/T03", "A02/T03"}, Source: map[string]string{"core": "A01/T03", "api": "A02/T03"}, Project: "project"}
	if p, err := s.resolve("write_file", "core/debug_test.go"); err != nil || p != "A01/T03/core/debug_test.go" {
		t.Fatal("missing private debug scope", p, err)
	}
	if _, err := s.resolve("write_file", "api/debug_test.go"); err == nil {
		t.Fatal("cross-worker debug write")
	}
	for _, v := range []string{"api/api.go", "A02/T03/api/api.go", "project/api/api.go", "core/../../api/bad.go", "acceptance/test.go", "core/main_test.go"} {
		if _, err := s.resolve("write_file", v); err == nil {
			t.Fatal(v)
		}
	}
	p, err := s.resolve("read_file", "project/api/api.go")
	if err != nil || p != "A02/T03/api/api.go" {
		t.Fatal(err, p)
	}
	if _, err := s.resolve("make_dir", "A01/T03"); err == nil {
		t.Fatal("root mutation")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (&Engine{running: map[string]*job{}}).inspect(ctx, &job{}, functionCall{Name: "read_file", Arguments: "{}"}); err == nil {
		t.Fatal("stale access")
	}
}
