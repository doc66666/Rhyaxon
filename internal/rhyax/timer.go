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
	ID       string `json:"id"`
	When     string `json:"when"`
	Goal     string `json:"goal"`
	Next     int64  `json:"next"`
	Every    int64  `json:"every,omitempty"`
	Delay    int64  `json:"delay,omitempty"` // A draft duration. Anchored when the user confirms.
	Days     int    `json:"days,omitempty"`
	LocalDay string `json:"localDay,omitempty"`
	Clock    string `json:"clock,omitempty"`
	Last     int64  `json:"last,omitempty"`
	Relay    *Relay `json:"relay,omitempty"`
}

var intervalPattern = regexp.MustCompile(`(每隔|每|倒计时)?\s*([0-9]{1,6})\s*(秒钟?|分钟|小时|天)(?:\s*((?:之|以)?后))?`)
var calendarPattern = regexp.MustCompile(`(每天|每日|每晚|每早|今天|明天|后天|每周[一二三四五六日天]|[0-9]{4}-[0-9]{2}-[0-9]{2})?\s*(凌晨|早上|上午|中午|下午|晚上)?\s*([0-9]{1,2})(?:[:：]([0-9]{1,2})|[点时]([0-9]{1,2}|半)?分?)`)
var timerWords = regexp.MustCompile(`^(?:请|帮我|请帮我|麻烦|设定|设置一个|设置|建一个|安排|创建|添加|定时任务|定时|一个|给我|在|于|到|的|任务|让你|提醒我在|[\s，,：:])+`)

var quotedTimerText = regexp.MustCompile(`“[^”]*”|「[^」]*」|‘[^’]*’|"[^"]*"|'[^']*'`)
var explicitTimer = regexp.MustCompile(`^(?:请|帮我|麻烦|给我|设置|设定|创建|安排|添加|一个|下|在|[，, ]+)*(?:定时(?:任务)?|提醒我|闹钟|倒计时|到时候|稍后提醒|每(?:天|日|早|晚|周[一二三四五六日天]?)(?:$|[^的]))`)

// "统计每隔十分钟产生的日志" describes the input, not a schedule.
var intervalModifier = regexp.MustCompile(`^\s*(?:产生|采集|生成|记录|收集|采样|更新|保存|上传|发送|出现|上报|抓取|执行|触发|刷新|统计|输出|导出|发生|写入)?(?:一次)?的`)

// A cadence attached to a measured quantity in a report describes observations.
// Skip only that span so a separate reminder later in the same request still works.
var measuredSubject = regexp.MustCompile(`(?:电压|温度|电流|湿度|读数|测量值|传感器|采样点|数据)\s*$`)
var measuredCadence = regexp.MustCompile(`^\s*(?:测|测量|采|采样|记录|采集|读取)\s*一次(?:[，。；、,;：:]|$)`)
var observationBoundary = regexp.MustCompile(`[。！？!?，,；;：:\n]\s*$`)

func describesMeasurement(q, before, after string) bool {
	if !measuredCadence.MatchString(after) {
		return false
	}
	if measuredSubject.MatchString(before) && anyText(q, "报告", "复核", "分析", "对吗", "记录表", "核对") {
		return true
	}
	// A separate sentence can state the sampling rate of an existing series.
	// Keep directives such as "请每隔…" and later reminders actionable.
	return observationBoundary.MatchString(before) &&
		anyText(before, "测量数据", "实验", "采样", "读数", "记录表") &&
		anyText(q, "核对", "复核", "判断", "分析", "对吗", "是否正确") &&
		anyText(after, "依次", "分别", "如下", "实测", "记录为", "读数为", "测得")
}

func scheduledInterval(q string) []string { m, _ := intervalAt(q); return m }
func intervalAt(q string) ([]string, int) {
	for _, pos := range intervalPattern.FindAllStringIndex(q, -1) {
		m := intervalPattern.FindStringSubmatch(q[pos[0]:pos[1]])
		if strings.HasPrefix(m[1], "每") && describesMeasurement(q, q[:pos[0]], q[pos[1]:]) {
			continue
		}
		if (m[1] != "" || m[4] != "") && !intervalModifier.MatchString(q[pos[1]:]) {
			return m, pos[0]
		}
	}
	return nil, -1
}

