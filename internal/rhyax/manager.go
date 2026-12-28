package rhyax

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/doc66666/Rhyaxon/internal/pool"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type Command struct {
	AttachmentRoot string       `json:"attachmentRoot,omitempty"`
	ContextTokens  *int         `json:"contextTokens,omitempty"`
	Work           *WorkOptions `json:"work,omitempty"`
	Request        string       `json:"request"`
	MiB            int64        `json:"mib"`
	Scope          string       `json:"scope"`
	Session        string       `json:"session"`
	Op             string       `json:"op"`
	Text           string       `json:"text"`
	Target         string       `json:"target"`
	Confirm        string       `json:"confirm"`
	Images         []string     `json:"images"`
}

// WorkOptions is a per-submission choice. It is never inferred from model
// output, inherited by the next request, or applied to a steering message.
type WorkOptions struct {
	Strict   bool `json:"strict"`
	Parallel bool `json:"parallel"`
}

func (w WorkOptions) enabled() bool { return w.Strict || w.Parallel }

func workOptions(q string, requested *WorkOptions) WorkOptions {
	// Legacy clients can opt in explicitly with the old command syntax.
	// A project description alone never enables autonomous Go acceptance.
	w := WorkOptions{Strict: goAcceptance.MatchString(q), Parallel: allowSplit(q)}
	if requested != nil {
		w = *requested
	}
	if anyText(q, "不要拆分", "不允许拆分", "禁止拆分", "无需拆分", "不要并行", "禁止并行", "只用一个 Axon") {
		w.Parallel = false
	}
	return w
}

// Manager is a pure assignment policy. No transcript or state survives a call.
type Manager struct{}
type slot struct {
	ID    string
	Idle  bool
	Scene string
}
type assignment struct {
	Actor         string
	Scene         string
	Parents, Tags []string
}

var namedScene = regexp.MustCompile(`场景\s*[\[【]([^\]】\n]{1,48})[\]】]`)

func sceneFor(goal string) string {
	if m := goAcceptance.FindStringSubmatch(goal); m != nil {
		return "go/" + strings.TrimSpace(m[1])
	}
	if m := namedScene.FindStringSubmatch(goal); m != nil {
		return strings.TrimSpace(m[1])
	}
	switch {
	case anyText(goal, "编译", "代码", "开发", "单测", "重构", ".go", ".ts", ".py"):
		return "开发"
	case anyText(goal, "对账", "汇总", "统计", ".csv", "数据分析"):
		return "数据处理"
	case anyText(goal, "改写", "写作", "翻译", "文案", "润色"):
		return "写作"
	}
	return ""
}

func (Manager) assign(slots []slot, choices []pool.Version, goal string) (assignment, error) {
	d := assignment{Tags: pool.Tags(workspace.Redact(goal)), Scene: sceneFor(goal)}
	for _, v := range choices {
		d.Parents = append(d.Parents, v.ID)
	}
	// Prefer the executor familiar with the best match. Reusing an executor
	// never implies inheriting its previous working set.
	for _, v := range choices {
		for _, s := range slots {
			if s.Idle && s.ID == v.Actor && (d.Scene == "" || s.Scene == d.Scene) {
				d.Actor = s.ID
				return d, nil
			}
		}
	}
	if d.Scene != "" {
		for _, s := range slots {
			if s.Idle && s.Scene == d.Scene {
				d.Actor = s.ID
				return d, nil
			}
		}
	}
	for _, s := range slots {
		if s.Idle && (s.Scene == "" || d.Scene == "" || len(slots) >= maxLive) {
			d.Actor = s.ID
			return d, nil
		}
	}
	if len(slots) >= maxLive {
		return d, errors.New("当前任务已满，请稍后再试")
	}
	return d, nil
}

func (e *Engine) slots(x *Session) []slot {
	var slots []slot
	for _, a := range x.Axons {
		if a.Timer != "" {
			continue
		}
		// A waiting relay owns the worker's directory until it ends.
		idle := !a.active() && e.running[a.ID] == nil && e.project(a.Relay) == nil
		slots = append(slots, slot{ID: a.ID, Idle: idle, Scene: a.Scene})
	}
	return slots
}

var urgentSplit = regexp.MustCompile(`(?:^|[\s，,。：:])紧急(?:拆分|并行|任务[，, ]*允许拆分)`)

