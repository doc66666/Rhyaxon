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

const firstDispatch = `{"action":"dispatch","step":"读取资料，再起草说明"}`
const nextDispatch = `{"action":"dispatch","summary":"说明已起草","step":"根据初稿补上验收用例"}`
const finishReview = `{"action":"done","summary":"两项已交付"}`

func stateWith(t *testing.T, e *Engine, ready func(State) bool) State {
	t.Helper()
	deadline := time.NewTimer(12 * time.Second)
	defer deadline.Stop()
	for {
		raw, _, ch := e.Snapshot()
		var s State
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		if ready(s) {
			return s
		}
		select {
		case <-ch:
		case <-deadline.C:
			t.Fatal("state timeout", string(raw))
		}
	}
}
func byPhase(t *testing.T, e *Engine, phase string) *Timer {
	t.Helper()
	return stateWith(t, e, func(s State) bool {
		return len(s.Timers) == 1 && s.Timers[0].Relay != nil && s.Timers[0].Relay.Phase == phase
	}).Timers[0]
}
func confirmRelay(t *testing.T, e *Engine, q string) string {
	t.Helper()
	send(t, e, "chat", q, "")
	proposal := cardID(t, e, "timer")
	issue(t, e, Command{Op: "answer", Target: proposal, Text: "可以"})
	s := stateWith(t, e, func(s State) bool {
		if len(s.Timers) == 0 {
			return false
		}
		last := s.Timers[len(s.Timers)-1]
		return last.Relay != nil && last.Relay.Phase == "review"
	})
	return s.Timers[len(s.Timers)-1].ID
}
func TestRelayClockChatSteerRestartAndHandoff(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	e, p := start(t, file)
	id := confirmRelay(t, e, "每隔一分钟持续推进接口开发，最多三轮")
	review := p.next(t, "review")
	if review.Tool != nil || review.Stream != nil || review.Goal != "接口开发" {
		t.Fatal(review.Input)
	}
	send(t, e, "chat", "春天是什么颜色", "")
	p.next(t, "chat").output <- "绿色"
	waitFor(t, e, func(x *Session) bool { return x.Messages[len(x.Messages)-1].Text == "绿色" })
	review.output <- firstDispatch
	a := p.next(t, "execute")
	if a.Output == "timer" || !strings.Contains(a.Step, "起草") {
		t.Fatal(a.Input)
	}
	cursor := byPhase(t, e, "working")
	if err := e.tick(time.UnixMilli(cursor.Next)); err != nil {
		t.Fatal(err)
	}
	if len(p) != 0 || byPhase(t, e, "working").Relay.Round != 1 {
		t.Fatal("overlapping invocation")
	}
	issue(t, e, Command{Op: "steer", Request: id, Text: "补充格式为中文"})
	<-a.ctx.Done()
	b := p.next(t, "execute")
	if b.Output != a.Output || !strings.Contains(b.Guidance, "中文") {
		t.Fatal(b.Input)
	}
	b.output <- "初稿 CHART-87"
	review = p.next(t, "review")
	if !strings.Contains(review.Context, "CHART-87") || strings.Contains(review.Context, "绿色") {
		t.Fatal(review.Context)
	}
	review.output <- nextDispatch
	pending := byPhase(t, e, "waiting")
	if len(pending.Relay.History) != 1 || pending.Relay.Limit != 3 {
		t.Fatal(pending)
	}
	first := pending.Relay.History[0]
	send(t, e, "chat", "补充：再写一条异常用例", "")
	e.Close()
	e, p = start(t, file)
	if len(p) != 0 {
		t.Fatal("premature replay")
	}
	issue(t, e, Command{Op: "pause", Target: id})
	if err := e.tick(time.UnixMilli(pending.Next)); err != nil {
		t.Fatal(err)
	}
	if len(p) != 0 || !byPhase(t, e, "waiting").Relay.Paused {
		t.Fatal("paused work ran")
	}
	issue(t, e, Command{Op: "resume", Target: id})
	if err := e.tick(time.UnixMilli(pending.Next)); err != nil {
		t.Fatal(err)
	}
	review = p.next(t, "review")
	if !strings.Contains(review.Guidance, "异常用例") {
		t.Fatal(review.Input)
	}
	review.output <- nextDispatch
	c := p.next(t, "execute")
	if c.Output != first.Worker || c.Output == "timer" || !strings.Contains(c.Guidance, "异常用例") || !strings.Contains(c.Guidance, "中文") || !strings.Contains(c.Context, "CHART-87") || len(c.Snapshots) != 1 || c.Snapshots[0] != first.Revision {
		t.Fatal(c.Input)
	}
	c.output <- "用例完成"
	p.next(t, "review").output <- finishReview
	s := stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 })
	last := s.Sessions[0].Messages
	if !strings.Contains(last[len(last)-1].Text, "两项已交付") || last[len(last)-1].Version == "" {
		t.Fatal(last)
	}
	summary := last[len(last)-1]
	if summary.Notice || len(summary.Rounds) != 2 || summary.Rounds[0].Revision != first.Revision || summary.ReplyTo != cursor.Relay.Source || s.Sessions[0].exchange(summary.ID) == nil {
		t.Fatal("missing handoff receipts or original request", summary)
	}
	if _, err := e.Send(Command{Op: "steer", Request: id, Text: "过期补充"}); err == nil {
		t.Fatal("late message accepted")
	}
	if err := e.tick(time.UnixMilli(pending.Next + 60000)); err != nil || len(p) != 0 {
		t.Fatal("completed task replayed", err)
	}
}

