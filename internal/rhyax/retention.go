package rhyax

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Choice struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Bytes int64  `json:"bytes"`
	score float64
	cold  bool
}

func (e *Engine) used() int64 {
	n := e.pool.Bytes()
	for _, t := range e.state.Timers {
		if t.Relay != nil {
			n += receiptBytes(t.Relay.History) + t.Relay.Team.size()
			n += int64(len(t.Relay.Fallback))
			for _, c := range t.Relay.Handoff {
				n += int64(len(c.Step) + len(c.Result) + len(c.Revision) + len(strings.Join(c.Files, "")))
			}
			if a := t.Relay.Acceptance; a != nil {
				n += int64(len(a.Draft)) + a.Plan.size()
			}
		}
	}
	for _, a := range e.state.Archives {
		n += a.Bytes
	}
	for _, m := range e.owner().Messages {
		if m.Notice || m.Archived {
			continue
		}
		n += int64(len(m.Text)) + receiptBytes(m.Rounds)
	}
	return n
}

func receiptBytes(receipts []RoundReceipt) int64 {
	var n int64
	for _, h := range receipts {
		n += h.Team.size() + int64(len(h.Fallback))
		n += int64(len(h.Step) + len(h.Result) + len(h.Request) + len(h.Worker) + len(h.Revision))
		for _, path := range h.Files {
			n += int64(len(path))
		}
		for _, c := range h.Criteria {
			n += int64(len(c.Text) + len(c.Evidence) + len(strings.Join(c.VerifiedBy, "")))
		}
		for _, c := range h.Commands {
			n += int64(len(c.Command) + len(c.Log))
		}
		for _, m := range h.Debug {
			n += int64(len(m.Owner) + len(m.Module) + len(m.Digest) + len(m.Status) + len(m.Detail) + len(strings.Join(m.Tests, "")) + len(strings.Join(m.Failed, "")))
		}
		for _, f := range h.Findings {
			n += int64(len(f.Key) + len(f.Kind) + len(f.Owner) + len(f.Detail) + len(f.State))
		}
		for _, risks := range h.RiskPasses {
			n += int64(len(strings.Join(risks, "")))
		}
		if h.Check != nil {
			n += int64(len(h.Check.Output))
		}
		if h.Baseline != nil {
			n += int64(len(h.Baseline.Output))
		}
		if h.Legacy != nil {
			n += int64(len(h.Legacy.Result))
		}
		for _, c := range h.Members {
			n += int64(len(c.Step) + len(c.Result) + len(c.Revision) + len(strings.Join(c.Files, "")))
		}
		n += h.Plan.size()
	}
	return n
}

// Only the scoped control signal is routed to the subnet. Titles, source
// messages and approval actions never leave the owner's console.
type SubnetNotice struct {
	Tool    string `json:"tool"`
	Percent int64  `json:"percent"`
	Text    string `json:"text"`
}

// A transport may subscribe after authenticating peers. The local GUI always
// receives the durable card via the existing event stream.
func (e *Engine) SubnetNotices() <-chan SubnetNotice { return e.subnet }
func (e *Engine) ReceiveMilestone(peer string, percent int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopped {
		return
	}
	e.notice(fmt.Sprintf("子网节点 %s 的上下文用量达到预算的 %d%%。请在对应节点查看清理建议。", peer, percent), nil)
	if err := e.commit(); err != nil {
		e.rollback()
	}
}
func (e *Engine) notifySubnet(percent int64, text string) {
	select {
	case e.subnet <- SubnetNotice{"notify_subnet", percent, text}:
	default:
	}
}
func (e *Engine) choices(now time.Time) []Choice {
	var choices []Choice
	add := func(key, label string, n, created int64) {
		a := e.state.Access[key]
		age := max(float64(now.UnixMilli()-max(created, a.Last))/float64(dayMS), 0)
		// Lower scores are evicted first, with logarithmic frequency weight.
		score := (1 + math.Log2(1+float64(a.Hits))) / (1 + age)
		choices = append(choices, Choice{key, label, n, score, age >= 7 && score < 0.20})
	}
	for day, a := range e.state.Archives {
		if e.recallDay == day || e.state.ArchiveRetry[day] != 0 {
			continue
		}
		add("day:"+day, fmt.Sprintf("%s 对话 · %d 条", day, a.Count), a.Bytes, a.At)
	}
	protected := map[string]bool{}
	for _, t := range e.state.Timers {
		if t.Relay != nil {
			for _, id := range t.Relay.Parents {
				protected[e.pool.Invocation(id)] = true
			}
		}
	}
	for _, a := range e.owner().Axons {
		if a.active() {
			for _, id := range a.Parents {
				protected[e.pool.Invocation(id)] = true
			}
			protected[e.pool.Invocation(a.Revision)] = true
		}
	}
	for _, r := range e.pool.Runs(e.owner().ID) {
		if r.Linked || protected[r.ID] || r.At > now.AddDate(0, 0, -3).UnixMilli() {
			continue
		}
		add("run:"+r.ID, time.UnixMilli(r.At).Format(dayLayout)+" 任务 · "+clip(r.Title, 40)+" · "+r.Head[:10], r.Bytes, r.At)
	}
	slices.SortFunc(choices, func(a, b Choice) int {
		if a.score != b.score {
			return cmp.Compare(a.score, b.score)
		}
		return cmp.Compare(a.Key, b.Key)
	})
	return choices
}
func (e *Engine) askCleanup(now time.Time, pct int64) {
	options := e.choices(now)
	text := "要清理哪些历史上下文？"
	if pct > 0 {
		text = fmt.Sprintf("上下文用量已达到预算的 %d%%。是否清理低频历史？", pct)
		e.notifySubnet(pct, "上下文容量提醒，请在本机查看清理建议。")
	}
	if len(options) == 0 {
		e.notice(fmt.Sprintf("上下文用量 %.2f MiB。当前没有可清理的历史，近期工作和有依赖的版本已保留。", float64(e.used())/(1<<20)), nil)
		return
	}
	e.notice(text, &Card{Kind: "cleanup", Choices: options[:min(8, len(options))]})
}

