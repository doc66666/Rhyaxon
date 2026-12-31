package bridge

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// A consumer can reuse a file only within its original plan grant. It still
// performs an authenticated conditional read for every new assignment.
type ProjectCache struct {
	mu    sync.Mutex
	brief string
	files map[string]string
	keys  map[string]string
	size  int
}

// ProjectReuse is an advisory snapshot for the coordinator of this grant.
// No paths, text, read permissions or inference history are exported.
type ProjectReuse struct {
	Steps []string `json:"steps,omitempty"`
	Files []string `json:"files,omitempty"`
}

// Cache keys are for scheduling only. Actual reads still verify the full
// digest and the current per-attempt authorization.
func ProjectCacheKey(name, body string) string {
	return hash([]byte(name + "\x00" + body))[:24]
}

// Caller owns the grant lock. Accepted or cancelled attempts alone are not
// evidence that a reusable conversation has been saved.
func (v *live) projectReuse() *ProjectReuse {
	var out ProjectReuse
	for _, t := range v.turns {
		if t.receipt.Status == c.Committed && v.workers[t.step].Start != nil && !slices.Contains(out.Steps, t.step) {
			out.Steps = append(out.Steps, t.step)
		}
	}
	if v.cache != nil {
		v.cache.mu.Lock()
		for _, key := range v.cache.keys {
			out.Files = append(out.Files, key)
		}
		v.cache.mu.Unlock()
	}
	if len(out.Steps)+len(out.Files) == 0 {
		return nil
	}
	slices.Sort(out.Steps)
	slices.Sort(out.Files)
	return &out
}

// Each live project grant owns its own cache. A cached brief still requires
// a successful conditional read under the current attempt's read ticket.
func (c *ProjectCache) Brief() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.brief
}
func (c *ProjectCache) RememberBrief(body string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.brief = body
}

type GoalCheck struct{ Attempt, Have string }

func (c *ProjectCache) Cached(path, digest string) (string, bool) {
	if c == nil {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	text, ok := c.files[path]
	return text, ok && hash([]byte(text)) == digest
}
func (c *ProjectCache) Remember(name, text string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.files == nil {
		c.files = map[string]string{}
	}
	if c.keys == nil {
		c.keys = map[string]string{}
	}
	if c.size-len(c.files[name])+len(text) > workspace.MaxProjectBytes || len(c.files) >= workspace.MaxProjectEntries {
		clear(c.files)
		clear(c.keys)
		c.size = 0
	}
	c.size += len(text) - len(c.files[name])
	c.files[name] = text
	c.keys[name] = ProjectCacheKey(name, text)
}

// Read grants never appear in share.list. They carry no permission to
// run tools, discover other plans or delegate a second time.
const readKind = "project-read"

type ProjectReader struct {
	Task, Attempt, Peer, Pin string
	Key                      []byte `json:",omitempty"`
}
type ProjectRoute struct {
	Key       []byte
	Addresses []string
}

// A producer explicitly requests an introduction only when the consumer is
// not paired. Existing peers and older servers return a plain string ticket.
type ProjectTicket struct {
	Token     string
	Introduce bool
}

func (t *ProjectTicket) UnmarshalJSON(raw []byte) error {
	*t = ProjectTicket{}
	if len(raw) > 0 && raw[0] == '"' {
		return json.Unmarshal(raw, &t.Token)
	}
	type wire ProjectTicket
	return json.Unmarshal(raw, (*wire)(t))
}

type ProjectChunk struct {
	Have          string `json:",omitempty"`
	Path, Attempt string
	Offset        int
}
type ProjectPart struct {
	Bytes            int
	Digest           string
	Node, Pin, Token string `json:",omitempty"`
}
type ProjectIndex struct {
	Standby               string                  `json:"-"` // set only by the receiver for an owned leased operation
	Routes                map[string]ProjectRoute `json:",omitempty"`
	ConditionalGoal       bool                    `json:",omitempty"`
	Task, Attempt, Backup string
	Parts                 map[string]ProjectPart
}

func (idx *ProjectIndex) valid() bool {
	if idx.Backup == "" || len(idx.Parts) > workspace.MaxProjectEntries {
		return false
	}
	names := workspace.ProjectFiles{}
	total := 0
	for path, part := range idx.Parts {
		if _, err := hex.DecodeString(part.Digest); err != nil || len(part.Digest) != 64 || part.Bytes < 0 || part.Bytes > workspace.MaxProjectBytes {
			return false
		}
		total += part.Bytes
		names[path] = ""
	}
	return total <= workspace.MaxProjectBytes && names.Validate() == nil
}

// The coordinator retains its verified snapshot for integration and recovery.
// Register immutable references, never another archive of all ancestors.
func (h *Host) ExposeProject(reader ProjectReader, files map[string]string, goal string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune()
	id, err := h.exposeLocked(reader, files, "", time.Now().Add(6*time.Minute))
	if err == nil {
		h.live[id].brief = goal
	}
	return id, err
}
func (h *Host) exposeLocked(r ProjectReader, files map[string]string, parent string, until time.Time) (string, error) {
	if r.Task == "" || r.Attempt == "" || r.Peer == "" || r.Peer == h.Node || !until.After(time.Now()) {
		return "", c.ErrInvalid
	}
	if h.live == nil {
		h.live = map[string]*live{}
	}
	if h.full() {
		return "", c.ErrConflict
	}
	id := nonce()
	h.live[id] = &live{Share: Share{ID: id, Kind: readKind, Task: r.Task, Peer: r.Peer, Project: true, Expires: until}, bound: r.Attempt, parts: files, parent: parent}
	return id, nil
}

// ReleaseProject is local and only covers coordinator-issued read grants.
func (h *Host) ReleaseProject(r ProjectReader) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.releaseReaderLocked(r, "")
}
func (h *Host) releaseReaderLocked(r ProjectReader, issuer string) {
	for id, g := range h.live {
		if g.Kind != readKind || g.Task != r.Task || g.bound != r.Attempt || g.Peer != r.Peer {
			continue
		}
		if issuer == "" && g.parent == "" {
			delete(h.live, id)
			continue
		}
		if parent := h.live[g.parent]; issuer != "" && parent != nil && parent.Peer == issuer && parent.Project && parent.Kind == "file" {
			delete(h.live, id)
		}
	}
}