func timerIntent(q string) bool {
	if anyText(q, "取消定时", "不要定时", "不要提醒", "不用提醒", "停止定时", "不需要提醒") {
		return false
	}
	q = normalizeTime(strings.TrimSpace(quotedTimerText.ReplaceAllString(q, "")))
	if explicitTimer.MatchString(q) {
		return true
	}
	if m := scheduledInterval(q); m != nil {
		return true
	}
	if m := calendarPattern.FindStringSubmatch(q); m != nil {
		return m[1] != "" || m[2] != "" || anyText(q, "执行", "提醒", "闹钟", "定时")
	}
	return false
}

// Normalize time expressions only for matching. Keep an offset map back to
// the user's original text, including quoted content, paths and numbers.
var timeToken = regexp.MustCompile(`每周[一二三四五六日天]|一刻钟|一个半小时|半个?小时|每小时|每分钟|([0-9]+|[零〇一二三四五六七八九十两]{1,3})(?:个)?(小时|分钟|秒|点|分|天)`)

func chineseNumber(s string) string {
	if s == "" || s[0] < '\x80' {
		return s
	}
	s = strings.NewReplacer("〇", "零", "两", "二").Replace(s)
	n := 0
	for _, r := range s {
		switch r {
		case '十':
			n = max(n, 1) * 10
		default:
			if !strings.Contains(s, "十") {
				n *= 10
			}
			n += strings.IndexRune("零一二三四五六七八九", r) / 3
		}
	}
	return strconv.Itoa(n)
}
func clockText(raw string) (string, []int) {
	var b strings.Builder
	positions := []int{0}
	from := 0
	copyTo := func(end int) {
		b.WriteString(raw[from:end])
		for from < end {
			from++
			positions = append(positions, from)
		}
	}
	for _, m := range timeToken.FindAllStringSubmatchIndex(raw, -1) {
		copyTo(m[0])
		replace := raw[m[0]:m[1]]
		switch replace {
		case "一个半小时":
			replace = "90分钟"
		case "一刻钟":
			replace = "15分钟"
		case "半个小时", "半小时":
			replace = "30分钟"
		case "每小时":
			replace = "每1小时"
		case "每分钟":
			replace = "每1分钟"
		default:
			// Consume weekday names atomically so "每周一九点" keeps its weekday.
			if m[2] >= 0 {
				replace = chineseNumber(raw[m[2]:m[3]]) + raw[m[4]:m[5]]
			}
		}
		b.WriteString(replace)
		for range len(replace) {
			positions = append(positions, m[1])
		}
		from = m[1]
	}
	copyTo(len(raw))
	return b.String(), positions
}
func normalizeTime(raw string) string { q, _ := clockText(raw); return q }

// Use the local path only for an unambiguous command with a leading time.
// Requests referring to other turns, quoted examples and edits stay in chat.
func standaloneSchedule(raw string, now time.Time) bool {
	q := normalizeTime(strings.TrimSpace(raw))
	if strings.ContainsAny(quotedTimerText.ReplaceAllString(q, ""), "？?") {
		return false
	}
	_, start := intervalAt(q)
	if start < 0 {
		at := calendarPattern.FindStringIndex(q)
		if at == nil || !(explicitTimer.MatchString(q) || anyText(q, "执行", "提醒", "闹钟", "定时")) {
			return false
		}
		start = at[0]
	}
	if strings.TrimSpace(timerWords.ReplaceAllString(q[:start], "")) != "" {
		return false
	}
	t, err := parseSchedule(raw, now)
	if err != nil || !validGoal(t.Goal) {
		return false
	}
	// Multiple times or quoted examples should go through the normal conversation.
	rest := normalizeTime(quotedTimerText.ReplaceAllString(t.Goal, ""))
	return scheduledInterval(rest) == nil && !calendarPattern.MatchString(rest)
}

var executionSeparator = regexp.MustCompile(`^(?:执行|开始执行|执行任务)(?:[，,。:：\s]+|$)`)

func scheduleBody(prefix, suffix string) string {
	prefix = strings.Trim(timerWords.ReplaceAllString(strings.TrimSpace(prefix), ""), " ，,：:。")
	suffix = strings.TrimLeft(suffix, " ，,：:")
	if prefix == "" {
		return strings.TrimSpace(executionSeparator.ReplaceAllString(suffix, ""))
	}
	if suffix == "" {
		return prefix
	}
	return prefix + " " + suffix
}

