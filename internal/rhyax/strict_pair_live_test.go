package rhyax

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Same project and additions as the simple comparison. Only drive the public
// commands: no preloaded interfaces, tests, verdicts or implementation hints.
func TestLiveStrictPair(t *testing.T) {
	provider, dir := os.Getenv("RHYAX_STRICT_COMPARE"), os.Getenv("RHYAX_MESH_TRIAL")
	if provider == "" || dir == "" {
		t.Skip("explicit scripts/test-live.ps1 -Live -Basket -CompareProvider ...")
	}
	if os.Getenv("RHYAX_MESH_SCENARIO") != "basket" {
		t.Fatal("basket only")
	}
	key := "DEEPSEEK_API_KEY"
	if provider == "openai" {
		key = "OPENAI_API_KEY"
	}
	m, err := comparisonModel(provider, os.Getenv(key))
	coldCheck(t, err)
	for _, k := range []string{"DEEPSEEK_API_KEY", "OPENAI_API_KEY", "RHYAX_API_KEY"} {
		coldCheck(t, os.Unsetenv(k))
	}
	m.DiscoverContext(t.Context())
	g := newStrictMeter(dir, provider)
	m.beginResponses = g.begin
	checkpoint := os.Getenv("RHYAX_STRICT_CHECKPOINT")
	root := dir
	var prior struct {
		ScenarioHash, Model, Status     string
		ElapsedMs, FirstWriteMs, ChatMs int64
		ChatDuring                      bool
		Peak, Assigned                  int
		ChangeMs                        []int64
		Stages                          []string
		Billing                         struct {
			Spent, UncertainReserve float64
			Calls, Reported         int
		}
	}
	if checkpoint != "" {
		root = checkpoint
		raw, err := os.ReadFile(filepath.Join(root, "report.json"))
		coldCheck(t, err)
		coldCheck(t, json.Unmarshal(raw, &prior))
		if prior.Model != m.worker || prior.Status == "completed" || !strings.HasPrefix(filepath.Base(root), "strict-") {
			t.Fatal("invalid checkpoint")
		}
		g.spent = prior.Billing.Spent
		g.unconfirmed = prior.Billing.UncertainReserve
		g.calls = prior.Billing.Calls
		g.reported = prior.Billing.Reported
	}
	work := filepath.Join(root, "work")
	if checkpoint == "" {
		coldCheck(t, os.Mkdir(work, 0700))
	}
	w, err := workspace.Open(work)
	coldCheck(t, err)
	defer w.Close()
	e, err := NewAt(filepath.Join(root, "state.json"), m, w, true)
	coldCheck(t, err)
	defer e.Close()
	send := func(c Command) { _, err := e.Send(c); coldCheck(t, err) }
	snap := func() (State, <-chan struct{}) {
		b, _, ch := e.Snapshot()
		var s State
		coldCheck(t, json.Unmarshal(b, &s))
		return s, ch
	}
	win := comparisonWindow
	if m.windowFor(m.worker, win, 16384).InputBudget != 922000 {
		t.Fatal("unequal window")
	}
	send(Command{Op: "contextWindow", ContextTokens: &win})
	goal := strings.TrimPrefix(basketGoal, "紧急拆分，")
	marks := []int{1, 3, 5}
	inputs, _ := json.Marshal([]any{goal, basketChanges, marks})
	begin := time.Now()
	ms := func() int64 { return prior.ElapsedMs + time.Since(begin).Milliseconds() }
	if checkpoint != "" {
		first, _ := snap()
		if prior.ScenarioHash != fmt.Sprintf("%x", sha256.Sum256(inputs)) || len(first.Timers) != 1 || first.Timers[0].Relay == nil || !first.Timers[0].Relay.Paused || first.Timers[0].Goal != strings.TrimSuffix(relayPrefix.ReplaceAllString(goal, ""), "。") || len(first.Timers[0].Relay.Inbox) != len(prior.ChangeMs) {
			t.Fatal("not the same paused basket")
		}
		send(Command{Op: "resume", Target: first.Timers[0].ID})
	} else {
		send(Command{Op: "chat", Text: goal, Work: &WorkOptions{Strict: true, Parallel: true}})
		first, _ := snap()
		consent := ""
		for _, msg := range first.Sessions[0].Messages {
			if msg.Card != nil && msg.Card.Kind == "timer" {
				consent = msg.ID
			}
		}
		if consent == "" {
			t.Fatal("missing confirmation")
		}
		send(Command{Op: "answer", Target: consent, Text: "可以"})
	}
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	files := map[string]bool{}
	var changes []int64
	var stages []string
	var rounds []RoundReceipt
	var source, project, phase, stop string
	var peak, assigned int
	var firstWrite, chatSent, chatMS int64
	var chatID string
	var during bool
	var usage Usage
	if checkpoint != "" {
		changes = prior.ChangeMs
		stages = prior.Stages
		peak, assigned = prior.Peak, prior.Assigned
		firstWrite, chatMS, during = prior.FirstWriteMs, prior.ChatMs, prior.ChatDuring
		if firstWrite != 0 {
			chatSent = firstWrite
		}
	}
	lastProgress := time.Now()
	const question = "用一句话解释彩虹是怎么形成的？"
	for stop == "" {
		state, next := snap()
		x := state.Sessions[0]
		usage = x.Usage
		if chatID != "" && chatMS == 0 {
			for _, msg := range x.Messages {
				if msg.ReplyTo == chatID && !msg.Failed && !msg.Pending && msg.Role == "assistant" {
					chatMS = ms() - chatSent
					during = len(state.Timers) > 0
					break
				}
			}
		}
		if len(state.Timers) == 0 {
			stop = "ended without verification"
			for _, msg := range x.Messages {
				if msg.ReplyTo == source && len(msg.Rounds) > 0 {
					rounds = msg.Rounds
					if strings.Contains(msg.Text, "持续任务已完成") {
						stop = "completed"
					} else {
						stop = "incomplete"
					}
				}
			}
			break
		}
		tm := state.Timers[0]
		r := tm.Relay
		if r == nil || r.Simple || !r.Urgent || r.Acceptance == nil {
			t.Fatal("unexpected work mode")
		}
		a := r.Acceptance
		source, project, rounds = r.Source, a.Dir, r.History
		if r.Paused || r.Fallback != "" {
			stop = "paused"
			break
		}
		running := 0
		for _, ax := range x.Axons {
			if ax.Status == "approval" || ax.Unsandboxed {
				stop = "approval or sandbox fallback"
				break
			}
			if ax.Relay != tm.ID {
				continue
			}
			if ax.Status == "running" {
				running++
			}
			for _, file := range ax.Files {
				if strings.HasSuffix(file, ".go") && !strings.HasSuffix(file, "_test.go") {
					files[file] = true
				}
			}
		}
		if stop != "" {
			break
		}
		if r.Phase == "working" {
			peak = max(peak, running)
			assigned = max(assigned, len(r.Members)+1)
		}
		tag := fmt.Sprintf("r%d %s %s files=%d receipts=%d", r.Round, r.Phase, a.Progress, len(files), len(rounds))
		if tag != phase {
			phase = tag
			lastProgress = time.Now()
			stages = append(stages, fmt.Sprintf("%dms %s", ms(), tag))
			coldSave(t, filepath.Join(dir, "progress.json"), stages)
			t.Log(stages[len(stages)-1])
		}
		if _, err := os.Stat(filepath.Join(dir, "STOP")); err == nil {
			g.halt("observer stopped trial")
		}
		if time.Since(begin) > comparisonTimeout {
			g.halt("observation timeout")
		}
		if time.Since(lastProgress) > 4*time.Minute {
			g.halt("stage stalled for four minutes")
		}
		if reason, _ := g.status(); reason != "" {
			stop = reason
			break
		}
		if firstWrite == 0 && len(files) > 0 {
			firstWrite = ms()
		}
		if i := len(changes); i < len(marks) && firstWrite > 0 && (len(files) >= marks[i] || ms()-firstWrite >= int64(30000+i*55000)) && (i == 0 || ms()-changes[i-1] > 750) {
			send(Command{Op: "steer", Request: tm.ID, Text: basketChanges[i]})
			changes = append(changes, ms())
			t.Log("addition", i+1, ms())
			coldSave(t, filepath.Join(dir, "changes.json"), changes)
		}
		if firstWrite > 0 && chatSent == 0 {
			chatSent = ms()
			send(Command{Op: "chat", Text: question, Work: &WorkOptions{}})
			follow, _ := snap()
			for _, msg := range follow.Sessions[0].Messages {
				if msg.Role == "user" && msg.Text == question {
					chatID = msg.ID
				}
			}
		}
		select {
		case <-tick.C:
		case <-next:
		}
	}
	elapsed := ms()
	e.Close()
	why, account := g.status()
	if why != "" && stop != "completed" {
		stop = why
	}
	coldSave(t, filepath.Join(dir, "report.json"), map[string]any{
		"scenarioHash": fmt.Sprintf("%x", sha256.Sum256(inputs)), "model": m.worker, "api": "responses", "effort": m.effort, "contextWindow": win,
		"elapsedMs": elapsed, "firstWriteMs": firstWrite, "changeMs": changes, "chatMs": chatMS, "chatDuring": during, "status": stop,
		"continued": checkpoint != "", "project": project, "peak": peak, "assigned": assigned, "usage": usage, "billing": account, "rounds": rounds, "stages": stages,
	})
	t.Log("terminal", stop, elapsed, "ms", len(changes), "changes", len(rounds), "rounds", account)
	if stop != "completed" || len(changes) != len(marks) || len(rounds) == 0 || rounds[len(rounds)-1].Check == nil || !rounds[len(rounds)-1].Check.Passed() {
		t.Fatal("no verified autonomous delivery")
	}
}
