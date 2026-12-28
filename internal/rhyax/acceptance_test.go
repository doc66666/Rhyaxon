package rhyax

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func TestAcceptanceGate(t *testing.T) {
	e := &Engine{}
	x := e.state.newSession()
	goal := "修复对账。按账户升序输出"
	v := &workspace.Verification{Build: "pass", Test: "fail", Tests: []string{"TestSort"}, Digest: "fake"}
	r := &Relay{Round: 1, Limit: 5, Phase: "review", Acceptance: &Acceptance{Latest: v}, History: []RoundReceipt{{Worker: "A1", Revision: "v1", Check: v}}}
	task := &Timer{ID: "T1", Goal: goal, Next: time.Now().Add(time.Hour).UnixMilli(), Every: 60000, Relay: r}
	e.state.Timers = []*Timer{task}
	update := e.state.message(x, "user", "改成降序，增加 TestDesc")
	update.UpdateFor = task.ID
	r.Inbox = []string{update.ID}
	reqs := e.requirements(task)
	if len(reqs) != 3 || reqs[2].ID != "U3" {
		t.Fatal(reqs)
	}
	j := e.reviewJob(task)
	if !strings.Contains(j.input.Guidance, "TestDesc") || !strings.Contains(j.input.Context, "按账户升序") {
		t.Fatal(j.input)
	}
	done := func(rows []Criterion) {
		r.Phase = "review"
		raw, _ := json.Marshal(map[string]any{"action": "done", "summary": "全通过", "criteria": rows})
		e.reviewed(j, string(raw), nil)
	}
	answers := []Criterion{{ID: "R1", Status: "pass", Evidence: "TestSort"}, {ID: "R2", Status: "superseded", By: "U3", Evidence: "顺序有变化"}, {ID: "U3", Status: "pass", Evidence: "TestDesc"}}
	done(answers)
	if r.Phase != "waiting" || !strings.Contains(r.Step, "未通过") {
		t.Fatal("a model overrode a failing test")
	}
	v.Test = "pass"
	done(answers[:2])
	if r.Phase != "review" || r.Acceptance.Retries != 1 || r.Round != 1 {
		t.Fatal("missing verdict triggered more writes")
	}
	done(answers)
	if r.Phase != "waiting" || !strings.Contains(r.Step, "U3") {
		t.Fatal("invented test accepted")
	}
	v.Tests = append(v.Tests, "TestDesc")
	j.stale = true
	done(answers)
	if r.Phase != "verify" {
		t.Fatal("stale test results accepted")
	}
	j.stale = false
	done(answers)
	if len(e.state.Timers) != 0 || !strings.Contains(x.Messages[len(x.Messages)-1].Text, "2 个测试通过") {
		t.Fatal("valid completion rejected")
	}
}

