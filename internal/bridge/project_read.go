package bridge

import (
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// A consumer can reuse a file only within its original plan grant. It still
// performs an authenticated conditional read for every new assignment.
type ProjectCache struct {
	mu    sync.Mutex
	files map[string]string
	size  int
}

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
	if c.size-len(c.files[name])+len(text) > 1<<20 || len(c.files) >= 96 {
		clear(c.files)
		c.size = 0
	}
	c.size += len(text) - len(c.files[name])
	c.files[name] = text
}

// Read grants never appear in share.list. They carry no permission to
// run tools, discover other plans or delegate a second time.
const readKind = "project-read"

type ProjectReader struct{ Task, Attempt, Peer, Pin string }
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
	Task, Attempt, Backup string
	Parts                 map[string]ProjectPart
}

func (idx *ProjectIndex) valid() bool {
	if idx.Backup == "" || len(idx.Parts) > 96 {
		return false
	}
	names := workspace.ProjectFiles{}
	total := 0
	for path, part := range idx.Parts {
		if _, err := hex.DecodeString(part.Digest); err != nil || len(part.Digest) != 64 || part.Bytes < 0 || part.Bytes > 256<<10 {
			return false
		}
		total += part.Bytes
		names[path] = ""
	}
	return total <= 1<<20 && names.Validate() == nil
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
	if len(h.live) >= 64 {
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

func (h *Host) delegateProject(output *live, r ProjectReader) (string, error) {
	if h.ProjectPin == nil || r.Peer == h.Node || r.Peer == output.Peer || r.Pin == "" {
		return "", c.ErrDenied
	}
	// Both sides must already know this peer with the same identity.
	if pin := h.ProjectPin(r.Peer); pin == "" {
		return "", c.ErrOffline
	} else if pin != r.Pin {
		return "", c.ErrDenied
	}
	var files workspace.ProjectFiles
	if json.Unmarshal(output.data, &files) != nil || files.Validate() != nil {
		return "", c.ErrInvalid
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune()
	if h.live[output.ID] != output {
		return "", c.ErrDenied
	}
	for _, g := range h.live {
		if g.Kind != "plan" || !g.Project || g.bound != r.Task || g.Peer != output.Peer {
			continue
		}
		for _, turn := range g.turns {
			if turn.file == output.ID && turn.receipt.Status == c.Committed {
				return h.exposeLocked(r, files, output.ID, minTime(minTime(g.Expires, output.Expires), time.Now().Add(6*time.Minute)))
			}
		}
	}
	return "", c.ErrDenied
}
