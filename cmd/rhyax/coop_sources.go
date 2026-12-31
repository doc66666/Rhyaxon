package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	"github.com/doc66666/Rhyaxon/internal/checkpoint"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// A branch owns only its own paths. The controller stores verified objects
// before accepting a checkpoint; no credentials or file contents enter the plan.
type codeTree map[string]string
type coopCode struct {
	Revision           uint64   `json:",omitempty"`
	Used               codeTree `json:",omitempty"`
	Names              string   `json:",omitempty"`
	Request, InputHash string
	Tree               codeTree
	Pass               int
	Seed               codeTree `json:",omitempty"`
	Commands           []string `json:",omitempty"`
}
type codeWork struct {
	Pass, Version int
	Own, Read     codeTree
	Feedback      string
	Inputs        map[int]string `json:",omitempty"`
}
type codeTransfer struct {
	From, Path, Digest string
	Bytes              int
}
type coopBuild struct {
	WebHistory []browserHistory  `json:",omitempty"`
	Web        *siteSnapshot     `json:",omitempty"`
	WebURL     string            `json:",omitempty"`
	Rejected   map[string]bool   `json:",omitempty"`
	Pending    map[int]*codeWork `json:",omitempty"`
	Active     *codeWork         `json:",omitempty"`
	Missing    map[int]int64     `json:",omitempty"`
	Resumes    int               `json:",omitempty"`
	Moves      []codeMove        `json:",omitempty"`
	Starts     []codeStart       `json:",omitempty"`
	Refresh    map[int]bool      `json:",omitempty"`
	Root       string            `json:",omitempty"`
	Seeds      []codeTree
	Allowed    []codeTree     `json:",omitempty"`
	Transfers  []codeTransfer `json:",omitempty"`
	Checks     []string       `json:",omitempty"`
	Folder     string         `json:",omitempty"`
	Repair     string         `json:",omitempty"`
	Target     int
	Frozen     bool
}

func newCoopBuild(n int) *coopBuild {
	return &coopBuild{Seeds: make([]codeTree, n), Allowed: make([]codeTree, n), Target: -1}
}

