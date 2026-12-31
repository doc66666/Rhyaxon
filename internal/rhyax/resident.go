package rhyax

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

const (
	dayLayout    = "2006-01-02"
	dayMS        = int64(24 * time.Hour / time.Millisecond)
	defaultLimit = 128 << 20
)

type Resident struct {
	ArchiveRetry   map[string]int64    `json:"archiveRetry,omitempty"`
	PendingCleanup *disposal           `json:"pendingCleanup,omitempty"`
	Legacy         []string            `json:"legacyScopes,omitempty"`
	Root           string              `json:"selectedRoot,omitempty"`
	Day            string              `json:"day"`
	Archives       map[string]Archive  `json:"archives"`
	Access         map[string]Access   `json:"access"`
	Limit          int64               `json:"limit"`
	Milestone      int64               `json:"milestone"`
	Preferences    map[string][]string `json:"preferences"`
	Reviewed       string              `json:"reviewed,omitempty"`
	Timers         []*Timer            `json:"timers"`
}
type Card struct {
	Fields     *scheduleFields `json:"schedule,omitempty"`
	Source     string          `json:"source,omitempty"`
	Targets    []string        `json:"targets,omitempty"`
	Kind       string          `json:"kind"`
	Scope      string          `json:"scope,omitempty"`
	Suggestion string          `json:"suggestion,omitempty"`
	Choices    []Choice        `json:"choices,omitempty"`
	Draft      *Timer          `json:"draft,omitempty"`
}

func (s *State) unify() {
	root := s.Sessions[0]
	rest := []*Session{root}
	for _, x := range s.Sessions[1:] {
		if x.Peer != "" {
			rest = append(rest, x)
			continue
		}
		s.Legacy = append(s.Legacy, x.ID)
		root.Messages = append(root.Messages, x.Messages...)
		root.Axons = append(root.Axons, x.Axons...)
		root.Usage.merge(x.Usage)
	}
	slices.SortStableFunc(root.Messages, func(a, b *Message) int { return cmp.Compare(a.At, b.At) })
	s.Sessions = rest
}
func (s *State) initialize() {
	if s.Archives == nil {
		s.Archives = map[string]Archive{}
	}
	if s.Access == nil {
		s.Access = map[string]Access{}
	}
	if s.Preferences == nil {
		s.Preferences = map[string][]string{}
	}
	if s.Limit <= 0 {
		s.Limit = defaultLimit
	}
	s.Sessions[0].Title = "Rhyax"
}
func (e *Engine) owner() *Session { return e.state.Sessions[0] }
func (e *Engine) notice(text string, card *Card) *Message {
	m := e.state.message(e.owner(), "assistant", text)
	m.Notice = true
	m.Card = card
	return m
}
func (e *Engine) hasCard(kind string) bool {
	for _, m := range e.owner().Messages {
		if m.Card != nil && m.Card.Kind == kind {
			return true
		}
	}
	return false
}
func (e *Engine) idle() bool {
	if len(e.running) > 0 || e.planSlots > 0 {
		return false
	}
	for _, x := range e.state.Sessions {
		for _, a := range x.Axons {
			if a.active() {
				return false
			}
		}
	}
	return true
}

// Public projection has one timeline. Peer state, cold transcripts, pool
// access statistics and internal scheduler events stay inside the runtime.
func (e *Engine) Console() []byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.console != nil {
		return e.console
	}
	s := &e.state
	x := e.owner()
	var visible []*Message
	for _, m := range x.Messages {
		if !m.Archived {
			visible = append(visible, consoleMessage(m))
		}
	}
	var days []string
	for d := range s.Archives {
		days = append(days, d)
	}
	slices.Sort(days)
	slices.Reverse(days)
	timers := consoleTimers(s.Timers)
	usage := x.Usage
	usage.Reuse = reuseStats{}
	e.consoleFiles = e.visibleDeliveries()
	b, _ := json.Marshal(map[string]any{"version": s.Version, "model": s.Model, "provider": s.Provider, "workspace": s.Workspace, "axonLimit": s.AxonLimit, "contextWindow": e.contextSettings(),
		"deliveries": e.consoleFiles, "messages": visible, "tasks": consoleTasks(x), "usage": usage, "day": s.Day, "days": days, "timers": timers, "preferences": s.Preferences, "used": e.used(), "limit": s.Limit})
	e.console = b
	return e.console
}