func TestAcceptanceTargetAndTestIntegrity(t *testing.T) {
	now := time.Now()
	for _, q := range []string{"每分钟持续推进 Go 自动验收[../private]", "每分钟持续推进 Go 自动验收[.] Go 自动验收[B]", "每分钟持续推进 Go 自动验收[]", "每分钟持续推进 Go 自动验收[a07/T03]", "每分钟持续推进 Go 自主验收[A12\\M03]", "每分钟持续推进 Go 自动验收[timer/F01]"} {
		if _, err := (timerAxon{}).plan(q, now); err == nil {
			t.Fatal("ambiguous scope accepted", q)
		}
	}
	root := t.TempDir()
	path := filepath.Join(root, "core_test.go")
	if err := os.WriteFile(path, []byte("package core"), 0600); err != nil {
		t.Fatal(err)
	}
	w, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	s, err := w.SnapshotGo(".")
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{space: w}
	if err := os.WriteFile(path, []byte("package changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.verify(&job{verify: &verificationJob{dir: ".", locked: s.Tests}}); err == nil || !strings.Contains(err.Error(), "基线") {
		t.Fatal(err)
	}
}

func TestNativeCheckResultsInvalidateStaleFinish(t *testing.T) {
	e := &Engine{}
	e.state.newSession()
	r := &Relay{Round: 1, Limit: 4, Phase: "review", History: []RoundReceipt{{Worker: "A1", Step: "实现功能"}}}
	task := &Timer{ID: "T1", Relay: r, Next: time.Now().Add(time.Hour).UnixMilli()}
	e.state.Timers = []*Timer{task}
	cmd := workspace.Action{Tool: "run_command", Args: workspace.Args{Command: "go test ./..."}}
	r.observeCommand(cmd, "exit 1\nexit 0\nfail", nil)
	e.reviewed(&job{key: "T1"}, finishReview, nil)
	if len(e.state.Timers) != 1 || r.Phase != "waiting" || !strings.Contains(r.Step, "exit 1") {
		t.Fatal("failure was ignored")
	}
	r.observeCommand(cmd, "exit 0\nok", nil)
	if r.pendingChecks() != "" {
		t.Fatal("rerun not counted")
	}
	r.observeCommand(workspace.Action{Tool: "edit_file"}, "", nil)
	if r.pendingChecks() == "" {
		t.Fatal("stale results accepted")
	}
	cmd.Args.Command += " && echo ok"
	r.observeCommand(cmd, "exit 0\nok", nil)
	if r.pendingChecks() == "" {
		t.Fatal("composite output counted as test")
	}
}

func TestManagerSceneAffinity(t *testing.T) {
	slots := []slot{{ID: "writer", Scene: "写作", Idle: true}, {ID: "ledger", Scene: "go/ledger", Idle: true}, {ID: "generic", Idle: true}}
	for q, want := range map[string]string{"Go 自动验收[ledger]": "ledger", "后台处理，润色文案": "writer", "后台处理 场景[新场景]": "generic"} {
		d, err := (Manager{}).assign(slots, nil, q)
		if err != nil || d.Actor != want {
			t.Fatal(q, d, err)
		}
	}
}

func pair(t *testing.T, p probe) (call, call) {
	t.Helper()
	var worker, helper call
	for range 2 {
		select {
		case c := <-p:
			if c.Role == "execute" {
				worker = c
			} else if c.Role == "member" {
				helper = c
			} else {
				t.Fatal(c.Role)
			}
		case <-time.After(8 * time.Second):
			t.Fatal("urgent pair not running")
		}
	}
	if (helper.Tool == nil) != (worker.Tool == nil) || worker.Output == helper.Output || worker.Output == "" || helper.Output == "" {
		t.Fatal("urgent roles not separated")
	}
	return worker, helper
}

func TestUrgentSplitAndControl(t *testing.T) {
	for _, stop := range []bool{true, false} {
		root := t.TempDir()
		e, p := start(t, "")
		issue(t, e, Command{Op: "workspace", Text: root})
		id := confirmRelay(t, e, "每隔5分钟持续推进紧急拆分，检查文件")
		p.next(t, "review").output <- firstDispatch
		w, h := pair(t, p)
		if w.Tool == nil {
			t.Fatal("primary lost file tools")
		}
		issue(t, e, Command{Op: "steer", Request: id, Text: "加上负数检查"})
		<-w.ctx.Done()
		<-h.ctx.Done()
		w, h = pair(t, p)
		if !strings.Contains(w.Guidance, "负数") || !strings.Contains(h.Guidance, "负数") {
			t.Fatal("missed steering")
		}
		if stop {
			issue(t, e, Command{Op: "pause", Target: id})
			<-w.ctx.Done()
			<-h.ctx.Done()
			issue(t, e, Command{Op: "resume", Target: id})
			w, h = pair(t, p)
			issue(t, e, Command{Op: "cancel", Target: id})
			<-w.ctx.Done()
			<-h.ctx.Done()
		} else {
			w.output <- "有结果"
			byPhase(t, e, "review")
			if len(p) > 0 {
				t.Fatal("review before analysis")
			}
			h.output <- "核对下溢"
			rev := p.next(t, "review")
			if !strings.Contains(rev.Context, "核对下溢") || !strings.Contains(rev.Context, "有结果") {
				t.Fatal(rev.Context)
			}
			rev.output <- finishReview
		}
		stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 })
		e.Close()
	}
}
