package main

import (
	"context"
	"regexp"
	"slices"
	"strings"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

var changeIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{16,64}$`)

// Only the origin sequences edits. A participant can contribute to the joint
// task it accepted, never a direct delegation or another writer's slot.
func (j *coopJob) canAmend(index int) bool {
	if j.Spec.Mode != "joint" || index < 0 || index >= len(j.Reports) {
		return false
	}
	switch j.Reports[index].State {
	case "bound", "running", "done":
		return j.Bound
	}
	return false
}

func (s *station) addCoopNote(ctx context.Context, id, token, text string) (any, error) {
	b := &s.coop
	b.Lock()
	j := b.state.Jobs[id]
	if j == nil {
		b.Unlock()
		return nil, c.ErrNotFound
	}
	if j.Spec.Origin == s.host.Node {
		defer b.Unlock()
		return b.appendNoteLocked(j, s.host.Node, token, text)
	}
	if j.terminal() || len(j.PeerStates) == 0 || !j.canAmend(j.Index) || !changeIDPattern.MatchString(token) || strings.TrimSpace(text) == "" || !cleanCoop(text, 128<<10) {
		b.Unlock()
		return nil, c.ErrDenied
	}
	peer, pin := j.Spec.Origin, j.OriginPin
	b.Unlock()
	// Do not hold the book across a round trip or optimistically mark a
	// version applied. Normal control messages deliver the ordered prefix
	// together with any updated upstream files.
	var ok bool
	err := s.coopCall(ctx, peer, pin, "amend", coopWire{ID: id, ChangeID: token, Notes: []string{text}}, &ok)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, c.ErrConflict
	}
	return true, nil
}

func (b *coopBook) appendNoteLocked(j *coopJob, author, token, text string) (any, error) {
	if token != "" && !changeIDPattern.MatchString(token) {
		return nil, c.ErrInvalid
	}
	key := author + ":" + token
	if pos, ok := j.NoteReceipts[key]; ok && token != "" {
		if pos < 0 || pos >= len(j.Notes) || j.Notes[pos] != text {
			return nil, c.ErrConflict
		}
		return true, nil
	}
	if j.terminal() || strings.TrimSpace(text) == "" || !cleanCoop(text, 128<<10) || !coopNotesFit(j.Notes, text) {
		return nil, c.ErrDenied
	}
	pos := len(j.Notes)
	if token != "" {
		if j.NoteReceipts == nil {
			j.NoteReceipts = map[string]int{}
		}
		j.NoteReceipts[key] = pos
	}
	if author != j.Spec.Origin {
		if j.NoteBy == nil {
			j.NoteBy = map[int]string{}
		}
		j.NoteBy[pos] = author
	}
	// Supersede only the in-flight verdict, not the job or its workers.
	obsolete := j.Spec.Project && j.Phase == "review"
	if obsolete {
		j.Phase = "running"
	}
	j.Notes = append(j.Notes, text)
	if err := b.change(j); err != nil {
		j.Notes = j.Notes[:pos]
		delete(j.NoteReceipts, key)
		delete(j.NoteBy, pos)
		return nil, err
	}
	if obsolete {
		if run := b.runs[j.Spec.ID]; run != nil && run.cancelReview != nil {
			run.cancelReview()
		}
	}
	return true, nil
}

// Keep a former contributor's identity out of a new invitation.
func (j *coopJob) authorsFor(spec coopSpec) map[int]string {
	if len(j.NoteBy) == 0 {
		return nil
	}
	out := make(map[int]string, len(j.NoteBy))
	for i, author := range j.NoteBy {
		if !slices.ContainsFunc(spec.Parties, func(p coopParty) bool { return p.Peer == author }) {
			author = "former"
		}
		out[i] = author
	}
	return out
}

func (m coopWire) validAuthors(spec coopSpec, old *coopJob) bool {
	for i, who := range m.NoteBy {
		if i < 0 || i >= len(m.Notes) || spec.Mode != "joint" || who == "" || who != "former" && !slices.ContainsFunc(spec.Parties, func(p coopParty) bool { return p.Peer == who }) {
			return false
		}
		if old != nil && i < len(old.Notes) && old.NoteBy[i] != "" && old.NoteBy[i] != who && !(who == "former" && old.NoteBy[i] != "") {
			return false
		}
	}
	if old != nil {
		for i := range old.NoteBy {
			if m.NoteBy[i] == "" {
				return false
			}
		}
	}
	return true
}

// An observer gets coarse state only. The origin's reports and the worker's
// own receipt remain the only authorities for execution and finalization.
func (j *coopJob) publicStates() []string {
	if j.Spec.Mode != "joint" || !j.Bound {
		return nil
	}
	states := make([]string, len(j.Reports))
	for i, r := range j.Reports {
		states[i] = r.State
		switch {
		case r.State == "left" || r.State == "failed":
		case j.Build != nil && j.Build.Missing[i] != 0:
			states[i] = "disconnected"
		case j.Build != nil && j.Build.Refresh[i] || r.State == "done" && r.Version < len(j.Notes):
			states[i] = "updating"
		}
	}
	return states
}

func (j *coopJob) applyPeerStates(states []string) bool {
	if j.Spec.Mode != "joint" || len(states) != len(j.Reports) || slices.Equal(states, j.PeerStates) {
		return false
	}
	for _, v := range states {
		switch v {
		case "", "invited", "accepted", "preparing", "ready", "bound", "running", "done", "failed", "left", "disconnected", "updating":
		default:
			return false
		}
	}
	j.PeerStates = slices.Clone(states)
	return true
}

// Apply to the detached UI copy only, including historical jobs whose final
// receipt proves that the origin had already verified every branch.
func (j *coopJob) projectPeerStates() {
	if j.Spec.Mode != "joint" || j.OriginPin == "" {
		return
	}
	for i := range j.Reports {
		if i == j.Index {
			continue
		}
		if j.Phase == "done" {
			j.Reports[i].State = "done"
		} else if i < len(j.PeerStates) {
			j.Reports[i].State = j.PeerStates[i]
		}
	}
}
