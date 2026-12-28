package rhyax

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDialogMultiTurnSchedule(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state")
	e, _ := start(t, file)
	submit := func(q string) { issue(t, e, Command{Op: "chat", Text: q}) }
	confirm := func(id string) { issue(t, e, Command{Op: "answer", Target: id, Text: "是"}) }
	submit("每天早上8点查询大连飞往郑州的机票")
	confirm(cardID(t, e, "timer"))
	submit("每天早上9点，查询一个新闻趣事")
	initial := cardID(t, e, "timer")
	type suggestion struct{ id, goal, when string }
	turns := make(chan suggestion, 4)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(raw), "已登记") || !strings.Contains(string(raw), "查询大连") || !strings.Contains(string(raw), "待确认草稿") || !strings.Contains(string(raw), "suggest_schedule") {
			t.Errorf("missing foreground facts or tool")
		}
		select {
		case s := <-turns:
			args, _ := json.Marshal(map[string]string{"goal": s.goal, "when": s.when, "draft": s.id})
			body, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"type": "function", "id": "update", "function": map[string]any{"name": "suggest_schedule", "arguments": string(args)}}}}}}})
			w.Header().Set("Content-Type", "application/json")
			w.Write(body)
		default:
			t.Error("unexpected model call")
			http.Error(w, "unexpected", 400)
		}
	}))
	defer ts.Close()
	model, err := NewChatModel(ts.URL+"/v1", "demo", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err = e.SwitchModel(model, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	previous := initial
	goal := "查询一条 AI 圈新闻趣事"
	for _, turn := range []struct{ input, goal, when string }{{"AI圈的", goal, ""}, {"每天", "", "每天"}, {"就每天九点", "", "每天 09:00"}} {
		turns <- suggestion{previous, turn.goal, turn.when}
		submit(turn.input)
		x := waitFor(t, e, func(x *Session) bool {
			last := x.Messages[len(x.Messages)-1]
			return scheduleCard(last) && last.ID != previous
		})
		n := 0
		for _, m := range x.Messages {
			if scheduleCard(m) {
				n++
				previous = m.ID
				if m.Card.Draft.Goal != goal || m.Card.Draft.Clock != "09:00" || m.Card.Draft.Days != 1 {
					t.Fatalf("wrong draft %+v", m.Card.Draft)
				}
			}
		}
		if n != 1 {
			t.Fatalf("pending %d", n)
		}
		t.Logf("%s → 一份草稿，每天 09:00 %s", turn.input, goal)
	}
	if _, err = e.Send(Command{Op: "answer", Target: initial, Text: "是"}); err == nil {
		t.Fatal("obsolete revision accepted")
	}
	e.Close()
	e, _ = start(t, file)
	confirm(previous)
	if _, err = e.Send(Command{Op: "answer", Target: previous, Text: "是"}); err == nil {
		t.Fatal("repeated confirmation")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.state.Timers) != 2 || e.state.Timers[0].Clock != "08:00" || e.state.Timers[1].Goal != goal {
		t.Fatal("wrong registration")
	}
}
func TestDialogScheduleSafety(t *testing.T) {
	e, _ := start(t, "")
	for _, q := range []string{"每天9点", "就每天九点", "那就每天九点吧", "每天8点提醒我"} {
		if _, err := (timerAxon{}).plan(q, time.Now()); err == nil {
			t.Fatalf("empty action accepted %s", q)
		}
	}
	issue(t, e, Command{Op: "newSchedule"})
	id := cardID(t, e, "when")
	issue(t, e, Command{Op: "editSchedule", Target: id, Text: "查看天气", Request: "每天 08:00"})
	id = cardID(t, e, "timer")
	issue(t, e, Command{Op: "chat", Text: "就每天九点"})
	now := cardID(t, e, "timer")
	if now == id {
		t.Fatal("time was not revised")
	}
	if _, err := e.Send(Command{Op: "editSchedule", Target: now, Request: "每天25:19", Text: "x"}); err == nil {
		t.Fatal("invalid clock")
	}
	issue(t, e, Command{Op: "answer", Target: now, Confirm: "decline"})
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.state.Timers) != 0 || e.hasCard("timer") {
		t.Fatal("cancelled draft remained")
	}
	e.state.Timers = []*Timer{{Goal: "就", Clock: "09:00", Days: 1}, {Goal: "保留正常任务", Days: 1}}
	e.reviewLegacySchedules()
	if len(e.state.Timers) != 1 || e.state.Timers[0].Goal != "保留正常任务" || !e.hasCard("when") {
		t.Fatal("legacy protection")
	}
}
func TestDialogWorkerHandoff(t *testing.T) {
	e, p := start(t, "")
	send(t, e, "chat", "稿件的读者是新生", "")
	p.next(t, "chat").output <- "明白了"
	waitFor(t, e, func(x *Session) bool { return len(x.Messages) == 2 })
	send(t, e, "chat", "后台处理，撰写稿件", "")
	job := p.next(t, "execute")
	if !strings.Contains(job.Context, "新生") {
		e.mu.Lock()
		defer e.mu.Unlock()
		x := e.owner()
		a := x.Axons[0]
		t.Fatalf("input=%q manual=%q request=%q local=%t quote=%q parents=%v goal=%s day=%s", job.Context, e.window(x, a.Request, a.Goal), a.Request, a.Local, a.Quote, a.Parents, a.Goal, e.state.Day)
	}
	job.output <- "已写好"
}

