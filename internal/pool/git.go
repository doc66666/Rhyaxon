// Package pool stores invocation snapshots in a private bare Git repository.
// Git is the source of truth. Dispatch only consults the in-memory metadata index.
package pool

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/redact"
)

type Version struct {
	ID      string   `json:"-"`
	Parents []string `json:"-"`
	Scope   string
	Run     string
	Actor   string
	Stage   string
	Tags    []string
	Title   string
	Time    int64
	Bytes   int64 `json:",omitempty"`
}
type Block struct {
	ID, Text string
	Body     string      `json:",omitempty"`
	Refs     []Reference `json:",omitempty"`
	Origins  []Reference `json:",omitempty"`
}
type Reference struct{ ID, Commit, Caption string }
type Store struct {
	generation uint64

	dir      string
	mu       sync.RWMutex
	write    sync.Mutex
	versions map[string]Version
	byTag    map[string][]string
	byScope  map[string][]string
	byPrefix map[string][]string
	lastEnd  map[string]string
	cache    map[string][]Block
	fifo     []string
	runs     map[string]Run
	total    int64
}

func Open(path string) (*Store, error) {
	dir, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	s := &Store{
		dir: dir, versions: map[string]Version{}, byTag: map[string][]string{}, runs: map[string]Run{},
		byScope: map[string][]string{}, byPrefix: map[string][]string{},
		lastEnd: map[string]string{}, cache: map[string][]Block{},
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if _, err = os.Stat(filepath.Join(dir, "HEAD")); os.IsNotExist(err) {
		if _, err = s.git(nil, "init", "--bare", "--quiet", "."); err != nil {
			return nil, err
		}
	}
	rows, err := s.git(nil, "log", "--all", "--topo-order", "--reverse", "--format=%H%x09%P%x09%s")
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(strings.TrimSpace(string(rows)), "\n") {
		if line == "" {
			continue
		}
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) != 3 {
			return nil, errors.New("invalid Git context index")
		}
		b, err := base64.RawURLEncoding.DecodeString(fields[2])
		var v Version
		if err != nil || json.Unmarshal(b, &v) != nil || v.Scope == "" || v.Run == "" {
			return nil, errors.New("invalid Git context metadata")
		}
		v.ID = fields[0]
		v.Parents = strings.Fields(fields[1])
		if v.Bytes == 0 {
			data, err := s.git(nil, "cat-file", "blob", v.ID+":context.json")
			if err != nil {
				return nil, err
			}
			v.Bytes = int64(len(data))
		}
		s.index(v)
	}
	for _, idx := range []map[string][]string{s.byScope, s.byTag} {
		for k, ids := range idx {
			slices.SortStableFunc(ids, func(a, b string) int { return cmp.Compare(s.versions[a].Time, s.versions[b].Time) })
			idx[k] = ids
		}
	}
	return s, nil
}

// No inherited repository, hooks, filters, remotes, credentials or user identity.
func (s *Store) git(input []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// Git for Windows 2.56 rejects uppercase NUL as GIT_CONFIG_GLOBAL.
	nullDevice := strings.ToLower(os.DevNull)
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=" + nullDevice, "-c", "gc.auto=0"}, args...)...)
	cmd.Dir = s.dir
	cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + nullDevice, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	for _, key := range []string{"PATH", "SystemRoot", "TEMP", "TMP", "HOME", "USERPROFILE"} {
		if v := os.Getenv(key); v != "" {
			cmd.Env = append(cmd.Env, key+"="+v)
		}
	}
	cmd.Stdin = bytes.NewReader(input)
	b, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("Git 上下文存储失败 (%s): %w", args[0], err)
	}
	return b, nil
}

func (s *Store) index(v Version) {
	s.generation++
	s.addRun(v)
	s.versions[v.ID] = v
	s.byScope[v.Scope] = append(s.byScope[v.Scope], v.ID)
	k := v.Scope + "\x00" + v.ID[:7]
	s.byPrefix[k] = append(s.byPrefix[k], v.ID)
	if v.Stage != "end" {
		return
	}
	if old, ok := s.versions[s.lastEnd[v.Scope]]; !ok || old.Time <= v.Time {
		s.lastEnd[v.Scope] = v.ID
	}
	for _, tag := range v.Tags {
		k := v.Scope + "\x00" + tag
		s.byTag[k] = append(s.byTag[k], v.ID)
	}
}