func TestRelayBoundaries(t *testing.T) {
	now := time.Now()
	if timerIntent("先完成解析器直到完成验收") {
		t.Fatal("a goal alone is not a schedule")
	}
	if draft, err := (timerAxon{}).plan("每十分钟持续推进第一轮调查，最多十二轮", now); err != nil || draft.Relay == nil || draft.Relay.Limit != 12 || draft.Goal != "第一轮调查" {
		t.Fatal(draft, err)
	}
	for _, q := range []string{"每分钟提醒我持续推进开发", "每周五 17:30 汇总日志", "10分钟后读取文件"} {
		draft, err := (timerAxon{}).plan(q, now)
		if err != nil || draft.Relay != nil {
			t.Fatal(q, err)
		}
	}
	if draft, err := (timerAxon{}).plan("每分钟持续推进开发，最多25轮", now); err != nil || draft.Relay == nil || draft.Relay.Limit != 25 {
		t.Fatal(draft, err)
	}
	if fast, err := (timerAxon{}).plan("每20秒持续推进同步", now); err != nil || fast.Every != 20000 || fast.Relay == nil || fast.Relay.Limit != 0 {
		t.Fatal("unexpected interval or round limit", fast, err)
	}
	for _, q := range []string{"1分钟后持续推进测试", "每分钟持续推进开发，最多0轮", "每分钟持续推进，最多8轮"} {
		if _, err := (timerAxon{}).plan(q, now); err == nil {
			t.Fatal("should not register", q)
		}
	}
	e, p := start(t, "")
	send(t, e, "chat", "每分钟持续推进项目甲", "")
	issue(t, e, Command{Op: "answer", Target: cardID(t, e, "timer"), Text: "否"})
	if len(p) != 0 {
		t.Fatal("declined proposal ran")
	}
	id := confirmRelay(t, e, "每分钟持续推进项目乙，最多1轮")
	p.next(t, "review").output <- firstDispatch
	p.next(t, "execute").output <- "进度1"
	p.next(t, "review").output <- nextDispatch
	waitFor(t, e, func(x *Session) bool { return strings.Contains(x.Messages[len(x.Messages)-1].Text, "上限") })
	if _, err := e.Send(Command{Op: "advance", Target: id}); err == nil {
		t.Fatal("limit bypass")
	}
	if len(p) > 0 {
		t.Fatal("extra round")
	}
}

func TestRelayPausedDoesNotStarveReminders(t *testing.T) {
	e, p := start(t, "")
	id := confirmRelay(t, e, "每分钟持续推进整理资料")
	p.next(t, "review").output <- firstDispatch
	p.next(t, "execute").output <- "第一阶段"
	p.next(t, "review").output <- nextDispatch
	cursor := byPhase(t, e, "waiting")
	issue(t, e, Command{Op: "pause", Target: id})
	send(t, e, "chat", "10秒后提醒我检查电池", "")
	issue(t, e, Command{Op: "answer", Target: cardID(t, e, "timer"), Text: "可以"})
	if err := e.tick(time.UnixMilli(cursor.Next + 1000)); err != nil {
		t.Fatal(err)
	}
	raw, _, _ := e.Snapshot()
	var s State
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	ms := s.Sessions[0].Messages
	if len(s.Timers) != 1 || s.Timers[0].Next != cursor.Next || len(p) != 0 || !strings.Contains(ms[len(ms)-1].Text, "检查电池") {
		t.Fatal("overdue paused schedule blocked ordinary notification", string(raw))
	}
}

func TestRelayRestartDuringPostWorkReviewKeepsDeadline(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	e, p := start(t, file)
	confirmRelay(t, e, "每隔半小时持续推进整理资料")
	p.next(t, "review").output <- firstDispatch
	p.next(t, "execute").output <- "已整理"
	p.next(t, "review")
	cursor := byPhase(t, e, "review")
	e.Close()
	e, p = start(t, file)
	p.next(t, "review").output <- nextDispatch
	pending := byPhase(t, e, "waiting")
	if pending.Next != cursor.Next || len(p) != 0 || pending.Relay.Round != 1 {
		t.Fatal(pending)
	}
}

