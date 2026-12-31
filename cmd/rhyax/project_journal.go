package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// One owner device serializes each task. Automatically routed projects
// also mirror committed sources there, never in public topology gossip.
type projectJournal struct {
	PublicationID string `json:",omitempty"`
	Record        planRecord
	Digests       map[string]string
	Owner         deskChoice
	Term          uint64
	Published     uint64
	Moving        bool
	Automatic     bool `json:",omitempty"`
}

var errProjectFence = errors.New("工程接管记录不可用或司南已变更，已停止派发和写入")

// Caller serializes checkpoint order via the voyage lock. No worker can
// receive an operation before the home has its recovery ticket. Publication
// is a separate single-use decision, never inferred from message delivery.
func (v *voyage) syncProjectLocked(publish bool) error {
	p := v.view
	if !p.Project || p.Home == "" {
		return nil
	}
	s := v.station
	if s == nil || p.Term == 0 || p.Coordinator != s.host.Node || p.CoordinatorPin != s.fingerprint {
		return errProjectFence
	}
	p.Events = nil
	p.Checks = nil
	p.Folder = ""
	p.Targets = nil
	p.Answer = ""
	if publish && v.recovery.Publication != nil {
		v.recovery.Serial = v.recovery.Publication.Serial
	} else {
		v.recovery.Serial++
	}
	j := projectJournal{Record: planRecord{Version: 1, View: p, Resume: v.recovery}, Digests: map[string]string{}}
	if publish && v.recovery.Publication != nil {
		j.PublicationID = v.recovery.Publication.ID
	}
	j.Record.Resume.Publication = nil
	// Discovery can produce more offers than the plan actually uses.
	// Never forward credentials for unused candidates to the next leader.
	j.Record.Resume.Grants = map[string]string{}
	j.Record.Resume.Pins = map[string]string{}
	j.Record.Resume.Profiles = map[string]planningProfile{}
	for _, step := range p.Steps {
		node := step.Node
		j.Record.Resume.Grants[node] = v.recovery.Grants[node]
		j.Record.Resume.Pins[node] = v.recovery.Pins[node]
		if profile, ok := v.recovery.Profiles[node]; ok {
			j.Record.Resume.Profiles[node] = profile
		}
	}
	j.Automatic = v.recovery.Discover && !v.recovery.Explicit && p.Parent == "" && managedOwner(s.host.Owner)
	if j.Automatic {
		j.Record.Files = map[string]rhyax.ProjectFiles{}
	}
	for id := range p.Partial {
		files := v.files[id]
		if len(files) == 0 {
			return errCheckpoint
		}
		body, err := json.Marshal(files)
		if err != nil {
			return errCheckpoint
		}
		j.Digests[id] = projectDigest(string(body))
		if j.Automatic {
			j.Record.Files[id] = files
		}
	}
	raw, err := json.Marshal(j)
	if err != nil {
		return errCheckpoint
	}
	action := "project.save"
	if publish {
		action = "project.publish"
	}
	if p.Home == s.host.Node {
		return s.stageProject(s.host.Node, p.ID, raw, publish)
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.directoryWait(p.Home)+3*time.Second)
	defer cancel()
	if len(raw) > 640<<10 {
		sh, e := s.host.ShareBranch(ctx, p.Home, raw)
		if e != nil {
			return fmt.Errorf("%w: %w", errProjectFence, e)
		}
		defer s.host.Revoke(sh.ID)
		raw, _ = json.Marshal(sh)
		_, err = s.callDesk(ctx, p.Home, deskRequest{Action: "project.bundle", Step: action, ID: p.ID, Data: raw})
	} else {
		_, err = s.callDesk(ctx, p.Home, deskRequest{Action: action, ID: p.ID, Data: raw})
	}
	if err != nil {
		return fmt.Errorf("%w：%w", errProjectFence, err)
	}
	return nil
}
func (s *station) stageProject(actor, id string, data json.RawMessage, publish bool) error {
	var j projectJournal
	if decodeLocal(data, &j) != nil {
		return c.ErrInvalid
	}
	p, r := j.Record.View, j.Record.Resume
	if !validDeskPlanID(id) || p.ID != id || p.Home != s.host.Node || p.Coordinator != actor || p.Term == 0 || p.Swarm || !p.Project || p.Creator == "" ||
		p.Revision == 0 || r.Serial == 0 || j.Record.Version != 1 || j.Record.Root != "" || !validMirror(j) || len(j.Digests) != len(p.Partial) ||
		len(p.Steps) == 0 || r.Local != p.CoordinatorPin || r.deadline() != p.Deadline {
		return c.ErrInvalid
	}
	if publish && (p.Phase != "review" || len(p.Partial) != len(p.Steps) || len(r.Pending) > 0 || r.Edit != nil || !r.active(time.Now())) {
		return c.ErrConflict
	}
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	if s.leaderPin(actor) != p.CoordinatorPin || p.CoordinatorPin == "" {
		return c.ErrDenied
	}
	old, exists := d.state.Projects[id]
	// A lost publish acknowledgement can only confirm the same immutable
	// decision. Never mutate or rewind the witness on this path.
	if exists && publish && j.PublicationID != "" && old.PublicationID == j.PublicationID && old.Published == p.Revision &&
		old.Term == p.Term && old.Owner.Node == actor && old.Owner.Pin == p.CoordinatorPin &&
		old.Record.View.Creator == p.Creator && old.Record.View.Revision == p.Revision && old.Record.View.Phase == "review" && r.Serial == old.Record.Resume.Serial &&
		!old.Moving && maps.Equal(old.Digests, j.Digests) && maps.Equal(old.Record.View.Required, p.Required) {
		return nil
	}
	if !exists {
		if p.Term != 1 {
			return c.ErrDenied
		}
		if actor != p.Creator {
			expected, ok := d.state.Submitted[id]
			if !ok || p.Creator != s.host.Node || expected.Choice.Node != actor || expected.Choice.Pin != p.CoordinatorPin {
				return c.ErrDenied
			}
		}
		old.Owner = deskChoice{actor, p.CoordinatorPin, p.Generation, p.Issuer}
		old.Term = 1
	} else if old.Term != p.Term || old.Owner.Node != actor || old.Owner.Pin != p.CoordinatorPin || old.Record.View.Creator != p.Creator ||
		old.Record.View.Deadline != p.Deadline || r.Serial <= old.Record.Resume.Serial || p.Revision < old.Record.View.Revision {
		return c.ErrConflict
	}
	j.Term = old.Term
	j.Owner = old.Owner
	if !publish {
		j.PublicationID = ""
	}
	j.Published = old.Published
	j.Moving = false
	if old.Record.View.Phase == "cancelled" {
		return c.ErrConflict
	}
	if publish {
		if j.Published >= p.Revision {
			return c.ErrConflict
		}
		j.Published = p.Revision
	}
	return d.update(func(st *deskState) {
		if st.Projects == nil {
			st.Projects = map[string]projectJournal{}
		}
		for k, h := range st.Projects {
			if k != id && !h.Record.Resume.Until.IsZero() && time.Since(h.Record.Resume.Until) > time.Hour {
				delete(st.Projects, k)
			}
		}
		st.Projects[id] = j
		if actor != s.host.Node {
			st.remember(compactPlan(p))
		} else {
			delete(st.Remote, id)
			delete(st.Copies, id)
		}
	})
}

