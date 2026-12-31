// Package rhyax owns local agents. Peer identities are never worker handles.
package rhyax

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/checkpoint"
)

const (
	maxText = 128 << 10
)

type State struct {
	StepOrigins    map[string]map[string]string `json:"stepOrigins,omitempty"`
	AxonLimit      int                          `json:"axonLimit,omitempty"`
	Runs           []TimerRun                   `json:"timerRuns,omitempty"`
	DeviceRequests []deviceReceipt              `json:"deviceRequests,omitempty"`
	Deliveries     []Delivery                   `json:"deliveries,omitempty"`
	ContextWindows map[string]int               `json:"contextWindows,omitempty"`
	Flows          map[string]*progressLog      `json:"flows,omitempty"`
	Resident
	Schema      int        `json:"schema"`
	Version     uint64     `json:"version"`
	Next        int        `json:"next"`
	Sessions    []*Session `json:"sessions"`
	Model       string     `json:"model"`
	WorkerModel string     `json:"workerModel"`
	Effort      string     `json:"effort,omitempty"`
	Workspace   string     `json:"workspace,omitempty"`
	Provider    string     `json:"provider"`
}

type Session struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	Messages []*Message `json:"messages"`
	Axons    []*Axon    `json:"axons"`
	Peer     string     `json:"peer,omitempty"`
	Events   []Event    `json:"events"`
	Usage    Usage      `json:"usage"`
}

type Usage struct {
	WebSearches        int        `json:"webSearches,omitempty"`
	WebReads           int        `json:"webReads,omitempty"`
	ThinkingRecoveries int        `json:"thinkingRecoveries,omitempty"`
	Patrols            int        `json:"patrols,omitempty"`
	Interventions      int        `json:"interventions,omitempty"`
	Retries            int        `json:"retries,omitempty"`
	Reuse              reuseStats `json:"reuse,omitzero"`
	CacheHit           int        `json:"cacheHit,omitempty"`
	CacheMiss          int        `json:"cacheMiss,omitempty"`
	CacheWrite         int        `json:"cacheWrite,omitempty"` // subset of misses
	Summaries          int        `json:"summaries,omitempty"`
	SummaryTokens      int        `json:"summaryTokens,omitempty"`
	SummaryHit         int        `json:"summaryHit,omitempty"`
	SummaryMiss        int        `json:"summaryMiss,omitempty"`
	Fallbacks          int        `json:"fallbacks,omitempty"`
	Calls              int        `json:"calls"`
	Tokens             int        `json:"tokens"`
	Reported           int        `json:"reported"`
}

type Message struct {
	PlanID        string       `json:"planId,omitempty"`
	PlanMode      string       `json:"planMode,omitempty"`
	PlanPhase     string       `json:"planPhase,omitempty"`
	PlanTerm      uint64       `json:"planTerm,omitempty"`
	PlanRevision  uint64       `json:"planRevision,omitempty"`
	PlanStamp     int64        `json:"planStamp,omitempty"`
	PlanRecovered bool         `json:"planRecovered,omitempty"`
	WebSearches   int          `json:"webSearches,omitempty"`
	WebReads      int          `json:"webReads,omitempty"`
	Turn          *turnReceipt `json:"turn,omitempty"`
	RunID         string       `json:"runId,omitempty"`
	Work          *WorkOptions `json:"work,omitempty"`
	ranked        *rankedMemory
	Rounds        []RoundReceipt `json:"rounds,omitempty"`
	// Bound to the invocation, never just a reusable worker ID.
	UpdateFor  string   `json:"updateFor,omitempty"`
	Candidates []string `json:"candidates,omitempty"`
	Failed     bool     `json:"failed,omitempty"`
	Notice     bool     `json:"notice,omitempty"`
	Card       *Card    `json:"card,omitempty"`
	Reviewed   bool     `json:"reviewed,omitempty"`
	Images     []string `json:"images,omitempty"`
	Version    string   `json:"revision,omitempty"`
	ID         string   `json:"id"`
	Role       string   `json:"role"`
	Text       string   `json:"text"`
	At         int64    `json:"at"`
	Pending    bool     `json:"pending,omitempty"`
	Archived   bool     `json:"archived,omitempty"`
	ReplyTo    string   `json:"replyTo,omitempty"`
	Local      bool     `json:"local,omitempty"`
}

type Event struct {
	From string `json:"from"`
	To   string `json:"to"`
	Text string `json:"text"`
	At   int64  `json:"at"`
}