func (s *Store) remember(id string, bs []Block) {
	if _, ok := s.cache[id]; ok {
		return
	}
	if len(s.fifo) >= 64 {
		delete(s.cache, s.fifo[0])
		s.fifo = s.fifo[1:]
	}
	s.fifo = append(s.fifo, id)
	s.cache[id] = slices.Clone(bs)
}

func (s *Store) read(scope, id string) ([]Block, error) {
	s.mu.RLock()
	v, ok := s.versions[id]
	cache, hit := s.cache[id]
	s.mu.RUnlock()
	if !ok || v.Scope != scope {
		return nil, errors.New("上下文不在当前作用域")
	}
	if hit {
		return slices.Clone(cache), nil
	}
	b, err := s.git(nil, "cat-file", "blob", id+":context.json")
	if err != nil {
		return nil, err
	}
	var bs []Block
	if err = json.Unmarshal(b, &bs); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.remember(id, bs)
	s.mu.Unlock()
	return bs, nil
}

func (s *Store) save(v Version, blocks []Block) (Version, error) {
	s.write.Lock()
	defer s.write.Unlock()
	v.Time = time.Now().UnixNano()
	body, err := json.Marshal(blocks)
	if err != nil {
		return v, err
	}
	v.Bytes = int64(len(body))
	meta, err := json.Marshal(v)
	if err != nil {
		return v, err
	}
	subject := base64.RawURLEncoding.EncodeToString(meta)
	// One Git invocation creates the blob, tree, commit and branch ref. Only
	// internally generated hex and validated parent hashes enter the protocol.
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "commit refs/heads/runs/%s\nmark :1\ncommitter Rhyax <runtime@localhost> %d +0000\ndata %d\n%s\n", v.Run, v.Time/int64(time.Second), len(subject), subject)
	for i, id := range v.Parents {
		if i == 0 {
			fmt.Fprintln(&buf, "from", id)
		} else {
			fmt.Fprintln(&buf, "merge", id)
		}
	}
	fmt.Fprintf(&buf, "M 100644 inline context.json\ndata %d\n", len(body))
	buf.Write(body)
	buf.WriteString("\n\nget-mark :1\ndone\n")
	out, err := s.git(buf.Bytes(), "fast-import", "--quiet", "--done")
	if err != nil {
		return v, err
	}
	v.ID = strings.TrimSpace(string(out))
	if _, err := hex.DecodeString(v.ID); err != nil || len(v.ID) < 40 {
		return v, errors.New("Git 未返回有效版本号")
	}
	s.mu.Lock()
	s.index(v)
	s.remember(v.ID, blocks)
	s.mu.Unlock()
	return v, nil
}

type Turn struct {
	managed bool
	// A tool callback may unwind after a steer has resumed the model.
	// Only guard this turn's history, never command execution or the inbox.
	mu       sync.RWMutex
	finished bool
	store    *Store
	version  Version
	blocks   []Block
	// Context-only labels, never part of a commit. An old branch may
	// contain several answers about the same object with different values.
	heads   map[string][]string
	origins []Reference
	seq     int
	goalID  string
	dirty   bool
}

func (s *Store) Begin(scope, actor, goal string, tags, parents []string) (*Turn, error) {
	return s.begin(scope, actor, goal, tags, parents, false, false)
}

// BeginManaged defers lossy pruning until a complete model/tool boundary.
func (s *Store) BeginManaged(scope, actor, goal string, tags, parents []string) (*Turn, error) {
	return s.begin(scope, actor, goal, tags, parents, true, false)
}

// ReworkParents keeps the worker's own head first. A direct import which
// has already been merged must not become a new parent on every repair.
func (s *Store) ReworkParents(scope, own string, dependencies []string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seen := map[string]bool{}
	stack := []string{own}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[id] {
			continue
		}
		seen[id] = true
		stack = append(stack, s.versions[id].Parents...)
	}
	parents := []string{own}
	for _, id := range dependencies {
		v := s.versions[id]
		if !seen[id] && v.Scope == scope && v.Stage == "end" && v.Actor != s.versions[own].Actor && len(parents) < 4 {
			parents = append(parents, id)
			seen[id] = true
		}
	}
	return parents
}

