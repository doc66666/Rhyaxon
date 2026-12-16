package rhyax

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The fixed timer Axon owns plans. Planning is deterministic and never
// inherits a model transcript. Each firing starts a fresh execution.
type timerAxon struct{}
type Timer struct {
	ID    string `json:"id"`
	When  string `json:"when"`
	Goal  string `json:"goal"`
	Next  int64  `json:"next"`
	Every int64  `json:"every,omitempty"`
	Days  int    `json:"days,omitempty"`
	Last  int64  `json:"last,omitempty"`
}

var intervalPattern = regexp.MustCompile(`(每隔|每|倒计时)?\s*([0-9]{1,6})\s*(秒钟?|分钟|小时|天)(之?后)?`)
var calendarPattern = regexp.MustCompile(`(每天|每日|每晚|每早|今天|明天|后天|每周[一二三四五六日天]|[0-9]{4}-[0-9]{2}-[0-9]{2})?\s*(凌晨|早上|上午|中午|下午|晚上)?\s*([0-9]{1,2})(?:[:：]([0-9]{1,2})|[点时]([0-9]{1,2}|半)?分?)`)
var timerWords = regexp.MustCompile(`^(?:请|帮我|请帮我|麻烦|设置一个|设置|建一个|安排|创建|添加|定时任务|定时|一个|给我|在|于|到|的|任务|让你|提醒我在|[\s，,：:])+`)

func timerIntent(q string) bool {
	if anyText(q, "取消定时", "不要定时", "不要提醒", "不用提醒", "停止定时", "不需要提醒") {
		return false
	}
	return anyText(q, "定时", "提醒我", "闹钟", "每天", "每日", "每晚", "每早", "每周", "每隔", "倒计时", "到时候", "稍后提醒", "每小时", "每分钟") || intervalPattern.MatchString(q) && anyText(q, "后", "每") || calendarPattern.MatchString(q) && anyText(q, "明天", "后天", "今天", "执行", "提醒")
}

var chineseTime = regexp.MustCompile(`([零一二三四五六七八九十两]{1,3})(小时|分钟|秒|点)`)

