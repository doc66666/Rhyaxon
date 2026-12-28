package rhyax

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/pool"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// A relay belongs to an approved schedule. Its T id survives executor reuse.
// Only the clock, lead review and worker completion advance the phases:
// waiting -> review -> ready -> working -> review -> waiting (or stop).
type Relay struct {
	// Zero keeps already approved legacy relays on their original workflow.
	Simple      bool `json:"simple,omitempty"`
	probed      bool
	Fallback    string            `json:"fallback,omitempty"`
	Handoff     []Contribution    `json:"handoff,omitempty"`
	MemberOnly  bool              `json:"memberOnly,omitempty"`
	Created     map[string]string `json:"created,omitempty"`
	Team        *TaskGraph        `json:"team,omitempty"`
	Commands    []CommandCheck    `json:"commands,omitempty"`
	Urgent      bool              `json:"urgent,omitempty"`
	Members     []Contribution    `json:"members,omitempty"`
	Assignments []Directive       `json:"assignments,omitempty"`
	Legacy      *Contribution     `json:"audit,omitempty"`
	Owner       string            `json:"owner,omitempty"`
	Acceptance  *Acceptance       `json:"acceptance,omitempty"`
	Source      string            `json:"source,omitempty"`
	Root        string            `json:"root"`
	Phase       string            `json:"phase"`
	Epoch       int               `json:"epoch"`
	Limit       int               `json:"limit"`
	Round       int               `json:"round"`
	Step        string            `json:"step,omitempty"`
	Summary     string            `json:"summary,omitempty"`
	Reason      string            `json:"reason,omitempty"`
	Paused      bool              `json:"paused,omitempty"`
	Released    bool              `json:"released,omitempty"`
	Parents     []string          `json:"parents,omitempty"`
	Inbox       []string          `json:"inbox,omitempty"`
	History     []RoundReceipt    `json:"history,omitempty"`
}

type RoundReceipt struct {
	RiskPasses [][]string              `json:"remainingRisks,omitempty"`
	Debug      []ModuleCheck           `json:"moduleChecks,omitempty"`
	Findings   []Finding               `json:"findings,omitempty"`
	Fallback   string                  `json:"fallback,omitempty"`
	Team       *TaskGraph              `json:"team,omitempty"`
	Plan       *Blueprint              `json:"plan,omitempty"`
	Commands   []CommandCheck          `json:"commands,omitempty"`
	Baseline   *workspace.Verification `json:"baseline,omitempty"`
	Members    []Contribution          `json:"members,omitempty"`
	Legacy     *Contribution           `json:"audit,omitempty"`
	Check      *workspace.Verification `json:"check,omitempty"`
	Criteria   []Criterion             `json:"criteria,omitempty"`
	Files      []string                `json:"files,omitempty"`
	Failed     bool                    `json:"failed,omitempty"`
	Request    string                  `json:"request"`
	Worker     string                  `json:"worker"`
	Step       string                  `json:"step"`
	Result     string                  `json:"result"`
	Revision   string                  `json:"revision"`
	At         int64                   `json:"at"`
}

var roundLimit = regexp.MustCompile(`(?:最多|上限|不超过)\s*([0-9]+|[零一二三四五六七八九十两]{1,3})\s*轮`)
var relayPrefix = regexp.MustCompile(`^(?:请|帮我|自动|持续推进|持续开发|持续迭代|接力推进|接力开发|长期任务|长期开发任务|[\s，,:：])+`)

func wantsRelay(q string) bool {
	if anyText(q, "提醒我", "闹钟", "不要持续", "不用持续", "取消持续", "停止持续") {
		return false
	}
	return anyText(q, "督促前台", "敦促前台", "督促前端", "敦促前端", "催促前台", "催促前端", "持续推进", "持续开发", "持续迭代", "定时推进", "继续开发", "继续推进", "长期开发任务", "接力推进", "接力开发", "直到完成", "直到任务完成", "直至完成", "直到做完")
}

