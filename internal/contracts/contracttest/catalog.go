package contracttest

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// ReadCatalog forwards local reads only. Tests may inject an actual module
// or a ReadProvider. Real policy, approval and result projection belong to 4.
type ReadCatalog struct {
	Provider c.Provider
	Now      func() time.Time
}

func (cat ReadCatalog) now() time.Time {
	if cat.Now != nil {
		return cat.Now()
	}
	return time.Now()
}

var _ c.Catalog = ReadCatalog{}

func (cat ReadCatalog) List(ctx context.Context, p c.Principal) ([]c.Capability, error) {
	if cat.Provider == nil {
		return nil, c.ErrDisabled
	}
	return cat.Provider.List(ctx, p)
}

func (cat ReadCatalog) Propose(ctx context.Context, p c.Principal, r c.Request) (c.Proposal, error) {
	if err := c.ValidateLocalRead(p, r, cat.now()); err != nil {
		return c.Proposal{}, err
	}
	items, err := cat.List(ctx, p)
	if err != nil {
		return c.Proposal{}, err
	}
	for _, item := range items {
		if item.Name != r.Capability || item.Provider != r.Provider {
			continue
		}
		if item.Version != r.CapabilityVersion {
			return c.Proposal{}, c.ErrUnsupported
		}
		if item.Kind != "read" || item.ExpiresAt != nil && !item.ExpiresAt.After(cat.now()) {
			return c.Proposal{}, c.ErrDenied
		}
		if !item.Online {
			return c.Proposal{}, c.ErrOffline
		}
		res, err := cat.Provider.Invoke(ctx, p, r)
		if err != nil {
			return c.Proposal{}, err
		}
		if !r.ExpiresAt.After(cat.now()) || item.ExpiresAt != nil && !item.ExpiresAt.After(cat.now()) {
			return c.Proposal{}, c.ErrDenied
		}
		return c.Proposal{Result: &res}, nil
	}
	return c.Proposal{}, c.ErrDenied
}

// ReadProvider returns one canned read. Configure before concurrent use.
// A viewer can see the capability without being allowed to invoke it.
type ReadProvider struct {
	Item    c.Capability
	Owner   c.Principal
	Viewer  c.Principal
	Reply   c.Result
	Revoked atomic.Bool
	Calls   atomic.Int64
}

var _ c.Provider = (*ReadProvider)(nil)

func (f *ReadProvider) List(ctx context.Context, p c.Principal) ([]c.Capability, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f.Revoked.Load() || p.Subject == "" || (p != f.Owner && p != f.Viewer) {
		return nil, nil
	}
	return []c.Capability{f.Item}, nil
}

func (f *ReadProvider) Invoke(ctx context.Context, p c.Principal, r c.Request) (c.Result, error) {
	if err := ctx.Err(); err != nil {
		return c.Result{}, err
	}
	if f.Revoked.Load() || p.Subject == "" || p != f.Owner || r.From != p.Node || r.To != p.Node || r.TaskID != p.TaskID {
		return c.Result{}, c.ErrDenied
	}
	if f.Item.Kind != "read" || r.ProtocolVersion != c.Version || r.CapabilityVersion != f.Item.Version || r.Capability != f.Item.Name || r.Provider != f.Item.Provider {
		return c.Result{}, c.ErrUnsupported
	}
	if !f.Item.Online {
		return c.Result{}, c.ErrOffline
	}
	f.Calls.Add(1)
	return f.Reply, nil
}

// ReadRequest constructs a synthetic local request. Use a new operation ID
// for each independent call. The supplied arguments must be JSON encodable.
func (l Lab) ReadRequest(name string, args any) c.Request {
	for _, item := range l.Catalog {
		if item.Name != name || item.Kind != "read" {
			continue
		}
		data, err := json.Marshal(args)
		if err != nil {
			panic(err)
		}
		return c.Request{
			ProtocolVersion: c.Version, MessageID: "m-" + name, OperationID: "op-" + name,
			TaskID: l.Owner.TaskID, StepID: "read", PlanVersion: 1, AttemptID: "a1",
			From: l.Owner.Node, To: l.Owner.Node, Provider: item.Provider, Capability: name,
			CapabilityVersion: item.Version, Arguments: data, ExpiresAt: l.Request.ExpiresAt,
		}
	}
	panic("unknown fixture read: " + name)
}
