package rhyax

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Durable per-task projections use the same commit as the runtime inbox.
// No worker ID is a task identifier. A redraw cannot advance the cursor.
type progressLog struct {
	c.Flow
	Events []c.Event         `json:"events"`
	Ops    map[string]string `json:"ops,omitempty"`
}

func (g *progressLog) emit(ev c.Event) {
	g.Seq++
	ev.Seq = g.Seq
	ev.TaskID = g.TaskID
	g.Events = append(g.Events, ev)
	if len(g.Events) > 128 {
		g.Events = g.Events[len(g.Events)-128:]
	}
	g.Updated = time.Now().UnixMilli()
}
func terminal(s string) bool { return s == "completed" || s == "cancelled" || s == "failed" }
func (e *Engine) updateFlow(id, phase string, round int, work []Responsibility, attempt string) {
	if id == "" {
		return
	}
	if e.state.Flows == nil {
		e.state.Flows = map[string]*progressLog{}
	}
	g := e.state.Flows[id]
	if g == nil {
		g = &progressLog{}
		g.TaskID = id
		e.state.Flows[id] = g
	}
	links := map[string][]string{}
	workers := map[string]string{}
	var steps []c.Event
	for _, w := range work {
		state := phase
		req := w.Request
		if req == "" {
			req = attempt
		}
		if w.ID == "dispatch" {
			state = "completed"
			if phase == "queued" {
				state = "running"
			}
		} else if w.ID == "result" {
			if !terminal(phase) {
				state = "queued"
			}
		} else if !terminal(phase) && phase != "paused" && w.ID != "task" {
			state = "queued"
			switch w.ID {
			case "plan", "contract", "tests":
				if round > 0 {
					state = "completed"
				} else {
					state = phase
				}
			case "review":
				if phase == "review" || phase == "verify" || phase == "waiting" {
					state = phase
				}
			case "ruling", "report":
				state = "completed"
				if phase == "conflict" {
					state = phase
				}
			default:
				if a := e.owner().axon(w.Worker); a != nil && a.Request == w.Request && a.Relay == id {
					state = a.Status
				}
			}
		}
		workers[w.ID] = w.Worker
		links[w.ID] = slices.Clone(w.Depends)
		steps = append(steps, c.Event{TaskID: id, StepID: w.ID, AttemptID: req, State: state, Kind: "step"})
	}
	changePlan := !reflect.DeepEqual(links, g.Links) || !reflect.DeepEqual(workers, g.Workers) || round != g.Round
	if !changePlan && phase == g.Phase && reflect.DeepEqual(steps, g.Steps) {
		return
	}
	if changePlan {
		g.PlanVersion++
	}
	g.Links = links
	g.Workers = workers
	g.Revision++
	g.Round = round
	g.Phase = phase
	g.emit(c.Event{Kind: "phase", State: phase, AttemptID: attempt})
	for _, s := range steps {
		if changePlan || !slices.ContainsFunc(g.Steps, func(o c.Event) bool { return reflect.DeepEqual(o, s) }) {
			g.emit(s)
		}
	}
	g.Steps = steps
}
func (e *Engine) syncFlows() {
	if len(e.state.Sessions) == 0 {
		return
	}
	for _, a := range e.owner().Axons {
		if a.Relay != "" || a.Request == "" || a.Status == "reserved" || a.Local {
			continue
		}
		attempt := fmt.Sprintf("%s.%d", a.Request, a.Epoch)
		e.updateFlow(a.Request, a.Status, 1, []Responsibility{
			{ID: "dispatch", Worker: "Manager", Request: attempt},
			{ID: "task", Worker: a.ID, Request: attempt, Depends: []string{"dispatch"}},
			{ID: "result", Worker: "Rhyax", Request: attempt, Depends: []string{"task"}},
		}, attempt)
	}
	for _, t := range e.state.Timers {
		r := t.Relay
		if r == nil {
			continue
		}
		phase := r.Phase
		work := []Responsibility{{ID: "task", Worker: r.Owner}}
		if r.Team != nil {
			if len(r.Team.Work) > 0 {
				work = r.Team.Work
			}
			if r.Team.Pending != nil {
				phase = "conflict"
			}
		}
		if r.Paused {
			phase = "paused"
		}
		e.updateFlow(t.ID, phase, r.Round, work, fmt.Sprintf("%s.%d.%d", t.ID, r.Round, r.Epoch))
	}
	if len(e.state.Flows) > 72 {
		var old []*progressLog
		for _, g := range e.state.Flows {
			if terminal(g.Phase) {
				old = append(old, g)
			}
		}
		slices.SortFunc(old, func(a, b *progressLog) int { return int(a.Updated - b.Updated) })
		for _, g := range old {
			if len(e.state.Flows) <= 72 {
				break
			}
			delete(e.state.Flows, g.TaskID)
		}
	}
}
func (e *Engine) endFlow(t *Timer, title string) {
	if g := e.state.Flows[t.ID]; g != nil {
		phase := "failed"
		if title == "持续任务已完成" {
			phase = "completed"
		} else if strings.Contains(title, "停止") {
			phase = "cancelled"
		}
		g.Phase = phase
		g.Revision++
		for i, s := range g.Steps {
			if !terminal(s.State) {
				g.Steps[i].State = phase
				g.emit(g.Steps[i])
			}
		}
		g.emit(c.Event{Kind: "phase", State: phase})
	}
}