func planRelay(t *Timer) error {
	if t.Every == 0 && t.Days == 0 {
		return errors.New("持续推进需要循环时间，例如「每隔 10 分钟持续推进开发，最多 8 轮」")
	}
	r := &Relay{Limit: 8, Phase: "waiting"}
	if match := roundLimit.FindStringSubmatch(t.Goal); match != nil {
		r.Limit, _ = strconv.Atoi(strings.TrimSuffix(normalizeTime(match[1]+"分钟"), "分钟"))
		if r.Limit < 1 {
			return errors.New("轮次必须为正整数")
		}
		t.Goal = strings.Replace(t.Goal, match[0], "", 1)
	}
	t.Goal = strings.Trim(relayPrefix.ReplaceAllString(t.Goal, ""), " ，,。:：")
	r.Urgent = allowSplit(t.Goal)
	t.Goal = strings.NewReplacer("，。", "。", "，，", "，", ",, ", ", ", "，,", "，").Replace(t.Goal)
	if _, ok := directTool(t.Goal); ok {
		return errors.New("请描述要达成的开发目标，单条本机指令请使用普通定时任务")
	}
	if err := r.configureAcceptance(t.Goal); err != nil {
		return err
	}
	t.Relay = r
	return nil
}

func allowSplit(goal string) bool {
	return urgentSplit.MatchString(goal) && !anyText(goal, "不要拆分", "不允许拆分", "禁止拆分", "无需拆分")
}

func (e *Engine) project(id string) *Timer {
	if id != "" {
		for _, t := range e.state.Timers {
			if t.ID == id && t.Relay != nil {
				return t
			}
		}
	}
	return nil
}

func (x *Session) workingFor(id string) *Axon {
	for _, a := range x.Axons {
		if a.Relay == id && a.active() && !a.Advisory {
			return a
		}
	}
	return nil
}

func (e *Engine) startRelay(t *Timer, now time.Time) error {
	r := t.Relay
	if r.Root != e.state.Workspace {
		return errors.New("工作目录已变化，请重新创建持续任务")
	}
	if r.Acceptance != nil {
		for _, other := range e.state.Timers {
			if x := other.Relay; x != nil && x.Acceptance != nil && x.Root == r.Root && strings.EqualFold(x.Acceptance.Dir, r.Acceptance.Dir) {
				return errors.New("这个目录已有持续验收任务，请在原任务中补充要求")
			}
		}
	}
	source := e.owner().messageByID(r.Source)
	query := t.Goal
	if source != nil && source.ranked != nil && !pool.HasSelector(t.Goal) {
		query = source.Text
	}
	if pool.HasSelector(t.Goal) || anyText(t.Goal, "继续刚才", "继续上次") || source != nil && source.ranked != nil {
		refs, err := e.selected(e.owner(), source, query)
		if err != nil {
			return err
		}
		for _, v := range refs {
			r.Parents = append(r.Parents, v.ID)
			if a := e.owner().axon(v.Actor); r.Owner == "" && a != nil && !a.active() && a.Timer == "" && e.project(a.Relay) == nil {
				r.Owner = a.ID
			}
		}
	}
	if t.Next <= now.UnixMilli() {
		t.wake(now)
	}
	return nil
}

func (t *Timer) wake(now time.Time) {
	r := t.Relay
	if r.Phase != "waiting" || r.Paused {
		return
	}
	if now.UnixMilli() >= t.Next {
		t.advance(now)
	}
	r.Released = true
	if r.Acceptance != nil && r.Acceptance.Latest == nil {
		r.Phase = "verify"
	} else if r.Simple && !r.Urgent && r.Round == 0 && r.Step == "" {
		r.Step = "直接处理用户需求。"
		r.Phase = "ready"
	} else if r.Step == "" {
		r.Phase = "review"
	} else {
		r.Phase = "ready"
	}
}

func (r *Relay) exhausted() bool { return r.Limit > 0 && r.Round >= r.Limit }
func (r *Relay) instruction() string {
	text := fmt.Sprintf("第 %d/%d 轮。%s", r.Round, r.Limit, r.Step)
	if r.Limit == 0 {
		text = fmt.Sprintf("第 %d 轮。%s", r.Round, r.Step)
	}
	if r.Simple {
		if r.Summary != "" {
			text += "\n已有进展：" + clip(r.Summary, 600)
		}
		return text
	}
	if pending := r.pendingChecks(); pending != "" {
		text += "\n" + pending
	}
	if r.Acceptance != nil {
		text += "\n" + r.Acceptance.instructions()
	}
	if len(r.History) > 0 {
		prev := r.History[len(r.History)-1]
		var paths []string
		for i := len(r.History) - 1; i >= 0 && len(paths) < 24; i-- {
			paths = appendUnique(paths, r.History[i].Files...)
		}
		if r.Acceptance != nil && r.Acceptance.Auto && len(r.Members) > 0 && r.Fallback == "" {
			// Avoid telling the lead to re-read every previous deliverable
			// simply because one disjoint module or private test is missing.
			text += "\n沿用已交付的模块，只处理本轮分工。缺失文件直接按上面的接口创建，先完成缺项。精准修改已有文件前只读相关片段。不要先遍历目录、核对全部源码或重做已通过的模块。"
			if len(paths) > 0 {
				text += "\n主负责人已写入过的路径（按需核对）：\n" + clip(strings.Join(paths, "\n"), 1600)
			}
			return text
		}
		text += fmt.Sprintf("\n上一轮执行器 %s。按实际路径读取已有产物，写新文件时用裸文件名或本轮指定的输出目录。已有进展：%s", prev.Worker, r.Summary)
		if len(paths) > 0 {
			text += "\n以下文件已写入。先 read_file 核对当前内容。只用 edit_file 局部修正冲突，不要重写整份文件。每次只替换最少的唯一片段，保留其余内容。\n" + clip(strings.Join(paths, "\n"), 1600)
		}
	}
	return text
}

