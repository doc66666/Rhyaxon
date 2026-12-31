package rhyax

import (
	"regexp"
	"slices"
	"strings"
)

// The UI needs action handles and progress, never a scheduler checkpoint.
// Don't marshal job inputs, mailbox contents or the assignment graph.
type consoleTask struct {
	ID       string    `json:"id"`
	Request  string    `json:"request"`
	Goal     string    `json:"goal"`
	Status   string    `json:"status"`
	Relay    string    `json:"relay,omitempty"`
	Approval *Approval `json:"approval,omitempty"`
	Local    bool      `json:"local,omitempty"`
	Pending  bool      `json:"pending,omitempty"`
}

func consoleTasks(x *Session) []consoleTask {
	out := make([]consoleTask, 0, len(x.Axons))
	for _, a := range x.Axons {
		if !a.active() {
			continue
		}
		out = append(out, consoleTask{ID: a.ID, Request: a.Request, Goal: consoleText(a.Goal), Status: a.Status, Relay: a.Relay,
			Approval: a.Approval, Local: a.Local, Pending: len(a.Inbox) > a.Applied})
	}
	return out
}

// Old saved notices and generated prose can contain role names. Keep
// user messages, literal command output, code blocks and paths intact.
var roleWord = regexp.MustCompile(`(?i)\b(?:Axons?|Manager)\b`)
var privateRole = regexp.MustCompile("(?is)(?:[a-z]:[\\\\/]|[/\\\\]|\\b)[^\\s`]*[/\\\\][^\\s`]*| *\\baxon-[0-9]+\\b|```.*?(?:```|$)|`[^`\\n]*`|(?:主|协作|工作|排障|单个?|前台|对话|定时|偏好|上下文管理)? *\\bAxons?\\b|\\bManager\\b(?:分配|派发|调度)")

func consoleText(text string) string {
	if !roleWord.MatchString(text) {
		return text
	}
	return privateRole.ReplaceAllStringFunc(text, func(part string) string {
		if strings.HasPrefix(part, "`") || strings.ContainsAny(part, `/\`) || strings.HasPrefix(strings.TrimSpace(strings.ToLower(part)), "axon-") {
			return part
		}
		if strings.HasPrefix(strings.ToLower(part), "manager") {
			return "安排"
		}
		return "任务"
	})
}

// A signed guide is stored with attribution for the worker. Project the
// human explanation without removing text from ordinary user messages.
var localGuide = regexp.MustCompile(`^【u-[0-9a-f]+ · task】`)
var remoteGuide = regexp.MustCompile(`^【peer/[^】]+ · [^】]+】`)

type scheduleFields struct {
	Goal  string `json:"goal"`
	When  string `json:"when"`
	Next  int64  `json:"next"`
	Delay int64  `json:"delay,omitempty"`
	Every int64  `json:"every,omitempty"`
}

func consoleMessage(m *Message) *Message {
	item := *m
	item.Work, item.Candidates, item.Turn = nil, nil, nil
	if item.Role == "user" && item.UpdateFor != "" {
		item.Text = localGuide.ReplaceAllString(item.Text, "")
		if item.Reviewed {
			item.Text = remoteGuide.ReplaceAllString(item.Text, "来自协作设备 · ")
		}
	}
	if item.Card != nil {
		card := *item.Card
		if scheduleCard(m) {
			card.Fields = &scheduleFields{}
			if d := card.Draft; d != nil {
				card.Fields = &scheduleFields{Goal: d.Goal, When: d.When, Next: d.Next, Delay: d.Delay, Every: d.Every}
			}
		}
		card.Draft = nil
		item.Card = &card
	}
	if item.Role == "assistant" && !item.Local {
		item.Text = consoleText(item.Text)
	}
	item.Rounds = consoleRounds(m.Rounds)
	return &item
}

func consoleRounds(src []RoundReceipt) []RoundReceipt {
	rounds := slices.Clone(src)
	for i := range rounds {
		h := &rounds[i]
		h.Team, h.Request, h.Worker = nil, "", ""
		h.Step, h.Result = consoleText(h.Step), consoleText(h.Result)
		if h.Fallback != "" {
			h.Fallback = "local"
		}
		h.Debug = slices.Clone(h.Debug)
		for n := range h.Debug {
			h.Debug[n].Owner = ""
		}
		h.Findings = slices.Clone(h.Findings)
		for n := range h.Findings {
			h.Findings[n].Owner = ""
		}
		h.Members = slices.Clone(h.Members)
		for n := range h.Members {
			c := &h.Members[n]
			c.Worker, c.Request, c.Revision = "", "", ""
			c.Step, c.Result = consoleText(c.Step), consoleText(c.Result)
		}
		if h.Legacy != nil {
			h.Legacy = &Contribution{Result: consoleText(h.Legacy.Result)}
		}
	}
	return rounds
}

func consoleTimers(src []*Timer) []*Timer {
	timers := slices.Clone(src)
	for i, t := range timers {
		r := t.Relay
		if r == nil {
			continue
		}
		item := *t
		view := &Relay{Phase: r.Phase, Paused: r.Paused, Limit: r.Limit, Round: r.Round, History: consoleRounds(r.History),
			Step: consoleText(r.Step), Summary: consoleText(r.Summary), Reason: consoleText(r.Reason)}
		if r.Team != nil && r.Team.Pending != nil {
			view.Phase = "align"
		}
		if r.Fallback != "" {
			view.Fallback = "local"
		}
		if a := r.Acceptance; a != nil {
			view.Acceptance = &Acceptance{Dir: a.Dir, Auto: a.Auto, Progress: a.Progress, Plan: a.Plan.summary(), Baseline: a.Baseline, Latest: a.Latest}
		}
		item.Relay = view
		timers[i] = &item
	}
	return timers
}
