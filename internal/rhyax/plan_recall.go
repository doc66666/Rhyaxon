package rhyax

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Find complete owner exchanges by shared terms, without requiring a recall
// command. Segment Han text into overlapping pairs and keep paths/IDs intact.
func planTerms(text string) map[string]bool {
	out := map[string]bool{}
	var last rune
	for _, term := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		if unicode.Is(unicode.Han, r) {
			if last != 0 {
				out[string([]rune{last, r})] = true
			}
			last = r
			return true
		}
		last = 0
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len(term) > 1 {
			out[term] = true
		}
	}
	return out
}

func (e *Engine) planHistory(goal string) string {
	x := e.owner()
	// Ordinary dialogue stays on the same day-window path. Plan turns are
	// selected as pairs, so a failed action can't masquerade as standing orders.
	visible := &Session{}
	prompts := map[string]*Message{}
	replies := map[string]*Message{}
	for _, m := range x.Messages {
		if m.Archived || m.Pending || m.Local || m.Notice || m.Card != nil || m.Failed {
			continue
		}
		if m.PlanID == "" {
			visible.Messages = append(visible.Messages, m)
			continue
		}
		if m.PlanPhase != "completed" {
			continue
		}
		if m.Role == "user" {
			prompts[m.PlanID] = m
		} else if m.Role == "assistant" {
			replies[m.PlanID] = m
		}
	}
	var b strings.Builder
	b.WriteString(e.dialogWindow(visible, "", goal, true))
	type hit struct {
		score float64
		at    int64
		id    string
	}
	var rows []hit
	query := planTerms(goal)
	df := map[string]int{}
	matched := map[string][]string{}
	for id, r := range replies {
		q := prompts[id]
		if q == nil || r.ReplyTo != q.ID {
			continue
		}
		for term := range planTerms(q.Text + " " + r.Text) {
			if query[term] {
				df[term]++
				matched[id] = append(matched[id], term)
			}
		}
	}
	for id, r := range replies {
		q := prompts[id]
		if q == nil || r.ReplyTo != q.ID {
			continue
		}
		score := 0.0
		slices.Sort(matched[id])
		for _, term := range matched[id] {
			score += 1 / float64(df[term])
		}
		at := r.PlanStamp
		if at == 0 {
			at = r.At
		}
		if score == 0 && time.UnixMilli(at).Format(dayLayout) < time.Now().AddDate(0, 0, -2).Format(dayLayout) {
			continue
		}
		rows = append(rows, hit{score, at, id})
	}
	slices.SortFunc(rows, func(a, b hit) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(b.at, a.at), cmp.Compare(a.id, b.id))
	})
	// Include local availability as a fact, independently of historical
	// model claims about deletion. No other owner's file paths are loaded.
	files := map[string]int{}
	if len(rows) > 0 {
		for _, f := range e.visibleDeliveries() {
			files[f.Task]++
		}
	}
	budget := 3600
	for i, h := range rows {
		if budget <= 0 || i > 0 && h.score == 0 {
			break
		}
		q, r := prompts[h.id], replies[h.id]
		availability := ""
		if files[h.id] > 0 {
			availability = fmt.Sprintf(" · 当前发起设备仍列有 %d 个交付文件", files[h.id])
		}
		line := fmt.Sprintf("\n%s · %s · %s · 已完成%s\n用户要求 · %s\n答复 · %s\n", time.UnixMilli(h.at).Format("01-02 15:04"), q.PlanMode, h.id, availability, q.Text, r.Text)
		// Paths and verification results often arrive at the end. The full
		// receipt is still addressable by ID when the context must be clipped.
		if text := []rune(line); len(text) > budget {
			if i > 0 {
				break
			}
			line = string(text[:budget/2-1]) + "…" + string(text[len(text)-budget/2:])
		}
		b.WriteString(line)
		budget -= len([]rune(line))
	}
	return e.withRelatedTasks(x, &Message{Text: goal}, b.String())
}
