package devices

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const callLimit = 5 * time.Second
const inputSchema = `{"type":"object","properties":{"device":{"type":"string"}},"required":["device"],"additionalProperties":false}`

const outputSchema = `{"type":"object","required":["device","source","sample_id","elapsed_s","value","unit","quality","revision"],"properties":{"device":{"type":"string"},"source":{"const":"simulated"},"sample_id":{"type":"string","minLength":1,"maxLength":64},"elapsed_s":{"type":"integer","minimum":0},"value":{"type":["number","null"]},"unit":{"const":"°C"},"quality":{"enum":["valid","missing"]},"revision":{"type":"integer","minimum":1},"sampledAt":{"type":"string","format":"date-time"}},"additionalProperties":false}`

// Probe is bound to one host-approved simulator and one authenticated local task.
// Its management methods are for the host, outside the model's capability catalog.
type Probe struct {
	mu              sync.RWMutex
	id              string
	command         Command
	owner           c.Principal
	viewers         map[c.Principal]time.Time
	now             func() time.Time
	online, revoked bool
	generation      uint64
}

var _ c.Provider = (*Probe)(nil)

func Register(ctx context.Context, id string, owner c.Principal, command Command, now func() time.Time) (*Probe, error) {
	if id == "" || !complete(owner) {
		return nil, c.ErrInvalid
	}
	if now == nil {
		now = time.Now
	}
	command.Args = append([]string(nil), command.Args...)
	p := &Probe{id: id, owner: owner, command: command, now: now, viewers: make(map[c.Principal]time.Time)}
	if err := p.Reconnect(ctx); err != nil {
		return nil, err
	}
	return p, nil
}

func complete(p c.Principal) bool {
	return p.Subject != "" && p.Node != "" && p.TaskID != "" && p.Audience != ""
}

func (p *Probe) ShareView(viewer c.Principal, until time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.revoked {
		return c.ErrDenied
	}
	if !complete(viewer) || viewer.TaskID != p.owner.TaskID || !until.After(p.now()) {
		return c.ErrInvalid
	}
	p.viewers[viewer] = until
	return nil
}

func (p *Probe) RevokeView(viewer c.Principal) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.viewers, viewer)
}

func (p *Probe) Disconnect() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.generation++
	p.online = false
}

func (p *Probe) Revoke() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.revoked = true
	p.online = false
	p.generation++
	clear(p.viewers)
}

func (p *Probe) Reconnect(ctx context.Context) error {
	p.mu.RLock()
	gen, revoked := p.generation, p.revoked
	p.mu.RUnlock()
	if revoked {
		return c.ErrDenied
	}
	if ctx.Err() == context.Canceled {
		return context.Canceled
	}
	ctx, cancel := context.WithTimeout(ctx, callLimit)
	defer cancel()
	_, err := p.command.run(ctx, p.id, nil)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.revoked {
		return c.ErrDenied
	}
	if gen != p.generation {
		return c.ErrConflict
	}
	// A caller withdrawing a refresh says nothing about device health.
	// Keep both the last observation and any in-flight read's generation.
	if cause := ctx.Err(); cause != nil {
		if cause == context.Canceled {
			return cause
		}
		err = cause
	}
	p.generation++
	p.online = err == nil
	return err
}

func (p *Probe) List(ctx context.Context, principal c.Principal) ([]c.Capability, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.revoked {
		return nil, nil
	}
	item := c.Capability{Name: "device.read", Provider: p.id, Version: 1, Kind: "read", Scope: "owner", InputSchema: json.RawMessage(inputSchema), OutputSchema: json.RawMessage(outputSchema), Online: p.online}
	if principal != p.owner {
		expiry, ok := p.viewers[principal]
		if !ok || !expiry.After(p.now()) {
			return nil, nil
		}
		item.ViewOnly = true
		item.ExpiresAt = &expiry
	}
	return []c.Capability{item}, nil
}

// authorize runs with the probe lock held at admission and at the final driver call.
func (p *Probe) authorize(principal c.Principal, r c.Request) error {
	if p.revoked || principal != p.owner || r.From != principal.Node || r.To != principal.Node || r.TaskID != principal.TaskID || !r.ExpiresAt.After(p.now()) {
		return c.ErrDenied
	}
	if r.ProtocolVersion != c.Version || r.CapabilityVersion != 1 || r.Capability != "device.read" || r.Provider != p.id {
		return c.ErrUnsupported
	}
	if !p.online {
		return c.ErrOffline
	}
	return nil
}

func (p *Probe) Invoke(ctx context.Context, principal c.Principal, r c.Request) (c.Result, error) {
	if err := ctx.Err(); err != nil {
		return c.Result{}, err
	}
	p.mu.RLock()
	err := p.authorize(principal, r)
	gen := p.generation
	p.mu.RUnlock()
	if err != nil {
		return c.Result{}, err
	}
	var args map[string]json.RawMessage
	var id string
	if json.Unmarshal(r.Arguments, &args) != nil || len(args) != 1 || json.Unmarshal(args["device"], &id) != nil || id != p.id || r.OperationID == "" {
		return c.Result{}, c.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, min(callLimit, r.ExpiresAt.Sub(p.now())))
	defer cancel()
	gate := func(call func() error) error {
		p.mu.RLock()
		defer p.mu.RUnlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.authorize(principal, r); err != nil {
			return err
		}
		if gen != p.generation {
			return c.ErrConflict
		}
		return call()
	}
	sample, err := p.command.run(ctx, id, gate)
	if ctx.Err() != nil {
		return c.Result{}, ctx.Err()
	}
	if err != nil {
		if errors.Is(err, c.ErrOffline) {
			p.mu.Lock()
			if gen == p.generation {
				p.online = false
				p.generation++
			}
			p.mu.Unlock()
		}
		return c.Result{}, err
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if err := p.authorize(principal, r); err != nil {
		return c.Result{}, err
	}
	if gen != p.generation {
		return c.Result{}, c.ErrConflict
	}
	data, err := json.Marshal(sample)
	if err != nil {
		return c.Result{}, c.ErrInvalid
	}
	return c.Result{Data: data}, nil
}
