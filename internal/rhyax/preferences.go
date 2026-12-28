package rhyax

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type preferenceAxon struct{}

// Only the local preference picker can nominate a rule for explicit sharing.
func (e *Engine) ConfirmedPreferences() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []string{}
	for _, rules := range e.state.Preferences {
		for _, text := range rules {
			if text != "" && workspace.Redact(text) == text {
				out = append(out, text)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (e *Engine) SetWorkMethods(lookup func(context.Context, string) string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.workMethods = lookup
}

func preferenceIntent(q string) bool {
	return anyText(q, "请记住", "记住我的", "以后都", "以后请", "下次请", "我的偏好", "之后都", "以后不要", "我习惯", "我更喜欢", "我偏好", "以后用", "请始终")
}
func (e *Engine) proposePreference(q, scope string) {
	if e.hasCard("preference") {
		return
	}
	if scope == "" {
		scope = "front"
	}
	e.notice("想把这条习惯记下来吗？可以修改适用对象和内容，保存后才会生效。", &Card{Kind: "preference", Scope: scope, Suggestion: clip(workspace.Redact(q), 360)})
}

// Scan only messages from the owner. No peer request, scheduled job, model
// reply or tool output may create a preference. Failed replies are signals,
// never a source of preference text.
func (preferenceAxon) review(e *Engine, now time.Time) {
	s := &e.state
	yesterday := now.AddDate(0, 0, -1).Format(dayLayout)
	if s.Reviewed == yesterday {
		return
	}
	last := s.Reviewed
	s.Reviewed = yesterday
	if e.hasCard("preference") {
		return
	}
	failures := map[string]bool{}
	var example string
	counts := map[string]int{}
	for _, m := range e.owner().Messages {
		d := dayOf(m)
		if d > yesterday || d <= last || m.Archived || m.Notice || m.Local || m.Reviewed {
			continue
		}
		if m.Failed {
			failures[m.ReplyTo] = true
			continue
		}
		if m.Role != "user" {
			continue
		}
		if instruction(m.Text) && anyText(m.Text, "简短", "简洁", "分点", "表格", "中文", "英文", "格式", "别再", "太长", "不要再", "不对", "每次") {
			example = m.Text
		}
		for _, token := range []string{"简短", "简洁", "表格", "分点", "中文", "英文", "先给结论"} {
			if strings.Contains(m.Text, token) {
				counts[token]++
			}
		}
	}
	for k, n := range counts {
		if n >= 2 {
			example = "回答时优先使用" + k + "的表达方式"
			break
		}
	}
	if example != "" {
		e.proposePreference(example, "front")
		return
	}
	for _, m := range e.owner().Messages {
		if m.Role == "user" && failures[m.ID] && !m.Local && !m.Notice {
			e.notice("昨天的本机任务有未完成的情况。下次执行需要注意什么？", &Card{Kind: "preference", Scope: "worker"})
			return
		}
	}
}
func (preferenceAxon) store(e *Engine, scope, value string) error {
	if scope != "worker" && scope != "timer" && scope != "front" && scope != "coordination" && e.owner().axon(scope) == nil {
		return errors.New("请选择有效的偏好对象")
	}
	if value == "" || len([]rune(value)) > 500 || workspace.Redact(value) != value {
		return errors.New("请填写不含敏感信息的偏好，最多 500 字")
	}
	rules := e.state.Preferences[scope]
	if !slices.Contains(rules, value) {
		rules = append(rules, value)
	}
	e.state.Preferences[scope] = rules[max(0, len(rules)-12):]
	e.notice("已保存偏好，下次处理时生效。", nil)
	return nil
}
func (e *Engine) preference(scope string) string {
	var rules []string
	if strings.HasPrefix(scope, "A") {
		rules = append(rules, e.state.Preferences["worker"]...)
	}
	rules = append(rules, e.state.Preferences[scope]...)
	return clip(strings.Join(rules, "\n"), 1800)
}
func (e *Engine) answer(c Command, now time.Time) error {
	var m *Message
	for _, msg := range e.owner().Messages {
		if msg.ID == c.Target && msg.Card != nil {
			m = msg
			break
		}
	}
	if m == nil {
		return errors.New("这条请求已处理")
	}
	card := m.Card
	value := strings.TrimSpace(c.Text)
	yes := slices.Contains([]string{"是", "可以", "好", "好的", "同意", "确定", "确认", "创建", "行", "没问题", "yes"}, strings.ToLower(strings.TrimRight(value, "。！!")))
	declined := c.Confirm == "decline" || slices.Contains([]string{"否", "不用", "不", "取消", "不需要", "no"}, strings.ToLower(value))
	if !declined {
		switch card.Kind {
		case "removeSchedule":
			if err := e.confirmRemoval(card, value); err != nil {
				return err
			}
		case "cleanup":
			if !yes {
				return errors.New("请先选择是或否")
			}
			e.notice("请选择要清理的内容。只会删除选中的历史上下文，无法撤销。", &Card{Kind: "choose", Choices: card.Choices})
		case "choose":
			picked, err := selection(card.Choices, value)
			if err != nil {
				return err
			}
			n, err := e.purge(picked, now)
			if err != nil {
				return err
			}
			e.notice(fmt.Sprintf("已清理 %d 份上下文，工作文件不受影响。", n), nil)
		case "when":
			if !timerIntent(value) && !calendarPattern.MatchString(value) {
				return errors.New("请输入时间和任务内容")
			}
			if _, err := (timerAxon{}).plan(value, now); err != nil {
				return err
			}
			source := e.state.message(e.owner(), "user", value)
			e.proposeTimer(value, source.ID, now)
		case "timer":
			if !yes {
				return errors.New("请确认或取消这份草稿")
			}
			if err := (timerAxon{}).register(e, card.Draft, now); err != nil {
				return err
			}
		case "preference":
			scope := c.Scope
			if scope == "" {
				scope = card.Scope
			}
			if yes {
				return errors.New("请直接填写希望记住的习惯")
			}
			if err := (preferenceAxon{}).store(e, scope, value); err != nil {
				return err
			}
		default:
			return errors.New("未知请求")
		}
	}
	m.Card = nil
	m.Archived = true
	return nil
}
