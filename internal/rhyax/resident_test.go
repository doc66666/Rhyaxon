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
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func issue(t *testing.T, e *Engine, c Command) {
	t.Helper()
	if _, err := e.Send(c); err != nil {
		t.Fatal(c, err)
	}
}
func cardID(t *testing.T, e *Engine, kind string) string {
	t.Helper()
	for _, m := range snapshot(t, e).Messages {
		if m.Card != nil && m.Card.Kind == kind {
			return m.ID
		}
	}
	t.Fatalf("missing %s", kind)
	return ""
}
func simulatedHistory(t *testing.T, ages ...int) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "runtime.json")
	s := State{Schema: 3, Next: 90}
	x := s.newSession()
	y := s.newSession()
	for i, n := range ages {
		dest := x
		if i%2 > 0 {
			dest = y
		}
		s.message(dest, "user", fmt.Sprintf("必须保留第%d天约束", n)).At = time.Now().AddDate(0, 0, -n).UnixMilli()
	}
	peer := s.newSession()
	peer.Peer = "remote"
	s.message(peer, "user", "以后请改为节点专属偏好").At = time.Now().AddDate(0, 0, -1).UnixMilli()
	b, _ := json.Marshal(s)
	if err := save(file, b); err != nil {
		t.Fatal(err)
	}
	return file
}
func TestResidentRolloverRecallIsolation(t *testing.T) {
	path := simulatedHistory(t, 0, 1, 2, 3, 10)
	e, p := start(t, path)
	if _, err := os.Stat(path + ".v3.bak"); err != nil {
		t.Fatal(err)
	}
	if len(snapshot(t, e).Messages) != 3 || strings.Contains(string(e.Console()), "节点专属") || strings.Contains(string(e.Console()), "sessions") {
		t.Fatal(string(e.Console()))
	}
	day := time.Now().AddDate(0, 0, -3).Format(dayLayout)
	issue(t, e, Command{Op: "chat", Text: "你好"})
	turn := p.next(t, "chat")
	if strings.Contains(turn.Context, "第3天") || !strings.Contains(turn.Context, "第2天") || !strings.Contains(turn.Context, "用户要求") {
		t.Fatal(turn.Context)
	}
	turn.output <- "hello"
	issue(t, e, Command{Op: "recall", Target: day})
	issue(t, e, Command{Op: "chat", Text: "查看约束"})
	turn = p.next(t, "chat")
	if !strings.Contains(turn.Context, "第3天") || strings.Contains(turn.Context, "第10天") {
		t.Fatal(turn.Context)
	}
	turn.output <- "ok"
	waitFor(t, e, func(x *Session) bool { return x.Messages[len(x.Messages)-1].Text == "ok" })
	e.Close()
	e, p = start(t, path)
	if e.state.Access["day:"+day].Hits != 2 || len(e.recalled) != 0 {
		t.Fatal("recall persistence")
	}
	issue(t, e, Command{Op: "chat", Text: "你好"})
	if c := p.next(t, "chat"); strings.Contains(c.Context, "第3天") {
		t.Fatal("implicit archive reload")
	}
}

func TestTimersRegistrationRestartNoSharedContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "timer.json")
	e, _ := start(t, path)
	issue(t, e, Command{Op: "chat", Text: "每天 09:00 汇总本地资料"})
	id := cardID(t, e, "timer")
	if len(e.state.Timers) != 0 {
		t.Fatal("registered without consent")
	}
	if _, err := e.Send(Command{Op: "answer", Target: id, Text: "先看看"}); err == nil {
		t.Fatal("unexpected consent")
	}
	issue(t, e, Command{Op: "answer", Target: id, Text: "可以"})
	if _, err := e.Send(Command{Op: "answer", Target: id, Text: "可以"}); err == nil {
		t.Fatal("replayed registration")
	}
	e.Close()
	e, p := start(t, path)
	e.mu.Lock()
	next := e.state.Timers[0].Next
	e.state.Preferences["timer"] = []string{"只给摘要"}
	e.mu.Unlock()
	for i := 0; i < 2; i++ {
		now := time.UnixMilli(next).AddDate(0, 0, i)
		if err := e.tick(now); err != nil {
			t.Fatal(err)
		}
		c := p.next(t, "execute")
		if c.Goal != "汇总本地资料" || c.Context != "" || c.Quote != nil || c.Preference != "只给摘要" {
			t.Fatal(c.Input)
		}
		c.output <- fmt.Sprintf("独立结果%d", i)
		waitFor(t, e, func(x *Session) bool {
			return len(x.Axons) == 1 && !x.Axons[0].active() && strings.Contains(x.Messages[len(x.Messages)-1].Text, fmt.Sprintf("独立结果%d", i))
		})
	}
	if len(e.pool.Runs(e.owner().ID)) != 2 {
		t.Fatal("timer was not isolated")
	}
	if err := e.tick(time.UnixMilli(next).AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	if len(p) > 0 {
		t.Fatal("double execution")
	}
}
func TestCalendarAndReminders(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 30, 0, 0, time.Local)
	for raw, expected := range map[string]string{
		"二十分钟后提醒我喝水":   "2026-12-16 10:50",
		"每天早上八点半提醒我喝水": "2026-12-17 08:30",
		"明天下午三点开会":     "2026-12-17 15:00",
		"每周五 17:30 汇总": "2026-12-18 17:30",
		"半小时后提醒我休息":    "2026-12-16 11:00",
		"每隔20分钟检查消息":   "2026-12-16 10:50",
	} {
		task, err := (timerAxon{}).plan(raw, now)
		if err != nil || time.UnixMilli(task.Next).Format("2006-01-02 15:04") != expected {
			t.Fatal(raw, task, err)
		}
	}
	e, p := start(t, "")
	issue(t, e, Command{Op: "chat", Text: "10分钟后提醒我喝水"})
	issue(t, e, Command{Op: "answer", Target: cardID(t, e, "timer"), Text: "可以"})
	if err := e.tick(time.Now().Add(11 * time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(p) != 0 || !strings.Contains(string(e.Console()), "⏰ 喝水") {
		t.Fatal(string(e.Console()))
	}
}
func TestReviewUsesOnlyOwnerAndConfirmedPreference(t *testing.T) {
	e, p := start(t, simulatedHistory(t, 0, 1))
	if e.hasCard("preference") {
		t.Fatal("peer influenced review")
	}
	issue(t, e, Command{Op: "chat", Text: "以后请简短一点"})
	id := cardID(t, e, "preference")
	if len(e.state.Preferences) != 0 {
		t.Fatal("saved before confirmation")
	}
	issue(t, e, Command{Op: "answer", Target: id, Scope: "front", Text: "先说结论"})
	issue(t, e, Command{Op: "chat", Text: "你好"})
	c := p.next(t, "chat")
	if c.Preference != "先说结论" {
		t.Fatal(c.Preference)
	}
	c.output <- "收到"
	issue(t, e, Command{Op: "chat", Text: "后台处理 #blue"})
	worker := p.next(t, "execute")
	if worker.Preference != "" {
		t.Fatal("prompt leak")
	}
	worker.output <- "done"
	x := waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() })
	if e.state.Access["run:"+e.pool.Invocation(x.Axons[0].Revision)].Hits != 0 {
		t.Fatal("new run was counted as reuse")
	}
	issue(t, e, Command{Op: "chat", Text: "后台处理 #blue"})
	next := p.next(t, "execute")
	next.output <- "done again"
	waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() })
	e.mu.Lock()
	hits := e.state.Access["run:"+e.pool.Invocation(x.Axons[0].Revision)].Hits
	e.mu.Unlock()
	if hits != 1 {
		t.Fatal("missed load", hits)
	}
	if err := e.tick(time.Now().Add(25 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(snapshot(t, e).Axons) != 0 {
		t.Fatal("idle worker leaked")
	}
}
func TestPreferenceSystemMessageIsSeparate(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data struct{ Messages []wireMessage }
		json.NewDecoder(r.Body).Decode(&data)
		m := data.Messages
		if len(m) != 3 || strings.Contains(m[0].Content, "仅用三行") || m[1].Role != "system" || !strings.Contains(m[1].Content, "仅用三行") {
			t.Error(m)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer ts.Close()
	model, _ := NewChatModel(ts.URL, "test", "")
	if _, err := model.Generate(context.Background(), Input{Goal: "hello", Preference: "仅用三行", Role: "chat"}); err != nil {
		t.Fatal(err)
	}
}
func TestCleanupLevelsAndColdFallback(t *testing.T) {
	e, _ := start(t, simulatedHistory(t, 5, 8, 12, 24))
	e.mu.Lock()
	e.state.Limit = e.used() * 4
	e.checked = 0
	e.mu.Unlock()
	if err := e.tick(time.Now()); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-e.SubnetNotices():
		if n.Percent != 25 {
			t.Fatal(n)
		}
	default:
		t.Fatal("no notification")
	}
	id := cardID(t, e, "cleanup")
	issue(t, e, Command{Op: "answer", Target: id, Text: "否"})
	if len(e.state.Archives) != 4 {
		t.Fatal("declining removed data")
	}
	issue(t, e, Command{Op: "review"})
	issue(t, e, Command{Op: "answer", Target: cardID(t, e, "cleanup"), Text: "是"})
	id = cardID(t, e, "choose")
	if _, err := e.Send(Command{Op: "answer", Target: id, Text: "77"}); err == nil {
		t.Fatal("out-of-range deleted history")
	}
	issue(t, e, Command{Op: "answer", Target: id, Text: "1"})
	if len(e.state.Archives) != 3 {
		t.Fatal("wrong removal")
	}
	today := time.Now()
	hot := today.AddDate(0, 0, -12).Format(dayLayout)
	e.mu.Lock()
	e.state.Access["day:"+hot] = Access{Last: today.UnixMilli(), Hits: 100}
	e.state.Limit = 10
	e.checked = 0
	e.mu.Unlock()
	if err := e.tick(today); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.state.Archives[hot]; !ok || len(e.state.Archives) != 2 {
		t.Fatal("hot/recent data lost or cold data kept", e.state.Archives)
	}
}
func TestWorkspacePersistsWithoutMovingPool(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	path := filepath.Join(t.TempDir(), "state.json")
	w, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	e, err := NewWithWorkspace(path, writeProbe{}, w)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	issue(t, e, Command{Op: "workspace", Text: other})
	issue(t, e, Command{Op: "chat", Text: "写入文档.md"})
	x := waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() })
	if _, err := os.Stat(filepath.Join(other, x.Axons[0].ID, x.Axons[0].Request, "写入文档.md")); err != nil {
		t.Fatal(err)
	}
	e.Close()
	e, p := start(t, path)
	if e.space.Path() != other {
		t.Fatal("workspace lost")
	}
	issue(t, e, Command{Op: "chat", Text: "从版本 " + x.Axons[0].Revision[:10] + " 继续"})
	if c := p.next(t, "execute"); !strings.Contains(c.Context, "写入文档.md") {
		t.Fatal(c.Context)
	}
}
func TestDailyReviewIgnoresPeerAndAsksOwner(t *testing.T) {
	file := simulatedHistory(t, 1)
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var source State
	if err = json.Unmarshal(b, &source); err != nil {
		t.Fatal(err)
	}
	source.Sessions[0].Messages[0].Text = "请先给结论，尽量简短"
	b, err = json.Marshal(source)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, b, 0600); err != nil {
		t.Fatal(err)
	}
	e, _ := start(t, file)
	id := cardID(t, e, "preference")
	issue(t, e, Command{Op: "answer", Target: id, Text: "否"})
	if err = e.tick(time.Now()); err != nil {
		t.Fatal(err)
	}
	if e.hasCard("preference") || len(e.state.Preferences) > 0 {
		t.Fatal("decline was ignored")
	}
}
