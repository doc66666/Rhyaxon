package synapse_test

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge/synapse"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	ms "github.com/doc66666/Rhyaxon/internal/mesh/memorysync"
)

type rankFunc func(context.Context, c.MemoryQuery) ([]string, error)

func (f rankFunc) Rank(ctx context.Context, q c.MemoryQuery) ([]string, error) { return f(ctx, q) }

type lab struct {
	*synapse.View
	g    synapse.Grant
	now  time.Time
	key  ed25519.PrivateKey
	body []byte
}

func setup(t *testing.T) *lab {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	p := c.Principal{Node: "A/laptop", Subject: "A", TaskID: "T", Audience: "owner"}
	l := &lab{now: time.Now().UTC(), key: priv, body: []byte("example")}
	if _, err := synapse.New("B/pc", "B", pub, p, nil); !errors.Is(err, c.ErrDenied) {
		t.Fatal("cross-owner sync enabled")
	}
	l.View, err = synapse.New("A/pc", "A", pub, p, func() time.Time { return l.now })
	if err != nil {
		t.Fatal(err)
	}
	l.g = synapse.Grant{
		Use:      synapse.Use{Principal: p, Scope: ms.Scope{Kind: ms.ScopeProject, ID: "P"}, Project: "P", Purpose: "Check S3"},
		MemoryID: "mem", Version: 1, Reference: "approved", ExpiresAt: l.now.Add(time.Hour),
	}
	if err = l.Apply(l.snapshot(t, 1, false)); err != nil {
		t.Fatal(err)
	}
	return l
}
func (l *lab) snapshot(t *testing.T, version uint64, revoked bool) ms.ResyncResponse {
	t.Helper()
	rev := ms.SignedRevocationBatch{ProtocolVersion: 1, SourceNode: "A/pc", SourceSubject: "A", Epoch: 1, IssuedAt: l.now}
	if revoked {
		rev.Epoch = 2
		rev.Revoked = []ms.Revocation{{MemoryID: "mem", ThroughVersion: version}}
	}
	rev, err := ms.SignRevocationBatch(l.key, rev)
	if err != nil {
		t.Fatal(err)
	}
	index := ms.IndexPage{ProtocolVersion: 1, SourceNode: "A/pc", Complete: true, RevokeEpoch: rev.Epoch}
	for i := uint64(1); i <= version; i++ {
		e, err := ms.SignIndexEntry(l.key, ms.MemoryEntry{
			ProtocolVersion: 1, MemoryID: "mem", Version: i, Supersedes: i - 1,
			Scope: l.g.Scope, SourceNode: "A/pc", SourceSubject: "A",
			Title: fmt.Sprintf("revision %d", i), Tags: []string{"tag"},
			ContentType: "text/plain", Digest: fmt.Sprintf("%x", sha256.Sum256(l.body)),
			Bytes: int64(len(l.body)), IssuedAt: l.now, ExpiresAt: l.now.Add(time.Hour),
		})
		if err != nil {
			t.Fatal(err)
		}
		index.Entries = append(index.Entries, e)
	}
	return ms.ResyncResponse{ProtocolVersion: 1, SourceNode: "A/pc", RequesterNode: "A/laptop", Index: index, Revocation: &rev}
}
func (l *lab) fetch(_ context.Context, r ms.FetchRequest) (ms.FetchResponse, error) {
	if r.Purpose != l.g.Purpose || r.GrantRef != l.g.Reference {
		return ms.FetchResponse{}, c.ErrDenied
	}
	return ms.SignFetchResponse(l.key, ms.FetchResponse{
		ProtocolVersion: 1, RequestID: r.RequestID, RequesterNode: r.RequesterNode,
		RequesterSubject: r.RequesterSubject, SourceNode: r.SourceNode, SourceSubject: "A",
		Scope: r.Scope, MemoryID: r.MemoryID, Version: r.Version, ContentType: "text/plain",
		Data: l.body, Digest: fmt.Sprintf("%x", sha256.Sum256(l.body)), IssuedAt: l.now, ExpiresAt: r.ExpiresAt,
	})
}

func TestMemoryGrantRenewal(t *testing.T) {
	l := setup(t)
	first := l.g
	first.ExpiresAt = l.now.Add(time.Minute)
	old, err := l.Allow(first)
	if err != nil {
		t.Fatal(err)
	}
	l.now = first.ExpiresAt
	next, err := l.Allow(l.g)
	if err != nil || old == next {
		t.Fatal("expired grant blocked renewal", err)
	}
	if b, err := l.Load(t.Context(), l.g.Use, old, l.fetch); !errors.Is(err, c.ErrDenied) || b != nil {
		t.Fatal(err)
	}
	// A valid response for a different body must not replace the indexed version.
	l.body = []byte("changed")
	if b, err := l.Load(t.Context(), l.g.Use, next, l.fetch); !errors.Is(err, c.ErrConflict) || b != nil {
		t.Fatal(err)
	}
}

