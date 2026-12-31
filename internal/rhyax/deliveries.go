package rhyax

import (
	"crypto/rand"
	"errors"
	"io"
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
	if n := len(e.state.Deliveries); n > 256 {
		e.state.Deliveries = slices.Clone(e.state.Deliveries[n-256:])
	}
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
	type artifact struct{ task, name, digest string }
	original := make(map[artifact]bool)
	// A downstream node may return an unchanged upstream file at the root
	// of its own output bundle. Compare the full path within each bundle.
	staged := make(map[artifact]bool)
	copies := make(map[string]artifact)
	for _, v := range e.state.Deliveries {
		if v.Root != e.state.Workspace || v.Digest == "" || filepath.IsAbs(v.Path) {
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
	for _, v := range e.state.Deliveries {
		if v.Root == e.state.Workspace {
			if key, ok := copies[v.ID]; ok && original[key] {
				continue
			}
			v.Root, v.Digest = "", ""
			result = append(result, v)
		}
	}
	return result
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
