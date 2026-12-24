package rhyax

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/pool"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// One local manager scope for a coordinator or an authenticated (grant,
// task, step). Never use a network-supplied ID to select a Git branch.
// Session stays out of the resident chat and restart queue. Git checkpoints
// use the normal pool, but only this handle can select their head.
type PlanLane struct {
	e       *Engine
	session Session
	active  *job
	closed  bool
}

func (e *Engine) NewPlanLane() *PlanLane {
	e.mu.Lock()
	defer e.mu.Unlock()
	return &PlanLane{e: e, session: Session{ID: e.owner().ID + "/plan/" + rand.Text()}}
}

func (l *PlanLane) Close() {
	e := l.e
	e.mu.Lock()
	defer e.mu.Unlock()
	l.closed = true
	if l.active != nil {
		l.active.cancel()
	}
	for k := range e.rounds {
		if k.session == l.session.ID {
			delete(e.rounds, k)
		}
	}
}

type PlanReply struct {
	Text  string
	Usage Usage
	Err   error
}

// Append changes only after a verified, unbroken transcript. Whole requests
// are still checkpointed and are used on a cold restore or compaction.
func planUpdate(previous, current string) string {
	var old, next map[string]json.RawMessage
	if json.Unmarshal([]byte(previous), &old) != nil || json.Unmarshal([]byte(current), &next) != nil || old == nil || next == nil {
		return current
	}
	for k, raw := range next {
		if k == "stage" {
			continue
		}
		if string(raw) == string(old[k]) {
			delete(next, k)
			continue
		}
		if (k == "results" || k == "inputs") && old[k] != nil {
			var before, after map[string]string
			if json.Unmarshal(old[k], &before) == nil && json.Unmarshal(raw, &after) == nil && len(after) > 0 {
				for id, v := range before {
					if got, ok := after[id]; ok && got == v {
						delete(after, id)
					}
				}
				next[k], _ = json.Marshal(after)
			}
		}
	}
	b, _ := json.Marshal(next)
	return "继续上轮，以下仅列出本轮变动，未列出的步骤和数据沿用前文。\n" + string(b)
}

func (e *Engine) PlanNotice(text string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopped {
		return
	}
	e.notice("司南 · "+text, nil)
	_ = e.commit()
}

// The grant is checked by the transport. Interrupt only the current attempt,
// leaving its Git turn, transcript and the original operation intact.
func (l *PlanLane) Guide(text string) error {
	e := l.e
	e.mu.Lock()
	defer e.mu.Unlock()
	j := l.active
	if l.closed || e.stopped || j == nil || j.finishing || j.ctx.Err() != nil {
		return c.ErrConflict
	}
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 4096 || workspace.Redact(text) != text {
		return c.ErrInvalid
	}
	x := &l.session
	a := x.axon(j.key)
	if a == nil || len(a.Inbox) >= 16 {
		return c.ErrConflict
	}
	m := e.state.message(x, "user", text)
	m.UpdateFor = a.Request
	a.Inbox = append(a.Inbox, m.ID)
	if j.interrupt != nil {
		j.interrupt()
	}
	return nil
}

// The admission lock only reserves a worker. Git, inference and model
// compaction run outside it. A second attempt cannot steal a busy lane.
func (l *PlanLane) Start(ctx context.Context, role, system, body string) (<-chan PlanReply, error) {
	return l.start(ctx, role, system, body, nil)
}
func (l *PlanLane) start(ctx context.Context, role, system, body string, project *ProjectTurn) (<-chan PlanReply, error) {
	if (role != "delegate" && role != "navigator" && role != "reschedule" && role != "reconcile" && role != "profile" && role != "discovery") || system == "" || body == "" || workspace.Redact(body) != body {
		return nil, c.ErrInvalid
	}
	e := l.e
	e.mu.Lock()
	defer e.mu.Unlock()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if l.closed || l.active != nil || e.freeLocked() < 1 {
		return nil, c.ErrConflict
	}
	x := &l.session
	var choices []pool.Version
	if len(x.Axons) > 0 {
		prev := x.Axons[0]
		if prev.Revision != "" {
			choices = []pool.Version{{ID: prev.Revision, Actor: prev.ID}}
		}
	}
	// The step itself is the scene. User text cannot redirect assignment.
	d, err := (Manager{}).assign(e.slots(x), choices, "")
	if err != nil {
		return nil, err
	}
	d.Tags = pool.Tags(body)
	a := e.enqueue(x, d, e.state.id("M"), body)
	a.Status = "running"
	x.Messages = nil
	in := Input{Role: role, planPrompt: system, projectTurn: project, Simple: true, TaskID: x.ID, Output: a.ID, Goal: body}
	if m, ok := e.model.(*ChatModel); ok {
		in.contextOverride = e.state.ContextWindows[m.windowKey()]
	}
	run, cancel := context.WithCancel(ctx)
	j := &job{plan: l, session: x.ID, key: a.ID, epoch: a.Epoch, input: in, parents: d.Parents, tags: d.Tags, ctx: run, cancel: cancel}
	e.takeTranscript(j)
	l.active = j
	e.planSlots++
	e.wg.Add(1)
	ch := make(chan PlanReply, 1)
	go func() {
		defer e.wg.Done()
		defer cancel()
		go func() {
			select {
			case <-e.quit:
				cancel()
			case <-run.Done():
			}
		}()
		var r PlanReply
		in.Usage = &r.Usage
		func() {
			defer func() {
				if recover() != nil {
					r.Err = errors.New("协作处理异常")
				}
			}()
			r.Text, r.Err = e.infer(j, in)
		}()
		e.mu.Lock()
		if run.Err() != nil {
			r.Err = run.Err()
		}
		if l.closed || e.stopped {
			r.Err = context.Canceled
		}
		if r.Err != nil {
			r.Text = ""
			a.Status = "failed"
			if len(d.Parents) > 0 {
				a.Revision = d.Parents[0]
			}
		} else {
			a.Status = "completed"
			a.Revision = j.turn.Head()
			e.keepTranscript(j, a.Revision, r.Text)
		}
		a.LastActive = time.Now().UnixMilli()
		x.Usage.merge(r.Usage)
		l.active = nil
		e.planSlots--
		if !e.stopped {
			_ = e.schedule()
		}
		e.mu.Unlock()
		ch <- r
		close(ch)
	}()
	return ch, nil
}
