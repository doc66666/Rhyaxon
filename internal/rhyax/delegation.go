package rhyax

import (
	"context"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/pool"
	"slices"
	"time"
)

// The host chooses the scope. A remote instruction never selects a local
// conversation, worker ID, shell privilege or a historical branch.
type delegation struct {
	lane               *PlanLane
	ctx                context.Context
	role, system, body string
	delivery           bool
	project            *ProjectTurn
	operation          func(context.Context) (string, error)
	tools              *DelegatedTools
	submitted          time.Time
	reply              chan PlanReply
	updates            []string
	stop               func() bool
}
type delegationPool struct {
	queue   []*delegation
	workers []managedSlot
	stats   DelegationStats
}
type managedSlot struct {
	slot
	last  time.Time
	epoch int
}
type DelegationStats struct {
	Created, Reused, Completed, Failed, Waiting, Running int
}

func (e *Engine) Delegations() DelegationStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	stats := e.delegates.stats
	stats.Waiting = len(e.delegates.queue)
	stats.Running = e.planSlots
	return stats
}

// No context is retained in a reusable slot. The grant-local lane owns the
// history, even when another eligible worker resumes it.
func (m Manager) reserve(e *Engine, x *Session, choices []pool.Version, scene string) (assignment, error) {
	p := &e.delegates
	now := time.Now()
	p.workers = slices.DeleteFunc(p.workers, func(w managedSlot) bool { return w.Idle && now.Sub(w.last) >= 24*time.Hour })
	slots := make([]slot, len(p.workers))
	for i, w := range p.workers {
		slots[i] = w.slot
	}
	d, err := m.assign(slots, choices, "")
	if err != nil {
		return d, err
	}
	// Reuse the most recently matching scene if there is no local parent.
	if len(choices) == 0 {
		var latest time.Time
		for _, w := range p.workers {
			if w.Idle && w.Scene == scene && w.last.After(latest) {
				d.Actor = w.ID
				latest = w.last
			}
		}
	}
	d.Scene = scene
	if d.Actor == "" {
		d.Actor = e.state.id("A")
		p.workers = append(p.workers, managedSlot{slot: slot{ID: d.Actor}})
		p.stats.Created++
	} else {
		p.stats.Reused++
	}
	for i := range p.workers {
		w := &p.workers[i]
		if w.ID == d.Actor {
			x.Axons = []*Axon{{ID: w.ID, Epoch: w.epoch}}
			w.Scene, w.Idle, w.epoch = scene, false, w.epoch+1
			break
		}
	}
	return d, nil
}
func (e *Engine) releaseDelegate(id string, err error) {
	p := &e.delegates
	for i := range p.workers {
		if p.workers[i].ID == id {
			p.workers[i].Idle = true
			p.workers[i].last = time.Now()
			break
		}
	}
	if err == nil {
		p.stats.Completed++
	} else {
		p.stats.Failed++
	}
}

// A queued request holds no inference slot. Cancellation completes its
// receipt and never executes the operation after its deadline.
func (q *delegation) fail(err error) {
	q.lane.pending = nil
	q.stop()
	q.reply <- PlanReply{Err: err}
	close(q.reply)
}
func (e *Engine) drainDelegations() {
	p := &e.delegates
	for i := 0; i < len(p.queue); {
		q := p.queue[i]
		err := q.ctx.Err()
		if e.stopped || q.lane.closed {
			err = context.Canceled
		}
		if err == nil && (e.freeLocked() < 1 || i != 0) {
			i++
			continue
		}
		p.queue = slices.Delete(p.queue, i, i+1)
		if err == nil {
			err = q.lane.launchLocked(q)
		}
		if err != nil {
			q.fail(err)
		}
	}
}

// BeginInputs reserves only the inbox while a peer fetch is in flight.
// submit atomically moves those amendments into the actual request.
func (l *PlanLane) BeginInputs(ctx context.Context) (func(), error) {
	e := l.e
	e.mu.Lock()
	defer e.mu.Unlock()
	if l.closed || e.stopped || l.active != nil || l.pending != nil || l.preparing != nil || ctx.Err() != nil {
		return nil, c.ErrConflict
	}
	inbox := &delegation{ctx: ctx}
	l.preparing = inbox
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if l.preparing == inbox {
			l.preparing = nil
		}
	}, nil
}
func (l *PlanLane) submit(q *delegation) (<-chan PlanReply, error) {
	e := l.e
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := q.ctx.Err(); err != nil {
		return nil, err
	}
	if l.closed || e.stopped || l.active != nil || l.pending != nil {
		return nil, c.ErrConflict
	}
	if preparing := l.preparing; preparing != nil {
		if preparing.ctx.Err() != nil || q.operation != nil {
			return nil, c.ErrConflict
		}
		q.updates = preparing.updates
		l.preparing = nil
	}
	q.lane = l
	q.submitted = time.Now()
	q.reply = make(chan PlanReply, 1)
	l.pending = q
	q.stop = context.AfterFunc(q.ctx, func() { e.mu.Lock(); defer e.mu.Unlock(); e.drainDelegations() })
	e.delegates.queue = append(e.delegates.queue, q)
	e.drainDelegations()
	return q.reply, nil
}

// Typed evidence reads are scheduled by the same manager without invoking
// a model or exposing the host's general-purpose tools.
func (l *PlanLane) StartRead(ctx context.Context, read func(context.Context) (string, error)) (<-chan PlanReply, error) {
	if read == nil {
		return nil, c.ErrInvalid
	}
	return l.submit(&delegation{ctx: ctx, role: "delegate", body: "evidence", operation: read})
}
