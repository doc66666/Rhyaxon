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
	mcp       mcpSession
	e         *Engine
	session   Session
	active    *job
	pending   *delegation
	preparing *delegation
	reading   bool
	closed    bool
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
	e.drainDelegations()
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

// The grant is checked by the transport. Interrupt only the current attempt,
// leaving its Git turn, transcript and the original operation intact.
func (l *PlanLane) Guide(text string) error {
	e := l.e
	e.mu.Lock()
	defer e.mu.Unlock()
	j := l.active
	q := l.pending
	if q == nil {
		q = l.preparing
	}
	if q != nil && !l.closed && !e.stopped && q.operation == nil && q.ctx.Err() == nil {
		text = strings.TrimSpace(text)
		if text == "" || workspace.Redact(text) != text {
			return c.ErrInvalid
		}
		q.updates = append(q.updates, text)
		return nil
	}
	if l.reading {
		return c.ErrConflict
	}
	if l.closed || e.stopped || j == nil || j.finishing || j.ctx.Err() != nil {
		return c.ErrConflict
	}
	text = strings.TrimSpace(text)
	if text == "" || workspace.Redact(text) != text {
		return c.ErrInvalid
	}
	x := &l.session
	a := x.axon(j.key)
	if a == nil {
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

// StartDelivery uses the same coordinator, queue and Git lineage. The caller
// supplies a complete snapshot, so stale drafts and planning instructions
// are not authoritative inputs to this decision.
func (l *PlanLane) StartDelivery(ctx context.Context, system, body string) (<-chan PlanReply, error) {
	if system == "" || body == "" || workspace.Redact(body) != body {
		return nil, c.ErrInvalid
	}
	return l.submit(&delegation{ctx: ctx, role: "reconcile", system: system, body: body, delivery: true})
}

// JSON-only model adapters retain the separate discovery request.
func (l *PlanLane) SupportsPlanTools() bool {
	_, ok := l.e.currentModel().(*ChatModel)
	return ok
}

func (l *PlanLane) StartNavigator(ctx context.Context, system, body string, searches ...ExternalTool) (<-chan PlanReply, error) {
	if len(searches) == 0 {
		return nil, c.ErrInvalid
	}
	for _, search := range searches {
		if (search.Name != "find_nodes" && search.Name != "list_network_tasks") || search.Run == nil {
			return nil, c.ErrInvalid
		}
	}
	return l.startWithTools(ctx, "navigator", system, body, nil, &DelegatedTools{
		External: searches,
		Call:     func(context.Context, string, json.RawMessage) (string, error) { return "", c.ErrDenied },
	})
}
func (l *PlanLane) start(ctx context.Context, role, system, body string, project *ProjectTurn) (<-chan PlanReply, error) {
	return l.startWithTools(ctx, role, system, body, project, nil)
}
func (l *PlanLane) StartDelegated(ctx context.Context, system, body string, project *ProjectTurn, tools *DelegatedTools) (<-chan PlanReply, error) {
	if project != nil && (project.Load == nil || project.Own == nil) {
		return nil, c.ErrInvalid
	}
	return l.startWithTools(ctx, "delegate", system, body, project, tools)
}
func (l *PlanLane) startWithTools(ctx context.Context, role, system, body string, project *ProjectTurn, tools *DelegatedTools) (<-chan PlanReply, error) {
	if (role != "delegate" && role != "navigator" && role != "reschedule" && role != "reconcile" && role != "profile" && role != "discovery") || system == "" || body == "" || workspace.Redact(body) != body {
		return nil, c.ErrInvalid
	}
	return l.submit(&delegation{ctx: ctx, role: role, system: system, body: body, project: project, tools: tools})
}
func (l *PlanLane) launchLocked(q *delegation) error {
	e := l.e
	ctx, role, system, body, project := q.ctx, q.role, q.system, q.body, q.project
	x := &l.session
	var choices []pool.Version
	if len(x.Axons) > 0 {
		prev := x.Axons[0]
		if prev.Revision != "" {
			choices = []pool.Version{{ID: prev.Revision, Actor: prev.ID}}
		}
	}
	scene := role
	if project != nil {
		scene = "project/" + project.Tool
	} else if q.operation != nil {
		scene = "evidence"
	} else if role == "delegate" {
		switch kind := sceneFor(body); kind {
		case "数据处理", "写作", "开发":
			scene = kind
		}
	}
	d, err := (Manager{}).reserve(e, x, choices, scene)
	if err != nil {
		return err
	}
	l.pending = nil
	q.stop()
	l.reading = q.operation != nil
	d.Tags = pool.Tags(body)
	a := e.enqueue(x, d, e.state.id("M"), body)
	a.Status = "running"
	x.Messages = nil
	for _, text := range q.updates {
		m := e.state.message(x, "user", text)
		m.UpdateFor = a.Request
		a.Inbox = append(a.Inbox, m.ID)
	}
	in := Input{Role: role, planPrompt: system, projectTurn: project, Simple: true, TaskID: x.ID, Output: a.ID, Goal: body}
	in.delegatedTools = q.tools
	if q.tools != nil {
		in.mcpSession = &l.mcp
		in.Capabilities = q.tools.Call
		in.external = q.tools.External
		// An owner lookup can be the only granted capability. Keep its
		// schema and dispatch live even without a skill or peripheral.
		if in.Capabilities == nil && len(in.external) > 0 {
			in.Capabilities = func(context.Context, string, json.RawMessage) (string, error) { return "", c.ErrDenied }
		}
	}
	// Only the local coordinator uses confirmed planning preferences.
	// Never attach them to peer instructions or evidence operations.
	if role == "navigator" || role == "reconcile" || role == "reschedule" {
		in.Preference = e.preference("coordination")
	}
	if m, ok := e.currentModel().(*ChatModel); ok {
		in.contextOverride = e.state.ContextWindows[m.windowKey()]
	}
	run, cancel := context.WithCancel(ctx)
	j := &job{plan: l, session: x.ID, key: a.ID, epoch: a.Epoch, input: in, parents: d.Parents, tags: d.Tags, ctx: run, cancel: cancel}
	j.delivery = q.delivery
	if j.delivery {
		delete(e.rounds, j.roundKey())
	} else {
		e.takeTranscript(j)
	}
	l.active = j
	e.planSlots++
	e.wg.Add(1)
	ch := q.reply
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
			if q.operation != nil {
				r.Text, r.Err = q.operation(run)
			} else {
				r.Text, r.Err = e.infer(j, in)
			}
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
			if q.operation == nil {
				a.Revision = j.turn.Head()
				e.keepTranscript(j, a.Revision, r.Text)
			}
		}
		a.LastActive = time.Now().UnixMilli()
		x.Usage.merge(r.Usage)
		// PlanLane sessions are transient and never enter State.Sessions.
		// Charge only the local inference delta, not the cumulative lane
		// counter or an imported result from another device.
		e.owner().Usage.merge(r.Usage)
		l.active = nil
		l.reading = false
		e.releaseDelegate(a.ID, r.Err)
		e.planSlots--
		if !e.stopped {
			e.drainDelegations()
			_ = e.schedule()
		}
		e.mu.Unlock()
		ch <- r
		close(ch)
	}()
	return nil
}