func (e *Engine) settings(c Command) (string, error) {
	s := &e.state
	switch c.Op {
	case "workspace":
		if !e.idle() {
			return "", errors.New("有未结束的工作，请在结束后切换目录")
		}
		path := strings.TrimSpace(c.Text)
		if !filepath.IsAbs(path) {
			return "", errors.New("请填写已有文件夹的绝对路径")
		}
		w, err := workspace.Open(path)
		if err != nil {
			return "", errors.New("工作目录不存在或无法访问")
		}
		s.Root = w.Path()
		s.Workspace = w.Path()
		for _, t := range s.Timers {
			if r := t.Relay; r != nil && !r.Paused && r.Root != s.Workspace {
				e.blockRelay(t, "请切回创建任务时的工作目录")
			}
		}
		if err = e.commit(); err != nil {
			w.Close()
			e.rollback()
			return "", err
		}
		if e.owned && e.space != nil {
			e.space.Close()
		}
		e.space = w
		e.owned = true
		return e.owner().ID, nil
	case "axonLimit":
		if c.AxonLimit == nil || *c.AxonLimit < 0 {
			return "", errors.New("请输入正整数，留空表示不限")
		}
		s.AxonLimit = *c.AxonLimit
	case "contextWindow":
		w := e.contextSettings()
		if w == nil || c.ContextTokens == nil {
			return "", errors.New("当前模型无法设置任务上下文")
		}
		n := *c.ContextTokens
		if n != 0 && n < 1024 {
			return "", errors.New("请输入至少 1024 个 Token，或留空恢复自动")
		}
		if w.Capacity > 0 && n > w.Capacity {
			return "", fmt.Errorf("当前模型的上下文上限为 %d 个 Token", w.Capacity)
		}
		key := e.currentModel().(*ChatModel).windowKey()
		if n == 0 {
			delete(s.ContextWindows, key)
		} else {
			if s.ContextWindows == nil {
				s.ContextWindows = make(map[string]int)
			}
			s.ContextWindows[key] = n
		}
	case "limit":
		if c.MiB < 1 || c.MiB > 1048576 {
			return "", errors.New("容量须在 1 到 1048576 MiB 之间")
		}
		s.Limit = c.MiB << 20
		s.Milestone = 0
	case "answer":
		if err := e.answer(c, time.Now()); err != nil {
			return "", err
		}
	case "recall":
		if err := e.restore(c.Target, time.Now()); err != nil {
			return "", err
		}
	case "review":
		if e.hasCard("cleanup") || e.hasCard("choose") {
			return "", errors.New("请先处理已有的清理提示")
		}
		e.askCleanup(time.Now(), 0)
	case "forget":
		delete(s.Preferences, c.Target)
	case "unschedule":
		if e.project(c.Target) != nil {
			return e.owner().ID, e.controlTask(e.owner(), "cancel", c.Target)
		}
		for i, t := range s.Timers {
			if t.ID == c.Target {
				s.Timers = slices.Delete(s.Timers, i, i+1)
				return e.owner().ID, nil
			}
		}
		return "", errors.New("该定时任务已停止")
	default:
		return "", errors.New("未知请求，请刷新工作台")
	}
	return e.owner().ID, nil
}

func (e *Engine) clockLoop() {
	defer e.wg.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-e.quit:
			return
		case now := <-ticker.C:
			if err := e.tick(now); err != nil {
				log.Print("定时检查失败 ", err)
			}
		}
	}
}

func (e *Engine) tick(now time.Time) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopped {
		return nil
	}
	if err := e.maintenance(now, false); err != nil {
		e.rollback()
		return err
	}
	return nil
}
func (e *Engine) maintenance(now time.Time, startup bool) error {
	e.pruneTranscripts(now)
	s := &e.state
	changed := startup && slices.ContainsFunc(s.Timers, func(t *Timer) bool {
		return t.Relay != nil && !t.Relay.Paused && (t.Relay.Phase == "review" || t.Relay.Phase == "ready" || t.Relay.Phase == "verify")
	})
	e.drainCleanup()
	if day := now.Format(dayLayout); s.Day != day {
		preferenceAxon{}.review(e, now)
		(contextAxon{}).rotate(e, now)
		e.recalled = nil
		e.recallDay = ""
		s.Day = day
		changed = true
	} else {
		for _, retry := range s.ArchiveRetry {
			if startup || now.UnixMilli() >= retry {
				(contextAxon{}).rotate(e, now)
				changed = true
				break
			}
		}
	}
	for _, x := range s.Sessions {
		n := len(x.Axons)
		x.Axons = slices.DeleteFunc(x.Axons, func(a *Axon) bool {
			return a.ID != "timer" && !a.active() && e.running[a.ID] == nil && e.project(a.Relay) == nil && now.UnixMilli()-a.LastActive >= dayMS
		})
		if n != len(x.Axons) {
			changed = true
		}
	}
	if (timerAxon{}).trigger(e, now) {
		changed = true
	}
	if e.checked != s.Version || changed || e.retryAt != 0 && now.UnixMilli() >= e.retryAt {
		if (contextAxon{}).check(e, now) {
			changed = true
		}
		e.checked = s.Version
	}
	if startup {
		e.patrol = now.Add(time.Minute)
	} else if !now.Before(e.patrol) {
		e.patrol = now.Add(time.Minute)
		if (doctorAxon{}).inspect(e, now, false) {
			changed = true
		}
	}
	if changed {
		return e.schedule()
	}
	return nil
}
