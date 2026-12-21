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
)

func interruptObserved(t *testing.T, c call) {
	t.Helper()
	select {
	case <-c.ctx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("missing interrupt", c.Role)
	}
}
func askRuling(t *testing.T, c call, kind, text string) error {
	t.Helper()
	if c.Coordinate == nil {
		t.Fatal("no task coordination channel")
	}
	raw, _ := json.Marshal(map[string]string{"text": text})
	return c.Coordinate(c.ctx, functionCall{Name: kind, Arguments: string(raw)})
}
func startPair(t *testing.T, e *Engine, p probe) (string, call, call) {
	t.Helper()
	id := confirmRelay(t, e, "每隔一分钟持续推进紧急拆分，开发导出接口，最多三轮")
	plan := p.next(t, "review")
	if plan.TaskID != id || plan.Lead == "" || plan.Output != plan.Lead || plan.Tool != nil {
		t.Fatal("planning without lead")
	}
	plan.output <- firstDispatch
	w, h := pair(t, p)
	if w.Output != plan.Lead || h.Lead != plan.Lead || w.TaskID != id || h.TaskID != id || !strings.Contains(h.Coordination, `"parent":"`+w.Output+`"`) {
		t.Fatal("bad topology", h.Coordination)
	}
	return id, w, h
}

func TestTaskConflictInterruptArbitrateBroadcastAndResume(t *testing.T) {
	root := t.TempDir()
	e, p := start(t, "")
	issue(t, e, Command{Op: "workspace", Text: root})
	id, w, h := startPair(t, e, p)
	if askRuling(t, h, "publish_ruling", "伪造结论") == nil || askRuling(t, w, "raise_conflict", "冒名上报") == nil {
		t.Fatal("wrong role accepted")
	}
	if h.Coordinate(h.ctx, functionCall{Name: "raise_conflict", Arguments: `{"text":"冲突","target":"T999"}`}) == nil {
		t.Fatal("model chose recipient")
	}
	save := functionCall{Name: "write_file", Arguments: `{"path":"partial.txt","text":"started"}`}
	if _, err := w.Tool(w.ctx, save); err != nil {
		t.Fatal(err)
	}
	if err := askRuling(t, h, "raise_conflict", "两个调用方用的时间单位不同"); err != nil {
		t.Fatal(err)
	}
	interruptObserved(t, w)
	interruptObserved(t, h)
	arb := p.next(t, "arbitrate")
	if arb.Output != w.Output || arb.Tool != nil || arb.TaskID != id || !strings.Contains(arb.Goal, "partial.txt") || !strings.Contains(arb.Goal, "时间单位") {
		t.Fatal("bad arbitration context", arb.Goal)
	}
	send(t, e, "chat", "今天心情好吗？", "")
	chat := p.next(t, "chat")
	if chat.Coordinate != nil || strings.Contains(chat.Roster+chat.Context, "时间单位") {
		t.Fatal("dispute leaked to chat")
	}
	chat.output <- "还不错"
	waitFor(t, e, func(x *Session) bool { return x.Messages[len(x.Messages)-1].Text == "还不错" })
	send(t, e, "chat", "后台帮我实现一个独立的字符串解析器", "")
	extra := p.next(t, "execute")
	if extra.Output == w.Output || extra.Output == h.Output || strings.Contains(extra.Coordination, "时间单位") {
		t.Fatal("bad multiplexing", extra.Input)
	}
	extra.output <- "独立工作完成"
	waitFor(t, e, func(x *Session) bool { return x.axon(extra.Output).Status == "completed" })
	issue(t, e, Command{Op: "steer", Request: id, Text: "新增要求，兼容旧客户端"})
	interruptObserved(t, arb)
	arb = p.next(t, "arbitrate")
	if !strings.Contains(arb.Goal, "兼容旧客户端") || strings.Contains(arb.Goal, "还不错") {
		t.Fatal("stale arbitration context")
	}
	arb.output <- `{"ruling":"统一由入口转换为秒"}`
	lead, helper := pair(t, p)
	for _, c := range []call{lead, helper} {
		if !strings.Contains(c.Coordination, "入口转换为秒") || !strings.Contains(c.Guidance, "旧客户端") || strings.Contains(c.Guidance, "转换为秒") {
			t.Fatal("wrong input channel", c.Input)
		}
	}
	if lead.Output != w.Output || helper.Output != h.Output || !strings.Contains(lead.Context, "partial.txt") {
		t.Fatal("lost prior effects", lead.Context)
	}
	if msg, err := lead.Tool(lead.ctx, save); err != nil || !strings.Contains(msg, "未重复") {
		t.Fatal("replayed write", msg, err)
	}
	if err := askRuling(t, lead, "publish_ruling", "日志中另存原始单位"); err != nil {
		t.Fatal(err)
	}
	interruptObserved(t, lead)
	interruptObserved(t, helper)
	lead, helper = pair(t, p)
	if !strings.Contains(helper.Coordination, "另存原始单位") || !strings.Contains(lead.Coordination, "另存原始单位") {
		t.Fatal("direct ruling missed")
	}
	if askRuling(t, lead, "publish_ruling", "日志中另存原始单位") == nil {
		t.Fatal("duplicate ruling accepted")
	}
	helper.output <- "已检查边界"
	lead.output <- "已完成导出"
	review := p.next(t, "review")
	if review.Output != w.Output || !strings.Contains(review.Context, "另存原始单位") || !strings.Contains(review.Context, "已检查边界") {
		t.Fatal("review missed broadcast")
	}
	review.output <- finishReview
	s := stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 })
	x := s.Sessions[0]
	last := x.Messages[len(x.Messages)-1]
	if len(last.Rounds) != 1 || len(last.Rounds[0].Team.Decisions) != 2 || len(last.Rounds[0].Files) != 1 || last.Rounds[0].Team.Pending != nil {
		t.Fatal("receipts", last.Rounds)
	}
	for _, m := range x.Messages {
		if strings.Contains(m.Text, "入口转换为秒") {
			t.Fatal("internal message leaked")
		}
	}
	if err := askRuling(t, helper, "raise_conflict", "late"); err == nil {
		t.Fatal("expired request accepted")
	}
	next := confirmRelay(t, e, "每隔一分钟持续推进开发新接口")
	fresh := p.next(t, "review")
	if fresh.Output != w.Output || fresh.TaskID == id || strings.Contains(fresh.Context, "入口转换为秒") {
		t.Fatal("reused actor leaked task decisions", fresh.Input)
	}
	issue(t, e, Command{Op: "cancel", Target: next})
}

