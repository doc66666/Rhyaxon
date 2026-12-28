package rhyax

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Model tools may propose values, never register a timer or opt into relay work.
// A card ID is a revision. Editing retires it, so a delayed reply or a second
// device cannot confirm a different draft than the one it actually saw.
var errScheduleTime = errors.New("没能确定执行时间，请在日程中选择时间")

type scheduleChange struct{ Action, Target, Draft, When, Goal string }

func (c *scheduleChange) Error() string { return "suggest_schedule" }

func parseChange(args string) error {
	var c scheduleChange
	if args != "" && json.Unmarshal([]byte(args), &c) != nil {
		return errors.New("没有读清这次修改，原有日程未变")
	}
	if c.Action != "" && c.Action != "upsert" && c.Action != "remove" {
		return errors.New("未识别日程操作，原有日程未变")
	}
	if c.Action == "remove" && (c.When != "" || c.Goal != "" || c.Draft != "") || c.Action != "remove" && c.Target != "" {
		return errors.New("日程操作有冲突，原有日程未变")
	}
	c.Goal = strings.TrimSpace(c.Goal)
	c.When = strings.TrimSpace(c.When)
	return &c
}

// A connective, date modifier or acknowledgement on its own has no action.
// This invariant applies to local parsing, tool suggestions and legacy saves.
var emptyAction = regexp.MustCompile(`^(?:[\s，。！？、,!.?：:]+|那就|就是|就|那么|那|吧|好|的|对|行|可以|确定|确认|改为|改成|设为|设置|请|帮我|提醒我?|每天|每日|每周|还是|只要|定时任务|是|否|取消)*$`)

func validGoal(s string) bool {
	return !emptyAction.MatchString(strings.TrimSpace(s)) && len([]rune(s)) <= maxText
}
func scheduleCard(m *Message) bool {
	return m != nil && !m.Archived && m.Card != nil && (m.Card.Kind == "timer" || m.Card.Kind == "when") && (m.Card.Draft == nil || m.Card.Draft.Relay == nil)
}
func (e *Engine) previewSchedule(t *Timer, source string) {
	first := "首次执行 " + time.UnixMilli(t.Next).Format("2006-01-02 15:04:05") + "（本机时间）"
	if t.Delay > 0 {
		first = "从确认时开始计时"
	}
	e.notice(fmt.Sprintf("**%s** · %s\n\n%s", t.When, t.Goal, first), &Card{Kind: "timer", Draft: t, Source: source})
}
func (e *Engine) incompleteSchedule(q, source string, now time.Time, why error) {
	t, err := parseSchedule(q, now)
	if err != nil {
		t = &Timer{}
		if !calendarPattern.MatchString(normalizeTime(q)) && scheduledInterval(normalizeTime(q)) == nil {
			t.Goal = strings.TrimSpace(timerWords.ReplaceAllString(explicitTimer.ReplaceAllString(q, ""), ""))
			if strings.HasPrefix(q, "提醒我") {
				t.Goal = q
			}
			if strings.HasPrefix(q, "每天") || strings.HasPrefix(q, "每日") {
				t.When = "每天"
			}
		}
	}
	if !validGoal(t.Goal) {
		t.Goal = ""
	}
	e.notice(why.Error(), &Card{Kind: "when", Source: source, Draft: t})
}
func (e *Engine) reviseSchedule(c scheduleChange, source string, visible []string, now time.Time) error {
	var old *Message
	var t Timer
	if c.Draft != "" {
		old = e.owner().messageByID(c.Draft)
		if !slices.Contains(visible, c.Draft) || !scheduleCard(old) {
			return errors.New("这份日程草稿已变化，请查看最新内容")
		}
		if old.Card.Draft != nil {
			t = *old.Card.Draft
		}
	}
	if c.Goal != "" {
		if !validGoal(c.Goal) || workspace.Redact(c.Goal) != c.Goal {
			return errors.New("请描述要做的事，不要包含密钥")
		}
		if len(attachedPaths(c.Goal)) == 0 && len(attachedPaths(t.Goal)) > 0 {
			c.Goal += "\n附件已存入本机工作目录\n" + strings.Join(attachedPaths(t.Goal), "\n")
		}
		t.Goal = c.Goal
	}
	if c.When == "每天" || c.When == "每日" {
		if t.Clock != "" {
			c.When = "每天 " + t.Clock
		} else if t.Next == 0 {
			t.When, c.When = "每天", ""
		} else if t.Every == 0 {
			c.When = "每天 " + time.UnixMilli(t.Next).Format("15:04")
		}
	}
	if c.When != "" && (c.When != t.When || t.Next == 0 || t.Next <= now.UnixMilli()) {
		next, err := parseSchedule(c.When, now)
		if err != nil || next.Goal != "" {
			return errScheduleTime
		}
		next.Goal = t.Goal
		t = *next
	}
	if old != nil {
		old.Card = nil
		old.Archived = true
	}
	if t.Next == 0 || !validGoal(t.Goal) {
		question := "想在什么时候执行？"
		if !validGoal(t.Goal) {
			question = "到时需要做什么？"
			t.Goal = ""
		}
		e.notice(question, &Card{Kind: "when", Draft: &t, Source: source})
	} else {
		e.previewSchedule(&t, source)
	}
	return nil
}