func TestRelayRestartWhileWorkingRequiresResume(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	e, p := start(t, file)
	id := confirmRelay(t, e, "每分钟持续推进接口测试")
	p.next(t, "review").output <- firstDispatch
	first := p.next(t, "execute")
	cursor := byPhase(t, e, "working")
	e.Close()
	e, p = start(t, file)
	if err := e.tick(time.UnixMilli(cursor.Next)); err != nil {
		t.Fatal(err)
	}
	if len(p) != 0 || !byPhase(t, e, "working").Relay.Paused {
		t.Fatal("unattended replay")
	}
	issue(t, e, Command{Op: "steer", Request: id, Text: "先核对已有产物"})
	issue(t, e, Command{Op: "resume", Target: id})
	c := p.next(t, "execute")
	if c.Output != first.Output || !strings.Contains(c.Guidance, "已有产物") || byPhase(t, e, "working").Relay.Round != 1 {
		t.Fatal(c.Input)
	}
	c.output <- "已核对并完成"
	p.next(t, "review").output <- finishReview
	stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 })
}

func TestRelayWorkspaceSwitchPauses(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	e, p := start(t, "")
	issue(t, e, Command{Op: "workspace", Text: root})
	id := confirmRelay(t, e, "每分钟持续推进测试")
	p.next(t, "review").output <- firstDispatch
	p.next(t, "execute").output <- "记录"
	p.next(t, "review").output <- nextDispatch
	byPhase(t, e, "waiting")
	issue(t, e, Command{Op: "workspace", Text: other})
	if !byPhase(t, e, "waiting").Relay.Paused {
		t.Fatal("switched without suspension")
	}
	if _, err := e.Send(Command{Op: "resume", Target: id}); err == nil {
		t.Fatal("resumed with different workspace")
	}
	issue(t, e, Command{Op: "workspace", Text: root})
	issue(t, e, Command{Op: "resume", Target: id})
	issue(t, e, Command{Op: "advance", Target: id})
	c := p.next(t, "execute")
	if c.Workspace != root {
		t.Fatal(c.Workspace)
	}
}
func TestRelayReviewCancellationAndNoProgress(t *testing.T) {
	e, p := start(t, "")
	id := confirmRelay(t, e, "每隔10分钟持续推进编写报告")
	old := p.next(t, "review")
	issue(t, e, Command{Op: "steer", Text: "改用Markdown", Request: id})
	<-old.ctx.Done()
	current := p.next(t, "review")
	old.output <- firstDispatch
	if !strings.Contains(current.Guidance, "Markdown") {
		t.Fatal(current.Input)
	}
	current.output <- "invalid"
	stateWith(t, e, func(s State) bool { return s.Timers[0].Relay.Paused })
	issue(t, e, Command{Op: "resume", Target: id})
	p.next(t, "review").output <- firstDispatch
	p.next(t, "execute").output <- "收到一份资料"
	p.next(t, "review").output <- firstDispatch
	s := stateWith(t, e, func(s State) bool { return s.Timers[0].Relay.Paused })
	if !strings.Contains(s.Timers[0].Relay.Reason, "相同") {
		t.Fatal(s.Timers[0])
	}
	issue(t, e, Command{Op: "resume", Target: id})
	last := p.next(t, "review")
	issue(t, e, Command{Op: "unschedule", Target: id})
	<-last.ctx.Done()
	last.output <- nextDispatch
	stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 })
	if len(p) != 0 {
		t.Fatal("resurrected relay")
	}
}

