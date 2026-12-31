package main

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"time"
)

// Only the original coordinator can publish a change of source availability.
// It never deletes a peer's files or removes historical work receipts. A
// missing replica, unavailable drive or access error says nothing about origin.
func (p planProgress) missingSource(step string) bool {
	return p.Unavailable[step] != "" && p.Unavailable[step] == p.Deliveries[step].Digest
}

func (s *station) checkPlanFiles(v *voyage, root string) {
	v.mu.Lock()
	if v.view.Phase != "completed" || v.view.Parent != "" || v.view.Coordinator != s.host.Node || len(v.view.Deliveries) == 0 || root == "" {
		v.mu.Unlock()
		return
	}
	p := copyPlanFolders(v.view)
	v.mu.Unlock()
	next := maps.Clone(p.Unavailable)
	if next == nil {
		next = map[string]string{}
	}
	for id, d := range p.Deliveries {
		if d.Folder == "" || d.Digest == "" || len(d.Files) == 0 || filepath.Dir(d.Folder) != root || p.Applied[id] != p.Required[id] {
			continue
		}
		if localDeliveryMissing(d.Folder, d.Files) {
			if info, err := os.Stat(root); err == nil && info.IsDir() {
				next[id] = d.Digest
			}
		} else if p.missingSource(id) {
			if _, err := s.engine.ReadStepFiles(d.Folder, d.Files, d.Digest); err == nil {
				delete(next, id)
			}
		}
	}
	if maps.Equal(next, p.Unavailable) {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.view.Phase != "completed" || v.view.Updated != p.Updated || v.view.Revision != p.Revision || v.view.Term != p.Term {
		return
	}
	v.view.Unavailable = next
	v.view.Updated = max(p.Updated+1, time.Now().UnixMilli())
	var err error
	if v.archived || !v.view.Project && !v.view.Resumable {
		receipt := v.view
		if !v.archived {
			receipt.Assignments = v.labelsLocked()
		}
		receipt.Editable = false
		err = v.writeRecordLocked(planRecord{Version: 2, View: receipt, Root: v.root, Resume: continuation{Local: s.fingerprint}})
	} else {
		err = v.saveLocalLocked()
	}
	if err != nil {
		v.view.Unavailable = p.Unavailable
		v.view.Updated = p.Updated
	}
}

func localDeliveryMissing(folder string, files []string) bool {
	for _, name := range files {
		if !filepath.IsLocal(name) {
			continue
		}
		_, err := os.Stat(filepath.Join(folder, name))
		if errors.Is(err, os.ErrNotExist) {
			return true
		}
	}

	return false
}

// A worker may remove its own project after delivery. This is a local UI
// detail only. Never erase the transfer receipt or trigger a new download.
type desktopPlan struct {
	planProgress
	LocalMissing map[string]bool `json:"localMissing,omitempty"`
}

func (s *station) desktopPlans() []desktopPlan {
	plans := s.allPlans()
	out := make([]desktopPlan, len(plans))
	if len(plans) == 0 {
		return out
	}
	root := s.engine.PlanRoot()
	for i, p := range plans {
		out[i].planProgress = p
		if root == "" || p.Phase != "completed" {
			continue
		}
		for id, d := range p.Deliveries {
			if d.Folder == "" || d.Digest == "" || filepath.Dir(d.Folder) != root || !localDeliveryMissing(d.Folder, d.Files) {
				continue
			}
			if out[i].LocalMissing == nil {
				out[i].LocalMissing = make(map[string]bool)
			}
			out[i].LocalMissing[id] = true
		}
	}
	return out
}