// Only explicit, standalone time changes can use the offline shortcut. A
// semantic follow-up belongs to the foreground, even with an active worker.
func (e *Engine) scheduleTurn(x *Session, m *Message) bool {
	if x != e.owner() || len(m.Images) > 0 {
		return false
	}
	q := m.Text
	var active *Message
	for i := len(x.Messages) - 2; i >= 0; i-- {
		prev := x.Messages[i]
		if prev.Archived {
			continue
		}
		if scheduleCard(prev) {
			active = prev
		}
		if prev.Role == "user" || prev.Card != nil || !prev.Notice {
			break
		}
	}
	now := time.Now()
	intent := timerIntent(q)
	if active != nil {
		t, err := parseSchedule(q, now)
		if err == nil && !validGoal(t.Goal) {
			when := t.When
			if p := active.Card.Draft; p != nil && (p.Days == 1 || p.When == "每天") && calendarPattern.FindStringSubmatch(when) != nil && calendarPattern.FindStringSubmatch(when)[1] == "" {
				when = "每天" + when
			}
			if e.reviseSchedule(scheduleChange{Draft: active.ID, When: when}, m.ID, []string{active.ID}, now) == nil {
				return true
			}
		}
		if !intent || err != nil {
			return false
		}
	}
	if !intent {
		return false
	}
	e.proposeTimer(q, m.ID, now)
	return true
}

// Expose an owner-only snapshot, bounded independently of transcript budgets.
// Never put a checkpoint, a credential, or peer work into model history.
func (e *Engine) dialogState(x *Session, before string) (string, []string) {
	_, drafts, choices := e.scheduleSnapshot(x, before)
	if len(choices) == 0 {
		return "", drafts
	}
	lines := []string{"\n定时任务（近期状态）"}
	for _, item := range choices {
		lines = append(lines, item.Label)
	}
	return strings.Join(lines, "\n"), drafts
}
func (e *Engine) scheduleSnapshot(x *Session, before string) (string, []string, []Choice) {
	if x != e.owner() {
		return "", nil, nil
	}
	var choices []Choice
	var rows []string
	var ids []string
	// A second message may have been queued while the first was streaming.
	// Include the first reply even though it was appended after this request.
	seen := make(map[string]bool)
	past := false
	for _, m := range x.Messages {
		if m.ID == before {
			past = true
		}
		if !past {
			seen[m.ID] = true
		}
		if !scheduleCard(m) || past && !seen[m.Card.Source] {
			continue
		}
		d := m.Card.Draft
		if d == nil {
			d = &Timer{}
		}
		ids = append(ids, m.ID)
		choices = append(choices, removalChoice(m.ID, "待确认", d))
		rows = append(rows, fmt.Sprintf("待确认草稿 %s · %s · %s", m.ID, clip(d.When, 48), clip(workspace.Redact(d.Goal), 220)))
	}
	if len(rows) > 6 {
		rows = rows[len(rows)-6:]
		ids = ids[len(ids)-6:]
		choices = choices[len(choices)-6:]
	}
	for i := len(e.state.Timers) - 1; i >= 0 && len(rows) < 18; i-- {
		t := e.state.Timers[i]
		if t.Relay == nil {
			choices = append(choices, removalChoice(t.ID, "已登记", t))
			rows = append(rows, fmt.Sprintf("已登记 %s · %s · %s", t.ID, clip(t.When, 48), clip(workspace.Redact(t.Goal), 120)))
		}
	}
	if len(rows) == 0 {
		return "", nil, nil
	}
	return "\n定时任务（近期状态）\n" + strings.Join(rows, "\n"), ids, choices
}

