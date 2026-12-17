package contracttest

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

type key struct {
	node string
	op   c.Operation
}

type entry struct {
	principal c.Principal
	digest    [32]byte
	grant     string
	expires   time.Time
	status    c.Status
}

// Executor is a concurrency-safe model of the receiver, with explicit grants.
// It counts simulated writes. It does not open files or survive a process exit.
type Executor struct {
	mu               sync.Mutex
	now              time.Time
	operations       map[key]*entry
	revoked          map[string]bool
	writes, receipts int
	next             c.Status
}

var _ c.Executor = (*Executor)(nil)

func NewExecutor(now time.Time) *Executor {
	return &Executor{now: now, operations: make(map[key]*entry), revoked: make(map[string]bool)}
}

// The digest is for equality in this test double only, not a wire signature.
func digest(r c.Request) ([32]byte, error) {
	r.MessageID = ""
	b, err := json.Marshal(r)
	return sha256.Sum256(b), err
}

// Allow installs an exact expected request before delivery, out of band.
// An existing operation cannot be rebound even after cancellation.
func (e *Executor) Allow(p c.Principal, r c.Request) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	k := key{p.Node, r.Operation()}
	if p.Node == "" || p.Subject == "" || p.Audience == "" || p.TaskID == "" || r.To == "" || r.OperationID == "" ||
		r.From != p.Node || r.TaskID != p.TaskID || r.GrantRef == "" || e.revoked[r.GrantRef] {
		return c.ErrDenied
	}
	if r.ProtocolVersion != c.Version || r.CapabilityVersion != 1 || r.Capability != "artifact.import" || r.Provider != "receiver" {
		return c.ErrUnsupported
	}
	if e.operations[k] != nil {
		return c.ErrConflict
	}
	d, err := digest(r)
	if err != nil {
		return c.ErrInvalid
	}
	e.operations[k] = &entry{principal: p, digest: d, grant: r.GrantRef, expires: r.ExpiresAt}
	return nil
}

func (e *Executor) Revoke(grant string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.revoked[grant] = true
}

func (e *Executor) Advance(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = e.now.Add(d)
}

// StopNextAt injects a delivery pause, an acceptance pause, or missing
// evidence after a write. A replay cannot advance an existing operation.
func (e *Executor) StopNextAt(s c.Status) {
	if s != c.Received && s != c.Accepted && s != c.Uncertain {
		panic("unsupported fault")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.next = s
}

func (e *Executor) Counts() (writes, receipts int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.writes, e.receipts
}

func (e *Executor) Accept(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	return e.step(ctx, p, r.Operation(), &r, false)
}

func (e *Executor) Lookup(ctx context.Context, p c.Principal, op c.Operation) (c.Receipt, error) {
	return e.step(ctx, p, op, nil, false)
}

func (e *Executor) Cancel(ctx context.Context, p c.Principal, op c.Operation) (c.Receipt, error) {
	return e.step(ctx, p, op, nil, true)
}

func (e *Executor) step(ctx context.Context, p c.Principal, op c.Operation, r *c.Request, cancel bool) (c.Receipt, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return c.Receipt{}, err
	}
	out := c.Receipt{Operation: op, TaskID: p.TaskID, Status: c.Denied}
	v := e.operations[key{p.Node, op}]
	if v == nil || v.principal != p || e.revoked[v.grant] {
		return out, nil
	}
	if r != nil {
		d, err := digest(*r)
		if err != nil || v.digest != d {
			return out, nil
		}
	}
	if !e.now.Before(v.expires) {
		out.Status = c.Expired
		return out, nil
	}
	if cancel && (v.status == "" || v.status == c.Received || v.status == c.Accepted) {
		v.status = c.Cancelled
	}
	if v.status == "" {
		if r == nil {
			return c.Receipt{}, c.ErrNotFound
		}
		v.status, e.next = e.next, ""
		if v.status == "" {
			v.status = c.Committed
			e.receipts++
		}
		if v.status == c.Committed || v.status == c.Uncertain {
			e.writes++
		}
	}
	out.Status = v.status
	return out, nil
}