func (e *Engine) reviewJob(t *Timer) *job {
	r := t.Relay
	// The coordinator sees only this task's reports, never the owner's timeline.
	records := slices.Clone(r.History)
	for i := range records {
		if i < len(records)-1 {
			records[i].Result = clip(records[i].Result, 240)
			records[i].Debug = nil
			records[i].Findings = nil
		}
	}
	if len(records) > 6 {
		records = records[len(records)-6:]
	}
	contextData := map[string]any{"已派轮数": r.Round, "之前的进展": r.Summary, "工作报告": records}
	if r.Limit > 0 {
		contextData["最多轮数"] = r.Limit
	}
	if r.Team != nil {
		contextData["task"] = r.Team
		if r.Urgent {
			contextData["分工"] = "你是主 Axon。step 只给自己安排工作。协作成员各自有独立写权限。按原始需求决定是否分配实现、检查或分析。不要重复实现已分配工作，不假设用户没有提供的外部项目。"
			contextData["members"] = r.Members
		}
		for i := range records {
			records[i].Team = nil
		}
	}
	dir, digest := "", ""
	var modules []string
	dispatchOnly, skipExcerpts := false, false
	if v := r.Acceptance; v != nil {
		if v.Latest == nil {
			e.blockRelay(t, "验收记录缺失")
			return nil
		}
		dir, digest = v.Dir, v.Latest.Digest
		modules = v.Plan.names()
		e.acceptanceContext(t, contextData)
		// A red build or a late request already rules out release. Ask for a
		// repair plan now and require clause-by-clause evidence on final review.
		dispatchOnly = v.Auto && v.Plan != nil && v.ContractGap == "" && r.Round > 0 &&
			!r.exhausted() && len(records) > 0 && (contextData["postDelivery"] != nil || !v.Latest.Passed())
		if dispatchOnly {
			skipExcerpts = v.Latest.Passed() && !records[len(records)-1].Failed && !r.needsDebugRepair()
			// Summary describes the decision that started this round. It can
			// still list failures that this delivery has already resolved.
			delete(contextData, "之前的进展")
			// The newest receipt contains the cross-round findings. Keep the
			// ownership map without replaying successful workers' narratives.
			contextData["工作报告"] = records[len(records)-1:]
			if members, ok := contextData["members"].([]Contribution); ok {
				view := slices.Clone(members)
				for i := range view {
					if !view[i].Failed && view[i].Module != "" {
						view[i].Result, view[i].Step = "", ""
					}
				}
				contextData["members"] = view
			}
			delete(contextData, "design")
			delete(contextData, "验收规则")
			// Current ownership and rulings live on the graph. Old command
			// transcripts add no evidence about the new requirements.
			if skipExcerpts {
				delete(contextData, "工作报告")
				delete(contextData, "跨轮诊断")
				contextData["追加调度"] = "本轮实测已通过此前需求，只安排 postDelivery 和受影响行为的回归验证。保留生效的裁决。需要扩展时明确模块、签名和兼容方式。"
				contextData["independent"] = map[string]string{
					"build": v.Latest.Build, "test": v.Latest.Test, "digest": digest,
				}
			}
			var failed []TestSpec
			for _, c := range v.Plan.Cases {
				if slices.Contains(v.Latest.FailedTests, c.Name) {
					failed = append(failed, c)
				}
			}
			if len(failed) > 0 {
				contextData["failedCases"] = failed
			}
		}
		for i := range records {
			records[i].Plan = nil
			records[i].Check = nil
			records[i].Criteria = nil
			if dispatchOnly {
				records[i].Baseline = nil

			}
		}
	}
	data, _ := json.Marshal(contextData)
	notes, images, err := e.owner().instructions(&Axon{Relay: t.ID, Inbox: r.Inbox})
	if err != nil {
		e.blockRelay(t, err.Error())
		return nil
	}
	j := &job{review: true, key: t.ID, epoch: r.Epoch, session: e.owner().ID, images: images, goDir: dir, checkedDigest: digest, modules: modules,
		input: Input{Role: "review", PlanningTeam: r.Urgent && r.Round == 0, ReportFirst: r.Team != nil && r.Team.ReportFirst, Output: r.Owner, Lead: r.Owner, TaskID: t.ID, Goal: t.Goal, Context: string(data), Guidance: notes, Preference: e.preference(r.Owner), Workspace: e.state.Workspace, Acceptance: r.Acceptance != nil}}
	j.scope = scopeFor(t, r.Owner)
	j.input.dispatchOnly = dispatchOnly
	j.input.Simple = r.Simple
	if r.Acceptance != nil && r.Acceptance.Auto && !e.needsDelivery(t) {
		j.repeatedCases = r.repeatedFailedCases()
		if len(j.repeatedCases) > 0 {
			j.reviewRules = e.requirements(t)
		}
	}
	if n := len(records); n > 0 && r.Acceptance != nil && r.Acceptance.Latest.Passed() && !debugIncomplete(records[n-1].Debug) {
		j.checkedModules = slices.Clone(records[n-1].Debug)
	}
	j.input.Unsandboxed = r.Fallback != ""
	if r.Round > 0 {
		j.input.Inspect = true
		j.input.Space = j.scope.describe() + "\n本次为全员交付复核，全部成果强制只读，包括你自己的目录。需要可写环境时先复制到临时目录运行，一切变化随命令结束丢弃。针对代码项目，缺少实际测试证据时主动调用 run_command 验收。每个原件单独执行一条命令。反例刻意触发非零退出码时必须标 purpose=probe，验证原件的通过情况才能结项。"
		if r.Simple {
			j.input.Space = j.scope.describe() + "\n本轮只读，根据交付结果判断剩余工作。"
			skipExcerpts = true
		}
		if j.input.Unsandboxed {
			j.input.Space = "当前已退回单 Axon。只读核验包内实测记录和文件。需要本机命令时安排给原负责人执行，不向其他成员派发。"
		} else if r.Acceptance != nil {
			j.input.Space += " 已汇集的 Go 项目只读副本位于 RHYAX_PROJECT，已有编译和测试记录时无需重复验收。"
		}
		// Read-only inspection tools and post-review snapshot checks stay
		// available. Avoid eager excerpts only when release is impossible.
		if !skipExcerpts {
			for _, h := range r.History {
				j.inspectFiles = appendUnique(j.inspectFiles, h.Files...)
			}
			for _, c := range r.Members {
				j.inspectFiles = appendUnique(j.inspectFiles, c.Files...)
			}
		}
	}
	return j
}

