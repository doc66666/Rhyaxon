package rhyax

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const modeGoal = "请从零自主开发一个多模块 Go 项目，实现本地报表"

func TestSimpleDirectSteering(t *testing.T) {
	for _, w := range []*WorkOptions{nil, {}} {
		e, p := start(t, "")
		issue(t, e, Command{Op: "chat", Text: modeGoal, Work: w})
		first := p.next(t, "execute")
		sys, goal, _ := prompt(first.Input)
		if !first.Simple || first.MultiProject || first.TaskID != "" || goal != modeGoal || anyText(sys, "debug_test.go", "验收用例", "制定初始计划", "设计接口", "工作 Axon") {
			t.Fatal(sys, goal)
		}
		a := snapshot(t, e).Axons[0]
		send(t, e, "chat", "你好", "")
		front := p.next(t, "chat")
		issue(t, e, Command{Op: "steer", Request: a.Request, Text: "追加 CSV 输出"})
		next := p.next(t, "execute")
		if !next.Simple || !strings.Contains(next.Guidance, "CSV") || next.Output != first.Output || first.ctx.Err() == nil || front.ctx.Err() != nil {
			t.Fatal("steering lost or switched workflows")
		}
		front.output <- "你好"
		next.output <- "已生成报表"
		waitFor(t, e, func(x *Session) bool { return hasText(x, "已生成报表") && hasText(x, "你好") })
	}
}

func TestWorkOptionsAreIndependent(t *testing.T) {
	for _, w := range []WorkOptions{{Strict: true}, {Parallel: true}, {Strict: true, Parallel: true}} {
		e, p := start(t, "")
		issue(t, e, Command{Op: "chat", Text: modeGoal, Work: &w})
		id := cardID(t, e, "timer")
		m := snapshot(t, e).messageByID(id)
		r := m.Card.Draft.Relay
		if r.Urgent != w.Parallel || r.Simple == w.Strict || (r.Acceptance != nil) != w.Strict || len(p) != 0 || !strings.Contains(m.Text, "缓存命中率") || strings.Contains(m.Text, "Axon") {
			t.Fatal(w, m.Text, r)
		}
		if data := string(e.Console()); anyText(data, "\"axons\"", "\"draft\"", "\"candidates\"", "\"work\"", "Axon") {
			t.Fatal(data)
		}
		issue(t, e, Command{Op: "answer", Target: id, Confirm: "decline"})
		issue(t, e, Command{Op: "chat", Text: modeGoal, Work: &WorkOptions{}})
		if !p.next(t, "execute").Simple {
			t.Fatal("mode leaked into next submission")
		}
	}
	if workOptions("紧急拆分，Go 自动验收[price]", &WorkOptions{}).enabled() || workOptions("不要并行", &WorkOptions{Parallel: true}).Parallel {
		t.Fatal("manual selection overridden")
	}
}

func TestSimpleParallelIsPermission(t *testing.T) {
	for _, split := range []bool{false, true} {
		e, p := start(t, "")
		issue(t, e, Command{Op: "chat", Text: modeGoal, Work: &WorkOptions{Parallel: true}})
		issue(t, e, Command{Op: "answer", Target: cardID(t, e, "timer"), Text: "可以"})
		dispatch := p.next(t, "review")
		sys, _, _ := prompt(dispatch.Input)
		if !dispatch.Simple || !dispatch.PlanningTeam || !strings.Contains(sys, "互不") || strings.Contains(sys, "制定初始计划") {
			t.Fatal(sys)
		}
		if split {
			dispatch.output <- `{"action":"dispatch","step":"整理报表","assignments":[{"step":"独立翻译手册"}]}`
			lead, other := pair(t, p)
			if !lead.Simple || !other.Simple || !strings.Contains(other.Step, "翻译手册") {
				t.Fatal("parallel work changed methods")
			}
			other.output <- "手册完成"
			lead.output <- "报表完成"
		} else {
			dispatch.output <- firstDispatch
			lead := p.next(t, "execute")
			if !lead.Simple || len(snapshot(t, e).Axons) != 1 {
				t.Fatal("invented a helper")
			}
			lead.output <- "报表完成"
		}
		review := p.next(t, "review")
		if !review.Simple || review.PlanningTeam || !review.Inspect {
			t.Fatal("missing light review")
		}
		review.output <- finishReview
		stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 })
		if data := string(e.Console()); anyText(data, "\"team\"", "\"axons\"", "\"assignments\"", "\"inbox\"") {
			t.Fatal(data)
		}
	}
}

func TestSimpleClockSkipsInitialPlan(t *testing.T) {
	e, p := start(t, "")
	issue(t, e, Command{Op: "chat", Text: "每隔一分钟持续推进数据清洗", Work: &WorkOptions{}})
	issue(t, e, Command{Op: "answer", Target: cardID(t, e, "timer"), Text: "可以"})
	c := p.next(t, "execute")
	if !c.Simple || c.Acceptance || c.MultiProject {
		t.Fatal(c.Input)
	}
	c.output <- "材料已处理"
	p.next(t, "review").output <- finishReview
	stateWith(t, e, func(s State) bool { return len(s.Timers) == 0 })
}

