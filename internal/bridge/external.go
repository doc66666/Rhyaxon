// Package bridge holds role 4's integration adapters. There is no listener,
// runtime hook or default executor. A zero External rejects all operations.
package bridge

import (
	"context"
	"encoding/hex"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// External checks routing and shape before handing off to a trusted executor.
// The caller authenticates the channel. The executor must check live grants,
// expiry, prior receipts, staged bytes and permissions on every operation.
type External struct {
	local    string
	executor c.Executor
}

func NewExternal(local string, executor c.Executor) External {
	return External{local: local, executor: executor}
}

var _ c.Executor = External{}

func (a External) check(ctx context.Context, p c.Principal, op c.Operation) error {
	if a.local == "" || a.executor == nil {
		return c.ErrDisabled
	}
	if p.Subject == "" || p.Node == "" || p.TaskID == "" || p.Audience == "" || op.To != a.local {
		return c.ErrDenied
	}
	if op.OperationID == "" {
		return c.ErrInvalid
	}
	return ctx.Err()
}

func (a External) Accept(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if err := a.check(ctx, p, r.Operation()); err != nil {
		return c.Receipt{}, err
	}
	if p.Node != r.From || p.TaskID != r.TaskID || r.GrantRef == "" || r.GrantRef == "fixture-only" {
		return c.Receipt{}, c.ErrDenied
	}
	if r.ProtocolVersion != c.Version || r.Provider != "receiver" || r.Capability != "artifact.import" || r.CapabilityVersion != 1 {
		return c.Receipt{}, c.ErrUnsupported
	}
	if r.StepID == "" || r.MessageID == "" || r.PlanVersion == 0 || r.AttemptID == "" || r.ExpiresAt.IsZero() ||
		len(r.Arguments) != 0 || r.Artifact == nil || r.Artifact.Ref == "" || r.Artifact.Bytes < 0 || len(r.Artifact.SHA256) != 64 {
		return c.Receipt{}, c.ErrInvalid
	}
	if _, err := hex.DecodeString(r.Artifact.SHA256); err != nil {
		return c.Receipt{}, c.ErrInvalid
	}
	return a.executor.Accept(ctx, p, r)
}

func (a External) Lookup(ctx context.Context, p c.Principal, op c.Operation) (c.Receipt, error) {
	if err := a.check(ctx, p, op); err != nil {
		return c.Receipt{}, err
	}
	return a.executor.Lookup(ctx, p, op)
}

func (a External) Cancel(ctx context.Context, p c.Principal, op c.Operation) (c.Receipt, error) {
	if err := a.check(ctx, p, op); err != nil {
		return c.Receipt{}, err
	}
	return a.executor.Cancel(ctx, p, op)
}
