package rhyax

import (
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type Delivery struct {
	ID     string `json:"id"`
	Task   string `json:"task"`
	Path   string `json:"path"`
	At     int64  `json:"at"`
	Root   string `json:"root,omitempty"`
	Digest string `json:"digest,omitempty"`
}

func (e *Engine) recordDelivery(a *Axon, action workspace.Action) {
	digest := action.DeliveryDigest()
	if digest == "" && action.Tool != "trash_file" {
		return
	}
	e.recordVerified(a, action.Args.Path, digest)
}

func (e *Engine) recordVerified(a *Axon, path, digest string) {
	e.state.Deliveries = slices.DeleteFunc(e.state.Deliveries, func(v Delivery) bool {
		return v.Root == e.state.Workspace && filepath.Clean(v.Path) == filepath.Clean(path)
	})
	if digest == "" || workspace.Redact(path) != path {
		return
	}
	task := a.Relay
	if task == "" {
		task = a.Request
	}
	if task == "" {
		return
	}
	e.state.Deliveries = append(e.state.Deliveries, Delivery{ID: rand.Text(), Task: task, Path: path, At: time.Now().UnixMilli(), Root: e.state.Workspace, Digest: digest})
}

// StagedInputPath returns the original relative path inside a StepRun input.
// Callers must also prove the original belongs to this task and matches its bytes.
func StagedInputPath(path string) (string, bool) {
	dir, rel, _ := strings.Cut(path, "/")
	id, ok := strings.CutPrefix(dir, "input-")
	return rel, ok && len(id) == 26 && strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == "" && rel != ""
}

// Keep the full audit trail, including inputs explicitly re-exported by a
// reviewer. Collapse only byte-identical copies under the runtime's own
// staging directories, never user folders with coincidentally equal bytes.
func (e *Engine) visibleDeliveries() []Delivery {
	return visibleAt(e.state.Workspace, e.state.Deliveries)
}
func visibleAt(workspaceRoot string, entries []Delivery) []Delivery {
	type artifact struct{ task, name, digest string }
	original := make(map[artifact]bool)
	// A downstream node may return an unchanged upstream file at the root
	// of its own output bundle. Compare the full path within each bundle.
	staged := make(map[artifact]bool)
	copies := make(map[string]artifact)
	// Check before deduplication: a surviving verified replica must take the
	// place of an absent original. An unavailable drive is not a deletion.
	missing := map[string]bool{}
	root, rootErr := os.Stat(workspaceRoot)
	for _, v := range entries {
		if v.Root != workspaceRoot {
			continue
		}
		if rootErr == nil && root.IsDir() && filepath.IsLocal(v.Path) {
			if _, err := os.Stat(filepath.Join(v.Root, v.Path)); errors.Is(err, os.ErrNotExist) {
				missing[v.ID] = true
				continue
			}
		}
		if v.Digest == "" || filepath.IsAbs(v.Path) {
			continue
		}
		p := filepath.ToSlash(v.Path)
		dir, tail, _ := strings.Cut(p, "/")
		sub, rel, _ := strings.Cut(tail, "/")
		key := artifact{v.Task, p, v.Digest}
		switch {
		case strings.HasPrefix(dir, "axon-") && len(dir) > 5 && strings.Trim(dir[5:], "0123456789") == "" && tail != "" && v.Task != "":
			if rel, ok := StagedInputPath(tail); ok {
				key.name = rel
				copies[v.ID] = key
			} else {
				key.name = tail
				if staged[key] {
					copies[v.ID] = key
				}
				staged[key] = true
				original[key] = true
			}
		case actorPath.MatchString(dir) && sub == v.Task && strings.HasPrefix(rel, dir+"/"+sub+"/"):
			key.name = rel
			copies[v.ID] = key
		default:
			original[key] = true
		}
	}
	var result []Delivery
	for _, v := range entries {
		if v.Root == workspaceRoot {
			if key, ok := copies[v.ID]; ok && original[key] {
				continue
			}
			if missing[v.ID] {
				continue
			}
			v.Root, v.Digest = "", ""
			result = append(result, v)
		}
	}
	return result
}

// A command or user may remove files without any state mutation. Compare
// the active console projection outside the engine lock, and publish only a
// real change. A concurrent commit already invalidates that projection.
func (e *Engine) RefreshDeliveries() error {
	e.mu.Lock()
	if e.stopped || e.console == nil || len(e.state.Deliveries) == 0 {
		e.mu.Unlock()
		return nil
	}
	version, root, entries := e.state.Version, e.state.Workspace, slices.Clone(e.state.Deliveries)
	e.mu.Unlock()
	fresh := visibleAt(root, entries)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopped || e.state.Version != version || e.console == nil || slices.Equal(fresh, e.consoleFiles) {
		return nil
	}
	if err := e.commit(); err != nil {
		e.rollback()
		return err
	}
	return nil
}

// ProjectFiles only exposes the currently selected workspace's recorded files.
func (e *Engine) ProjectFiles(id string) (Delivery, []Delivery) {
	e.mu.Lock()
	defer e.mu.Unlock()
	list := e.visibleDeliveries()
	for _, entry := range list {
		if entry.ID == id {
			return entry, slices.DeleteFunc(list, func(f Delivery) bool { return f.Task != entry.Task })
		}
	}
	return Delivery{}, nil
}

func (e *Engine) Delivery(id string) ([]byte, error) {
	e.mu.Lock()
	for _, v := range e.state.Deliveries {
		if v.ID == id && v.Root == e.state.Workspace && e.space != nil && !e.stopped {
			w, err := e.space.FileView()
			e.mu.Unlock()
			if err != nil {
				return nil, err
			}
			defer w.Close()
			if filepath.IsAbs(v.Path) && e.localFiles {
				bound, rel, err := w.LocalTarget(v.Path)
				if err != nil {
					return nil, err
				}
				if bound != w {
					defer bound.Close()
				}
				return bound.Delivery(rel, v.Digest)
			}
			return w.Delivery(v.Path, v.Digest)
		}
	}
	e.mu.Unlock()
	return nil, errors.New("文件不可用")
}

func (e *Engine) ImportAttachment(root, name string, src io.Reader) (string, error) {
	e.mu.Lock()
	if e.stopped || e.space == nil || root == "" || root != e.state.Workspace {
		e.mu.Unlock()
		return "", errors.New("工作目录已变化")
	}
	w, err := e.space.FileView()
	e.mu.Unlock()
	if err != nil {
		return "", err
	}
	defer w.Close()
	return w.Import(name, src)
}
