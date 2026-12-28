package bridge

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/redact"
)

// ReadGrant is supplied only by the trusted host after local approval.
// A zero expiry is reserved for local owner bindings tied to this process.
type ReadGrant struct {
	Principal            c.Principal
	Provider, Capability string
	Version              uint32
	ExpiresAt            time.Time
	ViewOnly             bool
}

type readKey struct {
	principal      c.Principal
	provider, name string
	version        uint32
}

type binding struct {
	grant    ReadGrant
	impl     c.Provider
	lifetime context.Context
	cancel   context.CancelFunc
}

// ReadCatalog exposes no management methods through contracts.Catalog.
// Registrations live in memory. Never hold mu across a provider call.
type ReadCatalog struct {
	mu       sync.Mutex
	bindings map[readKey]*binding
}

var _ c.Catalog = (*ReadCatalog)(nil)

// Mount binds one exact identity, task and read capability. An old unmount
// closure cannot cancel a later registration under the same key.
func (d *ReadCatalog) Mount(g ReadGrant, p c.Provider) (func(), error) {
	if p == nil || !c.ValidPrincipal(g.Principal) || strings.TrimSpace(g.Provider) == "" || strings.TrimSpace(g.Capability) == "" || g.Version == 0 {
		return nil, c.ErrInvalid
	}
	if g.ExpiresAt.IsZero() && g.Principal.Audience != "owner" || !g.ExpiresAt.IsZero() && !g.ExpiresAt.After(time.Now()) {
		return nil, c.ErrDenied
	}
	k := readKey{g.Principal, g.Provider, g.Capability, g.Version}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.bindings == nil {
		d.bindings = make(map[readKey]*binding)
	}
	if b := d.bindings[k]; b != nil && b.live() {
		return nil, c.ErrConflict
	}
	b := &binding{grant: g, impl: p}
	if g.ExpiresAt.IsZero() {
		b.lifetime, b.cancel = context.WithCancel(context.Background())
	} else {
		b.lifetime, b.cancel = context.WithDeadline(context.Background(), g.ExpiresAt)
	}
	d.bindings[k] = b
	remove := func() {
		d.mu.Lock()
		if d.bindings[k] == b {
			delete(d.bindings, k)
		}
		d.mu.Unlock()
	}
	context.AfterFunc(b.lifetime, remove)
	return func() { b.cancel(); remove() }, nil
}

func (b *binding) live() bool {
	return b.lifetime.Err() == nil && (b.grant.ExpiresAt.IsZero() || time.Now().Before(b.grant.ExpiresAt))
}

func (b *binding) lookup(ctx context.Context) (c.Capability, error) {
	g := b.grant
	if !b.live() {
		return c.Capability{}, c.ErrDenied
	}
	items, err := b.impl.List(ctx, g.Principal)
	if !b.live() {
		return c.Capability{}, c.ErrDenied
	}
	if err != nil {
		return c.Capability{}, err
	}
	var found c.Capability
	for _, v := range items {
		if v.Provider != g.Provider || v.Name != g.Capability || v.Version != g.Version {
			continue
		}
		if found.Name != "" {
			return c.Capability{}, c.ErrConflict
		}
		if v.Kind != "read" {
			return c.Capability{}, c.ErrDenied
		}
		end := g.ExpiresAt
		if v.ExpiresAt != nil {
			if !v.ExpiresAt.After(time.Now()) {
				return c.Capability{}, c.ErrDenied
			}
			if end.IsZero() || v.ExpiresAt.Before(end) {
				end = *v.ExpiresAt
			}
		}
		if !end.IsZero() {
			v.ExpiresAt = &end
		}
		v.ViewOnly = v.ViewOnly || g.ViewOnly
		v.InputSchema = bytes.Clone(v.InputSchema)
		v.OutputSchema = bytes.Clone(v.OutputSchema)
		found = v
	}
	if found.Name == "" {
		return c.Capability{}, c.ErrDenied
	}
	return found, ctx.Err()
}

