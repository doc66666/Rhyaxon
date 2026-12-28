package rhyax

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/sandbox"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Called under the scheduler lock. The mode belongs to one task, not to the
// reusable Axon, the workspace or the whole device.
func (e *Engine) warnSingle(task string, err error) string {
	reason := clip(workspace.Redact(err.Error()), 220)
	e.notice("**隔离环境不可用，已关闭并行处理**\n\n任务「"+clip(task, 64)+"」会保留现有成果。后续命令将直接在本机运行，执行前会显示命令并请求确认。其他任务不受影响。", nil)
	return reason
}

func (e *Engine) singleMode(t *Timer, cause error) {
	r := t.Relay
	if r.Fallback != "" || !errors.Is(cause, sandbox.ErrUnavailable) {
		return
	}
	r.Fallback = e.warnSingle(t.Goal, cause)
	r.Epoch++
	r.Urgent = false
	r.MemberOnly = false
	r.Assignments = nil
	if g := r.Team; g != nil {
		g.ReportFirst = false
		g.Pending = nil
	}
	if r.Round == 0 {
		if r.Simple {
			r.Step = "直接处理用户需求。"
			r.Phase = "ready"
		}
		return
	}
	// Stop all writers, including anyone waiting on a tool or a ruling. Old
	// callbacks have the old epoch. Do not reuse any slot until they drain.
	r.Phase = "draining"
	e.stopMembers(t)
	if a := e.owner().workingFor(t.ID); a != nil {
		_ = control(e.owner(), "cancel", a.ID)
	}
}

func (e *Engine) resumeSingle(t *Timer) {
	r := t.Relay
	if r.Fallback == "" || r.Team == nil {
		return
	}
	for _, active := range e.running {
		if active.key == t.ID || active.input.TaskID == t.ID {
			return
		}
	}
	x := e.owner()
	a := x.axon(r.Owner)
	if a == nil || a.Relay != t.ID || a.active() {
		e.blockRelay(t, "原负责人暂不可用，已保留交付。")
		return
	}
	// The in-flight round is resumed under the same task ID and round budget.
	// Keep member artifacts in their original folders, as read-only handoffs.
	if n := len(r.History); n == r.Round && n > 0 {
		r.History = r.History[:n-1]
	}
	if len(r.Members) > 0 {
		r.Handoff = slices.Clone(r.Members)
	}
	r.Members = nil
	g := r.Team
	g.Work = slices.DeleteFunc(g.Work, func(w Responsibility) bool {
		return w.Worker != r.Owner || w.ID == "ruling" || strings.HasPrefix(w.ID, "member/")
	})
	var b strings.Builder
	b.WriteString("单人继续原任务。保留已完成的工作，核对当前文件，接手全部剩余职责，不再派工。其他成员的文件只读，需要变更时先在自己的目录内形成独立副本。")
	for i := range r.Handoff {
		c := &r.Handoff[i]
		if prev := x.axon(c.Worker); prev != nil && prev.Relay == t.ID {
			c.Files = appendUnique(c.Files, prev.Files...)
			c.Revision = prev.Revision
		}
		b.WriteString("\n" + c.Worker + "/" + t.ID + " 负责 " + clip(c.Step, 360) + "，文件 " + clip(strings.Join(c.Files, "、"), 500))
	}
	r.Step = b.String() + "\n原步骤：" + clip(r.Step, 600)
	r.Phase = "working"
	parents := slices.Clone(r.Parents)
	if a.Revision != "" {
		parents = []string{a.Revision}
	}
	files := slices.Clone(a.Files)
	lead := e.enqueue(x, assignment{Actor: a.ID, Scene: a.Scene, Tags: a.Tags, Parents: parents}, e.state.id("F"), t.Goal)
	lead.Relay = t.ID
	lead.Files = files
	lead.Inbox = slices.Clone(r.Inbox)
	lead.Unsandboxed = true
	(Manager{}).assignWork(r, lead)
}

func (e *Engine) lostSandbox(j *job, err error) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, valid := e.currentShell(j)
	if !valid {
		return context.Canceled
	}
	if r != nil {
		e.singleMode(e.project(j.input.TaskID), err)
	} else {
		a := e.state.session(j.session).axon(j.key)
		if a.Unsandboxed {
			return context.Canceled
		}
		e.warnSingle(a.Goal, err)
		a.Unsandboxed = true
		a.Status = "queued"
		a.Epoch++
	}
	// The unsuccessful command is never resubmitted with different privileges.
	if err := e.schedule(); err != nil {
		return err
	}
	return context.Canceled
}