func TestDialogDraftIsolationAndLegacyReview(t *testing.T) {
	e, _ := start(t, "")
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	x := e.owner()
	a := e.state.message(x, "user", "每天九点看新闻")
	b := e.state.message(x, "user", "只看体育")
	if err := e.reviseSchedule(scheduleChange{Goal: "看新闻", When: "每天 09:00"}, a.ID, nil, now); err != nil {
		t.Fatal(err)
	}
	first := x.Messages[len(x.Messages)-1]
	if err := e.reviseSchedule(scheduleChange{Goal: "查天气", When: "每天 10:00"}, b.ID, nil, now); err != nil {
		t.Fatal(err)
	}
	second := x.Messages[len(x.Messages)-1]
	state, ids := e.dialogState(x, b.ID)
	if len(ids) != 1 || ids[0] != first.ID || !strings.Contains(state, "看新闻") || strings.Contains(state, "天气") {
		t.Fatal(state)
	}
	if err := e.reviseSchedule(scheduleChange{Draft: second.ID, Goal: "体育"}, b.ID, ids, now); err == nil {
		t.Fatal("modified a draft invisible to this turn")
	}
	if err := e.reviseSchedule(scheduleChange{Draft: first.ID, Goal: "体育新闻"}, b.ID, ids, now); err != nil {
		t.Fatal(err)
	}
	d := x.Messages[len(x.Messages)-1]
	if d.Card.Draft.Clock != "09:00" || second.Card.Draft.Goal != "查天气" || scheduleCard(first) {
		t.Fatal("unrelated draft changed")
	}
	legacy := e.notice("请补充时间", &Card{Kind: "when", Suggestion: "每天"})
	e.state.Timers = []*Timer{{Goal: "查询机票", Clock: "08:00", Days: 1}, {Goal: "就", Clock: "09:00", Days: 1}}
	e.reviewLegacySchedules()
	if len(e.state.Timers) != 1 || e.state.Timers[0].Goal != "查询机票" || scheduleCard(legacy) || e.hasCard("when") || !scheduleCard(d) || !scheduleCard(second) {
		t.Fatal("invalid registration or redundant legacy card")
	}
}