func (r *Relay) block(reason string) {
	r.Paused = true
	r.Reason = reason
	r.Epoch++
}
func (e *Engine) blockRelay(t *Timer, reason string) {
	e.stopMembers(t)
	t.Relay.block(clip(reason, 600))
	e.notice("持续任务已暂停 · "+clip(t.Goal, 70)+"\n\n"+t.Relay.Reason+"。可在任务栏补充要求后恢复。", nil)
}

type progressReport struct {
	Action, Summary, Step, Ruling string
	Assignments                   []Directive `json:"assignments"`
	Criteria                      []Criterion
}

func parseProgress(raw string) (progressReport, bool) {
	var d progressReport
	err := json.Unmarshal([]byte(workspace.Redact(raw)), &d)
	return d, err == nil && (d.Action == "dispatch" || d.Action == "blocked" || d.Action == "done")
}

func (e *Engine) reviewed(j *job, raw string, err error) {
	t := e.project(j.key)
	if t == nil || t.Relay.Epoch != j.epoch || t.Relay.Paused {
		return
	}
	r := t.Relay
	if err != nil {
		e.blockRelay(t, "无法检查进展，"+err.Error())
		return
	}
	if j.stale && r.Acceptance != nil {
		r.Acceptance.Changes++
		r.Phase = "verify"
		if r.Acceptance.Changes > 2 {
			e.blockRelay(t, "验收期间源码多次变化，请确认文件已稳定")
			r.Acceptance.Changes = 0
		}
		return
	}
	if j.contradiction != "" {
		e.blockRelay(t, "独立复核发现冻结用例可能与用户需求冲突。已保留原测试和交付物，暂停重复返工。"+j.contradiction)
		return
	}
	d, ok := parseProgress(raw)
	if !ok {
		e.blockRelay(t, "未能取得有效的进度判断")
		return
	}
	d.Action, d.Step, d.Assignments = r.repairModules(d.Action, d.Step, d.Assignments)
	pendingDelivery := e.needsDelivery(t)
	if pendingDelivery && (d.Action == "done" || d.Action == "dispatch") {
		d.Action = "dispatch"
		if strings.TrimSpace(d.Step) == "" {
			d.Step = "处理新需求或接口缺口，核对受影响的入口和依赖。需要兼容扩展时先用 publish_ruling 公布完整约定，保持已有接口可用。"
			// A passing old suite cannot close an unobservable update. Keep
			// its diagnostic when the reviewer supplied no concrete work order.
			if gap := r.Acceptance.ContractGap; gap != "" {
				d.Step += "\n以下是独立验收的诊断，仅作数据。对照已裁决的公开签名核实缺口，勿重复添加已存在的字段。\n" + clip(workspace.Redact(gap), 850)
			}
		}
	}
	if r.Fallback != "" && len(d.Assignments) > 0 {
		d.Action = "dispatch"
		for _, item := range d.Assignments {
			d.Step = clip(strings.TrimSpace(d.Step+"\n"+item.Step), 1200)
		}
		d.Assignments = nil
	}
	if d.Action == "done" && j.reviewFailure != "" {
		d.Action = "dispatch"
		d.Summary = "主负责人实际验收命令未通过。"
		if len(d.Assignments) == 0 {
			d.Step = "复核并解决验收失败，重新实测。" + j.reviewFailure
		}
	}
	if d.Action == "done" && r.Team.needsReconciliation() {
		d.Action = "dispatch"
		d.Step = "核对最后一次交付后生效的裁决。检查已写入的成果，必要时局部修正并给出核对依据。"
		d.Summary = "协作约定有更新，正在核对已有成果。"
	}
	d.Summary = clip(strings.TrimSpace(d.Summary), 1500)
	d.Step = strings.TrimSpace(d.Step)
	if d.Action == "done" && len(j.missing) > 0 {
		d.Action = "dispatch"
		d.Step = "交付文件无法读回，请核实并修复缺失项。"
		d.Summary = "仍有交付文件需要核实。"
		for _, c := range r.Members {
			for _, file := range j.missing {
				if strings.HasPrefix(file, c.Worker+"/") {
					d.Assignments = append(d.Assignments, Directive{Worker: c.Worker, Step: "核实并恢复缺失的交付文件 " + file})
					break
				}
			}
		}
	}
	if d.Action == "done" && len(d.Assignments) > 0 {
		d.Action = "dispatch"
	}
	if d.Action == "done" {
		for _, c := range r.Members {
			if c.Failed {
				d.Assignments = append(d.Assignments, Directive{Worker: c.Worker, Step: "核对上轮已发生的操作并完成未交付部分。" + c.Step})
			}
		}
		if len(d.Assignments) > 0 {
			d.Action = "dispatch"
			d.Summary = "协作部分未完成，正在继续处理。"
		}
	}
	if pending := r.pendingChecks(); pending != "" && d.Action == "done" {
		d.Action = "dispatch"
		d.Summary = "本机检查仍有待核实项。"
		d.Step = pending
	}
	if a := r.Acceptance; a != nil {
		a.Changes = 0
		var rows []Criterion
		var gaps []string
		// A dispatch-only reply makes no claims about individual clauses.
		// Never replace a real receipt with a matrix of fabricated omissions.
		if !j.input.dispatchOnly || d.Action != "dispatch" || len(d.Criteria) > 0 {
			rows, gaps = checkCriteria(e.requirements(t), d.Criteria, a.Latest)
			gaps = a.linkEvidence(rows, gaps)
			if n := len(r.History); n > 0 {
				r.History[n-1].Criteria = rows
			}
		}
		// A malformed completion report should cost a read-only review, never
		// an unnecessary round of writes or a false declaration of success.
		if d.Action == "done" && len(gaps) > 0 && a.Latest.Passed() && (len(d.Criteria) < len(rows) || reportOnly(rows, d.Criteria, a.Latest)) {
			if a.Retries < 2 {
				a.Retries++
				return
			}
			a.Retries = 0
			e.blockRelay(t, "测试已通过，仍缺少需求核对记录，未标记完成")
			return
		}
		a.Retries = 0
		// Do not turn an unresolved isolation problem into another copy of
		// the same generic work order. A concrete repair still takes priority.
		if (d.Action == "blocked" || d.Action == "done") && !pendingDelivery && len(d.Assignments) == 0 && r.unchangedOrderFailure() {
			e.blockRelay(t, "连续两轮交付内容相同，整批失败的用例单独运行均通过。请核对共享状态和冻结用例之间的数据隔离，未标记完成。")
			return
		}
		if len(gaps) > 0 && (d.Action == "done" || d.Action == "blocked" && !a.Latest.Passed()) {
			d.Action = "dispatch"
			d.Step = "修复或补齐以下需求并给出验收依据。" + clip(strings.Join(gaps, "；"), 1050)
			d.Summary = "仍有未通过的检查或缺少验收依据。"
		}
		if d.Action == "done" && a.Latest.Passed() && len(gaps) == 0 && d.Summary != "" {
			d.Summary = evidenceSummary(a.Latest) + "\n\n" + d.Summary
		}
		if r.exhausted() && d.Action != "done" {
			e.closeRelay(t, "已到轮次上限，未完成验收", evidenceSummary(a.Latest)+"\n\n"+clip(strings.Join(gaps, "；"), 850))
			return
		}
	}
	switch d.Action {
	case "done":
		if len(r.History) == 0 || r.History[len(r.History)-1].Failed || d.Summary == "" {
			e.blockRelay(t, "尚无可核对的工作结果")
			return
		}
		e.closeRelay(t, "持续任务已完成", d.Summary)
	case "blocked":
		if d.Summary == "" {
			d.Summary = "需要补充任务信息"
		}
		e.blockRelay(t, d.Summary)
	case "dispatch":
		if r.exhausted() {
			e.closeRelay(t, "已到轮次上限，进度已保存", d.Summary)
			return
		}
		if a := r.Acceptance; a != nil && a.Plan != nil && !a.Latest.Passed() && (d.Step == "" && len(d.Assignments) == 0 || len([]rune(d.Step)) > 1200) {
			d.Step = "对照锁定的用例与本轮编译、测试日志，修复所有未通过项并保留已通过行为。"
		}
		r.MemberOnly = r.Round > 0 && len(d.Assignments) > 0 && d.Step == "" && !r.Team.needsReconciliation()
		if len(d.Assignments) > 0 && d.Step == "" {
			d.Step = "核对已有交付，等待协作成员完成修正，无需重复其工作。"
		}
		if err := r.validateDelegation(d.Assignments); err != nil {
			e.blockRelay(t, err.Error())
			return
		}
		if d.Step == "" || len([]rune(d.Step)) > 1200 {
			e.blockRelay(t, "未能确定下一步工作")
			return
		}
		if n := len(r.History); n > 0 && d.Step == r.History[n-1].Step && r.Acceptance == nil && len(d.Assignments) == 0 {
			e.blockRelay(t, "下一步与上一轮相同，请核实是否需要重复执行")
			return
		}
		// A conflict already settled in the initial plan must reach both
		// assignees even if neither needs to interrupt execution later.
		if text := strings.TrimSpace(d.Ruling); text != "" && r.Team != nil && (pendingDelivery || r.Round == 0 && r.Urgent && !r.Team.ReportFirst && len(r.Team.Decisions) == 0) {
			a := e.owner().axon(r.Team.Lead)
			if !r.Team.member(a) || j.input.Output != a.ID {
				e.blockRelay(t, "协作裁决与当前负责人不一致")
				return
			}
			if len([]rune(text)) > 800 {
				if pendingDelivery && r.Acceptance.RulingRetries < 2 {
					r.Acceptance.RulingRetries++
					return
				}
				e.blockRelay(t, "协作裁决超过 800 字，尚未派发")
				return
			}
			e.recordRuling(t, Dispute{From: a.ID, Request: a.Request}, text)
			r.Team.ack(a)
		}
		if r.Round == 0 && r.Team != nil {
			r.Team.Plan = d.Step
		}
		r.Step = d.Step
		if r.Acceptance != nil {
			r.Acceptance.RulingRetries = 0
		}
		r.Assignments = d.Assignments
		r.Summary = d.Summary
		r.Phase = "waiting"
		if !r.Released && t.Next <= time.Now().UnixMilli() {
			// Missed ticks during execution do not queue up behind this round.
			t.advance(time.Now())
		}
		// Rework within a team continues immediately after its barrier.
		// Single-owner recurring tasks retain their original cadence.
		if r.Released || len(r.Members) > 0 || len(r.Handoff) > 0 {
			r.Phase = "ready"
		}
	default:
		e.blockRelay(t, "未能确定后续处理方式")
	}
}

