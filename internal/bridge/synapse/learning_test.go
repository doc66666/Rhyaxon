package synapse_test

import (
	"errors"
	"testing"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/learning"
)

func TestLearningRankerScopeRevisionAndRevocation(t *testing.T) {
	l := setup(t)
	ctx := t.Context()
	r := learning.NewMemoryRanker()
	old, err := l.Allow(l.g)
	if err != nil {
		t.Fatal(err)
	}
	if err = l.Apply(l.snapshot(t, 2, false)); err != nil {
		t.Fatal(err)
	}
	l.g.Version = 2
	id, err := l.Allow(l.g)
	if err != nil {
		t.Fatal(err)
	}
	found, err := l.Rank(ctx, l.g.Use, "revision 2", 5, r)
	if err != nil || len(found) != 1 || found[0] != id || old == id {
		t.Fatal("version", found, err)
	}
	other := l.g.Use
	other.Project = "another"
	if got, e := l.Rank(ctx, other, "revision 2", 5, r); e != nil || len(got) != 0 {
		t.Fatal("scope", got, e)
	}
	if got, e := l.Rank(ctx, l.g.Use, "unknownxyz", 5, r); e != nil || len(got) != 0 {
		t.Fatal("empty", got, e)
	}
	if err = l.Apply(l.snapshot(t, 2, true)); err != nil {
		t.Fatal(err)
	}
	if _, e := l.Load(ctx, l.g.Use, id, l.fetch); !errors.Is(e, c.ErrDenied) {
		t.Fatal("revocation", e)
	}
	l = setup(t)
	if _, e := l.Allow(l.g); e != nil {
		t.Fatal(e)
	}
	l.now = l.g.ExpiresAt
	if got, e := l.Rank(ctx, l.g.Use, "revision", 5, r); e != nil || len(got) != 0 {
		t.Fatal("expired", got, e)
	}
}