// Only explicit sequencing creates a dependency. Normally the lead can
// settle cross-module questions immediately, including during planning.
var reportBeforeDecision = regexp.MustCompile(`(?:收到|等到|等待|听取|先)[^，。！？\n]{0,24}(?:上报|汇报|反馈|报告)(?:[后时再才，,]|冲突)[^。！？\n]{0,24}(?:裁决|决定|决策|定夺|敲定|拍板|统一)`)

func reportFirst(goal string) bool {
	return reportBeforeDecision.MatchString(goal) && !anyText(goal, "不必等", "不用等", "无需等", "不要等")
}

// A participant keeps the same identity and directory across work rounds.
// Only its invocation and private Git revision change on targeted rework.
type Contribution struct {
	Worker   string   `json:"worker"`
	Request  string   `json:"request"`
	Step     string   `json:"step"`
	Round    int      `json:"round"`
	Result   string   `json:"result,omitempty"`
	Revision string   `json:"revision,omitempty"`
	Failed   bool     `json:"failed,omitempty"`
	Files    []string `json:"files,omitempty"`
	Module   string   `json:"module,omitempty"`
}

type Directive struct {
	Worker string `json:"worker,omitempty"`
	Step   string `json:"step"`
}

func (r *Relay) member(id string) *Contribution {
	for i := range r.Members {
		if r.Members[i].Worker == id {
			return &r.Members[i]
		}
	}
	return nil
}

// A model supplies responsibilities, never an actor to borrow from a different task.
func (r *Relay) validateDelegation(ds []Directive) error {
	if len(ds) > 3 || len(ds) > 0 && !r.Urgent {
		return errors.New("当前分工超出任务范围")
	}
	seen := map[string]bool{}
	for _, d := range ds {
		if strings.TrimSpace(d.Step) == "" || len([]rune(d.Step)) > 1000 ||
			r.Round == 0 && d.Worker != "" || r.Round > 0 && (r.member(d.Worker) == nil || seen[d.Worker]) {
			return errors.New("需要给本任务已有成员指定明确、唯一的返工步骤")
		}
		seen[d.Worker] = true
	}
	return nil
}

func (m Manager) dispatchMembers(e *Engine, t *Timer) {
	x, r := e.owner(), t.Relay
	ds := r.Assignments
	r.Assignments = nil
	var modules []string
	if r.Acceptance != nil {
		modules = r.Acceptance.Plan.names()
	}
	if r.Round == 1 {
		if len(modules) > 1 {
			// Separate module ownership from imports. The lead keeps the remaining modules.
			ds = nil
			for _, name := range modules[:min(3, len(modules)-1)] {
				ds = append(ds, Directive{Step: "实现并自查 " + name + " 模块，遵守统一接口。"})
			}
		} else if len(ds) == 0 && !r.Simple {
			ds = []Directive{{Step: "按用户分工完成协作部分，独立核对边界与接口。用户只要求分析时在报告中交付。"}}
		}
	}
	for i, d := range ds {
		var c *Contribution
		var spec assignment
		if r.Round == 1 {
			var err error
			spec, err = m.assign(e.slots(x), nil, d.Step)
			if err != nil {
				r.Step += "\n由主负责人兼做未派出的工作：" + d.Step
				continue
			}
			r.Members = append(r.Members, Contribution{})
			c = &r.Members[len(r.Members)-1]
			if len(modules) > 1 {
				c.Module = modules[i]
			}
		} else {
			c = r.member(d.Worker)
			a := x.axon(d.Worker)
			if c == nil || a == nil || a.Relay != t.ID || a.active() || e.running[d.Worker] != nil {
				e.blockRelay(t, "原协作成员已不可用，无法继续原工作")
				return
			}
			spec = assignment{Actor: a.ID, Scene: a.Scene, Tags: a.Tags}
			if c.Revision != "" {
				spec.Parents = []string{c.Revision}
			}
		}
		a := e.enqueue(x, spec, e.state.id("F"), t.Goal)
		a.Advisory = true // persisted flag for non-lead members, including pre-upgrade tasks
		a.Relay = t.ID
		a.Inbox = slices.Clone(r.Inbox)
		*c = Contribution{Worker: a.ID, Request: a.Request, Step: d.Step, Round: r.Round, Module: c.Module, Files: slices.Clone(c.Files)}
	}
}

