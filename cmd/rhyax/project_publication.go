package main

import (
	"context"
	"crypto/rand"
	"path/filepath"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Saved only after successful integration and review. An interrupted
// publisher can finish installing these bytes without another model turn.
type projectPublication struct {
	ID, Digest, Answer     string
	Term, Revision, Serial uint64
}

func (s *station) finishPublication(ctx context.Context, v *voyage, files rhyax.ProjectFiles, answer string) (string, error) {
	tree := rhyax.StepFiles{}
	for name, body := range files {
		tree[name] = []byte(body)
	}
	_, digest, err := tree.Pack()
	if err != nil {
		return "", err
	}
	for {
		if err = v.awaitResume(ctx); err != nil {
			return "", err
		}
		v.mu.Lock()
		if v.pause == nil {
			break
		}
		v.mu.Unlock()
	}
	p := v.view
	if p.Phase != "review" || v.userStopped || ctx.Err() != nil || v.recovery.Edit != nil || len(v.recovery.Pending) != 0 || len(p.Partial) != len(p.Steps) {
		v.mu.Unlock()
		return "", c.ErrConflict
	}
	if old := v.recovery.Publication; old != nil {
		if old.Digest != digest || old.Answer != answer || old.Term != p.Term || old.Revision != p.Revision {
			v.mu.Unlock()
			return "", c.ErrConflict
		}
	} else if p.Parent == "" {
		v.recovery.Publication = &projectPublication{ID: rand.Text(), Digest: digest, Answer: answer, Term: p.Term, Revision: p.Revision, Serial: v.recovery.Serial + 1}
	}
	err = v.saveLocalLocked()
	if err == nil {
		err = v.syncProjectLocked(true)
	}
	v.mu.Unlock()
	if err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	folder, err := s.engine.DeliverProject(p.ID, v.root, files)
	if err != nil {
		return "", err
	}
	v.mu.Lock()
	v.view.Folder = folder
	if p.Parent == "" {
		if v.view.Deliveries == nil {
			v.view.Deliveries = map[string]bridge.Delivery{}
		}
		v.view.Deliveries[""] = bridge.Delivery{Kind: "project", Folder: filepath.Join(v.root, folder), Digest: digest, Files: tree.Names()}
	}
	v.mu.Unlock()
	return answer, nil
}