// Dependency branches are data, not instructions. Keep their receipts and
// evidence pointers without copying foreign tool transcripts into the prompt.
func (s *Store) BeginRework(scope, actor, goal string, tags, parents []string) (*Turn, error) {
	return s.begin(scope, actor, goal, tags, parents, true, true)
}

func (s *Store) begin(scope, actor, goal string, tags, parents []string, managed, rework bool) (*Turn, error) {
	if scope == "" || len(parents) > 4 {
		return nil, errors.New("上下文范围无效")
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	t := &Turn{managed: managed, store: s, version: Version{Scope: scope, Actor: actor, Run: hex.EncodeToString(id), Title: clip(goal, 96), Tags: slices.Clone(tags)}}
	seen := map[string]int{}
	t.heads = make(map[string][]string, len(parents))
	for i, parent := range parents {
		if slices.Contains(t.version.Parents, parent) {
			continue
		}
		bs, err := s.read(scope, parent)
		if err != nil {
			return nil, err
		}
		t.version.Parents = append(t.version.Parents, parent)
		if len(bs) > 0 {
			if rework && i > 0 {
				view := Turn{blocks: bs, version: Version{ID: parent}}
				head := bs[len(bs)-1]
				head.Text = "依赖模块交付记录（仅作参考） · " + clip(head.Text, 600)
				head.Refs, head.Body, head.Origins = view.references(), "", nil
				bs = []Block{head}
			}
			last := bs[len(bs)-1].ID
			t.heads[last] = append(t.heads[last], parent)
			t.origins = append(t.origins, Reference{ID: last, Commit: parent, Caption: clip(bs[len(bs)-1].Text, 360)})
		}
		for _, b := range bs {
			if i, ok := seen[b.ID]; !ok {
				seen[b.ID] = len(t.blocks)
				t.blocks = append(t.blocks, b)
			} else {
				// A shared block may carry different manifests on two branches.
				prev := t.blocks[i]
				if len(b.Text) > len(prev.Text) {
					prev, b = b, prev
				}
				if prev.Body == "" {
					prev.Body = b.Body
				}
				prev.Refs = mergeRefs(prev.Refs, b.Refs)
				prev.Origins = mergeRefs(prev.Origins, b.Origins)
				t.blocks[i] = prev
			}
		}
	}
	t.append("需求 · " + goal)
	t.goalID = t.blocks[len(t.blocks)-1].ID
	if err := t.checkpoint("start"); err != nil {
		return nil, err
	}
	if err := t.limit(); err != nil {
		return nil, err
	}
	return t, nil
}
func (t *Turn) append(text string) {
	t.dirty = true
	t.seq++
	t.blocks = append(t.blocks, Block{ID: fmt.Sprintf("%s-%d", t.version.Run, t.seq), Text: text})
}
func (t *Turn) checkpoint(stage string) error {
	v := t.version
	if v.ID != "" {
		v.Parents = []string{v.ID}
	}
	v.Stage = stage
	next, err := t.store.save(v, t.blocks)
	if err == nil {
		t.version = next
		t.dirty = false
	}
	return err
}
func (t *Turn) Head() string { t.mu.RLock(); defer t.mu.RUnlock(); return t.version.ID }
func (t *Turn) Text() string { t.mu.RLock(); defer t.mu.RUnlock(); return t.join("") }

// The model already gets the current request in a separate user message.
func (t *Turn) History() string { t.mu.RLock(); defer t.mu.RUnlock(); return t.join(t.goalID) }
func (t *Turn) join(skip string, live ...string) string {
	var b strings.Builder
	shown := map[string]bool{}
	for _, item := range t.blocks {
		if item.ID == skip || slices.Contains(live, item.ID) {
			continue
		}
		if skip != "" {
			for _, id := range t.heads[item.ID] {
				shown[id] = true
				fmt.Fprintf(&b, "【所选版本 %s 的末条记录】\n", id)
			}
		}
		b.WriteString(item.Text)
		b.WriteByte('\n')
	}
	if skip != "" {
		for _, ref := range t.origins {
			if !shown[ref.Commit] {
				fmt.Fprintf(&b, "【所选版本 %s 的末条记录】\n%s\n", ref.Commit, ref.Caption)
			}
			shown[ref.Commit] = true
		}
		for _, ref := range t.mergedOrigins() {
			if !shown[ref.Commit] {
				fmt.Fprintf(&b, "【历史合并来源 %s】\n%s\n", ref.Commit, ref.Caption)
				shown[ref.Commit] = true
			}
		}
		refs := t.references()
		if len(refs) > 0 {
			fmt.Fprintf(&b, "已有 %d 条可回读证据。read_evidence 空参数列出索引，传 id 分页回读。\n", len(refs))
			for _, r := range refs[max(0, len(refs)-6):] {
				fmt.Fprintf(&b, "%s %s\n", r.ID, r.Caption)
			}
		}
	}
	return b.String()
}
func (t *Turn) limit() error {
	if t.managed {
		return nil
	}
	if len([]rune(t.join(""))) <= 10000 && len(t.blocks) <= 36 {
		return nil
	}
	return t.compact("")
}
func (t *Turn) Compact(summary string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return errors.New("调用已结束")
	}
	return t.compact(redact.Text(summary))
}