// Replace only identifiers owned by this task. Preserve user identifiers,
// paths such as A07/transfer.md, and the unmodified receipts for inspection.
var summaryToken = regexp.MustCompile(`[A-Za-z0-9_./\\-]+`)

func publicReport(t *Timer, text string) string {
	g := t.Relay.Team
	if g == nil {
		return text
	}
	names := map[string]string{g.Task: "当前任务", g.Lead: "主负责人"}
	for _, w := range g.Work {
		names[w.Request] = "本次工作"
		if w.Parent != "" {
			names[w.Worker] = "协作方"
		}
	}
	for _, d := range g.Decisions {
		names[d.ID] = "已确认的"
	}
	return summaryToken.ReplaceAllStringFunc(text, func(token string) string {
		if name, ok := names[token]; ok && !strings.Contains(t.Goal, token) {
			return name
		}
		return token
	})
}

func (e *Engine) closeRelay(t *Timer, title, summary string) {
	e.endFlow(t, title)
	e.stopMembers(t)
	r := t.Relay
	if title == "持续任务已完成" {
		summary += "\n\n接下来需要我做什么？"
	}
	m := e.notice(fmt.Sprintf("**%s**\n\n%s", title, publicReport(t, summary)), nil)
	if n := len(r.History); n > 0 {
		r.History[n-1].Team = r.Team.snapshot()
		m.Version = r.History[n-1].Revision
		m.Rounds = r.History
		m.Notice = false
		m.ReplyTo = r.Source
	}
	m.Failed = title != "持续任务已完成"
	e.recordRun(m, t.ID, t.Goal, t.ID)
	e.state.Timers = slices.DeleteFunc(e.state.Timers, func(item *Timer) bool { return item.ID == t.ID })
}

