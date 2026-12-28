package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDelayedScheduleKeepsRequestAndStartsAtConfirmation(t *testing.T) {
	now := time.Date(2031, 1, 8, 17, 28, 54, 0, time.Local)
	e, _ := start(t, "")
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, tc := range []struct {
		request, goal string
		delay         time.Duration
	}{
		{"帮我设定一个定时任务，一分钟以后执行，查询今天大连天气", "查询今天大连天气", time.Minute},
		{"二十五分钟之后执行，写一篇“一小时后”的读后感", "写一篇“一小时后”的读后感", 25 * time.Minute},
		{"半个小时后整理两份清单", "整理两份清单", 30 * time.Minute},
		{"每隔两分钟同步一份进度", "同步一份进度", 2 * time.Minute},
	} {
		a := timerAxon{}
		draft, err := a.plan(tc.request, now)
		if err != nil || !standaloneSchedule(tc.request, now) || draft.Goal != tc.goal || draft.Delay != tc.delay.Milliseconds() {
			t.Fatalf("%s -> %+v, %v", tc.request, draft, err)
		}
		confirmed := now.Add(93 * time.Second)
		if err = a.register(e, draft, confirmed); err != nil || draft.Next != confirmed.Add(tc.delay).UnixMilli() {
			t.Fatalf("confirmed %+v: %v", draft, err)
		}
		if strings.HasPrefix(tc.request, "每") && draft.Every != tc.delay.Milliseconds() {
			t.Fatal("lost repeat")
		}
	}
	for _, q := range []string{"明天八点有什么会", "一分钟后能到吗？", "每天8点和9点同步", "帮我设定一个定时任务", "就每天九点", "解释“一分钟后执行”"} {
		if standaloneSchedule(q, now) {
			t.Errorf("mistook %q for complete schedule", q)
		}
	}
}

func TestScheduleConfirmationAcrossWallClock(t *testing.T) {
	now := time.Date(2031, 1, 8, 8, 20, 0, 0, time.Local)
	e, _ := start(t, "")
	e.mu.Lock()
	defer e.mu.Unlock()
	a := timerAxon{}
	d, err := a.plan("每天早上八点二十五分核对三笔账", now)
	if err != nil || d.Clock != "08:25" || d.Goal != "核对三笔账" {
		t.Fatal(d, err)
	}
	weekly, err := a.plan("每周一九点同步进度", now)
	if err != nil || weekly.Days != 7 || weekly.Clock != "09:00" || time.UnixMilli(weekly.Next).Weekday() != time.Monday || weekly.Goal != "同步进度" {
		t.Fatal(weekly, err)
	}
	later := now.Add(10 * time.Minute)
	if err = a.register(e, d, later); err != nil || d.Last != 0 || d.Next != now.AddDate(0, 0, 1).Add(5*time.Minute).UnixMilli() {
		t.Fatal(d, err)
	}
	once, err := a.plan("今天上午八点二十五分核对三笔账", now)
	if err != nil || a.register(e, once, later) == nil {
		t.Fatal("stale one-off accepted", err)
	}
}

func TestTimerFollowUpHasContextWithoutCommandOutput(t *testing.T) {
	e, _ := start(t, "")
	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.owner()
	m := e.state.message(x, "assistant", "定时任务 · 汇总待办\n\n结果片段")
	m.Version = "V4"
	m.ReplyTo = "F1"
	e.recordRun(m, "T1", "汇总待办", m.ReplyTo)
	follow := e.state.message(x, "user", "再查一次")
	for _, task := range []bool{false, true} {
		v := e.dialogWindow(x, follow.ID, follow.Text, task)
		if !strings.Contains(v, "汇总待办") || strings.Contains(v, "结果片段") == task {
			t.Fatal(task, v)
		}
	}
}

func TestFrontCanChangeStrategyAfterMultipleFailedReads(t *testing.T) {
	steps := []string{"nonexistent", "list_peers", "list_capabilities"}
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    json.RawMessage
			Messages []wireMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		n := 0
		for _, msg := range req.Messages {
			if msg.Role == "tool" {
				n++
			}
		}
		if len(req.Tools) == 0 || n > len(steps) {
			t.Error("lost tools or repeated read", n)
			patrolReply(w, wireMessage{Role: "assistant", Content: "fail"})
			return
		}
		if n == len(steps) {
			patrolReply(w, wireMessage{Role: "assistant", Content: "有其他来源吗？"})
			return
		}
		c := toolCall{ID: "c" + steps[n], Type: "function", Function: functionCall{Name: steps[n], Arguments: "{}"}}
		patrolReply(w, wireMessage{Role: "assistant", Calls: []toolCall{c}})
	})
	reads := 0
	f := func(context.Context, string, json.RawMessage) (string, error) {
		reads++
		return "", errors.New("offline")
	}
	in := Input{Role: "chat", Goal: "query", Usage: &Usage{}, Capabilities: f, desk: f, receipt: &turnReceipt{}}
	out, err := m.Generate(t.Context(), in)
	if err != nil || reads != 2 || out != "有其他来源吗？" {
		t.Fatal(out, err, reads)
	}
}
