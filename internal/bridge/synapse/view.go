// Package synapse integrates the offline P2 index with the P1 ranking port.
// A view is deliberately process-local. It never subscribes, publishes or
// connects on its own. A signed index is not a permission to use its contents.
package synapse

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"slices"
	"strings"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ms "github.com/doc66666/Rhyaxon/internal/mesh/memorysync"
	"github.com/doc66666/Rhyaxon/internal/redact"
)

// Use and Grant are host-side data, not decoded from a model or peer.
type Use struct {
	Principal        c.Principal
	Scope            ms.Scope
	Project, Purpose string
}

type Grant struct {
	Use
	MemoryID  string
	Version   uint64
	Reference string
	ExpiresAt time.Time
}

// View is scoped to a single authenticated source and a single recipient.
// Until recipient-bound records are agreed, only same-owner direct sync is enabled.
type View struct {
	mu        sync.Mutex
	state     *ms.SyncState
	recipient c.Principal
	key       ed25519.PublicKey
	now       func() time.Time
	ready     bool
	latest    map[string]uint64
	visible   map[string]uint64
	grants    map[string]Grant
}

// New accepts the identity and pinned key from an authenticated local trust
// record. They must never come from the index itself.
func New(sourceNode, sourceSubject string, pinned ed25519.PublicKey, recipient c.Principal, now func() time.Time) (*View, error) {
	if !c.ValidPrincipal(recipient) || recipient.Audience != "owner" || recipient.Node == sourceNode || sourceSubject != recipient.Subject {
		return nil, c.ErrDenied
	}
	state, err := ms.NewSyncState(sourceNode, pinned)
	if err != nil {
		return nil, err
	}
	if now == nil {
		now = time.Now
	}
	return &View{
		state: state, key: bytes.Clone(pinned), recipient: recipient, now: now,
		latest: map[string]uint64{}, grants: map[string]Grant{},
	}, nil
}

// Disconnect invalidates all outstanding handles. A reconnect must first
// install revocations and a complete index, then obtain fresh approvals.
func (v *View) Disconnect() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ready = false
	clear(v.grants)
}

// Apply accepts only a complete, single-page snapshot from this source.
// A missing or rejected snapshot leaves the entire view unavailable.
func (v *View) Apply(r ms.ResyncResponse) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ready = false
	if r.RequesterNode != v.recipient.Node || r.SourceNode != v.state.SourceNode() || r.Revocation == nil || r.Revocation.SourceSubject != v.recipient.Subject {
		return c.ErrDenied
	}
	if !r.Index.Complete {
		return c.ErrGap
	}
	for _, i := range r.Index.Entries {
		if i.Entry.SourceSubject != v.recipient.Subject {
			return c.ErrDenied
		}
	}
	if _, err := v.state.ApplyResync(r, v.now()); err != nil {
		return err
	}
	// Never resurrect an older revision after a newer one expires or is revoked.
	present := make(map[string]uint64)
	for _, s := range r.Index.Entries {
		e := s.Entry
		v.latest[e.MemoryID] = max(v.latest[e.MemoryID], e.Version)
		present[e.MemoryID] = max(present[e.MemoryID], e.Version)
	}
	v.visible = present
	v.ready = true
	for handle, g := range v.grants {
		if _, ok := v.current(g); !ok {
			delete(v.grants, handle)
		}
	}
	return nil
}

// current runs under mu. Version identity, grant and source state must still
// agree even when an access was previously selected by the local ranker.
func (v *View) current(g Grant) (ms.MemoryEntry, bool) {
	now := v.now()
	if !v.ready || g.Principal != v.recipient || !now.Before(g.ExpiresAt) || v.latest[g.MemoryID] != g.Version || v.visible[g.MemoryID] != g.Version {
		return ms.MemoryEntry{}, false
	}
	item, ok := v.state.Entry(g.MemoryID, g.Version)
	e := item.Entry
	if !ok || e.Scope != g.Scope || e.ValidateAt(now) != nil {
		return ms.MemoryEntry{}, false
	}
	return e, true
}