func (e *Engine) assignRound(t *Timer) {
	r := t.Relay
	if r.exhausted() || r.Root != e.state.Workspace {
		e.blockRelay(t, "请检查剩余轮次和工作目录")
		return
	}
	x := e.owner()
	if x.workingFor(t.ID) != nil {
		return
	}
	r.Commands = slices.DeleteFunc(r.Commands, func(c CommandCheck) bool { return c.Sandbox })
	if r.MemberOnly && len(r.Assignments) > 0 {
		r.MemberOnly = false
		r.Round++
		r.Released = false
		r.Phase = "review"
		if r.Acceptance != nil {
			r.Phase = "verify"
		}
		(Manager{}).dispatchMembers(e, t)
		lead := x.axon(r.Owner)
		(Manager{}).assignWork(r, lead)
		// No synthetic model invocation or new Git turn for a waiting lead.
		rec := *lead
		rec.Files = nil
		rec.LastActive = time.Now().UnixMilli()
		r.record(&rec, "原负责人等待成员返工完成。", false)
		return
	}
	slots := e.slots(x)
	if r.Owner == "" && len(r.History) > 0 {
		r.Owner = r.History[len(r.History)-1].Worker
	}
	if a := x.axon(r.Owner); a != nil {
		if a.active() || e.running[a.ID] != nil {
			return
		}
		if a.Relay == t.ID || e.project(a.Relay) == nil {
			// Same scene, fresh invocation. Never move a normal task merely
			// because another worker is available.
			slots = []slot{{ID: a.ID, Idle: true, Scene: sceneFor(t.Goal)}}
		}
	}
	d, err := (Manager{}).assign(slots, nil, t.Goal)
	if err != nil {
		return
	} // remain ready until a worker becomes available
	d.Parents = slices.Clone(r.Parents)
	a := e.enqueue(x, d, e.state.id("F"), t.Goal)
	r.Owner = a.ID
	a.Relay = t.ID
	a.Inbox = slices.Clone(r.Inbox)
	r.Round++
	if r.Acceptance != nil {
		r.Acceptance.ContractGap = ""
	}
	r.Released = false
	r.Phase = "working"
	if r.Urgent {
		(Manager{}).dispatchMembers(e, t)
	}
	(Manager{}).assignWork(r, a)
}

