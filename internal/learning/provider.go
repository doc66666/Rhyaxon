package learning

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/doc66666/Rhyaxon/internal/contracts"
)

// Provider exposes the single read-only capability learning.search to the
// host's catalog. It never approves sharing or performs external actions.
type Provider struct {
	store   *Store
	version uint32
}

var _ contracts.Provider = (*Provider)(nil)

// NewProvider wraps a store for the v1 catalog. The host constructs the
// Principal from the authenticated connection; the provider only reads it.
func NewProvider(s *Store) *Provider {
	return &Provider{store: s, version: contracts.Version}
}

// List returns the capability only for the collection owner's owner view. An
// unauthorized or empty principal sees no entries (the contract's "invisible
// subject has no catalog entry" rule), not an error.
func (p *Provider) List(ctx context.Context, who contracts.Principal) ([]contracts.Capability, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p == nil || p.store == nil {
		return nil, contracts.ErrDisabled
	}
	if err := p.store.authorize(who); err != nil {
		if errors.Is(err, contracts.ErrDenied) {
			return nil, nil
		}
		return nil, err
	}
	return []contracts.Capability{{
		Name:        CapabilityName,
		Provider:    ProviderName,
		Version:     p.version,
		Kind:        "read",
		Scope:       "project",
		Online:      true,
		InputSchema: json.RawMessage(`{"type":"object","required":["collection","current","text"],"properties":{"collection":{"type":"string"},"current":{"type":"string"},"compare":{"type":"array","items":{"type":"string"}},"text":{"type":"string"},"passage":{"type":"boolean"}},"additionalProperties":false}`),
	}}, nil
}

// Invoke validates the request shape and the authenticated principal, decodes
// SearchQuery from Arguments and returns only citations. Unauthorized callers
// receive contracts.ErrDenied and no data.
func (p *Provider) Invoke(ctx context.Context, who contracts.Principal, r contracts.Request) (contracts.Result, error) {
	if err := ctx.Err(); err != nil {
		return contracts.Result{}, err
	}
	if p == nil || p.store == nil {
		return contracts.Result{}, contracts.ErrDisabled
	}
	if err := p.store.authorize(who); err != nil {
		return contracts.Result{}, contracts.ErrDenied
	}
	if err := contracts.ValidateLocalRead(who, r, time.Now()); err != nil {
		return contracts.Result{}, err
	}
	if r.Provider != ProviderName || r.Capability != CapabilityName || r.CapabilityVersion != p.version {
		return contracts.Result{}, contracts.ErrUnsupported
	}
	if len(r.Arguments) == 0 {
		return contracts.Result{}, contracts.ErrInvalid
	}
	var q contracts.SearchQuery
	dec := json.NewDecoder(bytes.NewReader(r.Arguments))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&q); err != nil {
		return contracts.Result{}, contracts.ErrInvalid
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return contracts.Result{}, contracts.ErrInvalid
	}
	sources, err := p.store.Search(ctx, who, q)
	if err != nil {
		return contracts.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return contracts.Result{}, err
	}
	if !r.ExpiresAt.After(time.Now()) {
		return contracts.Result{}, contracts.ErrDenied
	}
	return contracts.Result{Sources: sources}, nil
}
