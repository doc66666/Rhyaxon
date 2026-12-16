package pool

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// One removable unit is a complete invocation branch. A surviving child
// (including a merge from an old checkpoint) protects all of its parents.
type Run struct {
	ID, Scope, Head, Title, Stage string
	Bytes, At                     int64
	Linked                        bool
}

func (s *Store) addRun(v Version) {
	r := s.runs[v.Run]
	r.ID, r.Scope, r.Head, r.Title, r.Stage = v.Run, v.Scope, v.ID, v.Title, v.Stage
	r.At = v.Time / 1e6
	r.Bytes += v.Bytes
	s.total += v.Bytes
	s.runs[v.Run] = r
	for _, p := range v.Parents {
		id := s.versions[p].Run
		if id != "" && id != v.Run {
			parent := s.runs[id]
			parent.Linked = true
			s.runs[id] = parent
		}
	}
}

func (s *Store) Bytes() int64 { s.mu.RLock(); defer s.mu.RUnlock(); return s.total }
func (s *Store) Runs(scope string) []Run {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Run
	for _, r := range s.runs {
		if r.Scope == scope {
			out = append(out, r)
		}
	}
	return out
}
func (s *Store) Invocation(version string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.versions[version].Run
}

// Canonicalize legacy local scopes in the index only. Commit IDs never change.
func (s *Store) Join(scope string, legacy []string) {
	if len(legacy) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, v := range s.versions {
		if slices.Contains(legacy, v.Scope) {
			v.Scope = scope
			s.versions[id] = v
		}
	}
	s.reindex()
}
func (s *Store) reindex() {
	vs := make([]Version, 0, len(s.versions))
	for _, v := range s.versions {
		vs = append(vs, v)
	}
	slices.SortFunc(vs, func(a, b Version) int { return cmp.Compare(a.Time, b.Time) })
	clear(s.versions)
	clear(s.runs)
	clear(s.lastEnd)
	clear(s.byTag)
	clear(s.byScope)
	clear(s.byPrefix)
	clear(s.cache)
	s.fifo = nil
	s.total = 0
	for _, v := range vs {
		s.index(v)
	}
}

// Called at a quiescent point by the runtime. Use a ref transaction with
// expected hashes so an externally advanced branch cannot be removed.
func (s *Store) Remove(scope string, runs []string) error {
	if len(runs) == 0 {
		return nil
	}
	s.write.Lock()
	defer s.write.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	var buf strings.Builder
	removed := map[string]bool{}
	for _, id := range runs {
		r, ok := s.runs[id]
		if !ok || r.Scope != scope || r.Linked || len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" {
			return errors.New("所选任务仍有引用或已过期")
		}
		if !removed[id] {
			fmt.Fprintf(&buf, "delete refs/heads/runs/%s %s\n", id, r.Head)
		}
		removed[id] = true
	}
	if _, err := s.git([]byte(buf.String()), "update-ref", "--stdin"); err != nil {
		return err
	}
	for id, v := range s.versions {
		if removed[v.Run] {
			delete(s.versions, id)
		}
	}
	s.reindex()
	// Reclaim only unreachable objects of this private bare repository.
	_, err := s.git(nil, "gc", "--prune=now", "--quiet")
	if err != nil {
		return fmt.Errorf("已移除索引，Git 空间回收待重试: %w", err)
	}
	return nil
}