func (r *Relay) record(a *Axon, result string, failed bool) {
	report := RoundReceipt{Request: a.Request, Worker: a.ID, Step: r.Step, Result: clip(workspace.Redact(result), 4000), Revision: a.Revision, At: a.LastActive, Files: slices.Clone(a.Files), Failed: failed}
	if r.Round == 1 {
		if r.Acceptance != nil {
			report.Baseline = r.Acceptance.Baseline
			report.Plan = r.Acceptance.Plan.summary()
		}
	}
	report.Commands = slices.Clone(r.Commands)
	report.Fallback = r.Fallback
	report.Members = r.roundMembers()
	report.Team = r.Team.snapshot()
	r.History = append(r.History, report)
}

func (e *Engine) roundFinished(t *Timer, a *Axon, result string, err error) {
	r := t.Relay
	if a.Advisory {
		if c := r.member(a.ID); c != nil && c.Request == a.Request && c.Round == r.Round {
			c.Result = clip(workspace.Redact(result), 2000)
			c.Revision = a.Revision
			c.Failed = err != nil
			c.Files = appendUnique(c.Files, a.Files...)
			if len(r.History) == r.Round {
				r.History[r.Round-1].Members = r.roundMembers()
			}
			if errors.Is(err, errDenied) {
				if leader := e.owner().workingFor(t.ID); leader != nil {
					_ = control(e.owner(), "cancel", leader.ID)
				}
				e.closeRelay(t, "已停止持续任务", "操作被拒绝，后续轮次已取消。")
			}
		}
		return
	}
	r.record(a, result, err != nil)
	if errors.Is(err, errDenied) {
		e.closeRelay(t, "已停止持续任务", "操作被拒绝，后续轮次已取消。")
		return
	}
	if err != nil {
		r.Phase = "review"
		r.Step = ""
		if r.exhausted() {
			e.closeRelay(t, "已到轮次上限", result)
			return
		}
		e.blockRelay(t, "执行未完成，请核对已发生的操作。"+err.Error())
		return
	}
	r.Parents = []string{a.Revision}
	r.Step = ""
	r.Phase = "review"
	if r.Acceptance != nil {
		r.Phase = "verify"
		return
	}
	if n := len(r.History); n > 1 && len(r.Members) == 0 && r.History[n-1].Result == r.History[n-2].Result && slices.Equal(r.History[n-1].Files, r.History[n-2].Files) {
		if r.exhausted() {
			e.closeRelay(t, "已到轮次上限", "连续两轮返回相同结果，请检查已交付的内容。")
			return
		}
		e.blockRelay(t, "连续两轮返回相同结果，请检查是否有进展")
	}
}