func (x *Session) helpers(t *Timer) []*Axon {
	var out []*Axon
	for _, a := range x.Axons {
		if a.active() && a.Advisory && a.Relay == t.ID {
			out = append(out, a)
		}
	}
	return out
}

func (e *Engine) stopMembers(t *Timer) {
	x := e.owner()
	for _, a := range x.helpers(t) {
		_ = control(x, "cancel", a.ID)
		if c := t.Relay.member(a.ID); c != nil {
			c.Failed = true
			c.Result = "已停止"
			c.Files = appendUnique(c.Files, a.Files...)
		}
	}
}

func appendUnique(files []string, add ...string) []string {
	for _, f := range add {
		if !slices.Contains(files, f) {
			files = append(files, f)
		}
	}
	return files
}

func (e *Engine) dispatch(x *Session, m *Message, goal string) error {
	// Link a follow-up to the actual answer the user saw. A later background
	// completion must not replace a quoted answer with an unrelated task.
	var quote string
	query := goal
	if ref := x.reference(m); ref != nil {
		if ref.Version != "" {
			query = "版本 " + ref.Version
			if verbatimPath(goal) != "" {
				quote = ref.ID
			}
		} else {
			quote = ref.ID
			query = ""
		}
	}
	if _, ok := directTool(goal); ok && len(m.Images) == 0 {
		query = ""
		quote = ""
		m.Local = true
	}
	candidates, err := e.selected(x, m, query)
	if err != nil {
		return err
	}
	d, err := (Manager{}).assign(e.slots(x), candidates, goal)
	if err != nil {
		return err
	}
	a := e.enqueue(x, d, m.ID, goal)
	a.Quote = quote
	a.Local = m.Local
	a.Images = m.Images
	m.Pending = false
	return nil
}

func (e *Engine) enqueue(x *Session, d assignment, request, goal string) *Axon {
	a := x.axon(d.Actor)
	if a == nil {
		a = &Axon{ID: e.state.id("A")}
		x.Axons = append(x.Axons, a)
	}
	*a = Axon{ID: a.ID, Scene: d.Scene, Epoch: a.Epoch + 1, Goal: goal, Request: request, Parents: d.Parents, Tags: d.Tags, Status: "queued"}
	a.LastActive = time.Now().UnixMilli()
	return a
}

func anyText(q string, items ...string) bool {
	for _, s := range items {
		if strings.Contains(q, s) {
			return true
		}
	}
	return false
}
func localQuestion(q string) bool {
	return q == "pwd" || (!strings.ContainsAny(q, "\r\n") && strings.HasSuffix(q, "在哪里") &&
		(strings.HasSuffix(q, "工作目录在哪里") || strings.HasSuffix(q, "当前目录在哪里") || strings.HasSuffix(q, "当前的空间在哪里")))
}
func obviousWork(q string) bool {
	if pool.HasSelector(q) && anyText(q, "继续", "分支", "合并", "基于", "综合", "结合", "接着", "续写") {
		return true
	}
	if _, ok := directTool(q); ok {
		return true
	}
	return anyText(q, "帮我创建", "创建文件", "新建", "写入", "保存到", "存到", "另存为", "生成文件", "列出目录", "检查目录", "运行测试", "执行命令", "运行命令", "后台执行", "后台处理", "后台帮我", "继续上次", "继续刚才", "从版本", "根据版本", "合并版本") ||
		anyText(q, "查", "看", "读", "修改", "搜索", "分析", "整理", "删除", "运行", "列出", "审查", "打开") && anyText(q, "目录", "文件", "代码库", "工作区", "项目", ".go", ".md", ".txt", ".ts", ".json", ".py", ".csv", ".log", "本机", "仓库")
}