// A pre-existing pairing always wins, including a pin mismatch. An unpaired
// reader needs a same-owner introduction from the authenticated issuer.
// This never writes to the trust store or authorizes general RPC.
func (h *Host) checkReader(issuer string, r ProjectReader) ([]byte, error) {
	if h.ProjectPin == nil || r.Peer == h.Node || r.Peer == issuer || r.Pin == "" {
		return nil, c.ErrDenied
	}
	var readerKey []byte
	if pin := h.ProjectPin(r.Peer); pin == "" {
		if len(r.Key) == 0 || h.ProjectEdge == nil {
			return nil, c.ErrOffline
		}
		if !h.ProjectEdge(issuer, r.Peer, r.Pin, r.Key) {
			return nil, c.ErrDenied
		}
		readerKey = r.Key
	} else if pin != r.Pin {
		return nil, c.ErrDenied
	}
	return readerKey, nil
}

func (h *Host) delegateProject(output *live, r ProjectReader) (ProjectTicket, error) {
	readerKey, err := h.checkReader(output.Peer, r)
	if err != nil {
		return ProjectTicket{}, err
	}
	var files workspace.ProjectFiles
	if json.Unmarshal(output.data, &files) != nil || files.Validate() != nil {
		return ProjectTicket{}, c.ErrInvalid
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune()
	if h.live[output.ID] != output {
		return ProjectTicket{}, c.ErrDenied
	}
	for _, g := range h.live {
		if g.Kind != "plan" || !g.Project || g.bound != r.Task || g.Peer != output.Peer {
			continue
		}
		for _, turn := range g.turns {
			if turn.file == output.ID && turn.receipt.Status == c.Committed {
				id, err := h.exposeLocked(r, files, output.ID, minTime(minTime(g.Expires, output.Expires), time.Now().Add(6*time.Minute)))
				if err == nil && len(readerKey) > 0 {
					h.live[id].readerKey = bytes.Clone(readerKey)
					h.live[id].issuerPin = h.ProjectPin(output.Peer)
					return ProjectTicket{Token: id, Introduce: true}, nil
				}
				return ProjectTicket{Token: id}, err
			}
		}
	}
	return ProjectTicket{}, c.ErrDenied
}

// ResolveProjectReader is used only by the authenticated, read-only mesh
// endpoint. A retained socket gives no authority to read a new task.
func (h *Host) ResolveProjectReader(key []byte, ticket string) string {
	if len(key) == 0 || h.ProjectPin == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune()
	for _, v := range h.live {
		if v.Kind != readKind || ticket != "" && ticket != v.ID || !bytes.Equal(key, v.readerKey) {
			continue
		}
		parent := h.live[v.parent]
		if parent != nil && v.issuerPin != "" && h.ProjectPin(parent.Peer) == v.issuerPin {
			return v.Peer
		}
	}
	return ""
}