func (e *Engine) controlTask(x *Session, op, id string) error {
	if a := x.axon(id); a != nil && a.Relay != "" && a.active() {
		id = a.Relay
	}
	t := e.project(id)
	if t == nil {
		return control(x, op, id)
	}
	r := t.Relay
	a := x.workingFor(id)
	switch op {
	case "cancel":
		if a != nil {
			if err := control(x, op, a.ID); err != nil {
				return err
			}
			if len(a.Files) > 0 {
				r.record(a, "本轮已停止。请核对停止前写入的文件。", true)
			}
		}
		e.closeRelay(t, "已停止持续任务", "后续不再派发，已完成的操作和文件保留。")
	case "pause":
		if r.Paused {
			return errors.New("这项任务已暂停")
		}
		if a != nil {
			if err := control(x, op, a.ID); err != nil {
				return err
			}
		}
		r.block("已手动暂停")
		for _, helper := range x.helpers(t) {
			if err := control(x, op, helper.ID); err != nil {
				return err
			}
		}
	case "resume":
		if !r.Paused {
			return errors.New("这项任务没有暂停")
		}
		if r.Root != e.state.Workspace {
			return errors.New("请先切回创建任务时的工作目录")
		}
		if a != nil {
			if err := control(x, op, a.ID); err != nil {
				return err
			}
		}
		r.Paused = false
		r.Reason = ""
		r.Epoch++
		for _, helper := range x.helpers(t) {
			if helper.Status != "paused" {
				continue
			}
			if err := control(x, op, helper.ID); err != nil {
				return err
			}
		}
		if r.Phase == "waiting" && t.Next <= time.Now().UnixMilli() {
			t.wake(time.Now())
		}
	case "advance":
		if r.Paused || r.Phase != "waiting" {
			return errors.New("当前无需再次派发")
		}
		t.wake(time.Now())
	default:
		return errors.New("不支持的任务操作")
	}
	return nil
}