func (e *Engine) submit(x *Session, text string, images []string, peer bool, requested *WorkOptions) error {
	q := strings.TrimSpace(text)
	if q == "" && len(images) == 0 {
		return errors.New("请输入内容或添加图片")
	}
	if utf8.RuneCountInString(q) > maxText {
		return errors.New("单条消息过长，可将资料作为附件发送")
	}
	if q == "" {
		q = "请描述这张图片中的关键信息。"
	}
	if len(images) == 0 && !peer && !pool.HasSelector(q) && anyText(q, "刚才的图", "上张图", "上一张图", "刚才那张", "刚发的图", "上面的图", "这张图", "这张截图") {
		for i := len(x.Messages) - 1; i >= 0; i-- {
			prev := x.Messages[i]
			if !prev.Archived && len(prev.Images) > 0 {
				images = prev.Images
				break
			}
		}
	}
	m := e.state.message(x, "user", q)
	m.ranked = e.prepared
	m.Images = images
	if !peer {
		if requested != nil {
			options := workOptions(q, requested)
			m.Work = &options
		}
		m.Candidates = e.targets(x)
		if e.taskDesk != nil && networkReference(q) {
			m.Candidates = nil
		}
	}
	reply := func(result string) { e.state.message(x, "assistant", result).ReplyTo = m.ID }
	hasFiles := len(attachedPaths(q)) > 0
	intentText, _, _ := strings.Cut(q, "\n附件已存入本机工作目录\n")
	if !peer && hasFiles && timerIntent(intentText) {
		e.proposeTimer(q, m.ID, time.Now())
		return nil
	}
	if !peer && workOptions(intentText, m.Work).enabled() {
		e.proposeTimer(q, m.ID, time.Now())
		return nil
	}
	if !peer {
		// Resolve intent in the same foreground as ordinary conversation. Do
		// not steer a worker just because a schedule edit sounds corrective.
		intent := timerIntent(intentText)
		drafts := slices.ContainsFunc(x.Messages, scheduleCard)
		if intent && x == e.owner() && !hasFiles && len(images) == 0 && !wantsRelay(intentText) && !correction(intentText) && standaloneSchedule(intentText, time.Now()) {
			e.proposeTimer(q, m.ID, time.Now())
			return nil
		}
		if model, ok := e.currentModel().(*ChatModel); ok && !model.bundled && x == e.owner() &&
			!wantsRelay(q) && (intent || !hasFiles && (preferenceIntent(q) || drafts && correction(q))) {
			return queueConversation(x, m)
		}
		if !hasFiles && e.scheduleTurn(x, m) {
			return nil
		}
		if len(m.Candidates) > 0 && correction(intentText) && !drafts && !intent {
			return e.forward(x, m, "")
		}
	}
	if !peer && hasFiles {
		return e.dispatch(x, m, q)
	}
	if !peer && len(images) == 0 {
		plain := strings.TrimRight(q, " ?？。！!")
		if d := dateMention.FindString(q); d != "" && anyText(q, "找回", "载入", "恢复", "回忆", "调回", "查看暂存", "读取暂存", "调取") {
			if err := e.restore(d, time.Now()); err != nil {
				return err
			}
			if !anyText(q, "什么", "哪些", "总结", "整理", "回顾", "分析", "写入", "保存", "输出", "？", "?") {
				return nil
			}
		}
		if plain == "清理上下文" || plain == "查看清理建议" {
			_, err := e.settings(Command{Op: "review"})
			return err
		}
		if preferenceIntent(q) && !e.hasCard("preference") {
			m.Reviewed = true
			scope := "front"
			if anyText(q, "执行", "文件", "工作目录", "写代码") {
				scope = "worker"
			}
			if networkReference(q) {
				scope = "coordination"
			}
			e.proposePreference(q, scope)
			if !obviousWork(q) {
				return nil
			}
		}
		if localQuestion(plain) {
			if e.space == nil {
				return errors.New("当前没有绑定工作目录")
			}
			reply("当前工作目录是 `" + e.space.Path() + "`。")
			return nil
		}
		if (e.taskDesk == nil || !networkReference(q)) && (plain == "进度" || anyText(plain, "进度怎么样", "在做什么", "查看进度", "任务进度", "还在做吗", "有哪些任务", "哪些任务在", "目前的任务")) {
			agenda, _ := e.dialogState(x, m.ID)
			reply(e.roster(x, nil) + agenda)
			return nil
		}
		if op := map[string]string{"先停一下": "pause", "暂停": "pause", "暂停任务": "pause", "继续执行": "resume", "恢复任务": "resume", "取消任务": "cancel", "停止任务": "cancel"}[plain]; op != "" {
			var id string
			for _, t := range e.state.Timers {
				if t.Relay == nil {
					continue
				}
				if id != "" {
					reply("有多项工作正在进行，请在任务面板里选择要操作的那一项。")
					return nil
				}
				id = t.ID
			}
			for _, a := range x.Axons {
				if a.active() && a.Relay == "" {
					if id != "" {
						reply("有多项工作正在进行，请在任务面板里选择要操作的那一项。")
						return nil
					}
					id = a.ID
				}
			}
			if id == "" {
				reply(x.roster())
				return nil
			}
			if err := e.controlTask(x, op, id); err != nil {
				return err
			}
			reply(map[string]string{"pause": "已暂停。", "resume": "已恢复。", "cancel": "已取消。"}[op])
			return nil
		}
	}
	if peer || (!(e.taskDesk != nil && networkReference(q)) && (autonomousProject(q) || obviousWork(q) || verbatimPath(q) != "")) {
		return e.dispatch(x, m, q)
	}
	return queueConversation(x, m)
}