type flowStore struct {
	e    *Engine
	node string
}

func (e *Engine) TaskStore(node string) c.FlowStore { return flowStore{e, node} }
func (s flowStore) access(ctx context.Context, p c.Principal, id string) (*progressLog, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if s.node == "" || p.Node != s.node || p.Audience != "owner" || p.Subject == "" || p.TaskID != id || id == "" {
		return nil, c.ErrDenied
	}
	g := s.e.state.Flows[id]
	if g == nil {
		return nil, c.ErrNotFound
	}
	return g, nil
}
func cloneFlow(f c.Flow) c.Flow {
	b, _ := json.Marshal(f)
	var dst c.Flow
	_ = json.Unmarshal(b, &dst)
	return dst
}
func (s flowStore) Flow(ctx context.Context, p c.Principal, id string) (c.Flow, error) {
	s.e.mu.Lock()
	defer s.e.mu.Unlock()
	g, err := s.access(ctx, p, id)
	if err != nil {
		return c.Flow{}, err
	}
	return cloneFlow(g.Flow), nil
}
func (s flowStore) Snapshot(ctx context.Context, p c.Principal, id string) (c.Snapshot, error) {
	f, err := s.Flow(ctx, p, id)
	return f.Snapshot, err
}
func (s flowStore) After(ctx context.Context, p c.Principal, id string, seq uint64) ([]c.Event, error) {
	s.e.mu.Lock()
	defer s.e.mu.Unlock()
	g, err := s.access(ctx, p, id)
	if err != nil {
		return nil, err
	}
	if seq > g.Seq || seq < g.Seq-uint64(len(g.Events)) {
		return nil, c.ErrGap
	}
	return slices.Clone(g.Events[len(g.Events)-int(g.Seq-seq):]), nil
}
func (s flowStore) Commit(ctx context.Context, p c.Principal, i c.Intent) (c.Snapshot, error) {
	e := s.e
	e.mu.Lock()
	defer e.mu.Unlock()
	g, err := s.access(ctx, p, i.TaskID)
	if err != nil {
		return c.Snapshot{}, err
	}
	if e.stopped {
		return c.Snapshot{}, c.ErrDisabled
	}
	if i.Kind != "note" && i.Kind != "mark" && i.Kind != "guide" {
		return c.Snapshot{}, c.ErrUnsupported
	}
	var body string
	if len(i.Data) > 8192 || json.Unmarshal(i.Data, &body) != nil || strings.TrimSpace(body) == "" || utf8.RuneCountInString(body) > 1000 || i.OperationID == "" || len(i.OperationID) > 128 {
		return c.Snapshot{}, c.ErrInvalid
	}
	op := p.Subject + "\x00" + i.OperationID
	b, _ := json.Marshal(i)
	digest := fmt.Sprintf("%x", sha256.Sum256(b))
	if prev, ok := g.Ops[op]; ok {
		if prev != digest {
			return c.Snapshot{}, c.ErrConflict
		}
		return cloneFlow(g.Flow).Snapshot, nil
	}
	if g.Revision != i.ExpectedRevision || g.PlanVersion != i.PlanVersion || len(g.Marks) >= 128 || !slices.ContainsFunc(g.Steps, func(s c.Event) bool { return s.StepID == i.StepID && s.AttemptID == i.AttemptID }) {
		return c.Snapshot{}, c.ErrConflict
	}
	if i.Kind == "guide" {
		if terminal(g.Phase) {
			return c.Snapshot{}, c.ErrConflict
		}
		m := e.state.message(e.owner(), "user", body)
		if strings.HasPrefix(p.Subject, "peer/") {
			m.Text = "【" + p.Subject + " · " + i.StepID + "】" + body
			m.Reviewed = true
		}
		if err = e.deliver(e.owner(), i.TaskID, m); err != nil {
			e.rollback()
			return c.Snapshot{}, err
		}
	}
	if g.Ops == nil {
		g.Ops = map[string]string{}
	}
	g.Ops[op] = digest
	g.Marks = append(g.Marks, c.Mark{Kind: i.Kind, StepID: i.StepID, AttemptID: i.AttemptID, Author: p.Subject, Text: workspace.Redact(body), At: time.Now().UnixMilli()})
	g.emit(c.Event{StepID: i.StepID, AttemptID: i.AttemptID, Kind: i.Kind, State: g.Phase})
	g.Revision++
	if err = e.schedule(); err != nil {
		return c.Snapshot{}, err
	}
	return cloneFlow(g.Flow).Snapshot, nil
}
func (s flowStore) Recorded(ctx context.Context, p c.Principal, op string) bool {
	s.e.mu.Lock()
	defer s.e.mu.Unlock()
	g, err := s.access(ctx, p, p.TaskID)
	if err != nil {
		return false
	}
	return g.Ops[p.Subject+"\x00"+op] != ""
}
func (e *Engine) Flows() []c.Flow {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []c.Flow
	for _, g := range e.state.Flows {
		out = append(out, cloneFlow(g.Flow))
	}
	slices.SortFunc(out, func(a, b c.Flow) int { return int(b.Updated - a.Updated) })
	return out
}