func TestRelayScopedFilesAndPendingApproval(t *testing.T) {
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := make(probe, 8)
	e, err := NewWithWorkspace("", p, w)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	id := confirmRelay(t, e, "每分钟持续推进测试，最后写入工作区根目录 existing.txt")
	p.next(t, "review").output <- firstDispatch
	first := p.next(t, "execute")
	first.output <- "初稿"
	p.next(t, "review").output <- nextDispatch
	byPhase(t, e, "waiting")
	issue(t, e, Command{Op: "advance", Target: id})
	worker := p.next(t, "execute")
	if _, err = e.Send(Command{Op: "advance", Target: id}); err == nil {
		t.Fatal("double dispatch")
	}
	write := func(path string) error {
		raw, _ := json.Marshal(workspace.Args{Path: path, Text: "new"})
		_, err := worker.Tool(worker.ctx, functionCall{Name: "write_file", Arguments: string(raw)})
		return err
	}
	if err = write(first.Output + "/cases.md"); err != nil {
		t.Fatal(err)
	}
	if !w.Exists(worker.Output+"/"+id+"/cases.md") || w.Exists(worker.Output+"/"+first.Output+"/cases.md") {
		t.Fatal("nested output")
	}
	if err = os.WriteFile(filepath.Join(w.Path(), worker.Output, id, "existing.txt"), []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	ch := make(chan error, 1)
	go func() { ch <- write("existing.txt") }()
	state := waitFor(t, e, func(x *Session) bool { return x.workingFor(id).Approval != nil })
	a := state.workingFor(id)
	issue(t, e, Command{Op: "unschedule", Target: id})
	if err := <-ch; err == nil {
		t.Fatal("superseded write ran")
	}
	x := waitFor(t, e, func(x *Session) bool { return len(x.Messages[len(x.Messages)-1].Rounds) > 0 })
	recs := x.Messages[len(x.Messages)-1].Rounds
	if len(recs) != 2 || !recs[1].Failed || len(recs[1].Files) != 1 || recs[1].Files[0] != worker.Output+"/"+id+"/cases.md" {
		t.Fatal(recs)
	}
	if _, err := e.Send(Command{Op: "approve", Target: a.ID, Confirm: a.Approval.ID}); err == nil {
		t.Fatal("expired confirmation accepted")
	}
	data, err := os.ReadFile(filepath.Join(w.Path(), worker.Output, id, "existing.txt"))
	if err != nil || string(data) != "old" {
		t.Fatal(err, string(data))
	}
}

func TestRelayTwoProjectsWhileChatAndBothWorkerSlotsBusy(t *testing.T) {
	e, p := start(t, "")
	one := confirmRelay(t, e, "每隔两分钟持续推进设计甲")
	p.next(t, "review").output <- firstDispatch
	a := p.next(t, "execute")
	two := confirmRelay(t, e, "每隔三分钟敦促前台推进设计乙")
	p.next(t, "review").output <- firstDispatch
	b := p.next(t, "execute")
	if a.Output == b.Output || a.Goal == b.Goal {
		t.Fatal("shared executor")
	}
	send(t, e, "chat", "太阳是恒星吗？", "")
	chat := p.next(t, "chat")
	send(t, e, "chat", "补充：只给乙加印章", "")
	card := cardID(t, e, "route")
	issue(t, e, Command{Op: "route", Target: card, Request: two})
	select {
	case <-b.ctx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("steering blocked by chat")
	}
	c := p.next(t, "execute")
	if c.Output != b.Output || !strings.Contains(c.Guidance, "乙加印章") || a.ctx.Err() != nil || chat.ctx.Err() != nil {
		t.Fatal("steering crossed tasks", c.Input)
	}
	issue(t, e, Command{Op: "cancel", Target: one})
	chat.output <- "是恒星"
	c.output <- "加印章已完成"
	review := p.next(t, "review")
	if strings.Contains(review.Context, "设计甲") || strings.Contains(review.Context, "恒星") || !strings.Contains(review.Context, "加印章已完成") {
		t.Fatal("review crossed tasks", review.Context)
	}
	review.output <- finishReview
	s := stateWith(t, e, func(s State) bool {
		if len(s.Timers) > 0 {
			return false
		}
		for _, m := range s.Sessions[0].Messages {
			if m.Text == "是恒星" {
				return true
			}
		}
		return false
	})
	if s.Sessions[0].workingFor(two) != nil || len(p) > 0 {
		t.Fatal("unfinished work")
	}
}

func TestRelayCorrectionDuringGitCommitReachesReview(t *testing.T) {
	// Exercise the exact transition, independent of filesystem timing.
	e := &Engine{running: map[string]*job{}}
	x := e.state.newSession()
	a := &Axon{ID: "A01", Request: "F01", Relay: "T01", Status: "running", Revision: "saved"}
	x.Axons = []*Axon{a}
	task := &Timer{ID: a.Relay, Goal: "整理产品文档", Relay: &Relay{Phase: "working", Round: 1, Limit: 3, Step: "生成文档"}}
	e.state.Timers = []*Timer{task}
	j := &job{finishing: true}
	e.running[a.ID] = j
	m := e.state.message(x, "user", "追加一个错误示例")
	if err := e.deliver(x, task.ID, m); err != nil {
		t.Fatal(err)
	}
	if task.Relay.Phase != "working" || a.Applied != 0 {
		t.Fatal("old work reopened")
	}
	j.declined = true
	if err := e.deliver(x, task.ID, e.state.message(x, "user", "拒绝操作后不应再接收")); err != errTaskGone {
		t.Fatal(err)
	}
	delete(e.running, a.ID)
	a.Status = "completed"
	e.roundFinished(task, a, "已写入内容", nil)
	review := e.reviewJob(task)
	if review == nil || review.input.Guidance != "1. 追加一个错误示例\n" || !strings.Contains(review.input.Context, "已写入内容") {
		t.Fatal("missing late correction", review)
	}
}
