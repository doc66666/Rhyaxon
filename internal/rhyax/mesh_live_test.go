package rhyax

import (
	"encoding/json"
	"fmt"
	"github.com/doc66666/Rhyaxon/internal/workspace"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const meshGoal = `紧急拆分，请从零自主开发一个多模块 Go 项目，做一个内存里的应急通信线路预订系统。网络拓扑、分时带宽、选路、预约履约、断链恢复、审计追踪要分成六个能独立维护、真实联动的业务模块。使用有向链路，允许平行边，不允许自环，链路编号全局唯一，时延和带宽容量是正整数，重复登记不能覆盖原记录。预约包含唯一单号、不同的起终点、起止分钟、所需带宽和最大总时延。时间是非负整数，区间非空，含起点不含终点，带宽和时延上限为正。整段时间只能走一条无环路径，路径中每条边在任一时刻的并发占用都不能超容量，要考虑不同时间的占用峰值。总时延可以恰好等于上限，选总时延最小的可行路径，再选跳数少的，仍相同按链路编号序列逐项字典序最小。试算不能占用资源，提交必须整条成功或完全回滚。重试同单号同参数的有效预约应返回当前路径且不重复占用，同号不同参数要拒绝，取消后释放全路径且单号不能再用。支持永久停用一条链路。停用时所有仍有效且经过它的预约要同时释放旧路径，再按单号升序在剩余网络逐一重选，未受影响的预约保持原样。任何一单无法重选就撤销整次停用，链路可用性、已有路径、带宽和审计都必须恢复。能按单查询当前状态和完整路径，按链路及分钟查询实际占用，还能按发生顺序查每单的创建、改道、取消历史和当时的路径。失败、试算和重复操作不能增加历史记录，历史不能被后续改道覆盖。`
const meshChange = `现场新增救援专线规则。大写 RSC- 开头的预约单，无论试算、提交还是断链改道，都必须给路径上的每条边留出至少一个单位的空闲带宽，再按原选路规则择优。调度中心说必须多于一个单位，现场说恰好留一个就可以，按现场口径执行。这个余量只在为该单选路时检查，不额外占用带宽，不改变普通单的规则。断链重排时先处理这类救援单，再处理普通单，同类仍按单号升序。`

type chatSample struct {
	Phase, Question, Reply       string
	SentMs, EnqueueMs, LatencyMs int64
	During                       bool
}

// The only inputs are a natural brief, normal consent, one mid-flight change
// and unrelated front-channel questions. No fixtures or repair instructions.
func TestLiveMesh(t *testing.T) {
	dir := os.Getenv("RHYAX_MESH_TRIAL")
	if dir == "" {
		t.Skip("use scripts/test-live.ps1 -Live -Mesh")
	}
	work := filepath.Join(dir, "work")
	coldCheck(t, os.Mkdir(work, 0700))
	w, err := workspace.Open(work)
	coldCheck(t, err)
	defer w.Close()
	model := coldModel(t)
	e, err := NewAt(filepath.Join(dir, "state.json"), model, w, true)
	coldCheck(t, err)
	defer e.Close()
	begin := time.Now()
	send := func(cmd Command) { _, err := e.Send(cmd); coldCheck(t, err) }
	snap := func() (State, <-chan struct{}) {
		raw, _, notify := e.Snapshot()
		var s State
		coldCheck(t, json.Unmarshal(raw, &s))
		return s, notify
	}
	send(Command{Op: "chat", Text: meshGoal})
	first, _ := snap()
	var consent string
	for _, m := range first.Sessions[0].Messages {
		if m.Card != nil && m.Card.Kind == "timer" {
			consent = m.ID
		}
	}
	if consent == "" {
		t.Fatal("no task confirmation")
	}
	send(Command{Op: "answer", Target: consent, Text: "可以"})
	var stages, active []string
	var records []RoundReceipt
	var source, project, frozen, reason, last string
	var changeMs, maxRead int64
	var finished bool
	var calls int
	questions := []chatSample{
		{Phase: "design", Question: "用一句话告诉我月亮为什么会发光？"},
		{Phase: "working", Question: "用一句话解释彩虹是怎么形成的？"},
		{Phase: "verify", Question: "海水为什么有咸味？简单说一句就行。"},
	}
	probe := func(i int) {
		q := &questions[i]
		if q.SentMs != 0 {
			return
		}
		now := time.Now()
		q.SentMs = now.Sub(begin).Milliseconds() + 1
		send(Command{Op: "chat", Text: q.Question})
		q.EnqueueMs = time.Since(now).Milliseconds()
	}
	for {
		tick := time.Now()
		s, next := snap()
		maxRead = max(maxRead, time.Since(tick).Milliseconds())
		x := s.Sessions[0]
		for i, q := range questions {
			if q.SentMs == 0 || q.Reply != "" {
				continue
			}
			for _, m := range x.Messages {
				if m.Role != "assistant" || m.ReplyTo == "" || m.Failed || m.Pending || len(m.Rounds) > 0 {
					continue
				}
				p := x.messageByID(m.ReplyTo)
				if p != nil && p.Text == q.Question {
					questions[i].Reply = m.Text
					questions[i].LatencyMs = time.Since(begin).Milliseconds() - q.SentMs + 1
					questions[i].During = len(s.Timers) > 0
					t.Log("chat", q.Phase, "ms", questions[i].LatencyMs)
				}
			}
		}
		calls = int(x.Usage.Calls)
		if len(s.Timers) == 0 {
			for _, m := range x.Messages {
				if m.ReplyTo == source && len(m.Rounds) > 0 {
					records = m.Rounds
					finished = strings.Contains(m.Text, "持续任务已完成")
					if !finished {
						reason = m.Text
					}
				}
			}
			break
		}
		tm := s.Timers[0]
		r := tm.Relay
		if r == nil || r.Acceptance == nil {
			t.Fatal("expected automatic development")
		}
		a := r.Acceptance
		project, source = a.Dir, r.Source
		if frozen == "" && a.Locked != nil {
			frozen = a.Locked[workspace.SuitePath]
		}
		records = r.History
		for _, worker := range x.Axons {
			if worker.Status == "approval" {
				reason = "unexpected intervention required"
			}
		}
		if r.Paused || r.Fallback != "" || reason != "" {
			if reason == "" {
				reason = r.Reason + r.Fallback
			}
			break
		}
		label := fmt.Sprintf("r%d %s %s", r.Round, r.Phase, a.Progress)
		if n := len(records); n > 0 && records[n-1].Check != nil {
			v := records[n-1].Check
			label += fmt.Sprintf(" %s/%s pass=%d failed=%d", v.Build, v.Test, len(v.Tests), len(v.FailedTests))
		}
		if label != last {
			last = label
			line := fmt.Sprintf("%ds %s", int(time.Since(begin).Seconds()), label)
			t.Log(line)
			stages = append(stages, line)
			coldSave(t, filepath.Join(dir, "progress.json"), stages)
			if len(records) > 0 {
				coldSave(t, filepath.Join(dir, "receipts.json"), records)
			}
		}
		if r.Round == 0 && a.Progress != "" {
			probe(0)
		}
		if r.Round == 1 && r.Phase == "working" && len(r.Members) > 0 {
			probe(1)
			var running []string
			wrote := false
			for _, ax := range x.Axons {
				if ax.Relay != tm.ID {
					continue
				}
				if ax.Status == "running" {
					running = append(running, ax.ID)
				}
				for _, file := range ax.Files {
					if strings.HasSuffix(file, ".go") && !strings.HasSuffix(file, "_test.go") {
						wrote = true
					}
				}
			}
			if wrote && len(running) > 0 && changeMs == 0 {
				active = running
				changeMs = time.Since(begin).Milliseconds()
				send(Command{Op: "steer", Request: tm.ID, Text: meshChange})
				t.Log("change while working", changeMs, running)
			}
		}
		if r.Round > 0 && r.Phase == "verify" && len(x.helpers(tm)) == 0 {
			probe(2)
		}
		<-next
	}
	report := map[string]any{"brief": meshGoal, "update": meshChange, "done": finished, "reason": reason, "model": model.Name(), "binary": coldHash(t, os.Args[0]), "elapsedMs": time.Since(begin).Milliseconds(), "changeMs": changeMs, "activeAtChange": active, "rounds": records, "dir": project, "frozen": frozen, "stage": stages, "chats": questions, "maxSnapshotMs": maxRead, "modelCalls": calls}
	var plan *Blueprint
	for _, h := range records {
		if h.Plan != nil {
			plan = h.Plan
		}
	}
	report["plan"] = plan
	coldSave(t, filepath.Join(dir, "autonomy.json"), report)
	if !finished || plan == nil || len(records) == 0 || changeMs == 0 || len(plan.Modules) != 6 || len(records[0].Members) < 2 {
		t.Fatal("incomplete natural trial", reason)
	}
	h := records[len(records)-1]
	if !h.Check.Passed() || len(h.Debug) != 6 || h.Check.Strength == nil || len(h.Check.Strength.Survived)+len(h.Check.Strength.Inconclusive) != 0 || len(h.Criteria) == 0 || coldHash(t, filepath.Join(work, project, workspace.SuitePath)) != frozen {
		t.Fatal("missing evidence")
	}
	for _, c := range h.Criteria {
		if c.Status != "pass" {
			t.Error(c.ID, c.Status)
		}
	}
	for _, m := range h.Debug {
		if m.Status != "pass" || len(m.Tests) == 0 {
			t.Error(m.Module, m.Status)
		}
	}
	for _, q := range questions {
		if !q.During || q.Reply == "" {
			t.Error("chat did not finish during background work", q.Phase)
		}
	}
	t.Log("completed", len(records), "rounds", len(h.Check.Tests), "cases", len(h.Criteria), "requirements")
}
