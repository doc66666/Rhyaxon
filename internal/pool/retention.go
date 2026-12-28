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

// Cleanup belongs to the local owner, including isolated plan scopes.
// Reading, merging and selecting versions still require exact scope equality.
func retainedBy(scope, owner string) bool {
	return scope == owner || strings.HasPrefix(scope, owner+"/plan/")
}

func (s *Store) Runs(scope string) []Run {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Run
	for _, r := range s.runs {
		if retainedBy(r.Scope, scope) {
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
	s.generation++ // also invalidate observers when the last run is removed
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

// A removal plan pins the exact branch heads at the time of selection.
func (s *Store) PlanRemoval(scope string, runs []string) (map[string]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	heads := make(map[string]string, len(runs))
	for _, id := range runs {
		r, ok := s.runs[id]
		if !ok || !retainedBy(r.Scope, scope) || r.Linked || !validRef(id, r.Head) {
			return nil, errors.New("所选任务仍有引用或已过期")
		}
		heads[id] = r.Head
	}
	return heads, nil
}
func validRef(id, head string) bool {
	return len(id) == 32 && (len(head) == 40 || len(head) == 64) && strings.Trim(id+head, "0123456789abcdef") == ""
}

// Once the caller has durably committed a tombstone, hide its runs on
// startup and on first commit, even if garbage collection needs a retry.
func (s *Store) Hide(scope string, heads map[string]string) error {
	if len(heads) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, head := range heads {
		r, ok := s.runs[id]
		if !validRef(id, head) || ok && (!retainedBy(r.Scope, scope) || r.Linked || r.Head != head) {
			return errors.New("清理目标已变化，保留现有版本")
		}
	}
	changed := false
	for id, v := range s.versions {
		if _, ok := heads[v.Run]; ok {
			delete(s.versions, id)
			changed = true
		}
	}
	if changed {
		s.reindex()
	}
	return nil
}

// Idempotent across a crash between update-ref and gc. Never delete a
// branch advanced by someone else, or interpolate untrusted ref names.
func (s *Store) Collect(heads map[string]string) error {
	if len(heads) == 0 {
		return nil
	}
	s.write.Lock()
	defer s.write.Unlock()
	out, err := s.git(nil, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads/runs/")
	if err != nil {
		return err
	}
	var buf strings.Builder
	for _, line := range strings.Split(string(out), "\n") {
		ref, hash, _ := strings.Cut(strings.TrimSpace(line), " ")
		id := strings.TrimPrefix(ref, "refs/heads/runs/")
		if head, ok := heads[id]; ok {
			if !validRef(id, head) || head != hash {
				return errors.New("清理目标已变化，保留现有版本")
			}
			fmt.Fprintf(&buf, "delete refs/heads/runs/%s %s\n", id, head)
		}
	}
	if buf.Len() > 0 {
		if _, err := s.git([]byte(buf.String()), "update-ref", "--stdin"); err != nil {
			return err
		}
	}
	if _, err = s.git(nil, "gc", "--prune=now", "--quiet"); err != nil {
		return fmt.Errorf("%w: %w", errGC, err)
	}
	return nil
}

var errGC = errors.New("Git 空间回收待重试")

func (s *Store) Remove(scope string, runs []string) error {
	heads, err := s.PlanRemoval(scope, runs)
	if err != nil {
		return err
	}
	if err = s.Collect(heads); errors.Is(err, errGC) {
		return errors.Join(err, s.Hide(scope, heads))
	} else if err != nil {
		return err
	}
	return s.Hide(scope, heads)
}