func (s *station) projectRPC(ctx context.Context, actor string, q deskRequest) (any, error) {
	if !validDeskPlanID(q.ID) {
		return nil, c.ErrInvalid
	}
	switch q.Action {
	case "project.recover":
		return s.readOutstanding(ctx, actor, q)
	case "project.bundle":
		return s.receiveJournal(ctx, actor, q)
	case "project.save", "project.publish":
		return true, s.stageProject(actor, q.ID, q.Data, q.Action == "project.publish")
	case "project.owner":
		d := &s.desk
		d.mu.Lock()
		defer d.mu.Unlock()
		j, ok := d.state.Projects[q.ID]
		if !ok {
			return nil, c.ErrNotFound
		}
		return projectOwner{j.Owner.Node, j.Term}, nil
	case "project.check", "project.activate":
		var j projectJournal
		if decodeLocal(q.Data, &j) != nil || j.Record.View.ID != q.ID || j.Record.View.Home != actor || j.Owner.Node != s.host.Node || j.Owner.Pin != s.fingerprint || j.Term != j.Record.View.Term+1 || !j.Moving {
			return nil, c.ErrDenied
		}
		return s.importProject(ctx, j, q.Action == "project.check")
	}
	return nil, c.ErrUnsupported
}

// Check the new owner's permissions before fencing the old one. Then
// compare-and-swap the exact checkpoint that was inspected. Partial transfer
// may only be retried to the same target; never roll back the term.
func (s *station) takeProject(ctx context.Context, id string) (string, error) {
	d := &s.desk
	d.mu.Lock()
	j, ok := d.state.Projects[id]
	choice := d.state.Choice
	trusted := s.leaderPin(choice.Node) == choice.Pin && choice.Pin != ""
	d.mu.Unlock()
	p := j.Record.View
	if !ok || !trusted || p.Home != s.host.Node || !j.Record.Resume.active(time.Now()) {
		return "", c.ErrConflict
	}
	if j.Owner.Node == choice.Node && !j.Moving {
		if p.Former != "" {
			return id, nil
		}
		return "", c.ErrConflict
	}
	if p.Phase == "completed" || p.Phase == "cancelled" || j.Published >= p.Revision || j.Moving && (j.Owner.Node != choice.Node || j.Owner.Pin != choice.Pin) {
		return "", c.ErrConflict
	}
	if !j.Moving {
		j.Owner = choice
		j.Moving = true
		j.Term++
		raw, err := json.Marshal(j)
		if err != nil {
			return "", err
		}
		if _, err = s.callDesk(ctx, choice.Node, deskRequest{Action: "project.check", ID: id, Data: raw}); err != nil {
			return "", err
		}
		d.mu.Lock()
		now := d.state.Projects[id]
		if d.state.Choice != choice || now.Moving || now.Term+1 != j.Term || now.Record.Resume.Serial != j.Record.Resume.Serial || now.Published != j.Published {
			d.mu.Unlock()
			return "", c.ErrConflict
		}
		err = d.update(func(st *deskState) { st.Projects[id] = j })
		d.mu.Unlock()
		if err != nil {
			return "", err
		}
	}
	raw, err := json.Marshal(j)
	if err != nil {
		return "", err
	}
	_, err = s.callDesk(ctx, j.Owner.Node, deskRequest{Action: "project.activate", ID: id, Data: raw})
	if err != nil {
		return "", err
	}
	return id, nil
}
