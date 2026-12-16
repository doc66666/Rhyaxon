package rhyax

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/pool"
)

type contextAxon struct{}
type Archive struct {
	Bytes int64
	Count int
	At    int64
}
type Access struct {
	Last int64
	Hits int
}

func (e *Engine) touch(id string, now time.Time) {
	v := e.state.Access[id]
	v.Hits++
	v.Last = now.UnixMilli()
	e.state.Access[id] = v
}
func (e *Engine) archivePath(day string) string { return filepath.Join(e.days, day+".json.gz") }
func (e *Engine) readDay(day string) ([]*Message, error) {
	if _, err := time.Parse(dayLayout, day); err != nil {
		return nil, err
	}
	f, err := os.Open(e.archivePath(day))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	reader, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	b, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	var ms []*Message
	err = json.Unmarshal(b, &ms)
	return ms, err
}
func dayOf(m *Message) string { return time.UnixMilli(m.At).Format(dayLayout) }
func (contextAxon) rotate(e *Engine, now time.Time) error {
	x := e.owner()
	cutoff := now.AddDate(0, 0, -2).Format(dayLayout)
	keep := map[string]bool{}
	for _, a := range x.Axons {
		if a.active() {
			keep[a.Request] = true
			keep[a.Quote] = true
			for _, id := range a.Inbox {
				keep[id] = true
			}
		}
	}
	for _, m := range x.Messages {
		if m.Card != nil && m.Card.Source != "" {
			keep[m.Card.Source] = true
		}
	}
	groups := map[string][]*Message{}
	var live []*Message
	for _, m := range x.Messages {
		d := dayOf(m)
		if d >= cutoff || m.Pending || m.Card != nil || keep[m.ID] || m.At == 0 {
			live = append(live, m)
		} else {
			groups[d] = append(groups[d], m)
		}
	}
	for day, ms := range groups {
		if _, ok := e.state.Archives[day]; ok {
			old, err := e.readDay(day)
			if err != nil {
				return err
			}
			seen := map[string]bool{}
			for _, m := range old {
				seen[m.ID] = true
			}
			for _, m := range ms {
				if !seen[m.ID] {
					old = append(old, m)
				}
			}
			ms = old
		}
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		if err := json.NewEncoder(zw).Encode(ms); err != nil {
			return err
		}
		if err := zw.Close(); err != nil {
			return err
		}
		if err := save(e.archivePath(day), buf.Bytes()); err != nil {
			return err
		}
		e.state.Archives[day] = Archive{int64(buf.Len()), len(ms), ms[len(ms)-1].At}
	}
	x.Messages = live
	e.recalled = nil
	e.recallDay = ""
	return nil
}

var dateMention = regexp.MustCompile(`\b[0-9]{4}-[0-9]{2}-[0-9]{2}\b`)

func (e *Engine) restore(day string, now time.Time) error {
	if _, ok := e.state.Archives[day]; !ok {
		return errors.New("未找到这一天的暂存对话")
	}
	ms, err := e.readDay(day)
	if err != nil {
		return errors.New("暂存记录不可读，原件已保留")
	}
	e.recalled = ms
	e.recallDay = day
	e.touch("day:"+day, now)
	e.notice(fmt.Sprintf("已临时载入 %s 的对话。下次零点或重启时退出当前上下文。", day), nil)
	return nil
}

func instruction(q string) bool {
	return anyText(q, "要求", "一定", "必须", "不要", "禁止", "不能", "务必", "只能", "只要", "确保", "除非", "优先", "以后", "需要", "希望", "请", "记住", "只用", "改成", "改为", "别再")
}

// Extract one day's constraints first and then recent turns. Each line has a
// time index. A strict budget per date prevents older days swallowing today.
func digest(ms []*Message, day string, budget int, query string) string {
	if len(ms) == 0 {
		return ""
	}
	selected := map[int]string{}
	tags := pool.Tags(query)
	for pass := 0; pass < 4; pass++ {
		for i := len(ms) - 1; i >= 0 && budget > 12; i-- {
			m := ms[i]
			if m.Archived || m.Pending || m.Local || m.Notice || m.Card != nil || m.Text == "" {
				continue
			}
			if m.Role != "user" && m.Role != "assistant" {
				continue
			}
			rank := 3
			required := m.Role == "user" && instruction(m.Text)
			if len(tags) > 0 && anyText(strings.ToLower(m.Text), tags...) {
				rank = 0
			} else if required {
				rank = 1
			} else if i >= len(ms)-2 {
				rank = 2
			}
			if rank != pass {
				continue
			}
			label := "答"
			if m.Role == "user" {
				label = "问"
				if required {
					label = "用户要求"
				}
			}
			line := time.UnixMilli(m.At).Format("15:04") + " " + label + " " + strings.TrimSpace(m.Text)
			line = clip(line, min(budget, max(90, budget/3), 520))
			selected[i] = line
			budget -= len([]rune(line)) + 1
		}
	}
	if len(selected) == 0 {
		return ""
	}
	var lines []string
	for i := range ms {
		if line, ok := selected[i]; ok {
			lines = append(lines, line)
		}
	}
	return "【" + day + "】\n" + strings.Join(lines, "\n") + "\n"
}
func (e *Engine) recalledContext(query string) string {
	e.touch("day:"+e.recallDay, time.Now())
	return digest(e.recalled, e.recallDay, 360, query)
}
func (e *Engine) window(x *Session, before, query string) string {
	end := len(x.Messages)
	seen := map[string]bool{}
	for i, m := range x.Messages {
		if m.ID == before {
			end = i
			break
		}
		seen[m.ID] = true
	}
	groups := map[string][]*Message{}
	for i, m := range x.Messages {
		if i >= end && !seen[m.ReplyTo] {
			continue
		}
		d := dayOf(m)
		groups[d] = append(groups[d], m)
	}
	now, err := time.ParseInLocation(dayLayout, e.state.Day, time.Local)
	if err != nil {
		now = time.Now()
	}
	var b strings.Builder
	if x == e.owner() && len(e.recalled) > 0 {
		b.WriteString(e.recalledContext(query))
	}
	for age := 2; age >= 0; age-- {
		d := now.AddDate(0, 0, -age).Format(dayLayout)
		budget := []int{3600, 1500, 720}[age]
		b.WriteString(digest(groups[d], d, budget, query))
	}
	return b.String()
}