func TestInitialDecisionSharedBeforeFirstTool(t *testing.T) {
	e, p := start(t, "")
	id := confirmRelay(t, e, "每隔一分钟持续推进紧急拆分，统一单位，最多三轮")
	plan := p.next(t, "review")
	plan.output <- `{"action":"dispatch","step":"解释单位","ruling":"统一以秒为准"}`
	w, h := pair(t, p)
	for _, c := range []call{w, h} {
		if !strings.Contains(c.Coordination, "统一以秒为准") || c.Guidance != "" || c.TaskID != id || c.Lead != plan.Output {
			t.Fatal("missing initial ruling", c.Input)
		}
	}
	g := byPhase(t, e, "working").Relay.Team
	if !plan.PlanningTeam || g.Plan != "解释单位" || len(g.Decisions) != 1 || g.Decisions[0].From != plan.Output || g.Version != 1 || g.needsReconciliation() {
		t.Fatal("bad initial decision", g)
	}
	w.output <- "已完成"
	h.output <- "已核对"
	p.next(t, "review").output <- fmt.Sprintf(`{"action":"done","summary":"按 %s 约定交付 %s/demo.md，%s 已核对"}`, g.Decisions[0].ID, w.Output, h.Output)
	s := stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 })
	ms := s.Sessions[0].Messages
	got := ms[len(ms)-1].Text
	if strings.Contains(got, g.Decisions[0].ID) || strings.Contains(got, h.Output) || !strings.Contains(got, w.Output+"/demo.md") {
		t.Fatal("report identifiers", got)
	}
}

