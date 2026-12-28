package embedding

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/redact"
)

// Only the authoritative inventory can create entries. No retry outbox of
// plaintext: after a crash pending work is inventory minus verified vectors.
type Index struct {
	dir          string
	writer       sync.Mutex
	mu           sync.RWMutex
	vectors      map[string]Vector
	refs         map[string]string
	prunePending bool
}
type Inventory struct {
	Scope string
	Items []c.MemoryCandidate
}
type Encoder func(context.Context, Request) (Response, error)
type Counts struct {
	Total   int `json:"total"`
	Indexed int `json:"indexed"`
	Pending int `json:"pending"`
}

func NewIndex(dir string) *Index {
	return &Index{dir: dir, vectors: map[string]Vector{}, refs: map[string]string{}}
}
func clipped(text string) string {
	text = strings.TrimSpace(redact.Text(text))
	if len(text) > MaxBytes {
		text = text[:MaxBytes]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	return text
}
func QueryText(q string) string {
	return clipped("Instruct: Given a user request, retrieve relevant previous tasks and experiences.\nQuery: " + q)
}
func document(scope string, a c.MemoryCandidate) (string, string) {
	text := clipped(a.Title + "\n" + strings.Join(a.Tags, " "))
	if a.Revision == "" || text == "" {
		return "", ""
	}
	h := sha256.Sum256([]byte(Space + "\x00" + scope + "\x00" + text))
	return hex.EncodeToString(h[:]), text
}
func (i *Index) Counts() Counts {
	i.mu.RLock()
	defer i.mu.RUnlock()
	c := Counts{Total: len(i.refs)}
	for _, k := range i.refs {
		if i.vectors[k] != nil {
			c.Indexed++
		}
	}
	c.Pending = c.Total - c.Indexed
	return c
}
func (i *Index) load(k string) Vector {
	if i.dir == "" {
		return nil
	}
	name := filepath.Join(i.dir, k+".vec")
	st, err := os.Lstat(name)
	if err != nil || !st.Mode().IsRegular() || st.Size() != Dimensions*4+sha256.Size {
		return nil
	}
	raw, err := os.ReadFile(name)
	if err != nil || len(raw) != Dimensions*4+sha256.Size {
		return nil
	}
	v := Vector(raw[:Dimensions*4])
	sum := sha256.Sum256(append([]byte(k), v...))
	if !slices.Equal(sum[:], raw[len(v):]) || !v.Valid() {
		return nil
	}
	return v
}
func (i *Index) store(k string, v Vector) error {
	if i.dir == "" {
		return nil
	}
	if err := os.MkdirAll(i.dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(i.dir, ".vec-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	sum := sha256.Sum256(append([]byte(k), v...))
	_, err = f.Write(v)
	if err == nil {
		_, err = f.Write(sum[:])
	}
	if err == nil {
		err = f.Sync()
	}
	ex := f.Close()
	if err != nil {
		return err
	}
	if ex != nil {
		return ex
	}
	return os.Rename(f.Name(), filepath.Join(i.dir, k+".vec"))
}

// Each tick spends at most one background batch. Always remove obsolete
// entries, even if the provider is offline. Deduplication is scope-local.
func (i *Index) Reconcile(ctx context.Context, source func() Inventory, encode Encoder) error {
	i.writer.Lock()
	defer i.writer.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	inv := source()
	refs := map[string]string{}
	active := map[string]bool{}
	var keys, texts []string
	i.mu.RLock()
	prev := i.vectors
	oldRefs := i.refs
	i.mu.RUnlock()
	vectors := map[string]Vector{}
	for _, a := range inv.Items {
		k, text := document(inv.Scope, a)
		if k == "" {
			continue
		}
		refs[a.Revision] = k
		if active[k] {
			continue
		}
		active[k] = true
		v := prev[k]
		if v == nil && oldRefs[a.Revision] != k {
			v = i.load(k)
		}
		if v != nil {
			vectors[k] = v
		} else if len(keys) < MaxBatch {
			keys = append(keys, k)
			texts = append(texts, text)
		}
	}
	i.mu.Lock()
	i.vectors = vectors
	i.refs = refs
	i.mu.Unlock()
	if i.dir != "" && (i.prunePending || len(oldRefs) == 0 || !maps.Equal(oldRefs, refs)) {
		i.prunePending = true
		entries, err := os.ReadDir(i.dir)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		for _, entry := range entries {
			k, ok := strings.CutSuffix(entry.Name(), ".vec")
			if !ok || len(k) != 64 || !entry.Type().IsRegular() || active[k] {
				continue
			}
			if _, err := hex.DecodeString(k); err == nil {
				if err := os.Remove(filepath.Join(i.dir, entry.Name())); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
		}
		i.prunePending = false
	}
	if len(keys) == 0 || encode == nil {
		return nil
	}
	q := Request{Space: Space, Texts: texts}
	r, err := encode(ctx, q)
	if err != nil {
		return err
	}
	if err = r.Verify(q); err != nil {
		return err
	}
	// A removal or midnight rotation can race an in-flight batch.
	current := source()
	valid := map[string]bool{}
	for _, a := range current.Items {
		k, _ := document(current.Scope, a)
		valid[k] = true
	}
	for n, k := range keys {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !valid[k] {
			continue
		}
		v := r.Vectors[n]
		if err := i.store(k, v); err != nil {
			return err
		}
		i.mu.Lock()
		i.vectors[k] = v
		i.mu.Unlock()
	}
	return nil
}

// The query has already been encoded under separate consent. Rank is pure
// local scoring and cannot invoke the network or read a memory body.
func (i *Index) Prepared(v Vector) c.MemoryRetriever { return prepared{i, v} }

type prepared struct {
	index *Index
	query Vector
}

func (r prepared) Rank(ctx context.Context, q c.MemoryQuery) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if q.Limit <= 0 || len(q.Allowed) == 0 {
		return nil, nil
	}
	if !r.query.Valid() {
		return nil, ErrInvalid
	}
	type hit struct {
		id    string
		score float64
		when  int64
	}
	var found []hit
	seen := map[string]bool{}
	r.index.mu.RLock()
	defer r.index.mu.RUnlock()
	for _, a := range q.Allowed {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if seen[a.Revision] {
			continue
		}
		seen[a.Revision] = true
		k, _ := document(q.Scope, a)
		if k == "" {
			continue
		}
		if r.index.refs[a.Revision] != k || r.index.vectors[k] == nil {
			return nil, ErrUnavailable
		}
		score := r.query.Similarity(r.index.vectors[k])
		if score >= 0.55 {
			found = append(found, hit{a.Revision, score, a.UpdatedUnixNano})
		}
	}
	slices.SortFunc(found, func(a, b hit) int {
		if a.score > b.score || a.score == b.score && a.when > b.when {
			return -1
		}
		if a.score < b.score || a.score == b.score && a.when < b.when {
			return 1
		}
		return strings.Compare(a.id, b.id)
	})
	var ids []string
	for _, h := range found {
		if len(ids) >= q.Limit {
			break
		}
		ids = append(ids, h.id)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}
