package rhyax

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/doc66666/Rhyaxon/internal/pool"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type Command struct {
	Request string   `json:"request"`
	MiB     int64    `json:"mib"`
	Scope   string   `json:"scope"`
	Session string   `json:"session"`
	Op      string   `json:"op"`
	Text    string   `json:"text"`
	Target  string   `json:"target"`
	Confirm string   `json:"confirm"`
	Images  []string `json:"images"`
}

// Manager is a pure assignment policy. No transcript or state survives a call.
type Manager struct{}
type slot struct {
	ID   string
	Idle bool
}
type assignment struct {
	Actor         string
	Parents, Tags []string
}

func (Manager) assign(slots []slot, choices []pool.Version, goal string) (assignment, error) {
	d := assignment{Tags: pool.Tags(workspace.Redact(goal))}
	for _, v := range choices {
		d.Parents = append(d.Parents, v.ID)
	}
	// Prefer the executor familiar with the best match. Reusing an executor
	// never implies inheriting its previous working set.
	for _, v := range choices {
		for _, s := range slots {
			if s.Idle && s.ID == v.Actor {
				d.Actor = s.ID
				return d, nil
			}
		}
	}
	for _, s := range slots {
		if s.Idle {
			d.Actor = s.ID
			return d, nil
		}
	}
	if len(slots) >= maxLive {
		return d, errors.New("当前任务已满，请稍后再试")
	}
	return d, nil
}

func (e *Engine) dispatch(x *Session, m *Message, goal string) error {
	var slots []slot
	for _, a := range x.Axons {
		if a.Timer != "" {
			continue
		}
		slots = append(slots, slot{a.ID, !a.active() && e.running[a.ID] == nil})
	}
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
	candidates, err := e.candidates(x, query)
	if err != nil {
		return err
	}
	d, err := (Manager{}).assign(slots, candidates, goal)
	if err != nil {
		return err
	}
	a := x.axon(d.Actor)
	if a == nil {
		a = &Axon{ID: e.state.id("A")}
		x.Axons = append(x.Axons, a)
	}
	*a = Axon{ID: a.ID, Epoch: a.Epoch + 1, Goal: goal, Request: m.ID, Parents: d.Parents, Tags: d.Tags, Images: m.Images, Status: "queued"}
	a.Quote = quote
	a.Local = m.Local
	a.LastActive = time.Now().UnixMilli()
	m.Pending = false
	return nil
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
	return utf8.RuneCountInString(q) < 75 && !anyText(q, "并", "然后", "写入", "创建", "修改", "删除", "整理", "下的", "里面", "包含", "总结", "生成", "分析", "读取", "所有") &&
		(q == "pwd" || anyText(q, "工作目录", "工作区", "当前路径", "当前目录", "工作空间", "当前的空间", "当前空间", "当前在哪", "项目位置", "项目路径", "项目在哪", "本机路径") && anyText(q, "哪", "位置", "路径", "查看", "看看", "看一下", "是什么", "多少", "显示", "告诉我"))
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

func (e *Engine) submit(x *Session, text string, images []string, peer bool) error {
	q := strings.TrimSpace(text)
	if q == "" && len(images) == 0 {
		return errors.New("请输入内容或添加图片")
	}
	if utf8.RuneCountInString(q) > maxText {
		return errors.New("消息超过 6000 字")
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
	m.Images = images
	if !peer {
		m.Candidates = x.targets()
		if len(m.Candidates) > 0 && correction(q) {
			return e.forward(x, m, "")
		}
	}
	reply := func(result string) { e.state.message(x, "assistant", result).ReplyTo = m.ID }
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
		if timerIntent(q) {
			e.proposeTimer(q, time.Now())
			return nil
		}
		if preferenceIntent(q) && !e.hasCard("preference") {
			m.Reviewed = true
			scope := "front"
			if anyText(q, "执行", "文件", "工作目录", "写代码") {
				scope = "worker"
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
		if plain == "进度" || anyText(plain, "进度怎么样", "在做什么", "查看进度", "任务进度", "还在做吗", "有哪些任务", "哪些任务在", "目前的任务") {
			reply(x.roster())
			return nil
		}
		if op := map[string]string{"先停一下": "pause", "暂停": "pause", "暂停任务": "pause", "继续执行": "resume", "恢复任务": "resume", "取消任务": "cancel", "停止任务": "cancel"}[plain]; op != "" {
			var id string
			for _, a := range x.Axons {
				if a.active() {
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
			if err := control(x, op, id); err != nil {
				return err
			}
			reply(map[string]string{"pause": "已暂停。", "resume": "已恢复。", "cancel": "已取消。"}[op])
			return nil
		}
	}
	if peer || obviousWork(q) || verbatimPath(q) != "" {
		return e.dispatch(x, m, q)
	}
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
	case "chat":
		return x.ID, e.submit(x, c.Text, images, false)
	case "steer":
		q := strings.TrimSpace(c.Text)
		if utf8.RuneCountInString(q) > maxText || q == "" && len(images) == 0 {
			return "", errors.New("请填写不超过 6000 字的补充要求，或添加图片")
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
	case "cancel", "pause", "resume":
		if a := x.axon(c.Target); a == nil || c.Request != "" && a.Request != c.Request {
			return "", errTaskGone
		}
		return x.ID, control(x, c.Op, c.Target)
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
	if err := e.submit(x, task, nil, true); err != nil {
		e.rollback()
		return "", err
	}
	return x.ID, e.schedule()
}