func TestLateRulingRequiresSameLeadToRecheck(t *testing.T) {
	e, p := start(t, "")
	id, w, h := startPair(t, e, p)
	w.output <- "已按最初规范交付"
	byPhase(t, e, "review")
	if err := askRuling(t, h, "raise_conflict", "旧版入口还要求毫秒"); err != nil {
		t.Fatal(err)
	}
	p.next(t, "arbitrate").output <- `{"ruling":"保留旧版入口并转换为秒"}`
	helper := p.next(t, "member")
	helper.output <- "旧版已核对"
	p.next(t, "review").output <- finishReview
	fix := p.next(t, "execute")
	if fix.TaskID != id || !strings.Contains(fix.Step, "裁决") || fix.Output != w.Output || !strings.Contains(fix.Coordination, "保留旧版入口") {
		t.Fatal("wrong follow-up", fix.Input)
	}
	fix.output <- "已核对旧版入口，补齐单位转换"
	p.next(t, "review").output <- finishReview
	s := stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 })
	m := s.Sessions[0].Messages
	rounds := m[len(m)-1].Rounds
	if len(rounds) != 2 || !rounds[0].Team.needsReconciliation() || rounds[1].Team.needsReconciliation() || rounds[1].Team.Version == 0 {
		t.Fatal("missing or mutated version", rounds)
	}
}

func TestConflictPauseResumeAndStaleApproval(t *testing.T) {
	root := t.TempDir()
	e, p := start(t, "")
	issue(t, e, Command{Op: "workspace", Text: root})
	id, w, h := startPair(t, e, p)
	file := filepath.Join(root, w.Output, id, "draft.txt")
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = w.Tool(w.ctx, functionCall{Name: "write_file", Arguments: `{"path":"draft.txt","text":"replacement"}`})
	}()
	x := waitFor(t, e, func(x *Session) bool { return x.axon(w.Output).Approval != nil })
	ticket := x.axon(w.Output).Approval.ID
	if err := askRuling(t, h, "raise_conflict", "格式冲突"); err != nil {
		t.Fatal(err)
	}
	arb := p.next(t, "arbitrate")
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stale tool gate blocked")
	}
	if _, err := e.Send(Command{Op: "approve", Target: w.Output, Confirm: ticket}); err == nil {
		t.Fatal("superseded approval succeeded")
	}
	issue(t, e, Command{Op: "pause", Target: id})
	interruptObserved(t, arb)
	issue(t, e, Command{Op: "resume", Target: id})
	arb = p.next(t, "arbitrate")
	arb.output <- `{"blocked":"需要明确格式"}`
	s := stateWith(t, e, func(s State) bool { return len(s.Timers) > 0 && s.Timers[0].Relay.Paused })
	if s.Timers[0].Relay.Team.Pending == nil {
		t.Fatal("lost pending dispute")
	}
	issue(t, e, Command{Op: "steer", Request: id, Text: "采用 JSON"})
	issue(t, e, Command{Op: "resume", Target: id})
	arb = p.next(t, "arbitrate")
	if !strings.Contains(arb.Goal, "采用 JSON") {
		t.Fatal(arb.Goal)
	}
	issue(t, e, Command{Op: "cancel", Target: id})
	interruptObserved(t, arb)
	got, err := os.ReadFile(file)
	if err != nil || string(got) != "original" {
		t.Fatal("stale write", err, string(got))
	}
}

func TestExplicitReportBeforeDecision(t *testing.T) {
	if reportFirst("无需等待分析员上报后再做决定") || reportFirst("先执行分析，完成后发送报告") {
		t.Fatal("unexpected dependency")
	}
	e, p := start(t, "")
	id := confirmRelay(t, e, "每分钟持续推进紧急拆分，收到分析员反馈后再决定接口格式")
	plan := p.next(t, "review")
	if !plan.ReportFirst {
		t.Fatal("ordering not applied")
	}
	plan.output <- `{"action":"dispatch","step":"起草接口说明","ruling":"不得提前发出的约定"}`
	w, h := pair(t, p)
	if strings.Contains(h.Coordination, "提前发出") || askRuling(t, w, "publish_ruling", "主执行器抢先裁决") == nil {
		t.Fatal("premature ruling")
	}
	if err := askRuling(t, h, "raise_conflict", "字段精度不一致"); err != nil {
		t.Fatal(err)
	}
	p.next(t, "arbitrate").output <- `{"ruling":"保留两位"}`
	lead, helper := pair(t, p)
	g := byPhase(t, e, "working").Relay.Team
	if g.Pending != nil || len(g.Decisions) != 1 || g.Decisions[0].From != h.Output || !strings.Contains(lead.Coordination, "保留两位") || !strings.Contains(helper.Coordination, "保留两位") {
		t.Fatal("missing decision", g)
	}
	deps := map[string]string{}
	for _, w := range g.Work {
		deps[w.ID] = strings.Join(w.Depends, ",")
	}
	if deps["ruling"] != "report" || deps["member/"+h.Output] != "ruling" || deps["implementation"] != "plan,ruling" {
		t.Fatal("missing dependency", deps)
	}
	issue(t, e, Command{Op: "cancel", Target: id})
}

