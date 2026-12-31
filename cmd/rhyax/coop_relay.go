package main

import (
	"maps"
	"slices"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// A slot keeps its role and edges. Within a job an owner can occupy only one
// slot, ever, so (job, peer, pairing pin) identifies one writer incarnation.
type codeMove struct {
	Slot     int
	From, To string
	Files    int
	At       int64
}

type codeStart struct {
	Slot, Pass, Version int
	Request             string
	At                  int64
}

func (j *coopJob) currentWriter(i int, peer, pin string) bool {
	return i >= 0 && i < len(j.Spec.Parties) && j.Spec.Parties[i].Peer == peer && j.Pins[i] == pin && j.Reports[i].State != "left"
}

func (j *coopJob) sourcePeer(peer, pin string) bool {
	if j.OriginPin != "" {
		return j.Spec.Origin == peer && j.OriginPin == pin
	}
	i := slices.IndexFunc(j.Spec.Parties, func(p coopParty) bool { return p.Peer == peer })
	return j.currentWriter(i, peer, pin)
}

// Called under the collaboration lock from both push and poll. Keep the
// controller's last verified tree, never a departing peer's last message.
func (s *station) departLocked(j *coopJob, i int) {
	r := &j.Reports[i]
	if j.terminal() || r.State == "left" {
		return
	}
	r.State = "left"
	peer := j.Spec.Parties[i].Peer
	if !j.Spec.Project || !j.Bound {
		s.hangLocked(j, "协作者 "+peer+" 已退出")
		return
	}
	j.Phase = "running"
	if j.Reason == "等待连接恢复 · "+peer {
		j.Reason = ""
	}
	j.Build.Allowed[i] = nil
	delete(j.Build.Pending, i)
	delete(j.Build.Missing, i)
	if run := s.coop.runs[j.Spec.ID]; run != nil {
		if run.cancelReview != nil {
			run.cancelReview()
		}
		for grant, pin := range run.grants {
			if j.Pins[i] == pin {
				delete(run.grants, grant)
				s.host.Revoke(grant)
			}
		}
	}
	// Downstream turns may finish against their immutable inputs. They can
	// certify the new tree only if those inputs are still byte-identical.
	if j.Build.Refresh == nil {
		j.Build.Refresh = map[int]bool{}
	}
	for k := range j.Reports {
		if k != i && j.upstream(k, i) {
			j.Build.Refresh[k] = true
		}
	}
	_ = s.coop.change(j)
}

func (j *coopJob) upstream(k, i int) bool {
	seen := map[int]bool{}
	var visit func(int) bool
	visit = func(n int) bool {
		if seen[n] {
			return false
		}
		seen[n] = true
		for _, d := range j.Spec.Parties[n].Depends {
			if d == i || visit(d) {
				return true
			}
		}
		return false
	}
	return visit(k)
}

func (s *station) replaceLocked(j *coopJob, old, next string) error {
	if j.Spec.Origin != s.host.Node || !j.Spec.Project || !j.Bound || j.Phase != "running" {
		return c.ErrDenied
	}
	i := slices.IndexFunc(j.Spec.Parties, func(p coopParty) bool { return p.Peer == old })
	if i < 0 || i == j.Index || !j.replaceable(i, time.Now()) {
		return c.ErrConflict
	}
	pin := s.coopEpoch(next)
	owner, _, ok := strings.Cut(next, "/")
	if !ok || owner == "" || pin == "" || len(next) > 256 {
		return c.ErrDenied
	}
	for _, p := range j.Spec.Parties {
		if strings.HasPrefix(p.Peer, owner+"/") {
			return c.ErrDenied
		}
	}
	for _, m := range j.Build.Moves {
		if strings.HasPrefix(m.From, owner+"/") {
			return c.ErrDenied
		}
	}
	if j.Reports[i].State != "left" {
		s.departLocked(j, i)
		if j.terminal() {
			return c.ErrConflict
		}
	}
	r := &j.Reports[i]
	if r.Code != nil {
		j.Build.Seeds[i] = maps.Clone(r.Code.Tree)
	}
	j.Build.Moves = append(j.Build.Moves, codeMove{Slot: i, From: old, To: next, At: time.Now().UnixMilli(), Files: len(j.Build.Seeds[i])})
	// The replacement gets a new invitation, even if the job has already
	// run longer than the lifetime of its original invitation.
	j.Spec.Until = coopInviteUntil()
	j.Spec.Parties[i].Peer = next
	j.Pins[i] = pin
	*r = coopReport{Graph: r.Graph}
	return nil
}

// Clear a dependency barrier without dispatch if the replacement published
// the same inputs. A changed manifest needs a fresh turn on that branch only.
func (j *coopJob) settleInputs() {
	if j.Build == nil || len(j.Build.Refresh) == 0 {
		return
	}
	for {
		before := len(j.Build.Refresh)
		for i := range j.Build.Refresh {
			r := j.Reports[i]
			if r.State != "done" || r.Code == nil {
				continue
			}
			if w, err := j.codeWork(i); err == nil && w != nil && r.Code.sameInputs(w.Read) {
				delete(j.Build.Refresh, i)
			}
		}
		if before == len(j.Build.Refresh) {
			return
		}
	}
}

// A poll can report the current turn or acknowledge a pending dispatch.
// A completed turn is immutable. No unsolicited pass may publish files.
func validCodeReply(prev, next coopReport, w *codeWork) bool {
	if w != nil && next.Code != nil && next.Code.Pass == w.Pass {
		return next.Code.Request == coopSum(w) && next.Code.InputHash == coopSum(w.Read)
	}
	if prev.Code == nil || next.Code == nil {
		return prev.Code == next.Code
	}
	if next.Code.Revision < prev.Code.Revision || (next.Code.Revision == prev.Code.Revision && !maps.Equal(next.Code.Tree, prev.Code.Tree)) {
		return false
	}
	if prev.State == "done" {
		return next.State == "done" && coopSum(prev.Code) == coopSum(next.Code) && prev.Version == next.Version
	}
	return prev.Code.Pass == next.Code.Pass && prev.Code.Request == next.Code.Request && prev.Code.InputHash == next.Code.InputHash
}

// Participants receive just the new display roster. It cannot alter this
// participant, the origin, its pairing, the agreed roles or dependency DAG.
func (j *coopJob) updateRoster(peers []string) error {
	spec := j.Spec
	if !spec.Project || len(peers) != len(spec.Parties) {
		return c.ErrInvalid
	}
	spec.Parties = slices.Clone(spec.Parties)
	for i, p := range spec.Parties {
		if (i == j.Index || p.Peer == spec.Origin) && peers[i] != p.Peer {
			return c.ErrDenied
		}
		spec.Parties[i].Peer = peers[i]
	}
	if !validStoredSpec(spec) {
		return c.ErrInvalid
	}
	j.Spec = spec
	j.NoteBy = j.authorsFor(spec)
	return nil
}