func (tree codeTree) directory() (rhyax.ProjectFiles, error) {
	f := rhyax.ProjectFiles{}
	for path, hash := range tree {
		if len(hash) != 64 {
			return nil, errSource
		}
		if _, err := hex.DecodeString(hash); err != nil {
			return nil, errSource
		}
		f[path] = ""
	}
	return f, f.Validate()
}
func (s *station) codeDir(id string) string { return filepath.Join(s.coop.dir, "engineering", id) }
func (s *station) codeObjects(id string, tree codeTree) (rhyax.ProjectFiles, error) {
	if !validCoopID.MatchString(id) {
		return nil, c.ErrInvalid
	}
	f, err := tree.directory()
	if err != nil {
		return nil, err
	}
	for name, digest := range tree {
		raw, err := os.ReadFile(filepath.Join(s.codeDir(id), digest))
		if err != nil {
			return nil, err
		}
		if fmt.Sprintf("%x", sha256.Sum256(raw)) != digest {
			return nil, errSource
		}
		f[name] = string(raw)
	}
	return f, f.Validate()
}
func (s *station) storeCode(id string, f rhyax.ProjectFiles) (codeTree, error) {
	if !validCoopID.MatchString(id) {
		return nil, c.ErrInvalid
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	dir := s.codeDir(id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	tree := codeTree{}
	for path, body := range f {
		hash := projectDigest(body)
		tree[path] = hash
		name := filepath.Join(dir, hash)
		if data, e := os.ReadFile(name); e == nil && string(data) == body {
			continue
		}
		tmp, err := os.CreateTemp(dir, ".source-")
		if err != nil {
			return nil, err
		}
		_, err = tmp.WriteString(body)
		if err == nil {
			err = tmp.Sync()
		}
		if e := tmp.Close(); err == nil {
			err = e
		}
		if err == nil {
			err = checkpoint.Replace(tmp.Name(), name)
		}
		if err != nil {
			os.Remove(tmp.Name())
			return nil, err
		}
	}
	return tree, nil
}

// Never answer arbitrary database lookups by digest. Only the active issuer
// can read the branch, and only the assigned slice can read its seed/deps.
func (s *station) codeOffer(ctx context.Context, peer, pin string, m coopWire) (any, error) {
	b := &s.coop
	b.Lock()
	j := b.state.Jobs[m.ID]
	if j == nil || !j.Spec.Project || j.terminal() || len(m.Want) == 0 {
		b.Unlock()
		return nil, c.ErrDenied
	}
	var allowed codeTree
	if j.Spec.Origin == s.host.Node {
		i := slices.IndexFunc(j.Spec.Parties, func(p coopParty) bool { return p.Peer == peer })
		if j.currentWriter(i, peer, pin) {
			allowed = j.Build.Allowed[i]
		}
	} else if j.Spec.Origin == peer && j.OriginPin == pin {
		if code := j.Reports[j.Index].Code; code != nil {
			allowed = code.Tree
		}
	}
	if allowed == nil {
		b.Unlock()
		return nil, c.ErrDenied
	}
	for name, hash := range m.Want {
		if hash == "" || allowed[name] != hash {
			b.Unlock()
			return nil, c.ErrConflict
		}
	}
	b.Unlock()
	files, err := s.codeObjects(m.ID, m.Want)
	if err != nil {
		return nil, errSource
	}
	raw, err := encodeProjectSource(files)
	if err != nil {
		return nil, err
	}
	sh, err := s.host.ShareBranch(ctx, peer, raw)
	if err != nil {
		return nil, err
	}
	return s.grantBundle(j, peer, pin, sh)
}
func (s *station) grantBundle(j *coopJob, peer, pin string, sh bridge.Share) (any, error) {
	b := &s.coop
	b.Lock()
	defer b.Unlock()
	run := b.runs[j.Spec.ID]
	if run == nil || run.ctx.Err() != nil || j.terminal() || !j.sourcePeer(peer, pin) || s.coopEpoch(peer) != pin {
		s.host.Revoke(sh.ID)
		return nil, c.ErrDenied
	}
	if run.grants == nil {
		run.grants = map[string]string{}
		b.spawn(func() {
			<-run.ctx.Done()
			b.Lock()
			grants := run.grants
			run.grants = nil
			b.Unlock()
			for token := range grants {
				s.host.Revoke(token)
			}
		})
	}
	run.grants[sh.ID] = pin
	return sh, nil
}

// Missing objects use the normal resumable, granted artifact channel. A
// receiver rehashes decoded source in addition to verifying the bundle digest.
func (s *station) pullCode(ctx context.Context, id, peer, pin string, tree codeTree) (rhyax.ProjectFiles, error) {
	if _, err := tree.directory(); err != nil {
		return nil, err
	}
	if peer == s.host.Node || len(tree) == 0 {
		return s.codeObjects(id, tree)
	}
	// A guessed hash from a sibling is not proof of delivery by this
	// writer. A cache hit also requires a previous receipt or an explicitly
	// inherited seed for the same path and peer.
	b := &s.coop
	b.Lock()
	job := b.state.Jobs[id]
	if job == nil || job.terminal() || job.Build == nil || !job.sourcePeer(peer, pin) {
		b.Unlock()
		return nil, c.ErrDenied
	}
	known := codeTree{}
	if job.Spec.Origin == s.host.Node {
		for i, p := range job.Spec.Parties {
			if p.Peer == peer && job.Pins[i] == pin {
				maps.Copy(known, job.Build.Seeds[i])
			}
		}
	}
	for _, tx := range job.Build.Transfers {
		if tx.From == peer && tree[tx.Path] == tx.Digest {
			known[tx.Path] = tx.Digest
		}
	}
	b.Unlock()
	want := codeTree{}
	for name, h := range tree {
		if known[name] != h {
			want[name] = h
			continue
		}
		if _, err := s.codeObjects(id, codeTree{name: h}); err != nil {
			want[name] = h
		}
	}
	if len(want) > 0 {
		var sh bridge.Share
		if err := s.coopCall(ctx, peer, pin, "bundle", coopWire{ID: id, Want: want}, &sh); err != nil {
			return nil, err
		}
		if s.coopEpoch(peer) != pin || !sh.Branch {
			return nil, c.ErrDenied
		}
		f, err := s.receiveSource(ctx, peer, &sh)
		if err != nil {
			return nil, err
		}
		if len(f) != len(want) {
			return nil, errSource
		}
		for path, body := range f {
			if want[path] != projectDigest(body) {
				return nil, errSource
			}
		}
		if s.coopEpoch(peer) != pin {
			return nil, c.ErrDenied
		}
		if _, err = s.storeCode(id, f); err != nil {
			return nil, err
		}
		b.Lock()
		j := b.state.Jobs[id]
		if j == nil || j.terminal() || !j.sourcePeer(peer, pin) {
			b.Unlock()
			return nil, c.ErrConflict
		}
		for _, name := range f.Names() {
			j.Build.Transfers = append(j.Build.Transfers, codeTransfer{peer, name, want[name], len(f[name])})
		}
		err = b.change(j)
		b.Unlock()
		if err != nil {
			return nil, err
		}
		_ = s.coopCall(ctx, peer, pin, "received", coopWire{ID: id, Action: sh.ID}, nil)
	}
	return s.codeObjects(id, tree)
}

// Changed scope needs a fresh assignment, not a fresh empty repository.
// Reuse verified sources only. No prior completion, command or acceptance
// survives replanning. Unassigned files stay with their owner or the origin.
func (s *station) replanCode(j, prev *coopJob) error {
	if j.Index < 0 || j.Index >= len(j.Spec.Parties) || len(prev.Build.Seeds) != len(prev.Spec.Parties) || len(prev.Reports) != len(prev.Spec.Parties) {
		return c.ErrConflict
	}
	seen := map[string]bool{}
	for i, p := range prev.Spec.Parties {
		tree := prev.Build.Seeds[i]
		if code := prev.Reports[i].Code; code != nil {
			tree = code.Tree
		}
		if len(tree) == 0 {
			continue
		}
		files, err := s.codeObjects(prev.Spec.ID, tree)
		if err != nil {
			return errHandoff
		}
		slot := slices.IndexFunc(j.Spec.Parties, func(x coopParty) bool { return x.Peer == p.Peer })
		if slot < 0 {
			slot = j.Index
		}
		for _, name := range files.Names() {
			key := strings.ToLower(name)
			if seen[key] {
				return c.ErrConflict
			}
			seen[key] = true
			j.HandoffNames = append(j.HandoffNames, name)
		}
		seed, err := s.storeCode(j.Spec.ID, files)
		if err != nil {
			return err
		}
		if j.Build.Seeds[slot] == nil {
			j.Build.Seeds[slot] = codeTree{}
		}
		maps.Copy(j.Build.Seeds[slot], seed)
	}
	slices.Sort(j.HandoffNames)
	return nil
}

// Apply a fresh plan's declared path ownership once, before invitations.
func (j *coopJob) assignSeeds() {
	if j.Build == nil || j.Build.Frozen || len(j.HandoffNames) == 0 {
		return
	}
	owners := map[string]int{}
	for i, p := range j.Spec.Parties {
		for _, path := range p.Outputs {
			owners[strings.ToLower(path)] = i
		}
	}
	next := make([]codeTree, len(j.Spec.Parties))
	for i, tree := range j.Build.Seeds {
		for path, digest := range tree {
			slot, ok := owners[strings.ToLower(path)]
			if !ok {
				slot = i
			}
			if next[slot] == nil {
				next[slot] = codeTree{}
			}
			next[slot][path] = digest
		}
	}
	j.Build.Seeds = next
}

// Keep the approved DAG and path ownership stable across a replacement.
// Infer only a single unambiguous substitution. A changed scope needs a new plan.
func (s *station) inheritCode(j, prev *coopJob) error {
	if prev.Build == nil || j.Build == nil || len(prev.Pins) != len(prev.Spec.Parties) || len(j.Pins) != len(j.Spec.Parties) {
		return c.ErrConflict
	}
	for i, old := range prev.Spec.Parties {
		k := slices.IndexFunc(j.Spec.Parties, func(p coopParty) bool { return p.Peer == old.Peer })
		if k >= 0 && j.Pins[k] != prev.Pins[i] {
			return c.ErrDenied
		}
	}
	if prev.Spec.Goal != j.Spec.Goal || len(prev.Spec.Parties) != len(j.Spec.Parties) || !prev.Bound {
		return s.replanCode(j, prev)
	}
	pending := -1
	replacements := []coopParty{}
	mapped := make([]coopParty, len(j.Spec.Parties))
	pins := make([]string, len(j.Pins))
	for i, old := range prev.Spec.Parties {
		k := slices.IndexFunc(j.Spec.Parties, func(p coopParty) bool { return p.Peer == old.Peer })
		if k < 0 {
			if pending != -1 {
				return s.replanCode(j, prev)
			}
			pending = i
			continue
		}
		mapped[i] = j.Spec.Parties[k]
		pins[i] = j.Pins[k]
	}
	for _, p := range j.Spec.Parties {
		if !slices.ContainsFunc(prev.Spec.Parties, func(old coopParty) bool { return p.Peer == old.Peer }) {
			replacements = append(replacements, p)
		}
	}
	if pending >= 0 {
		if len(replacements) != 1 {
			return c.ErrInvalid
		}
		mapped[pending] = replacements[0]
		pins[pending] = j.Pins[slices.IndexFunc(j.Spec.Parties, func(p coopParty) bool { return p.Peer == mapped[pending].Peer })]
	}
	for i, p := range mapped {
		old := prev.Spec.Parties[i]
		if p.Role != "" && p.Role != old.Role || p.Preference != "" && p.Preference != old.Preference {
			return s.replanCode(j, prev)
		}
	}
	for i, p := range mapped {
		old := prev.Spec.Parties[i]
		mapped[i] = old
		mapped[i].Peer = p.Peer
		r := prev.Reports[i]
		tree := prev.Build.Seeds[i]
		if r.Code != nil {
			tree = r.Code.Tree
		}
		if len(tree) == 0 {
			continue
		}
		files, err := s.codeObjects(prev.Spec.ID, tree)
		if err != nil {
			return errHandoff
		}
		j.Build.Seeds[i], err = s.storeCode(j.Spec.ID, files)
		if err != nil {
			return err
		}
		if i != pending && len(old.Depends) == 0 && r.State == "done" && r.Version == len(j.Notes) && len(files) > 0 {
			r.Reused = true
			j.Reports[i] = coopCopy(r)
		}
	}
	j.Spec.Parties = mapped
	j.Pins = pins
	j.Index = prev.Index
	j.Spec.Contract = prev.Spec.Contract
	j.Build.Frozen = true
	return nil
}
func (j *coopJob) codeWork(i int) (*codeWork, error) {
	r := j.Reports[i]
	fix := j.Build.Target == i
	if r.State != "bound" && !(r.State == "done" && (r.Version < len(j.Notes) || fix || j.Build.Refresh[i])) {
		return nil, nil
	}
	if _, ok := j.depends(i); !ok {
		return nil, nil
	}
	w := &codeWork{Pass: 1, Version: len(j.Notes), Own: maps.Clone(j.Build.Seeds[i]), Read: codeTree{}}
	if len(j.Spec.Parties[i].Depends) > 0 {
		w.Inputs = map[int]string{}
		for _, d := range j.Spec.Parties[i].Depends {
			w.Inputs[d] = clipReport(j.Reports[d].Text)
		}
	}
	if r.Code != nil {
		w.Pass = r.Code.Pass + 1
		w.Own = maps.Clone(r.Code.Tree)
	}
	if fix {
		w.Feedback = j.Build.Repair
	}
	seen := map[int]bool{}
	var walk func(int) error
	walk = func(node int) error {
		if seen[node] {
			return nil
		}
		seen[node] = true
		for _, d := range j.Spec.Parties[node].Depends {
			if err := walk(d); err != nil {
				return err
			}
		}
		if node != i {
			owner := j.Reports[node].Code
			if owner == nil {
				return errSource
			}
			for name, h := range owner.Tree {
				if w.Own[name] != "" || w.Read[name] != "" {
					return fmt.Errorf("分支文件重名 %s", name)
				}
				w.Read[name] = h
			}
		}
		return nil
	}
	if err := walk(i); err != nil {
		return nil, err
	}
	return w, nil
}