// ID identifies a reusable local executor. Invocation data is replaced atomically.
type Axon struct {
	RunQuote    *Exchange `json:"runQuote,omitempty"`
	Unsandboxed bool      `json:"unsandboxed,omitempty"`
	Guides      []string  `json:"guides,omitempty"`
	Advisory    bool      `json:"advisory,omitempty"`
	Scene       string    `json:"scene,omitempty"`
	Relay       string    `json:"relay,omitempty"`
	Files       []string  `json:"files,omitempty"`
	Inbox       []string  `json:"inbox,omitempty"`
	Applied     int       `json:"applied,omitempty"`
	Local       bool      `json:"local,omitempty"`
	LastActive  int64     `json:"lastActive,omitempty"`
	Timer       string    `json:"timer,omitempty"`
	ID          string    `json:"id"`
	Request     string    `json:"request"`
	Quote       string    `json:"quote,omitempty"`
	Goal        string    `json:"goal"`
	Status      string    `json:"status"`
	Epoch       int       `json:"epoch"`
	Parents     []string  `json:"parents,omitempty"`
	Tags        []string  `json:"tags,omitempty"`
	Revision    string    `json:"revision,omitempty"`
	Images      []string  `json:"images,omitempty"`
	Approval    *Approval `json:"approval,omitempty"`
	Actions     int       `json:"actions,omitempty"`
	Result      string    `json:"result,omitempty"`
	Error       string    `json:"error,omitempty"`
}

func (a *Axon) active() bool {
	return a.Status != "reserved" && a.Status != "completed" && a.Status != "cancelled" && a.Status != "failed"
}

func (s *State) id(prefix string) string {
	s.Next++
	return fmt.Sprintf("%s%02d", prefix, s.Next)
}

func (s *State) newSession() *Session {
	x := &Session{ID: s.id("S"), Title: "新会话"}
	s.Sessions = append(s.Sessions, x)
	return x
}

func (s *State) session(id string) *Session {
	for _, v := range s.Sessions {
		if v.ID == id {
			return v
		}
	}
	return nil
}

func (s *Session) axon(id string) *Axon {
	for _, v := range s.Axons {
		if v.ID == id {
			return v
		}
	}
	return nil
}

func (s *Session) event(from, to, text string) Event {
	e := Event{From: from, To: to, Text: text, At: time.Now().UnixMilli()}
	s.Events = append(s.Events, e)
	if len(s.Events) > 80 {
		s.Events = s.Events[len(s.Events)-80:]
	}
	return e
}

func (s *State) message(x *Session, role, text string) *Message {
	m := &Message{ID: s.id("M"), Role: role, Text: text, At: time.Now().UnixMilli()}
	if x.Title == "新会话" && role == "user" {
		x.Title = clip(strings.Join(strings.Fields(text), " "), 22)
	}
	x.Messages = append(x.Messages, m)
	return m
}

func load(path string) (State, error) {
	var s State
	if path != "" {
		b, err := os.ReadFile(path)
		if err == nil {
			if err = json.Unmarshal(b, &s); err != nil {
				return s, err
			}
			if len(s.Sessions) == 0 {
				return s, errors.New("invalid local state")
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return s, err
		}
	}
	if s.Schema < 3 && len(s.Sessions) > 0 {
		// Preserve earlier transcripts on disk. Start the new interface with a clean thread.
		old, err := os.ReadFile(path)
		if err != nil {
			return s, err
		}
		if _, err = os.Stat(path + ".v2.bak"); os.IsNotExist(err) {
			if err = save(path+".v2.bak", old); err != nil {
				return s, err
			}
		}
		for _, x := range s.Sessions {
			x.Axons = nil
			x.Events = nil
			for _, m := range x.Messages {
				m.Pending = false
				if m.Role == "user" {
					m.Text = cleanLegacy(m.Text)
				}
				if m.Role == "manager" && (strings.Contains(m.Text, "Axon") || strings.Contains(m.Text, "/agent") || strings.Contains(m.Text, "双人复核") || strings.Contains(m.Text, "本机执行」")) {
					m.Archived = true
				}
			}
			x.Title = cleanLegacy(x.Title)
		}
		s.Sessions = append([]*Session{{ID: s.id("S"), Title: "新会话"}}, s.Sessions...)
	}
	if len(s.Sessions) == 0 {
		s.newSession()
	}
	if s.Schema > 4 {
		return s, errors.New("状态来自较新版本，请升级程序")
	}
	if s.Schema < 4 {
		if b, err := os.ReadFile(path); err == nil {
			if _, err = os.Stat(path + ".v3.bak"); os.IsNotExist(err) {
				if err = save(path+".v3.bak", b); err != nil {
					return s, err
				}
			}
		}
		s.unify()
	}
	s.Schema = 4
	s.initialize()
	// No implicit replay of a request after an unclean shutdown.
	for _, x := range s.Sessions {
		for _, a := range x.Axons {
			if a.LastActive == 0 {
				a.LastActive = time.Now().UnixMilli()
			}
			a.Approval = nil
			if a.active() && a.Status != "paused" {
				a.Status = "paused"
				a.Epoch++

				x.event("Manager", a.ID, "重启后暂停，等待手动恢复")
			}
		}
		for _, m := range x.Messages {
			if m.Pending {
				m.Pending = false
				s.message(x, "assistant", "上一轮回复因服务重启而中止，请重新发送。").ReplyTo = m.ID
			}
		}
	}
	return s, nil
}

// A small, single-process checkpoint for the local MVP. Never truncate a good
// checkpoint if serialization or disk I/O fails.
func save(path string, data []byte) error {
	if path == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".rhyax-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return checkpoint.Replace(f.Name(), path)
}