func TestMemoryS5S7(t *testing.T) {
	l := setup(t)
	ctx := t.Context()
	old, err := l.Allow(l.g)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Apply(l.snapshot(t, 2, false)); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Allow(l.g); !errors.Is(err, c.ErrDenied) {
		t.Fatal("superseded", err)
	}
	l.g.Version = 2
	id, err := l.Allow(l.g)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	rank := rankFunc(func(_ context.Context, q c.MemoryQuery) ([]string, error) {
		calls++
		if len(q.Allowed) != 1 || q.Allowed[0].Title != "revision 2" || q.Allowed[0].Revision != id || id == old || id == l.g.Reference {
			t.Fatalf("S5 exposed superseded or unapproved metadata: %+v", q)
		}
		return []string{id}, nil
	})
	for _, edit := range []func(*synapse.Use){
		func(u *synapse.Use) { u.Principal.Subject = "B" }, func(u *synapse.Use) { u.Principal.Node = "A/elsewhere" },
		func(u *synapse.Use) { u.Principal.TaskID = "other" }, func(u *synapse.Use) { u.Principal.Audience = "member" },
		func(u *synapse.Use) { u.Project = "other" }, func(u *synapse.Use) { u.Purpose = "share" }, func(u *synapse.Use) { u.Scope.ID = "other" },
	} {
		u := l.g.Use
		edit(&u)
		if got, err := l.Rank(ctx, u, "question", 1, rank); err != nil || len(got) != 0 || calls != 0 {
			t.Fatal("S7 unauthorized rank", got, err)
		}
		if data, err := l.Load(ctx, u, id, l.fetch); !errors.Is(err, c.ErrDenied) || data != nil {
			t.Fatal("S7 unauthorized load", err)
		}
	}
	got, err := l.Rank(ctx, l.g.Use, "question", 1, rank)
	if err != nil || len(got) != 1 || got[0] != id || calls != 1 {
		t.Fatal(got, err)
	}
	if body, err := l.Load(ctx, l.g.Use, id, l.fetch); err != nil || string(body) != "example" {
		t.Fatal(string(body), err)
	}
	if err := l.Apply(l.snapshot(t, 2, true)); err != nil {
		t.Fatal(err)
	}
	if body, err := l.Load(ctx, l.g.Use, id, l.fetch); !errors.Is(err, c.ErrDenied) || body != nil {
		t.Fatal("revoked after ranking", err)
	}
}

func TestMemoryRevocationAndStaleResults(t *testing.T) {
	for _, mode := range []string{"disconnect", "expired", "rank", "load", "bad-rank", "wrong-recipient", "empty", "short-page"} {
		t.Run(mode, func(t *testing.T) {
			l := setup(t)
			ctx := t.Context()
			id, err := l.Allow(l.g)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "disconnect":
				l.Disconnect()
			case "expired":
				l.now = l.g.ExpiresAt
			case "wrong-recipient", "short-page":
				r := l.snapshot(t, 1, false)
				if mode == "wrong-recipient" {
					r.RequesterNode = "other"
				} else {
					r.Index.Complete = false
					r.Index.NextCursor = "next"
				}
				if err := l.Apply(r); err == nil {
					t.Fatal("unexpected sync")
				}
			}
			calls := 0
			got, err := l.Rank(ctx, l.g.Use, "q", 1, rankFunc(func(context.Context, c.MemoryQuery) ([]string, error) {
				calls++
				switch mode {
				case "empty":
					return nil, nil
				case "bad-rank":
					return []string{"unapproved"}, nil
				case "rank":
					l.Revoke(id)
				}
				return []string{id}, nil
			}))
			switch mode {
			case "rank", "bad-rank":
				if err == nil || len(got) != 0 {
					t.Fatal(got, err)
				}
			case "empty":
				if err != nil || calls != 1 || len(got) != 0 {
					t.Fatal(got, err)
				}
			case "load":
				if err != nil || len(got) != 1 {
					t.Fatal(got, err)
				}
				body, err := l.Load(ctx, l.g.Use, id, func(ctx context.Context, r ms.FetchRequest) (ms.FetchResponse, error) {
					l.Revoke(id)
					return l.fetch(ctx, r)
				})
				if body != nil || !errors.Is(err, c.ErrDenied) {
					t.Fatal("late body released", err)
				}
			default:
				if calls != 0 || len(got) != 0 || err != nil {
					t.Fatal(got, err)
				}
			}
		})
	}
}
