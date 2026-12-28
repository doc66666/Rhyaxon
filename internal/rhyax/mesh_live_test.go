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

// These are product requests, never test fixtures or remediation hints.
// Late changes are published on delivery events, independent of verdicts.
const basketGoal = `紧急拆分，请从零自主开发一个多模块 Go 项目，为多仓生鲜订阅平台实现一套内存里的菜箱预售履约系统。商品目录、菜箱配方、分仓原料库存、配送时段、结算选仓、订单履约六个业务模块要独立维护并真实联动。原料有唯一编号和正整数克重，菜箱有唯一编号、正整数售价（分）和若干不重复的原料及每箱正整数用量，配方不能为空或引用未知原料，重复登记不能覆盖。每仓可按原料补充正整数库存，配送时段由仓号和日期共同确定，每个时段独立登记正整数可接单数、载重上限（克）和非负基础配送费（分），不能覆盖已有时段。顾客用唯一订单号订同一天的多种菜箱及箱数，可指定一个优先仓，箱种不重复、箱数为正，空单和未知菜箱拒绝。不同菜箱共用的原料要合并计算。一单只能由同一仓完成，原料、当日剩余单数和剩余载重均须满足，恰好用完允许。商品额按箱汇总，每单配送费为基础费加每满或不足一千克收一段、每段三十分，商品额达到五千分只免基础费。可行仓先选实付总额最低的，再优先顾客指定的仓，再选扣货后所需各原料剩余件数之和最少的，仍相同取仓号字典序最小的。报价只读，提交应按实时状态重新选择并一起扣减原料、一单名额和总克重。相同有效订单忽略菜箱行顺序重试返回原结果，不能重复扣减，同号改参数拒绝。支持把有效订单改到不同日期，先在逻辑上释放原占用再按新日期重新选仓计价，失败时完整保留原订单和所有资源。改期成功后以新日期为当前参数。撤销只释放当前占用一次，单号不得再用。能查询各仓原料余量、每个时段剩余单数与载重、订单当前状态和历次成功提交、改期、撤销的日期、仓、原料明细、克重和金额快照。失败、报价和重复提交不能留下任何副作用，返回的明细不能修改内部历史。`

var basketChanges = []string{
	"补充一下，顾客填的优先仓如果不存在也允许报价、提交和改期，仍从可行仓中按原规则选择，重试时优先仓字段仍须一致。",
	"刚接到团购渠道的履约要求。订单号以大写 TEAM- 开头的单，每种菜箱每买满三箱额外配送一箱同款，不同款不能合并凑赠，赠品不参与下一次满赠。赠箱也要占用原料和载重并影响选仓与运费，商品额只算顾客实际购买的箱数。报价、提交、改期和释放都按这个口径，重复判断仍用顾客下单的箱数。",
	"仓库又新增了一条规则。仓号以大写 HUB- 开头的仓，每单要加二百克周转箱自重，计入占用载重、配送费和订单记录的总克重，不增加原料用量。这些仓当日还必须给应急配送留一个空余单额，仓库说至少留两个，按平台最终口径恰好留一个就允许。两个要求适用于所有订单，也与团购叠加，报价、提交、改期和撤销都要一致，预留名额不能额外扣账。",
}

// The speaker defines two responsibilities, not the API or the test plan.
const libraryGoal = "紧急拆分，请从零自主开发一个多模块 Go 项目。只用两个业务模块，分别负责书目和借阅。登记时一本书一个唯一编号，借阅时必须有这本书且尚未借出，重复借阅要拒绝且不改变现有记录。归还后能再次借阅，可以查询当前借阅状态。"
const libraryChange = "补充一点，借出的书在归还前重复登记同一编号必须失败，不能影响当前借阅状态。"

type changeEvent struct {
	Round int
	Phase string
	AtMs  int64
}

func checkClauseEvidence(t *testing.T, rows []Criterion, brief string, changes []string) {
	t.Helper()
	i := 0
	for n, msg := range append([]string{brief}, changes...) {
		prefix := "R"
		if n > 0 {
			prefix = "U"
		}
		for _, clause := range strings.FieldsFunc(msg, func(c rune) bool { return strings.ContainsRune("。；\n", c) }) {
			if i >= len(rows) || rows[i].ID != fmt.Sprintf("%s%d", prefix, i+1) || rows[i].Text != clause || rows[i].Status != "pass" || len(rows[i].VerifiedBy) == 0 {
				t.Fatalf("missing requirement evidence at %s%d", prefix, i+1)
			}
			i++
		}
	}
	if len(rows) != i {
		t.Fatal("extra requirement records")
	}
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
	scenario := os.Getenv("RHYAX_MESH_SCENARIO")
	basket := scenario == "basket"
	modules, minMembers := 6, 2
	brief, changes := meshGoal, []string{meshChange}
	if basket {
		brief, changes = basketGoal, basketChanges
	} else if scenario == "library" {
		brief, changes = libraryGoal, []string{libraryChange}
		modules, minMembers = 2, 1
	}
	var events []changeEvent
	send(Command{Op: "chat", Text: brief, Work: &WorkOptions{Strict: true, Parallel: allowSplit(brief)}})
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
	var usage Usage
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
		usage = x.Usage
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
				send(Command{Op: "steer", Request: tm.ID, Text: changes[0]})
				events = append(events, changeEvent{r.Round, r.Phase, changeMs})
				t.Log("change while working", changeMs, running)
			}
		}
		if r.Round > 0 && r.Phase == "verify" && len(x.helpers(tm)) == 0 {
			probe(2)
			if basket && r.Round == len(events) && len(events) < len(changes) && len(records) == r.Round && x.workingFor(tm.ID) == nil {
				at := time.Since(begin).Milliseconds()
				send(Command{Op: "steer", Request: tm.ID, Text: changes[len(events)]})
				events = append(events, changeEvent{r.Round, r.Phase, at})
				t.Log("natural update", len(events), "after delivery", r.Round, at)
			}
		}
		<-next
	}
	report := map[string]any{"brief": brief, "update": strings.Join(changes, "\n"), "changeEvents": events, "done": finished, "reason": reason, "model": model.Name(), "binary": coldHash(t, os.Args[0]), "elapsedMs": time.Since(begin).Milliseconds(), "changeMs": changeMs, "activeAtChange": active, "rounds": records, "dir": project, "frozen": frozen, "stage": stages, "chats": questions, "maxSnapshotMs": maxRead, "modelCalls": calls}
	var plan *Blueprint
	for _, h := range records {
		if h.Plan != nil {
			plan = h.Plan
		}
	}
	report["plan"] = plan
	report["usage"] = usage
	coldSave(t, filepath.Join(dir, "autonomy.json"), report)
	if !finished || plan == nil || len(records) == 0 || changeMs == 0 || len(events) != len(changes) || len(plan.Modules) != modules || len(records[0].Members) < minMembers {
		t.Fatal("incomplete natural trial", reason)
	}
	h := records[len(records)-1]
	if basket || scenario == "library" {
		checkClauseEvidence(t, h.Criteria, brief, changes)
	}
	if !h.Check.Passed() || len(h.Debug) != modules || h.Check.Strength == nil || len(h.Check.Strength.Survived)+len(h.Check.Strength.Inconclusive) != 0 || len(h.Criteria) == 0 || coldHash(t, filepath.Join(work, project, workspace.SuitePath)) != frozen {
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