func parseSchedule(raw string, now time.Time) (*Timer, error) {
	raw = strings.TrimSpace(raw)
	q, pos := clockText(raw)
	q = quotedTimerText.ReplaceAllStringFunc(q, func(v string) string { return strings.Repeat("_", len(v)) })
	offset := 0
	var t Timer
	var span string
	if m, idx := intervalAt(q); m != nil {
		offset = idx
		n, parseErr := strconv.Atoi(m[2])
		if parseErr != nil || n < 1 {
			return nil, errors.New("请填写有效时间")
		}
		unit := map[string]time.Duration{"秒": time.Second, "秒钟": time.Second, "分钟": time.Minute, "小时": time.Hour, "天": 24 * time.Hour}[m[3]]
		if unit <= 0 || int64(n) > int64((1<<63-1)/unit) {
			return nil, errors.New("日期超出支持范围")
		}
		period := time.Duration(n) * unit
		span = m[0]
		t.When = strings.TrimSpace(span)
		t.Delay = period.Milliseconds()
		t.Next = now.Add(period).UnixMilli()
		if strings.HasPrefix(m[1], "每") {
			t.Every = period.Milliseconds()
		}
	} else if m := calendarPattern.FindStringSubmatch(q); m != nil {
		offset = calendarPattern.FindStringIndex(q)[0]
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
		midnight := hour == 12 && (m[2] == "晚上" || m[1] == "每晚")
		if hour == 12 && (m[2] == "凌晨" || midnight) {
			hour = 0
		}
		at := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
		switch m[1] {
		case "每天", "每日", "每晚", "每早":
			t.Days = 1
		case "明天":
			at = at.AddDate(0, 0, 1)
		case "后天":
			at = at.AddDate(0, 0, 2)
		case "":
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
				at = d
			}
		}
		if midnight {
			at = at.AddDate(0, 0, 1)
		}
		day := at
		at = wallTime(day, hour, minute)
		if !at.After(now) && (m[1] == "" || t.Days > 0) {
			day = day.AddDate(0, 0, max(1, t.Days))
			at = wallTime(day, hour, minute)
		}
		if t.Days > 0 {
			t.Clock = fmt.Sprintf("%02d:%02d", hour, minute)
			t.LocalDay = day.Format(dayLayout)
		}
		if !at.After(now) {
			return nil, errors.New("指定的时间已经过去")
		}
		span = m[0]
		t.When = strings.TrimSpace(span)
		t.Next = at.UnixMilli()
	} else {
		return nil, errors.New("想在什么时候执行？")
	}
	t.Goal = scheduleBody(raw[:pos[offset]], raw[pos[offset+len(span)]:])
	return &t, nil
}
func (timerAxon) plan(raw string, now time.Time) (*Timer, error) {
	parsed, err := parseSchedule(raw, now)
	if err != nil {
		return nil, err
	}
	t := *parsed
	q := normalizeTime(strings.TrimSpace(raw))
	if wantsRelay(q) || allowSplit(q) && t.Every > 0 {
		if err := planRelay(&t); err != nil {
			return nil, err
		}
	}
	if (strings.Contains(raw, "提醒我") || strings.Contains(raw, "闹钟")) && !strings.Contains(t.Goal, "提醒") {
		t.Goal = "提醒我" + t.Goal
	}
	if !validGoal(t.Goal) {
		return nil, errors.New("请补充想要执行的任务")
	}
	return &t, nil
}
func autonomousProject(q string) bool {
	return strings.Contains(strings.ToLower(q), "go") && anyText(q, "多模块", "多个模块") && anyText(q, "自主开发", "从零开发", "从零实现", "从头开发", "自主实现") && !anyText(q, "不要开发", "无需开发", "不要自动", "只讨论", "先别", "先不", "只设计", "不用开发")
}
func (e *Engine) proposeTimer(q, source string, now time.Time) {
	var t *Timer
	var err error
	var requested *WorkOptions
	if msg := e.owner().messageByID(source); msg != nil {
		requested = msg.Work
	}
	text, _, _ := strings.Cut(q, "\n附件已存入本机工作目录\n")
	work := workOptions(text, requested)
	scheduled := timerIntent(text)
	if work.enabled() && !scheduled {
		t = &Timer{Goal: q, When: "每隔 1 分钟", Every: 60000}
		err = planRelay(t)
	} else {
		t, err = (timerAxon{}).plan(text, now)
		if err == nil && len(attachedPaths(q)) != 0 {
			t.Goal += "\n附件已存入本机工作目录\n" + strings.Join(attachedPaths(q), "\n")
		}
	}
	if err != nil {
		if work.enabled() || wantsRelay(q) {
			e.notice(err.Error(), nil)
			return
		}
		e.incompleteSchedule(q, source, now, err)
		return
	}
	if r := t.Relay; r != nil {
		// The timer parser removes the cadence and relay prefix before
		// legacy commands can be recognized at the start of the goal.
		if requested == nil {
			work = workOptions(t.Goal, nil)
		}
		r.Urgent = work.Parallel
		if !work.Strict {
			r.Acceptance = nil
		} else if r.Acceptance == nil && autonomousProject(q) {
			r.Acceptance = &Acceptance{Dir: "project-" + source, Auto: true, ByClause: true}
		}
		// Keep saved tasks and explicit legacy split commands compatible.
		r.Simple = !work.Strict && requested != nil
		r.Source = source
		r.Root = e.state.Workspace
		if e.localFiles && requested != nil && requested.enabled() && !scheduled {
			if r.Urgent {
				t.When = "每轮完成后检查"
			}
			if !roundLimit.MatchString(text) {
				r.Limit = 0
			}
			if err := (timerAxon{}).register(e, t, now); err != nil {
				e.notice(err.Error(), nil)
			}
			return
		}
		start := "确认后立即开始"
		if t.Days > 0 {
			start = "首次执行 " + time.UnixMilli(t.Next).Format("01-02 15:04")
		}
		verification := ""
		if work.Strict {
			verification = "\n\n强约束已开启。先规划，交付前再复核。"
		}
		if a := r.Acceptance; a != nil {
			verification += fmt.Sprintf("\n\n允许在「%s」中自动编译和测试 Go 项目，并向模型提供测试名和日志摘要。", a.Dir)
			if a.Auto {
				verification += "\n\n会新建项目，先确定接口和测试用例，再编写代码。"
			}
		}
		if work.enabled() {
			verification += "\n\n开启强约束或并行可能显著增加 Token 消耗并降低缓存命中率。"
		}
		budget := ""
		if r.Limit > 0 {
			budget = fmt.Sprintf("，最多 %d 轮", r.Limit)
		}
		if r.Urgent {
			if r.Simple {
				verification = "\n\n尽量减少并行处理，只有互不依赖的耗时工作才会同时进行。" + verification
			}
			if !timerIntent(q) {
				t.When = "每轮完成后检查"
			}
			e.notice(fmt.Sprintf("**允许并行处理这项工作？**\n\n%s\n\n%s%s，完成后自动停止。%s", t.Goal, start, budget, verification), &Card{Kind: "timer", Draft: t, Source: source})
			return
		}
		e.notice(fmt.Sprintf("**持续推进这项工作？**\n\n%s\n\n%s，%s检查一次%s。每轮结束后检查进度，完成即停止。%s", t.Goal, start, t.When, budget, verification), &Card{Kind: "timer", Draft: t, Source: source})
		return
	}
	e.previewSchedule(t, source)
}
func (timerAxon) register(e *Engine, t *Timer, now time.Time) error {
	if t == nil || !validGoal(t.Goal) {
		return errors.New("定时提议无效")
	}
	if t.Relay != nil && t.Every > 0 {
		t.Next = now.UnixMilli()
	} else if t.Relay == nil && t.Delay > 0 {
		t.Next = now.UnixMilli() + t.Delay
	} else if t.Relay == nil && t.Days > 0 && t.Next <= now.UnixMilli() {
		// A daily or weekly draft can cross its first slot during confirmation.
		t.advance(now)
		t.Last = 0
	} else if t.Next <= now.UnixMilli() {
		return errors.New("确认时已超过首次执行时间，请重新设置")
	}
	for _, old := range e.state.Timers {
		if old.Goal == t.Goal && (old.When == t.When || (t.Relay == nil && old.Relay == nil && t.Every == old.Every && t.Days == old.Days && (t.Next == old.Next || t.Every > 0))) {
			return errors.New("相同任务已经存在")
		}
	}
	t.ID = e.state.id("T")
	if t.Relay != nil {
		if err := e.startRelay(t, now); err != nil {
			return err
		}
		e.state.Timers = append(e.state.Timers, t)
		e.notice("已开启持续推进。可随时补充要求、暂停或停止。", nil)
		return nil
	}
	e.state.Timers = append(e.state.Timers, t)
	e.notice("已设置。首次执行时间为 "+time.UnixMilli(t.Next).Format("01-02 15:04:05")+"。", nil)
	return nil
}