// Restore unusable pre-upgrade registrations as drafts before the first tick.
// Keep the original time, never guess the owner's intended task.
func (e *Engine) reviewLegacySchedules() {
	e.state.Timers = slices.DeleteFunc(e.state.Timers, func(t *Timer) bool {
		if t.Relay != nil || validGoal(t.Goal) {
			return false
		}
		// A previous version could save a connective as a job while leaving
		// its intended draft and an empty frequency prompt on screen.
		var matching []*Message
		if t.Clock != "" && t.Days == 1 {
			for _, m := range e.owner().Messages {
				if !scheduleCard(m) {
					continue
				}
				d := m.Card.Draft
				if d != nil && validGoal(d.Goal) && d.Clock == t.Clock && d.Days == t.Days {
					matching = append(matching, m)
				}
			}
		}
		if len(matching) == 1 {
			for _, m := range e.owner().Messages {
				if !scheduleCard(m) || m.Card.Draft != nil || m.Card.Kind != "when" {
					continue
				}
				text := m.Card.Suggestion
				if source := e.owner().messageByID(m.Card.Source); source != nil {
					text = source.Text
				}
				if text == "每天" || text == "每日" {
					m.Card, m.Archived = nil, true
				}
			}
			e.notice(fmt.Sprintf("旧版的 %s 日程缺少任务内容，已停止执行。同一时刻有一份待确认草稿，请核对后再确认。", t.Clock), nil)
			return true
		}
		copy := *t
		copy.ID = ""
		copy.Goal = ""
		e.notice(fmt.Sprintf("原日程「%s」缺少任务内容，已暂停执行。请补充后再确认。", clip(t.When, 50)), &Card{Kind: "when", Draft: &copy})
		return true
	})
}

func removalChoice(id, status string, t *Timer) Choice {
	var detail string
	if t != nil {
		detail = strings.Trim(strings.TrimSpace(t.When)+" · "+clip(workspace.Redact(t.Goal), 220), " ·")
	}
	if detail == "" {
		detail = "未填写内容的日程"
	}
	return Choice{Key: id, Label: status + " · " + detail}
}

// Only offer entries from the owner's model-turn snapshot. An ID names
// one immutable draft revision or one registration, never a list index.
func (e *Engine) proposeRemoval(target, source string, snapshot []Choice) {
	var choices []Choice
	for _, item := range snapshot {
		if target == "" || item.Key == target {
			choices = append(choices, item)
		}
	}
	if len(choices) == 0 {
		e.notice("没有找到对应的定时任务或草稿，未做更改。", nil).ReplyTo = source
		return
	}
	for _, m := range e.owner().Messages {
		if m.Card != nil && m.Card.Kind == "removeSchedule" {
			m.Card = nil
			m.Archived = true
		}
	}
	text := "要移除哪一项？确认前不会更改日程。"
	if len(choices) == 1 {
		text = "确认移除这项日程吗？"
	}
	e.notice(text, &Card{Kind: "removeSchedule", Source: source, Choices: choices}).ReplyTo = source
}

func (e *Engine) confirmRemoval(card *Card, id string) error {
	if id == "" || !slices.ContainsFunc(card.Choices, func(c Choice) bool { return c.Key == id }) {
		return errors.New("请选择要移除的一项日程")
	}
	for _, t := range e.state.Timers {
		if t.ID == id && t.Relay == nil {
			if _, err := e.settings(Command{Op: "unschedule", Target: id}); err != nil {
				return err
			}
			e.notice("已停止后续执行并移除日程。", nil)
			return nil
		}
	}
	if d := e.owner().messageByID(id); scheduleCard(d) {
		d.Card = nil
		d.Archived = true
		e.notice("已移除待确认草稿。", nil)
		return nil
	}
	return errors.New("这项日程已变化或已移除，其他日程未受影响")
}