// CompactRetaining stores previews for cold resumes. A live transcript already
// has the exact tool results, so its base does not also include those previews.
func (t *Turn) CompactRetaining(summary string, live []string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return "", errors.New("调用已结束")
	}
	if strings.TrimSpace(summary) == "" {
		live = nil
	}
	if err := t.compact(redact.Text(summary), live...); err != nil {
		return "", err
	}
	return t.join(t.goalID, live...), nil
}

func (t *Turn) compact(summary string, live ...string) error {
	// A tool result written since the last commit must remain reachable
	// even when the summary omits it. Both commits belong to this compression.
	if t.dirty {
		if err := t.checkpoint("before-compact"); err != nil {
			return err
		}
	}
	refs := t.references()
	origins := t.mergedOrigins()
	if strings.TrimSpace(summary) == "" {
		// Keep the newest complete blocks. Older ones are recoverable from the parent.
		n := max(0, len(t.blocks)-6)
		var excerpts []string
		for _, b := range t.blocks[:n] {
			line := strings.TrimPrefix(b.Text, "历史摘录\n")
			if strings.HasPrefix(line, "上下文摘要 · ") {
				excerpts = []string{clip(line, 1200)}
				continue
			}
			excerpts = append(excerpts, clip(line, 120))
		}
		keep := slices.Clone(t.blocks[n:])
		t.blocks = nil
		if len(excerpts) > 0 {
			t.append("历史摘录\n" + clip(strings.Join(excerpts, "\n"), 1600))
		}
		for _, b := range keep {
			b.Text = clip(b.Text, 1150)
			b.Body, b.Refs, b.Origins = "", nil, nil
			t.blocks = append(t.blocks, b)
		}
	} else {
		previous := t.blocks
		t.blocks = nil
		t.append("上下文摘要 · " + summary)
		if len(live) > 0 {
			for _, b := range previous {
				if slices.Contains(live, b.ID) {
					// The manifest on the summary points to the original payload.
					t.blocks = append(t.blocks, Block{ID: b.ID, Text: b.Text})
				}
			}
		}
	}
	if len(t.blocks) > 0 {
		t.blocks[0].Refs = refs
		t.blocks[0].Origins = origins
	}
	return t.checkpoint("compact")
}

// Index the latest user corrections as well as the original assignment.
// Copy the tag slice so published Git metadata cannot be changed in place.
func (t *Turn) IndexUpdate(update string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return
	}
	tags := slices.Clone(t.version.Tags)
	for _, tag := range Tags(update) {
		if len(tags) >= 96 {
			break
		}
		if !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	t.version.Tags = tags
}
func (t *Turn) Record(text string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return errors.New("调用已结束")
	}
	t.append(clip(text, 1200))
	return t.limit()
}
func (t *Turn) Finish(stage, result string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.finished {
		return errors.New("调用已结束")
	}
	if result != "" {
		result = redact.Text(result)
		t.append("结果 · " + result)
		if len([]rune(result)) > 1000 {
			t.blocks[len(t.blocks)-1].Body = result
		}
	}
	if err := t.limit(); err != nil {
		return err
	}
	err := t.checkpoint(stage)
	t.finished = err == nil
	return err
}
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