func (d *ReadCatalog) List(ctx context.Context, p c.Principal) ([]c.Capability, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	var bindings []*binding
	for k, b := range d.bindings {
		if k.principal == p {
			bindings = append(bindings, b)
		}
	}
	d.mu.Unlock()
	// A failed module cannot hide unrelated capabilities.
	type visible struct {
		b    *binding
		item c.Capability
	}
	var candidates []visible
	for _, b := range bindings {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		call, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(b.lifetime, cancel)
		item, err := b.lookup(call)
		stop()
		cancel()
		if err == nil {
			candidates = append(candidates, visible{b, item})
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := []c.Capability{}
	for _, v := range candidates {
		if v.b.live() && (v.item.ExpiresAt == nil || time.Now().Before(*v.item.ExpiresAt)) {
			out = append(out, v.item)
		}
	}
	slices.SortFunc(out, func(a, b c.Capability) int {
		return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Version, b.Version))
	})
	return out, nil
}

func (d *ReadCatalog) Propose(ctx context.Context, p c.Principal, r c.Request) (c.Proposal, error) {
	if err := ctx.Err(); err != nil {
		return c.Proposal{}, err
	}
	if err := c.ValidateLocalRead(p, r, time.Now()); err != nil {
		return c.Proposal{}, err
	}
	d.mu.Lock()
	b := d.bindings[readKey{p, r.Provider, r.Capability, r.CapabilityVersion}]
	d.mu.Unlock()
	if b == nil || b.grant.ViewOnly || !b.live() {
		return c.Proposal{}, c.ErrDenied
	}
	call, cancel := context.WithDeadline(ctx, r.ExpiresAt)
	defer cancel()
	stop := context.AfterFunc(b.lifetime, cancel)
	defer stop()
	item, err := b.lookup(call)
	if err != nil {
		return c.Proposal{}, err
	}
	if item.ViewOnly {
		return c.Proposal{}, c.ErrDenied
	}
	if !item.Online {
		return c.Proposal{}, c.ErrOffline
	}
	if item.ExpiresAt != nil {
		limited, done := context.WithDeadline(call, *item.ExpiresAt)
		defer done()
		call = limited
	}
	if !b.live() || call.Err() != nil {
		return c.Proposal{}, c.ErrDenied
	}
	r.Arguments = bytes.Clone(r.Arguments)
	result, err := b.impl.Invoke(call, p, r)
	if err := ctx.Err(); err != nil {
		return c.Proposal{}, err
	}
	if !b.live() || !r.ExpiresAt.After(time.Now()) {
		return c.Proposal{}, c.ErrDenied
	}
	if err != nil {
		return c.Proposal{}, err
	}
	// Re-read the provider's current view after a slow operation. Revocation,
	// replacement and disconnect invalidate even a successful provider response.
	current, err := b.lookup(call)
	if err != nil {
		return c.Proposal{}, err
	}
	if !current.Online {
		return c.Proposal{}, c.ErrOffline
	}
	if current.ViewOnly || current.Scope != item.Scope {
		return c.Proposal{}, c.ErrDenied
	}
	raw, err := json.Marshal(result)
	if err != nil || len(raw) > 800<<10 {
		return c.Proposal{}, c.ErrInvalid
	}
	// Reject the whole projection rather than changing a cited quotation or
	// silently rewriting a typed measurement. Providers still own filtering.
	if redact.Credential.Match(raw) {
		return c.Proposal{}, c.ErrDenied
	}
	now := time.Now()
	if !b.live() || !r.ExpiresAt.After(now) || item.ExpiresAt != nil && !now.Before(*item.ExpiresAt) || current.ExpiresAt != nil && !now.Before(*current.ExpiresAt) {
		return c.Proposal{}, c.ErrDenied
	}
	if err := call.Err(); err != nil {
		return c.Proposal{}, err
	}
	return c.Proposal{Result: &result}, nil
}