// First occurrence on a fold. During a gap use the first valid local
// minute after the requested one, without changing the next day's clock.
func wallTime(day time.Time, h, m int) time.Time {
	y, month, d := day.Date()
	loc := day.Location()
	at := time.Date(y, month, d, h, m, 0, 0, loc)
	_, before := at.Add(-24 * time.Hour).Zone()
	_, after := at.Add(24 * time.Hour).Zone()
	if before == after {
		return at
	}
	want := time.Date(y, month, d, h, m, 0, 0, time.UTC)
	for i := 0; i <= 1440; i++ {
		for _, offset := range []int{max(before, after), min(before, after)} {
			candidate := want.Add(-time.Duration(offset) * time.Second).In(loc)
			_, actual := candidate.Zone()
			if actual == offset {
				return candidate
			}
		}
		want = want.Add(time.Minute)
	}
	return at
}
func (t *Timer) calendar(loc *time.Location) (time.Time, int, int) {
	day, err := time.ParseInLocation(dayLayout, t.LocalDay, loc)
	if err != nil {
		day = time.UnixMilli(t.Next).In(loc)
	}
	clock, err := time.Parse("15:04", t.Clock)
	if err != nil {
		clock = time.UnixMilli(t.Next).In(loc)
		if t.When != "" {
			if original, err := (timerAxon{}).plan(t.When+" 执行", day.AddDate(0, 0, -8)); err == nil && original.Clock != "" {
				clock, _ = time.Parse("15:04", original.Clock)
			}
		}
		t.Clock = clock.Format("15:04")
		t.LocalDay = day.Format(dayLayout)
	}
	return day, clock.Hour(), clock.Minute()
}
func (t *Timer) advance(now time.Time) {
	t.Last = now.UnixMilli()
	if t.Every > 0 {
		t.Next += (max(0, t.Last-t.Next)/t.Every + 1) * t.Every
	} else if t.Days > 0 {
		day, h, m := t.calendar(now.Location())
		day = day.AddDate(0, 0, t.Days)
		at := wallTime(day, h, m)
		for !at.After(now) {
			day = day.AddDate(0, 0, t.Days)
			at = wallTime(day, h, m)
		}
		t.LocalDay = day.Format(dayLayout)
		t.Next = at.UnixMilli()
	}
}