// Allow binds one approved revision. The opaque handle contains neither the
// source locator nor the grant reference. Never pass Reference to the ranker.
func (v *View) Allow(g Grant) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if strings.TrimSpace(g.Reference) == "" || strings.TrimSpace(g.Purpose) == "" || g.Version == 0 {
		return "", c.ErrInvalid
	}
	switch g.Scope.Kind {
	case ms.ScopeUser:
		if g.Scope.ID != v.recipient.Subject {
			return "", c.ErrDenied
		}
	case ms.ScopeProject:
		if g.Scope.ID != g.Project {
			return "", c.ErrDenied
		}
	case ms.ScopeTask:
		if g.Scope.ID != v.recipient.TaskID {
			return "", c.ErrDenied
		}
	default:
		return "", c.ErrInvalid
	}
	if _, ok := v.current(g); !ok {
		return "", c.ErrDenied
	}
	for h, old := range v.grants {
		if !v.now().Before(old.ExpiresAt) {
			delete(v.grants, h)
			continue
		}
		if old.Use == g.Use && old.MemoryID == g.MemoryID {
			if old == g {
				return h, nil
			}
			return "", c.ErrConflict
		}
	}
	h := rand.Text()
	v.grants[h] = g
	return h, nil
}

func (v *View) Revoke(handle string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.grants, handle)
}

func (v *View) candidates(u Use) []c.MemoryCandidate {
	v.mu.Lock()
	defer v.mu.Unlock()
	var out []c.MemoryCandidate
	for h, g := range v.grants {
		if g.Use != u {
			continue
		}
		e, ok := v.current(g)
		if !ok {
			continue
		}
		for i, s := range e.Tags {
			e.Tags[i] = redact.Text(s)
		}
		out = append(out, c.MemoryCandidate{Revision: h, Title: redact.Text(e.Title), Tags: e.Tags, UpdatedUnixNano: e.IssuedAt.UnixNano()})
	}
	return out
}

// Rank supplies only the approved metadata. No lock is held while waiting on
// the plugin. Failure never triggers an unrestricted search.
func (v *View) Rank(ctx context.Context, u Use, text string, limit int, ranker c.MemoryRetriever) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, nil
	}
	allowed := v.candidates(u)
	if len(allowed) == 0 {
		return nil, nil
	}
	if ranker == nil {
		return nil, c.ErrDisabled
	}
	ids := map[string]bool{}
	for _, a := range allowed {
		ids[a.Revision] = true
	}
	// Deterministic input even if a plugin uses stable sorting on equal scores.
	slices.SortFunc(allowed, func(a, b c.MemoryCandidate) int { return strings.Compare(a.Revision, b.Revision) })
	ranked, err := ranker.Rank(ctx, c.MemoryQuery{Scope: u.Scope.Kind + "/" + u.Scope.ID, Text: redact.Text(text), Allowed: allowed, Limit: limit})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if len(ranked) > limit {
		return nil, c.ErrInvalid
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, id := range ranked {
		if !ids[id] {
			return nil, c.ErrInvalid
		}
		delete(ids, id)
		if _, ok := v.current(v.grants[id]); !ok {
			return nil, c.ErrDenied
		}
	}
	return slices.Clone(ranked), nil
}

type Fetch func(context.Context, ms.FetchRequest) (ms.FetchResponse, error)

// Load rechecks the exact use before fetching and again before releasing bytes.
// The fetch adapter is supplied by the host, never by the ranker.
func (v *View) Load(ctx context.Context, u Use, id string, fetch Fetch) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	v.mu.Lock()
	g := v.grants[id]
	e, ok := v.current(g)
	v.mu.Unlock()
	if !ok || g.Use != u {
		return nil, c.ErrDenied
	}
	if fetch == nil {
		return nil, c.ErrDisabled
	}
	until := g.ExpiresAt
	if e.ExpiresAt.Before(until) {
		until = e.ExpiresAt
	}
	req := ms.FetchRequest{
		ProtocolVersion: ms.ProtocolVersion, RequestID: rand.Text(),
		RequesterNode: u.Principal.Node, RequesterSubject: u.Principal.Subject,
		SourceNode: e.SourceNode, Scope: e.Scope, MemoryID: e.MemoryID, Version: e.Version,
		Purpose: g.Purpose, GrantRef: g.Reference, ExpiresAt: until,
	}
	if err := req.ValidateAt(v.now()); err != nil {
		return nil, err
	}
	call, cancel := context.WithTimeout(ctx, until.Sub(v.now()))
	defer cancel()
	resp, err := fetch(call, req)
	if call.Err() != nil {
		return nil, call.Err()
	}
	if err != nil {
		return nil, err
	}
	if err := ms.VerifyFetchResponse(resp, v.key, req, v.now()); err != nil {
		return nil, err
	}
	if resp.SourceSubject != e.SourceSubject || resp.ContentType != e.ContentType || int64(len(resp.Data)) != e.Bytes || resp.Digest != e.Digest {
		return nil, c.ErrConflict
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := call.Err(); err != nil {
		return nil, err
	}
	if _, ok := v.current(v.grants[id]); !ok || !v.now().Before(resp.ExpiresAt) {
		return nil, c.ErrDenied
	}
	return bytes.Clone(resp.Data), nil
}
