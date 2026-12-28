package embedding

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Fixed unit vectors are protocol fixtures only. The live test uses CUDA.
func unit(dim int) Vector {
	v := make(Vector, 4*Dimensions)
	binary.LittleEndian.PutUint32(v[dim*4:], math.Float32bits(1))
	return v
}
func fixtureResponse(q Request) Response {
	r := Response{Space: q.Space, Digest: q.digest()}
	for n := range q.Texts {
		r.Vectors = append(r.Vectors, unit(n))
	}
	return r
}
func TestRepairOfflineDedupRestartAndPruning(t *testing.T) {
	dir := t.TempDir()
	i := NewIndex(dir)
	inv := Inventory{Scope: "S1", Items: []c.MemoryCandidate{
		{Revision: "a", Title: "线路", UpdatedUnixNano: 5}, {Revision: "b", Title: "线路", UpdatedUnixNano: 8}, {Revision: "c", Title: "生鲜"},
	}}
	get := func() Inventory { return inv }
	var calls int
	encode := func(_ context.Context, q Request) (Response, error) {
		calls += len(q.Texts)
		return fixtureResponse(q), nil
	}
	repair := func(e Encoder, expected Counts) {
		t.Helper()
		if err := i.Reconcile(t.Context(), get, e); err != nil || i.Counts() != expected {
			t.Fatalf("counts %+v, %v", i.Counts(), err)
		}
	}
	repair(nil, Counts{3, 0, 3})
	repair(encode, Counts{3, 3, 0})
	if calls != 2 {
		t.Fatal("identical text encoded twice", calls)
	}
	r := i.Prepared(unit(0))
	q := c.MemoryQuery{Scope: "S1", Allowed: inv.Items, Limit: 3}
	hits, err := r.Rank(t.Context(), q)
	if err != nil || !slices.Equal(hits, []string{"b", "a"}) {
		t.Fatal(hits, err)
	}
	q.Allowed = q.Allowed[:1]
	hits, err = r.Rank(t.Context(), q)
	if err != nil || !slices.Equal(hits, []string{"a"}) {
		t.Fatal("grant leaked", hits, err)
	}
	q.Scope = "S2"
	if _, err = r.Rank(t.Context(), q); !errors.Is(err, ErrUnavailable) {
		t.Fatal("scope leak")
	}
	i = NewIndex(dir)
	repair(nil, Counts{3, 3, 0})
	k, _ := document(inv.Scope, inv.Items[2])
	file := filepath.Join(dir, k+".vec")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	raw[4] ^= 1
	if err = os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	i = NewIndex(dir)
	repair(nil, Counts{3, 2, 1})
	repair(encode, Counts{3, 3, 0})
	if calls != 3 {
		t.Fatal("re-encoded healthy documents", calls)
	}
	inv.Items = inv.Items[:2]
	repair(nil, Counts{2, 2, 0})
	if _, err = os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("removed record still on disk", err)
	}
	inv.Items = nil
	repair(nil, Counts{})
}
func TestRejectStaleAndMismatchedBatch(t *testing.T) {
	i := NewIndex(t.TempDir())
	inv := Inventory{Scope: "S", Items: []c.MemoryCandidate{{Revision: "a", Title: "private token=superSecret123"}}}
	get := func() Inventory { return inv }
	if err := i.Reconcile(t.Context(), get, func(ctx context.Context, q Request) (Response, error) {
		if strings.Contains(q.Texts[0], "superSecret123") {
			t.Fatal("secret sent")
		}
		r := fixtureResponse(q)
		r.Digest = "stale"
		return r, nil
	}); !errors.Is(err, ErrInvalid) || i.Counts().Indexed != 0 {
		t.Fatal(err)
	}
	if err := i.Reconcile(t.Context(), get, func(ctx context.Context, q Request) (Response, error) {
		inv.Items = nil
		return fixtureResponse(q), nil
	}); err != nil || i.Counts().Indexed != 0 {
		t.Fatal("deletion lost race", err)
	}
	files, err := os.ReadDir(i.dir)
	if err != nil || len(files) != 0 {
		t.Fatal("stored after deletion", err)
	}
	if !(Request{Space: Space, Texts: []string{QueryText(strings.Repeat("甲", 900))}, Query: true}).Valid() {
		t.Fatal("invalid clipping")
	}
}
func TestVectorProtocol(t *testing.T) {
	q := Request{Space: Space, Query: true, Texts: []string{"a"}}
	for _, mutate := range []func(*Response){
		func(r *Response) { r.Space = "other" },
		func(r *Response) { r.Vectors = nil },
		func(r *Response) { r.Vectors[0] = Vector{1} },
		func(r *Response) { binary.LittleEndian.PutUint32(r.Vectors[0], math.Float32bits(float32(math.NaN()))) },
	} {
		r := fixtureResponse(q)
		mutate(&r)
		if r.Verify(q) == nil {
			t.Fatal("bad response accepted")
		}
	}
	for _, r := range []Request{{Space: Space, Texts: []string{"", "a"}}, {Space: "other", Texts: []string{"a"}}, {Space: Space, Texts: []string{strings.Repeat("a", MaxBytes+1)}}, {Space: Space, Query: true, Texts: []string{"a", "b"}}} {
		if r.Valid() {
			t.Fatal("invalid request accepted")
		}
	}
}