func normalizeTime(q string) string {
	q = strings.NewReplacer("一刻钟", "15分钟", "半小时", "30分钟", "每小时", "每1小时", "每分钟", "每1分钟").Replace(q)
	return chineseTime.ReplaceAllStringFunc(q, func(s string) string {
		m := chineseTime.FindStringSubmatch(s)
		n := 0
		for _, r := range m[1] {
			if r == '十' {
				n = max(1, n) * 10
				continue
			}
			if r == '两' {
				r = '二'
			}
			n += strings.IndexRune("零一二三四五六七八九", r) / 3
		}
		return strconv.Itoa(n) + m[2]
	})
}
func (timerAxon) plan(raw string, now time.Time) (*Timer, error) {
	q := normalizeTime(strings.TrimSpace(raw))
	var t Timer
	var span string
	if m := intervalPattern.FindStringSubmatch(q); m != nil && (m[1] != "" || m[4] != "") {
		n, _ := strconv.Atoi(m[2])
		if n < 1 || n > 10000 {
			return nil, errors.New("请填写有效时间")
		}
		unit := map[string]time.Duration{"秒": time.Second, "秒钟": time.Second, "分钟": time.Minute, "小时": time.Hour, "天": 24 * time.Hour}[m[3]]
		if n > 365 && m[3] == "天" {
			return nil, errors.New("日期超出支持范围")
		}
		period := time.Duration(n) * unit
		span = m[0]
		t.When = strings.TrimSpace(span)
		t.Next = now.Add(period).UnixMilli()
		if strings.HasPrefix(m[1], "每") {
			if period < time.Minute {
				return nil, errors.New("循环任务的最短间隔为一分钟")
			}
			t.Every = period.Milliseconds()
		}
	} else if m := calendarPattern.FindStringSubmatch(q); m != nil {
		hour, _ := strconv.Atoi(m[3])
		minute, _ := strconv.Atoi(m[4] + m[5])
		if m[5] == "半" {
			minute = 30
		}
		if hour > 23 || minute > 59 {
			return nil, errors.New("请检查小时和分钟")
		}
		if (m[1] == "每晚" || m[2] == "下午" || m[2] == "晚上" || m[2] == "中午") && hour < 12 {
			hour += 12
		}
		if hour == 12 && m[2] == "凌晨" {
			hour = 0
		}
		at := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
		switch m[1] {
		case "每天", "每日", "每晚", "每早":
			t.Days = 1
		case "明天":
			at = at.AddDate(0, 0, 1)
		case "后天":
			at = at.AddDate(0, 0, 2)
		case "":
			if !at.After(now) {
				at = at.AddDate(0, 0, 1)
			}
		case "今天":
		default:
			if strings.HasPrefix(m[1], "每周") {
				d := strings.IndexRune("日一二三四五六", []rune(m[1])[2]) / 3
				if strings.HasSuffix(m[1], "天") {
					d = 0
				}
				at = at.AddDate(0, 0, (d-int(now.Weekday())+7)%7)
				t.Days = 7
			} else {
				d, err := time.ParseInLocation(dayLayout, m[1], now.Location())
				if err != nil {
					return nil, err
				}
				at = time.Date(d.Year(), d.Month(), d.Day(), hour, minute, 0, 0, now.Location())
			}
		}
		if t.Days > 0 && !at.After(now) {
			at = at.AddDate(0, 0, t.Days)
		}
		if !at.After(now) {
			return nil, errors.New("指定的时间已经过去")
		}
		span = m[0]
		t.When = strings.TrimSpace(span)
		t.Next = at.UnixMilli()
	} else {
		return nil, errors.New("请写明时间，例如「每天 09:00」或「10 分钟后」")
	}
	t.Goal = strings.TrimSpace(timerWords.ReplaceAllString(strings.Replace(q, span, "", 1), ""))
	if (strings.Contains(raw, "提醒我") || strings.Contains(raw, "闹钟")) && !strings.Contains(t.Goal, "提醒") {
		t.Goal = "提醒我" + t.Goal
	}
	if t.Goal == "" || t.Goal == "提醒我" || len([]rune(t.Goal)) > maxText {
		return nil, errors.New("请补充想要执行的任务")
	}
	return &t, nil
}
func (e *Engine) proposeTimer(q string, now time.Time) {
	t, err := (timerAxon{}).plan(q, now)
	if err != nil {
		e.notice("可以为这件事设置定时任务。"+err.Error()+"。请在下方填入时间和任务内容。", &Card{Kind: "when", Suggestion: clip(q, 500)})
		return
	}
	e.notice(fmt.Sprintf("要创建定时任务吗？\n\n**%s** · %s\n\n首次执行 %s（本机时间）", t.When, t.Goal, time.UnixMilli(t.Next).Format("2006-01-02 15:04:05")), &Card{Kind: "timer", Draft: t})
}
func (timerAxon) register(e *Engine, t *Timer, now time.Time) error {
	if t == nil || t.Goal == "" {
		return errors.New("定时提议无效")
	}
	if t.Next <= now.UnixMilli() {
		return errors.New("确认时已超过首次执行时间，请重新设置")
	}
	for _, old := range e.state.Timers {
		if old.Goal == t.Goal && old.When == t.When {
			return errors.New("相同任务已经存在")
		}
	}
	t.ID = e.state.id("T")
	e.state.Timers = append(e.state.Timers, t)
	e.notice("已设置。首次执行时间为 "+time.UnixMilli(t.Next).Format("01-02 15:04:05")+"。", nil)
	return nil
}

func (timerAxon) trigger(e *Engine, now time.Time) bool {
	x := e.owner()
	a := x.axon("timer")
	busy := a != nil && (a.active() || e.running[a.ID] != nil)
	for i, t := range e.state.Timers {
		if t.Next > now.UnixMilli() || busy && !strings.HasPrefix(t.Goal, "提醒") {
			continue
		}
		// Missed periods coalesce into one execution. The cursor and the queued
		// invocation are written in the same state transaction before any I/O.
		t.Last = now.UnixMilli()
		switch {
		case t.Every > 0:
			t.Next += ((t.Last-t.Next)/t.Every + 1) * t.Every
		case t.Days > 0:
			at := time.UnixMilli(t.Next).In(now.Location())
			for !at.After(now) {
				at = at.AddDate(0, 0, t.Days)
			}
			t.Next = at.UnixMilli()
		default:
			e.state.Timers = append(e.state.Timers[:i], e.state.Timers[i+1:]...)
		}
		if strings.HasPrefix(t.Goal, "提醒") {
			msg := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(t.Goal, "提醒"), "我"))
			e.notice("⏰ "+strings.TrimLeft(msg, "，,：: "), nil)
		} else {
			if a == nil {
				a = &Axon{ID: "timer"}
				x.Axons = append(x.Axons, a)
			}
			*a = Axon{ID: "timer", Timer: t.ID, Epoch: a.Epoch + 1, Goal: t.Goal, Request: e.state.id("F"), Status: "queued", LastActive: t.Last}
			_, a.Local = directTool(t.Goal)
		}
		return true
	}
	return false
}