func (contextAxon) check(e *Engine, now time.Time) bool {
	s := &e.state
	used := e.used()
	level := used * 4 / s.Limit
	changed := false
	if level < s.Milestone {
		s.Milestone = level
		changed = true
	}
	if level > s.Milestone {
		s.Milestone = level
		changed = true
		// Coalesce simultaneous crossings into one actionable notification.
		if !e.hasCard("choose") && !e.hasCard("cleanup") {
			e.askCleanup(now, level*25)
		} else {
			e.notifySubnet(level*25, "上下文用量已上升，请查看待处理的清理建议。")
		}
	}
	if level < 5 {
		e.retryAt = 0
		return changed
	}
	if !e.idle() || s.PendingCleanup != nil {
		e.retryAt = now.Add(time.Minute).UnixMilli()
		return changed
	}
	if e.retryAt > now.UnixMilli() && !changed {
		return changed
	}
	e.retryAt = now.Add(time.Hour).UnixMilli()
	var cold []Choice
	for _, c := range e.choices(now) {
		if used <= s.Limit {
			break
		}
		if c.cold {
			cold = append(cold, c)
			used -= c.Bytes
		}
	}
	if len(cold) == 0 {
		return changed
	}
	count, err := e.purge(cold, now)
	if err != nil {
		e.notice("自动清理中止。"+err.Error(), nil)
		return true
	}
	e.notice(fmt.Sprintf("用量超过预算的 125%%，已按最近访问时间和频率回收 %d 份冷历史。", count), nil)
	return true
}
func (e *Engine) purge(selected []Choice, now time.Time) (int, error) {
	if !e.idle() {
		return 0, errors.New("请在当前任务结束后再清理")
	}
	valid := map[string]bool{}
	for _, c := range e.choices(now) {
		valid[c.Key] = true
	}
	var runs, days []string
	for _, c := range selected {
		if !valid[c.Key] {
			return 0, errors.New("有记录已被载入或不再适合清理，请重新选择")
		}
		if day, ok := strings.CutPrefix(c.Key, "day:"); ok {
			if _, err := time.Parse(dayLayout, day); err != nil {
				return 0, err
			}
			days = append(days, day)
		} else {
			runs = append(runs, strings.TrimPrefix(c.Key, "run:"))
		}
	}
	if e.state.PendingCleanup != nil {
		return 0, errors.New("上一批物理回收仍在重试，请稍后再清理")
	}
	p, err := e.prepareCleanup(runs, days)
	if err != nil {
		return 0, err
	}
	e.state.PendingCleanup = p
	for _, day := range days {
		delete(e.state.Archives, day)
	}
	e.state.Runs = slices.DeleteFunc(e.state.Runs, func(r TimerRun) bool {
		return slices.Contains(days, r.Day) && e.owner().messageByID(r.Message) == nil
	})
	for _, c := range selected {
		delete(e.state.Access, c.Key)
	}
	// End the cleaning turn here. No transcript of the controller is retained.
	for _, m := range e.owner().Messages {
		if m.Card != nil && (m.Card.Kind == "cleanup" || m.Card.Kind == "choose") {
			m.Card = nil
			m.Archived = true
		}
	}
	return len(selected), nil
}
func selection(options []Choice, text string) ([]Choice, error) {
	if text == "全部推荐" || text == "全部" {
		return options, nil
	}
	parts := strings.FieldsFunc(strings.TrimPrefix(text, "清理"), func(r rune) bool { return strings.ContainsRune(" ，,、;；和\n\t", r) })
	var out []Choice
	for _, part := range parts {
		i, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(part, "第"), "项"))
		if i == 0 && len(part) == 10 {
			i = 1 + slices.IndexFunc(options, func(c Choice) bool { return c.Key == "day:"+part })
		}
		if i < 1 || i > len(options) {
			return nil, errors.New("请填写提示中的序号，例如 1、3")
		}
		if !slices.Contains(out, options[i-1]) {
			out = append(out, options[i-1])
		}
	}
	if len(out) == 0 {
		return nil, errors.New("请选择需要清理的编号")
	}
	return out, nil
}
