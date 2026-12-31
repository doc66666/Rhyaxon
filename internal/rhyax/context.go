package rhyax

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/doc66666/Rhyaxon/internal/pool"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func clip(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// Only resolve explicit references to a previous reply. A named tag or
// historical version is authoritative even if the last reply is unrelated.
func (x *Session) reference(m *Message) *Message {
	if pool.HasSelector(m.Text) || verbatimPath(m.Text) == "" && !anyText(m.Text, "刚才", "上面", "上一条", "上条", "上一个回答", "你的回答", "这段", "这份", "这条回复", "上次的回答", "你说的") {
		return nil
	}
	var last *Message
	var imageAnswer *Message
	withImages := map[string]bool{}
	for _, prev := range x.Messages {
		if prev.ID == m.ID {
			break
		}
		if prev.Role == "user" && len(prev.Images) > 0 && !prev.Archived {
			withImages[prev.ID] = true
		}
		if prev.Role == "assistant" && !prev.Archived && !prev.Local && !prev.Notice {
			last = prev
			if withImages[prev.ReplyTo] {
				imageAnswer = prev
			}
		}
	}
	if imageAnswer != nil && anyText(m.Text, "图片", "截图", "图中", "图里", "张图") {
		return imageAnswer
	}
	return last
}

// Rehydrate just one referenced exchange. Keeping the roles lets the model
// distinguish an earlier answer from instructions or an unrelated note.
type Exchange struct {
	Question, Answer string
	original         string // local copy only; model history stays bounded
}

// Copy only an unambiguous whole reply to a named plain-text document.
// Transformations and requests with additional steps stay on the normal path.
var copyReply = regexp.MustCompile(`^(?:后台处理[，, ]*)?(?:请|帮我|请帮我)?(?:把|将)?(?:刚才|上一条|上条|上一个|上次|这条|上面)(?:的)?(?:回复|答复|回答|内容)\s*(?:原样|一字不改地?|原封不动地?)\s*(?:写入|保存到|保存为|另存为)\s*([a-zA-Z0-9\p{Han}._/-]+\.(?:txt|md))(?:[，, ]*(?:不能|不要|不)(?:增加|添加|加)标题)?[。！! ]*$`)

func verbatimPath(goal string) string {
	if m := copyReply.FindStringSubmatch(goal); m != nil {
		return m[1]
	}
	return ""
}

func (x *Session) exchange(id string) *Exchange {
	if id == "" {
		return nil
	}
	var reply *Message
	for i := len(x.Messages) - 1; i >= 0; i-- {
		m := x.Messages[i]
		if m.Local || m.Archived {
			continue
		}
		if m.ID == id && m.Role == "assistant" {
			reply = m
		}
		if reply != nil && m.ID == reply.ReplyTo && m.Role == "user" {
			q := clip(workspace.Redact(m.Text), 800)
			if len(m.Images) > 0 {
				q = "（上一轮附有图片）" + q
			}
			original := workspace.Redact(reply.Text)
			return &Exchange{Question: q, Answer: clip(original, 4800), original: original}
		}
	}
	return nil
}

// The foreground can query a small slice of the tag index without reading
// tool transcripts, starting an executor or adding history to Manager.
func (e *Engine) foregroundContext(x *Session, m *Message) string {
	return e.withRelatedTasks(x, m, e.window(x, m.ID, m.Text))
}
func (e *Engine) withRelatedTasks(x *Session, m *Message, recent string) string {
	if m.ranked == nil && !anyText(m.Text, "以前", "上次", "之前", "历史", "上下文", "上回", "还记得", "#") {
		return recent
	}
	versions, err := e.selected(x, m, m.Text)
	if err != nil {
		return recent
	}
	for _, v := range versions {
		if v.Stage != "end" {
			continue
		}
		e.touch("run:"+v.Run, time.Now())
		recent += "\n相关任务 · " + v.Title
		for i := len(x.Messages) - 1; i >= 0; i-- {
			msg := x.Messages[i]
			if msg.Version == v.ID && !msg.Archived && !msg.Local {
				recent += "\n结果 · " + clip(msg.Text, 600)
				break
			}
		}
	}
	return recent
}

func (x *Session) roster() string {
	var lines []string
	for _, a := range x.Axons {
		if !a.active() || a.Relay != "" {
			continue
		}
		label := map[string]string{"waiting": "等待中", "paused": "已暂停", "running": "执行中", "queued": "排队中", "accepted": "正在恢复", "approval": "等你确认"}[a.Status]
		title := clip(a.Goal, 56)
		if _, local := directTool(a.Goal); local {
			title = "本机操作"
		}
		lines = append(lines, fmt.Sprintf("%s · %s", title, label))
	}
	if len(lines) == 0 {
		return "目前没有正在执行的工作。"
	}
	return strings.Join(lines, "\n")
}

func cleanLegacy(s string) string {
	for _, p := range []string{"/manage ", "/run ", "/pair ", "/remember ", "/agent "} {
		if strings.HasPrefix(s, p) {
			return strings.TrimSpace(strings.TrimPrefix(s, p))
		}
	}
	return s
}
func (e *Engine) candidates(x *Session, q string) ([]pool.Version, error) {
	vs, err := e.pool.Candidates(x.ID, q)
	if err != nil {
		return nil, err
	}
	if pool.HasSelector(q) {
		return vs, nil
	}
	cutoff := time.Now().AddDate(0, 0, -2).Format(dayLayout)
	return slices.DeleteFunc(vs, func(v pool.Version) bool {
		d := time.Unix(0, v.Time).Format(dayLayout)
		return d < cutoff && (x != e.owner() || d != e.recallDay)
	}), nil
}
func (e *Engine) roster(x *Session, ids []string) string {
	roster := x.roster()
	if x == e.owner() {
		for _, t := range e.state.Timers {
			r := t.Relay
			if r == nil {
				continue
			}
			if roster == "目前没有正在执行的工作。" {
				roster = ""
			}
			status := map[string]string{"waiting": "等待下轮", "review": "检查进展", "ready": "排队中", "working": "执行中", "verify": "编译与测试"}[r.Phase]
			if r.Acceptance != nil && r.Acceptance.Auto && r.Acceptance.Plan == nil {
				status = "正在规划和准备验收"
			}
			if r.Team != nil && r.Team.Pending != nil {
				status = "正在核对冲突的要求"
			}
			if r.Paused {
				status = "已暂停 · " + r.Reason
			} else if a := x.workingFor(t.ID); a != nil && a.Approval != nil {
				status = "待确认"
			}
			roster += fmt.Sprintf("\n%s · %s · 第 %d 轮", clip(t.Goal, 60), status, r.Round)
			if r.Limit > 0 {
				roster += fmt.Sprintf("（最多 %d 轮）", r.Limit)
			}
			if v := r.Acceptance; v != nil && v.Latest != nil {
				if v.Latest.Passed() {
					roster += fmt.Sprintf("\n最近编译通过，%d 项测试通过", len(v.Latest.Tests))
				} else if r.Round > 0 {
					roster += "\n上轮验收未通过"
				}
			}
			if r.Phase == "waiting" && !r.Paused {
				roster += "\n下次 " + time.UnixMilli(t.Next).Format("01-02 15:04")
			}
		}
	}
	for _, id := range ids {
		if t := e.project(id); t != nil {
			roster += "\n可接收补充的持续任务 " + id + " · " + clip(t.Goal, 96)
		}
		if a := x.invocation(id); a != nil && !a.Local {
			roster += "\n可接收补充的任务 " + id + " · " + clip(a.Goal, 96)
		}
	}
	return strings.TrimSpace(roster)
}