func (timerAxon) trigger(e *Engine, now time.Time) bool {
	x := e.owner()
	var slot *Axon
	busy := map[string]bool{}
	for _, a := range x.Axons {
		if a.Timer == "" && a.ID != "timer" {
			continue
		}
		if a.active() || e.running[a.ID] != nil {
			busy[a.Timer] = true
		} else if slot == nil {
			slot = a
		}
	}
	updated := false
	for i, t := range e.state.Timers {
		if t.Days > 0 && t.Every == 0 {
			day, h, m := t.calendar(now.Location())
			if next := wallTime(day, h, m).UnixMilli(); next != t.Next {
				t.Next = next
				updated = true
			}
		}
		if t.Relay != nil {
			if !t.Relay.Paused && t.Relay.Phase == "waiting" && t.Next <= now.UnixMilli() {
				t.wake(now)
				return true
			}
			continue
		}
		if t.Next > now.UnixMilli() || busy[t.ID] && !strings.HasPrefix(t.Goal, "提醒") {
			continue
		}
		// Missed periods coalesce into one execution. The cursor and the queued
		// invocation are written in the same state transaction before any I/O.
		t.advance(now)
		if t.Every == 0 && t.Days == 0 {
			e.state.Timers = append(e.state.Timers[:i], e.state.Timers[i+1:]...)
		}
		if strings.HasPrefix(t.Goal, "提醒") {
			msg := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(t.Goal, "提醒"), "我"))
			m := e.notice("⏰ "+strings.TrimLeft(msg, "，,：: "), nil)
			e.recordRun(m, t.ID, t.Goal, e.state.id("F"))
		} else {
			a := slot
			if a == nil {
				a = &Axon{ID: "timer"}
				if x.axon("timer") != nil {
					a.ID = e.state.id("A")
				}
				x.Axons = append(x.Axons, a)
			}
			*a = Axon{ID: a.ID, Timer: t.ID, Epoch: a.Epoch + 1, Goal: t.Goal, Request: e.state.id("F"), Status: "queued", LastActive: t.Last}
			_, a.Local = directTool(t.Goal)
		}
		return true
	}
	return updated
}