func TestDialogPreferenceProposal(t *testing.T) {
	e, _ := start(t, "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(payload), "suggest_preference") {
			t.Error("missing preference tool")
		}
		reply, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"type": "function", "id": "a", "function": map[string]any{"name": "suggest_preference", "arguments": "{\"text\":\"用中文写代码注释\",\"scope\":\"worker\"}"}}}}}}})
		w.Header().Set("Content-Type", "application/json")
		w.Write(reply)
	}))
	defer server.Close()
	model, err := NewChatModel(server.URL+"/v1", "demo", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err = e.SwitchModel(model, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	issue(t, e, Command{Op: "chat", Text: "以后请这样写代码注释"})
	x := waitFor(t, e, func(x *Session) bool { return x.Messages[len(x.Messages)-1].Card != nil })
	c := x.Messages[len(x.Messages)-1].Card
	if c.Suggestion != "用中文写代码注释" || c.Scope != "worker" || len(e.ConfirmedPreferences()) > 0 {
		t.Fatal("preference skipped review or lost context")
	}
}

func TestDialogDayBoundariesInWorkerRequest(t *testing.T) {
	e, p := start(t, "")
	e.mu.Lock()
	x := e.owner()
	now := time.Now()
	pair := func(session *Session, label string, days int) *Message {
		at := now.AddDate(0, 0, -days).UnixMilli()
		q := e.state.message(session, "user", "请参考"+label)
		q.At = at
		r := e.state.message(session, "assistant", "已了解"+label)
		r.ReplyTo, r.At = q.ID, at
		return r
	}
	pair(x, "前天约定", 2)
	pair(x, "昨天约定", 1)
	pair(x, "超窗约定", 3)
	pair(x, "已失效", 0).Failed = true
	pair(x, "已执行命令", 0).Local = true
	pair(x, "已付诸执行", 0).Version = "V90"
	peer := e.state.newSession()
	peer.Peer = "remote"
	pair(peer, "其他设备的对话", 0)
	e.mu.Unlock()
	send(t, e, "chat", "后台处理，整理约定", "")
	request := p.next(t, "execute")
	for _, s := range []string{"前天约定", "昨天约定"} {
		if !strings.Contains(request.Context, s) {
			t.Fatalf("missing %s in %q", s, request.Context)
		}
	}
	for _, s := range []string{"超窗约定", "已失效", "已执行命令", "已付诸执行", "其他设备的对话"} {
		if strings.Contains(request.Context, s) {
			t.Fatalf("unexpected %s in worker context", s)
		}
	}
	request.output <- "已完成"
}

func TestDialogRemovalBoundToVisibleRevision(t *testing.T) {
	e, _ := start(t, "")
	e.mu.Lock()
	defer e.mu.Unlock()
	x, now := e.owner(), time.Now()
	origin := e.state.message(x, "user", "定时提醒")
	if err := e.reviseSchedule(scheduleChange{Goal: "保留内容", When: "每天 08:00"}, origin.ID, nil, now); err != nil {
		t.Fatal(err)
	}
	draft := x.Messages[len(x.Messages)-1]
	e.state.Timers = []*Timer{{ID: "T1", Goal: "保留已登记日程", Next: now.Add(time.Hour).UnixMilli()}}
	req := e.state.message(x, "user", "删除一条")
	_, ids, choices := e.scheduleSnapshot(x, req.ID)
	e.proposeRemoval(draft.ID, req.ID, choices)
	c := x.Messages[len(x.Messages)-1].Card
	if c == nil || len(c.Choices) != 1 || e.confirmRemoval(c, "T1") == nil {
		t.Fatal("wrong target accepted")
	}
	if err := e.reviseSchedule(scheduleChange{Draft: draft.ID, When: "每天 10:00"}, req.ID, ids, now); err != nil {
		t.Fatal(err)
	}
	current := x.Messages[len(x.Messages)-1]
	if e.confirmRemoval(c, draft.ID) == nil || !scheduleCard(current) || len(e.state.Timers) != 1 {
		t.Fatal("stale confirmation changed another entry")
	}
	req = e.state.message(x, "user", "移除草稿")
	_, _, choices = e.scheduleSnapshot(x, req.ID)
	e.proposeRemoval("", req.ID, choices)
	c = x.Messages[len(x.Messages)-1].Card
	if c == nil || e.confirmRemoval(c, current.ID) != nil || scheduleCard(current) || len(e.state.Timers) != 1 {
		t.Fatal("draft removal affected registration")
	}
}

func TestDialogDiagnosisLinksRequest(t *testing.T) {
	e, _ := start(t, "")
	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.owner()
	q := e.state.message(x, "user", "private request")
	q.Turn = &turnReceipt{Issue: "read failure", Calls: 2, Tokens: 250}
	e.state.message(x, "user", "unrelated")
	r := e.state.message(x, "assistant", "failed")
	r.ReplyTo = q.ID
	r.Failed = true
	old := e.state.message(x, "assistant", "这次没能完成，工具请求格式无效或重复")
	old.Failed = true
	recent := e.recentChatIssues(time.Now())
	if strings.Count(recent, "read failure") != 1 || !strings.Contains(recent, "未记录具体工具名") || strings.Contains(recent, "private request") || strings.Contains(recent, "详见对应回复") || consoleMessage(q).Turn != nil {
		t.Error(recent)
	}
	if e.recentChatIssues(time.Now().Add(time.Hour)) != "" {
		t.Fatal("expired issue")
	}
}