func queueConversation(x *Session, m *Message) error {
	count := 0
	for _, v := range x.Messages {
		if v.Pending {
			count++
		}
	}
	if count >= maxPending {
		return errors.New("请稍后再发，消息队列已满")
	}
	m.Pending = true
	return nil
}

func control(x *Session, op, target string) error {
	a := x.axon(target)
	if a == nil || !a.active() {
		return errors.New("任务不存在或已结束")
	}
	switch op {
	case "cancel":
		a.Status = "cancelled"
	case "pause":
		if a.Status == "paused" {
			return errors.New("任务已暂停")
		}
		a.Status = "paused"
	case "resume":
		if a.Status != "paused" {
			return errors.New("该任务没有暂停")
		}
		if a.Revision != "" {
			a.Parents = []string{a.Revision}
		}
		a.Status = "queued"
	default:
		return errors.New("不支持的任务操作")
	}
	a.Approval = nil
	a.LastActive = time.Now().UnixMilli()
	a.Epoch++
	return nil
}
func (e *Engine) command(c Command, images []string) (string, error) {
	x := e.state.session(c.Session)
	if x == nil {
		return "", errors.New("找不到会话")
	}
	switch c.Op {
	case "newSchedule":
		if x != e.owner() {
			return "", errors.New("只允许本机创建草稿")
		}
		e.notice("新建定时任务", &Card{Kind: "when", Draft: &Timer{}})
		return x.ID, nil
	case "editSchedule":
		if x != e.owner() {
			return "", errors.New("只允许本机修改草稿")
		}
		return x.ID, e.reviseSchedule(scheduleChange{Draft: c.Target, When: c.Request, Goal: strings.TrimSpace(c.Text)}, "", []string{c.Target}, time.Now())
	case "inspect":
		(doctorAxon{}).inspect(e, time.Now(), true)
		return x.ID, nil
	case "chat":
		return x.ID, e.submit(x, c.Text, images, false, c.Work)
	case "steer":
		q := strings.TrimSpace(c.Text)
		if utf8.RuneCountInString(q) > maxText || q == "" && len(images) == 0 {
			return "", errors.New("请检查补充内容的长度，或将资料作为附件添加")
		}
		if q == "" {
			q = "请结合这次补充的图片继续。"
		}
		m := e.state.message(x, "user", q)
		m.Images = images
		if c.Request == "" {
			return "", errTaskGone
		}
		return x.ID, e.deliver(x, c.Request, m)
	case "route":
		return x.ID, e.resolve(x, c)
	case "cancel", "pause", "resume", "advance":
		if e.project(c.Target) != nil {
			return x.ID, e.controlTask(x, c.Op, c.Target)
		}
		if a := x.axon(c.Target); a == nil || c.Request != "" && a.Request != c.Request {
			return "", errTaskGone
		}
		return x.ID, e.controlTask(x, c.Op, c.Target)
	default:
		return e.settings(c)
	}
}

// SubmitPeer is an internal boundary for a future authenticated peer transport.
// It is intentionally not exposed as a public HTTP endpoint. The caller must
// have authenticated and authorized this peer to use this workspace.
func (e *Engine) SubmitPeer(peer, task string) (string, error) {
	if strings.TrimSpace(peer) == "" {
		return "", errors.New("缺少已授权来源")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopped {
		return "", errors.New("服务已停止")
	}
	var x *Session
	for _, candidate := range e.state.Sessions {
		if candidate.Peer == peer {
			x = candidate
			break
		}
	}
	if x == nil {
		x = e.state.newSession()
		x.Peer = peer
	}
	if err := e.submit(x, task, nil, true, nil); err != nil {
		e.rollback()
		return "", err
	}
	return x.ID, e.schedule()
}