func TestRestartKeepsDisputeAndMembershipUntilResume(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	e, p := start(t, path)
	id, w, h := startPair(t, e, p)
	if err := askRuling(t, h, "raise_conflict", "内部字段有两种格式"); err != nil {
		t.Fatal(err)
	}
	arb := p.next(t, "arbitrate")
	old := byPhase(t, e, "working").Relay.Team
	e.Close()
	interruptObserved(t, arb)
	e, p = start(t, path)
	r := byPhase(t, e, "working").Relay
	if len(p) > 0 || !r.Paused || r.Team.Pending == nil || r.Team.Pending.ID != old.Pending.ID || r.Team.Lead != w.Output || r.Team.Pending.From != h.Output {
		t.Fatal("restart lost authority or replayed a request", r)
	}
	issue(t, e, Command{Op: "steer", Request: id, Text: "优先保留整数格式"})
	issue(t, e, Command{Op: "resume", Target: id})
	fresh := p.next(t, "arbitrate")
	if fresh.Output != w.Output || !strings.Contains(fresh.Goal, "整数格式") || !strings.Contains(fresh.Goal, "两种格式") {
		t.Fatal("lost requirements", fresh.Goal)
	}
	fresh.output <- `{"ruling":"整数为准"}`
	lead, worker := pair(t, p)
	if lead.Output != w.Output || worker.Output != h.Output || !strings.Contains(worker.Coordination, "整数为准") || !strings.Contains(lead.Coordination, "整数为准") {
		t.Fatal("ruling sent to different task")
	}
	issue(t, e, Command{Op: "cancel", Target: id})
}

func TestChangingResultsOnIdenticalRequestsGetOneWarning(t *testing.T) {
	for _, extraTool := range []bool{false, true} {
		requests, effects := 0, 0
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Tools    []any
				Messages []wireMessage
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			requests++
			if requests == patrolInterval+1 {
				n := len(body.Messages)
				if len(body.Tools) == 0 || n < 2 || body.Messages[n-2].Content != "observed 48" || !strings.Contains(body.Messages[n-1].Content, "重复操作") {
					t.Error("lost observation or warning")
				}
				if !extraTool {
					fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"已核对"}}]}`)
					return
				}
			}
			if requests > patrolInterval*2 {
				t.Error("unbounded polling")
				w.WriteHeader(400)
				return
			}
			fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call%d","type":"function","function":{"name":"read_file","arguments":"{}"}}]}}]}`, requests)
		}))
		m, err := NewChatModel(s.URL, "fixture", "")
		if err != nil {
			t.Fatal(err)
		}
		got, err := m.Generate(t.Context(), Input{Role: "execute", Goal: "核实", Tool: func(context.Context, functionCall) (string, error) {
			effects++
			return fmt.Sprintf("observed %d", effects), nil
		}})
		s.Close()
		if extraTool && (effects != 96 || requests != 96 || err != errStalled) || !extraTool && (effects != 48 || requests != 49 || err != nil || got != "已核对") {
			t.Fatal("warning or pause did not match the observed loop", got, err, requests, effects)
		}
	}
}

func TestLeadReasoningWire(t *testing.T) {
	roles := []string{"design", "repair-contract", "cases", "testgen", "spec-audit", "review", "arbitrate", "chat"}
	var count int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data struct {
			Model    string
			Thinking struct{ Type string }
			Effort   string `json:"reasoning_effort"`
			Tools    []any
		}
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
			t.Error(err)
			return
		}
		role := roles[count]
		count++
		if role == "chat" {
			if data.Model != "front" || data.Thinking.Type != "disabled" || data.Effort != "" {
				t.Error("front configuration", data)
			}
		} else if data.Model != "worker" || data.Thinking.Type != "enabled" || data.Effort != "high" || len(data.Tools) != 0 {
			t.Error("unexpected role", role, data)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
	}))
	defer ts.Close()
	m, err := NewChatModel(ts.URL, "front", "")
	if err != nil {
		t.Fatal(err)
	}
	m.deep = true
	m.worker = "worker"
	for _, role := range roles {
		if _, err = m.Generate(t.Context(), Input{Role: role, Goal: "ok"}); err != nil {
			t.Fatal(role, err)
		}
	}
}