func TestCacheCountersAndStableTools(t *testing.T) {
	for _, v := range []struct {
		raw       string
		hit, miss int
	}{
		{`{"total_tokens":120,"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":60}}`, 60, 40},
		{`{"total_tokens":120,"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":0}}`, 0, 100},
		{`{"total_tokens":120,"prompt_tokens":100}`, 0, 0},
		{`{"total_tokens":120,"prompt_tokens":100,"prompt_cache_hit_tokens":80,"prompt_cache_miss_tokens":20,"prompt_tokens_details":{"cached_tokens":60}}`, 80, 20},
	} {
		var u Usage
		var p providerUsage
		if err := json.Unmarshal([]byte(v.raw), &p); err != nil {
			t.Fatal(err)
		}
		u.record(p)
		if u.CacheHit != v.hit || u.CacheMiss != v.miss || u.Tokens != 120 {
			t.Fatal(u)
		}
	}
	bodies := make(chan string, 2)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Tools    json.RawMessage
			Messages []wireMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		bodies <- string(body.Tools) + body.Messages[0].Content
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer ts.Close()
	model, err := NewChatModel(ts.URL, "demo", "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"T12", "T13"} {
		if _, err = model.Generate(context.Background(), Input{Role: "chat", Goal: "进度", Targets: []string{id}, Roster: id}); err != nil {
			t.Fatal(err)
		}
	}
	a, b := <-bodies, <-bodies
	if a != b || !strings.Contains(a, "steer_task") || strings.Contains(a, "T12") {
		t.Fatal("target changed the cache prefix")
	}
}

func TestConsoleDoesNotRewriteSource(t *testing.T) {
	msg := &Message{Role: "assistant", Text: "主 Axon 处理。`Axon` Rhyaxon", Rounds: []RoundReceipt{{Team: &TaskGraph{}, Members: []Contribution{{Worker: "A08", Result: "工作 Axon 完成"}}}}}
	view := consoleMessage(msg)
	if strings.Contains(view.Text, "主 Axon") || !strings.Contains(view.Text, "`Axon` Rhyaxon") || view.Rounds[0].Team != nil || msg.Rounds[0].Team == nil || msg.Rounds[0].Members[0].Worker != "A08" {
		t.Fatal(view)
	}
	msg.Role = "user"
	if consoleMessage(msg).Text != msg.Text {
		t.Fatal("rewrote user input")
	}
}

func TestSimpleProgressAndManualCheckpoint(t *testing.T) {
	for _, stalled := range []bool{true, false} {
		var calls, operations, progress, compactions int
		var prefix string
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Tools    json.RawMessage
				Messages []wireMessage
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			calls++
			msg := wireMessage{Role: "assistant", Content: "工作结果"}
			if body.Tools != nil {
				head := string(body.Tools) + body.Messages[0].Content
				if calls == 1 {
					prefix = head
				}
				if head != prefix {
					t.Error("tool or system prefix changed")
				}
				action := functionCall{Name: "write_file", Arguments: fmt.Sprintf(`{"path":"%d.txt","text":"ok"}`, calls)}
				if stalled {
					action = functionCall{Name: "read_file", Arguments: `{"path":"a"}`}
				}
				if !stalled && calls == 4 {
					action = functionCall{Name: "compress_context", Arguments: `{"text":"保留阶段进展"}`}
				}
				if !stalled && calls == 5 && (len(body.Messages) != 2 || !strings.Contains(body.Messages[1].Content, "保留阶段进展")) {
					t.Error("checkpoint receipt missing")
				}
				if stalled || calls <= 21 {
					msg.Content = ""
					msg.Calls = []toolCall{{ID: fmt.Sprint(calls), Type: "function", Function: action}}
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}})
		}))
		model, err := NewChatModel(ts.URL, "demo", "mock")
		if err != nil {
			t.Fatal(err)
		}
		out, err := model.Generate(t.Context(), Input{Role: "execute", Simple: true, Goal: "整理本地报表，过程中压缩一次上下文",
			Tool:       func(context.Context, functionCall) (string, error) { operations++; return "ok", nil },
			Compact:    func(s string) (string, error) { compactions++; return s, nil },
			onProgress: func() { progress++ },
		})
		ts.Close()
		if stalled {
			if err != errStalled || out != "" || calls != patrolInterval || operations != patrolInterval || progress != 1 || compactions != 0 {
				t.Fatal(err, calls, operations, progress, compactions)
			}
		} else if err != nil || out != "工作结果" || calls != 22 || operations != 20 || progress != 20 || compactions != 1 {
			t.Fatal(err, calls, operations, progress, compactions)
		}
	}
}

func TestStreamingOpenAIUsage(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Options struct {
				Include bool `json:"include_usage"`
			} `json:"stream_options"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !body.Options.Include {
			t.Error("no stream usage request", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"ok"}}]}

data: {"choices":[],"usage":{"total_tokens":115,"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":75}}}

data: [DONE]

`)
	}))
	defer ts.Close()
	model, err := NewChatModel("https://api.openai.com/v1", "demo", "mock")
	if err != nil {
		t.Fatal(err)
	}
	model.endpoint = ts.URL
	var u Usage
	out, err := model.Generate(t.Context(), Input{Role: "chat", Goal: "你好", Stream: func(string) {}, Usage: &u})
	if err != nil || out != "ok" || u.CacheHit != 75 || u.CacheMiss != 25 || u.Tokens != 115 || u.Calls != 1 {
		t.Fatal(err, out, u)
	}
}
