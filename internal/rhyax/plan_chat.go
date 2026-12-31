package rhyax

import (
	"errors"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// A plan is already admitted by its own scheduler. Its user message must
// never be marked Pending: the regular foreground would dispatch it again.
type PlanTurn struct {
	ID, Mode, Goal, Phase, Answer string
	Term, Revision                uint64
	Updated                       int64
	Recovered                     bool
}

func (e *Engine) PlanContext(goal string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return workspace.Redact(e.planHistory(goal))
}

// Merge an authenticated progress snapshot into the creator's conversation.
// The reply keeps its identity across blocked -> resumed -> completed.
func (e *Engine) SyncPlanTurn(t PlanTurn) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopped || t.ID == "" || strings.TrimSpace(t.Goal) == "" {
		return errors.New("计划对话不可用")
	}
	x := e.owner()
	var user, reply *Message
	for i := len(x.Messages) - 1; i >= 0; i-- {
		m := x.Messages[i]
		if m.PlanID != t.ID {
			continue
		}
		if m.Role == "user" {
			user = m
			break
		}
		if m.Role == "assistant" {
			reply = m
		}
	}
	if user == nil && t.Recovered && (t.Updated == 0 || time.UnixMilli(t.Updated).Format(dayLayout) < time.Now().AddDate(0, 0, -2).Format(dayLayout)) {
		return nil
	}
	// Wall clocks may disagree across coordinators. A new leader or
	// revision supersedes an earlier snapshot regardless of wall time.
	sameVersion := user != nil && user.PlanTerm == t.Term && user.PlanRevision == t.Revision
	if user != nil && (user.PlanTerm > t.Term || user.PlanTerm == t.Term && user.PlanRevision > t.Revision) {
		return nil
	}
	if sameVersion && (user.PlanStamp > t.Updated || user.PlanStamp == t.Updated && (user.PlanPhase == "completed" || user.PlanPhase == "cancelled") && t.Phase != user.PlanPhase) {
		return nil
	}
	terminal := t.Phase == "completed" || t.Phase == "blocked" || t.Phase == "cancelled" || t.Phase == "failed"
	if sameVersion && user.PlanPhase == t.Phase && (!terminal || reply != nil && reply.Text == t.Answer || t.Answer == "") {
		return nil
	}
	n := len(x.Messages)
	var oldUser, oldReply Message
	if user == nil {
		user = e.state.message(x, "user", t.Goal)
		user.PlanID, user.PlanMode, user.PlanRecovered = t.ID, t.Mode, t.Recovered
		if t.Recovered && t.Updated > 0 {
			user.At = t.Updated
		}
	} else {
		oldUser = *user
	}
	user.PlanTerm, user.PlanRevision = t.Term, t.Revision
	user.PlanPhase, user.PlanStamp = t.Phase, t.Updated
	if reply != nil {
		oldReply = *reply
	}
	if terminal && t.Answer != "" {
		if reply == nil {
			reply = e.state.message(x, "assistant", t.Answer)
			if t.Recovered && t.Updated > 0 {
				reply.At = t.Updated
				reply.PlanRecovered = true
			}
		}
		reply.Text = t.Answer
		reply.PlanID, reply.PlanMode, reply.PlanPhase, reply.PlanStamp = t.ID, t.Mode, t.Phase, t.Updated
		reply.ReplyTo = user.ID
		reply.Failed = t.Phase != "completed"
	} else if !terminal && reply != nil {
		// Keep the old response visible as history, never as a current outcome.
		reply.PlanPhase, reply.PlanStamp = t.Phase, t.Updated
		reply.Failed = true
	}
	if reply != nil {
		reply.PlanTerm, reply.PlanRevision = t.Term, t.Revision
	}
	if err := e.commit(); err != nil {
		x.Messages = x.Messages[:n]
		if oldUser.ID != "" {
			*user = oldUser
		}
		if oldReply.ID != "" {
			*reply = oldReply
		}
		return err
	}
	return nil
}
