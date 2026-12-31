package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	"github.com/doc66666/Rhyaxon/internal/checkpoint"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Public plans carry opaque branch numbers. Registration pins, internal node
// names, approvals and work handles never appear in an invitation.
type coopProfile struct{ Name, Manual, Summary string }
type coopRule struct {
	Peer, Epoch            string
	Simple, Joint, Project bool
}
type coopParty struct {
	Outputs                []string `json:",omitempty"`
	Peer, Role, Preference string
	Depends                []int
}
type coopSpec struct {
	Project                bool
	Contract               string `json:",omitempty"`
	ID, Origin, Mode, Goal string
	Round                  int
	Parties                []coopParty
	Until                  int64
}
type coopStep struct {
	Name  string
	Needs []int
}

// Counts only. Private device identities, step IDs, inputs and control
// handles never cross the subnet boundary in a progress update.
type coopProgress struct {
	Steps, Active, Done int
}
type coopReport struct {
	SharedView          bool          `json:",omitempty"`
	Outputs             []string      `json:",omitempty"`
	Progress            *coopProgress `json:",omitempty"`
	Code                *coopCode     `json:",omitempty"`
	State, Text, Reason string
	Graph               []coopStep
	Version             int
	Reused              bool
}
type coopJob struct {
	PeerStates                      []string   `json:",omitempty"`
	Build                           *coopBuild `json:",omitempty"`
	Spec                            coopSpec
	Phase, Reason, Answer, Previous string
	NoteBy                          map[int]string `json:",omitempty"`
	Notes                           []string
	Reports                         []coopReport
	Index                           int
	Paused                          bool
	Child                           string
	Updated                         int64
	Created                         int64 `json:",omitempty"`
	Files                           []coopFile
	Versions                        []coopFile `json:",omitempty"`
	Attachments                     []coopAttachment
	Requested                       []coopParty `json:",omitempty"`
	HandoffNames                    []string    `json:",omitempty"`
	// Private, not included in the network projection.
	NoteReceipts map[string]int `json:",omitempty"`
	Pins         []string
	OriginPin    string
	Bound        bool
	Inputs       []string
	Receiving    bool             `json:",omitempty"`
	Inherited    []string         `json:",omitempty"`
	Dependencies map[int][]string `json:",omitempty"`
	Gathering    bool             `json:",omitempty"`
}
type coopState struct {
	Local, Topology string
	Profile         coopProfile
	Auto            []coopRule
	SimpleGrants    map[string]string
	Jobs            map[string]*coopJob
	Unconfirmed     map[string][]int `json:",omitempty"`
}
type coopBook struct {
	sites projectSites
	sync.Mutex
	invitation chan struct{}
	notify     func(string)
	ctx        context.Context
	cancel     context.CancelFunc
	dir        string
	state      coopState
	profiling  chan struct{}
	runs       map[string]*coopRun
	wg         sync.WaitGroup
}
type coopRun struct {
	cancelReview   context.CancelFunc
	child          *voyage // saved participant waits for a fresh message from this origin
	contact        time.Time
	resumeTransfer bool
	parked         bool
	ctx            context.Context
	cancel         context.CancelFunc
	gate           *coopGate
	grants         map[string]string
}
type coopGate struct {
	parent string
	ready  chan []coopStep
	start  chan string
}
type coopCommand struct {
	ChangeID                   string `json:",omitempty"`
	Project                    bool
	Mode, Goal, Text, Previous string
	Parties                    []coopParty
	Auto                       []coopRule
	Name, Manual               string
	Inherit                    bool
}
type coopWire struct {
	PeerStates    []string       `json:",omitempty"`
	ChangeID      string         `json:",omitempty"`
	NoteBy        map[int]string `json:",omitempty"`
	Roster        []string       `json:",omitempty"`
	Want          codeTree       `json:",omitempty"`
	Work          *codeWork      `json:",omitempty"`
	ID, Action    string
	Previous      string           `json:",omitempty"`
	Known         string           `json:",omitempty"`
	SameNotes     bool             `json:",omitempty"`
	Spec          *coopSpec        `json:",omitempty"`
	Graphs        [][]coopStep     `json:",omitempty"`
	Inherited     []string         `json:",omitempty"`
	Dependencies  map[int][]string `json:",omitempty"`
	Inputs, Notes []string         `json:",omitempty"`
	Pause         bool
}
type coopContact struct {
	Peer, Owner string
	Online      bool
}

func coopCopy[T any](v T) T {
	raw, _ := json.Marshal(v)
	var out T
	_ = json.Unmarshal(raw, &out)
	return out
}
func coopSum(v any) string {
	raw, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
func cleanCoop(text string, n int) bool { return len(text) <= n && workspace.Redact(text) == text }
func (s *station) openCoop(dir string) error {
	b := &s.coop
	b.Lock()
	defer b.Unlock()
	defer func() {
		// Unclaimed children cannot be run independently.
		for _, v := range s.plans.children {
			_ = v.forget()
		}
		s.plans.children = nil
	}()
	b.dir = dir
	b.state = coopState{Local: s.fingerprint, Jobs: map[string]*coopJob{}}
	changed := false
	data, err := os.ReadFile(filepath.Join(dir, "collaboration.json"))
	if err == nil {
		if json.Unmarshal(data, &b.state) != nil || b.state.Local != s.fingerprint || b.state.Jobs == nil {
			return c.ErrInvalid
		}
		for _, j := range b.state.Jobs {
			if s.resumeCollaboration(j) {
				continue
			}
			if s.canRecoverProject(j) && (j.Spec.Origin == s.host.Node || s.resumeCommitted) {
				if j.Spec.Origin == s.host.Node && !s.resumeCommitted {
					j.Phase = "recovering"
					j.Reason = "已保存工程进度。确认恢复后可能产生模型费用。"
					j.Paused = true
				}
				continue
			}
			if !j.terminal() && (j.Phase != "invited" || j.Spec.Until <= time.Now().UnixMilli()) {
				j.Paused = false
				j.Updated = max(j.Updated+1, time.Now().UnixMilli())
				j.Phase = "hung"
				j.Reason = "本机重新启动，保留已交付成果，请重新确认协作者"
				if j.Spec.Origin != s.host.Node {
					if j.Index < 0 || j.Index >= len(j.Reports) {
						return c.ErrInvalid
					}
					j.Reports[j.Index].State = "left"
				} else {
					b.queueFinal(j)
				}
				changed = true
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if changed {
		if err := b.save(); err != nil {
			return err
		}
	}
	b.notify = s.deliverFinal
	b.ctx, b.cancel = context.WithCancel(context.Background())
	b.runs = map[string]*coopRun{}
	for id := range b.state.Unconfirmed {
		b.spawn(func() { s.deliverFinal(id) })
	}
	for _, j := range b.state.Jobs {
		if s.resumeCollaboration(j) {
			r := b.run(j)
			r.resumeTransfer = j.Receiving
			if j.Child != "" && j.Index >= 0 && j.Reports[j.Index].State != "done" {
				r.child = s.plans.children[j.Child]
				delete(s.plans.children, j.Child)
			}
			if j.Spec.Origin == s.host.Node {
				s.wakeCoopChildLocked(j, r)
				if j.Phase == "review" {
					j.Phase = "running"
				}
				b.spawn(func() { s.driveCoop(j.Spec.ID, r) })
			} else if state := j.Reports[j.Index].State; j.Spec.Mode == "simple" && (state == "preparing" || state == "ready" || state == "bound") {
				b.spawn(func() { s.coopWorker(r.ctx, j.Spec.ID, r.gate) })
			}
		} else if j.Phase == "invited" {
			b.run(j)
		} else if s.resumeCommitted && s.canRecoverProject(j) {
			if err := s.recoverProjectLocked(j); err != nil {
				return err
			}
		}
	}
	return nil
}
func (s *station) closeCoop() {
	b := &s.coop
	b.Lock()
	if b.cancel != nil {
		b.cancel()
	}
	b.Unlock()
	b.wg.Wait()
	b.Lock()
	for id, site := range b.sites {
		site.Close()
		delete(b.sites, id)
	}
	b.Unlock()
}
func (b *coopBook) save() error {
	if b.dir == "" {
		return nil
	}
	f, err := os.CreateTemp(b.dir, ".coop-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(b.state); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return checkpoint.Replace(f.Name(), filepath.Join(b.dir, "collaboration.json"))
}

// All open workbenches observe the same edge-triggered notification.
// No job body is sent on the event stream. The snapshot remains authoritative.
func (b *coopBook) invitationWatch() <-chan struct{} {
	b.Lock()
	defer b.Unlock()
	if b.invitation == nil {
		b.invitation = make(chan struct{})
	}
	return b.invitation
}

func (b *coopBook) change(j *coopJob) error {
	if j.Created == 0 {
		j.Created = j.Updated
	}
	j.Updated = max(j.Updated+1, time.Now().UnixMilli())
	if j.Created == 0 {
		j.Created = j.Updated
	}
	notify := false
	if j.terminal() {
		if r := b.runs[j.Spec.ID]; r != nil {
			notify = b.queueFinal(j)
			delete(b.runs, j.Spec.ID)
			r.cancel()
		}
	}
	if err := b.save(); err != nil {
		j.Phase = "hung"
		j.Reason = "本机无法保存协作进度"
		if r := b.runs[j.Spec.ID]; r != nil {
			r.cancel()
		}
		return err
	}
	if notify && b.notify != nil {
		id := j.Spec.ID
		b.spawn(func() { b.notify(id) })
	}
	if j.Phase == "invited" && b.invitation != nil {
		close(b.invitation)
		b.invitation = nil
	}
	return nil
}
func (j *coopJob) terminal() bool {
	return j.Phase == "done" || j.Phase == "stopped" || j.Phase == "hung" || j.Phase == "left"
}
func (b *coopBook) run(j *coopJob) *coopRun {
	ctx, cancel := context.WithCancel(b.ctx)
	r := &coopRun{ctx: ctx, cancel: cancel, gate: &coopGate{j.Spec.ID, make(chan []coopStep, 1), make(chan string, 1)}}
	b.runs[j.Spec.ID] = r
	// A recipient may never hear from the origin again. Expire stale
	// invitations even when no fresh network traffic reaches this device.
	if j.Phase == "invited" || j.Phase == "draft" || j.Phase == "asking" {
		deadline := time.UnixMilli(j.Spec.Until) // snapshot under the book lock before planning replaces Spec
		b.spawn(func() {
			timer := time.NewTimer(time.Until(deadline))
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			b.Lock()
			defer b.Unlock()
			if b.runs[j.Spec.ID] != r || (j.Phase != "invited" && j.Phase != "asking" && j.Phase != "draft") || (j.Phase == "asking" && j.every("accepted", "done")) {
				return
			}
			j.Phase = "hung"
			j.Paused = false
			j.Reason = "协作邀请已过期"
			if j.Index >= 0 && j.OriginPin != "" {
				j.Reports[j.Index].State = "left"
			}
			_ = b.change(j)
		})
	}
	return r
}
func (b *coopBook) spawn(f func()) {
	if b.ctx != nil && b.ctx.Err() == nil {
		b.wg.Go(f)
	}
}
func (s *station) coopEpoch(id string) string {
	if id == s.host.Node {
		return s.fingerprint
	}
	if s.link == nil {
		return ""
	}
	p, ok := s.link.Identity(id)
	if !ok || p.Subject == s.host.Owner || p.Audience != "member" || p.Node != id {
		return ""
	}
	if t, ok := s.link.(interface{ coopPin(string) string }); ok {
		return t.coopPin(id)
	}
	return s.link.Pin(id)
}
func (s *station) coopCall(ctx context.Context, to, epoch, op string, in, out any) error {
	if epoch == "" || s.coopEpoch(to) != epoch {
		return c.ErrDenied
	}
	return s.host.Call(ctx, s.link, to, bridge.Share{Task: "collaboration"}, "collab."+op, in, out)
}
func (s *station) coopAction(ctx context.Context, a request) (any, error) {
	if s.link == nil {
		return nil, c.ErrDisabled
	}
	var q coopCommand
	if len(a.Payload) > 0 && decodeLocal(a.Payload, &q) != nil {
		return nil, c.ErrInvalid
	}
	b := &s.coop
	switch a.Op {
	case "coop.list":
		var peers []coopContact
		for _, p := range s.link.localPeers().Peers {
			if p.Subject != s.host.Owner && s.coopEpoch(p.Node) != "" {
				peers = append(peers, coopContact{Peer: p.Node, Owner: p.Subject, Online: p.Online})
			}
		}
		// Polling an unchanged inbox should not serialize every old delivery.
		b.Lock()
		defer b.Unlock()
		var auto []coopRule
		for _, p := range peers {
			if epoch := b.state.SimpleGrants[p.Peer]; epoch != "" && epoch == s.coopEpoch(p.Peer) {
				auto = append(auto, coopRule{Peer: p.Peer, Simple: true})
			}
		}
		versions := make(map[string]int64, len(b.state.Jobs))
		for id, j := range b.state.Jobs {
			versions[id] = j.Updated
		}
		key := coopSum([]any{s.fingerprint, peers, b.state.Profile, auto, versions})
		if q.Text == key {
			return false, nil
		}
		jobs := coopCopy(b.state.Jobs)
		for _, j := range jobs {
			j.projectPeerStates()
			j.NoteReceipts = nil
			j.Pins = nil
			j.OriginPin = ""
			j.Inputs = nil
			j.Dependencies = nil
			j.Inherited = nil
			j.Receiving = false
			j.Gathering = false
			if j.Build != nil {
				j.Build.Root = ""
				j.Build.WebURL = ""
				j.Build.WebHistory = nil
				if j.Spec.Origin == s.host.Node && j.Phase == "done" && j.Build.Web != nil {
					if site := b.sites[j.Spec.ID]; site != nil {
						j.Build.WebURL = site.URL
					}
				} else {
					j.Build.Web = nil
				}
				j.Build.Allowed = nil
				j.Build.Active = nil
				j.Build.Pending = nil
			}
		}
		return struct {
			Key, Self string
			Profile   coopProfile
			Auto      []coopRule
			Peers     []coopContact
			Jobs      map[string]*coopJob
		}{key, s.host.Node, b.state.Profile, auto, peers, jobs}, nil
	case "coop.site":
		return s.toggleProjectSite(ctx, a.ID, q.Text)
	case "coop.fetch":
		return s.fetchCoop(ctx, a.ID, q.Text)
	case "coop.profile":
		pin := s.coopEpoch(a.Peer)
		var profile coopProfile
		err := s.coopCall(ctx, a.Peer, pin, "profile", nil, &profile)
		return profile, err
	case "coop.trust":
		b.Lock()
		defer b.Unlock()
		epoch := s.coopEpoch(a.Peer)
		if epoch == "" || a.Peer == s.host.Node || q.Text != "allow" && q.Text != "ask" {
			return nil, c.ErrDenied
		}
		if b.state.SimpleGrants == nil {
			b.state.SimpleGrants = map[string]string{}
		}
		old := b.state.SimpleGrants[a.Peer]
		if q.Text == "allow" {
			b.state.SimpleGrants[a.Peer] = epoch
		} else {
			delete(b.state.SimpleGrants, a.Peer)
		}
		if err := b.save(); err != nil {
			b.state.SimpleGrants[a.Peer] = old
			return nil, err
		}
		return true, nil
	case "coop.settings":
		if !cleanCoop(q.Name, 96) || !cleanCoop(q.Manual, 512) {
			return nil, c.ErrInvalid
		}
		// Ignore obsolete auto-accept rules sent by older clients.
		b.Lock()
		defer b.Unlock()
		old, auto := b.state.Profile, b.state.Auto
		b.state.Profile.Name, b.state.Profile.Manual = q.Name, q.Manual
		b.state.Auto = nil
		if err := b.save(); err != nil {
			b.state.Profile, b.state.Auto = old, auto
			return nil, err
		}
		return true, nil
	case "coop.add":
		return s.addCoopNote(ctx, a.ID, q.ChangeID, q.Text)
	case "coop.start":
		return s.startCoop(q)
	case "coop.open":
		return true, s.revealCoop(a.ID, q.Text)
	}
	b.Lock()
	defer b.Unlock()
	j := b.state.Jobs[a.ID]
	if j == nil {
		return nil, c.ErrNotFound
	}
	local := j.Spec.Origin == s.host.Node
	if a.Op == "coop.decline" {
		if local || j.Phase != "invited" || j.OriginPin != s.coopEpoch(j.Spec.Origin) {
			return nil, c.ErrDenied
		}
		a.Op = "coop.exit"
	}
	switch a.Op {
	case "coop.replace":
		if len(q.Parties) != 1 {
			return nil, c.ErrInvalid
		}
		if err := s.replaceLocked(j, q.Text, q.Parties[0].Peer); err != nil {
			return nil, err
		}
	case "coop.accept":
		if local || j.Phase != "invited" || j.Spec.Until <= time.Now().UnixMilli() || j.OriginPin != s.coopEpoch(j.Spec.Origin) {
			return nil, c.ErrDenied
		}
		j.Phase = "accepted"
		j.Reports[j.Index].State = "accepted"
	case "coop.exit", "coop.stop":
		if j.Phase == "done" || j.Phase == "stopped" || j.Phase == "left" {
			return nil, c.ErrConflict
		}
		if local {
			if a.Op == "coop.stop" {
				j.Phase = "stopped"
				j.Paused = false
			} else {
				j.Phase = "hung"
				j.Reason = "发起人中止了本轮协作"
			}
		} else {
			j.Phase = "left"
			j.Paused = false
			j.Reports[j.Index].State = "left"
			id, peer, pin := j.Spec.ID, j.Spec.Origin, j.OriginPin
			b.spawn(func() { _ = s.coopCall(b.ctx, peer, pin, "leave", coopWire{ID: id}, nil) })
		}
		s.cancelCoopLocked(j)
	case "coop.pause", "coop.resume":
		if !local || j.terminal() {
			return nil, c.ErrDenied
		}
		if j.Phase == "recovering" {
			if a.Op != "coop.resume" {
				return nil, c.ErrDenied
			}
			if !s.canRecoverProject(j) {
				return nil, c.ErrDenied
			}
			j.Paused = false
			return true, s.recoverProjectLocked(j)
		}
		j.Paused = a.Op == "coop.pause"
		s.pauseChild(j)
	default:
		return nil, c.ErrUnsupported
	}
	return true, b.change(j)
}

func (s *station) cancelCoopLocked(j *coopJob) {
	if r := s.coop.runs[j.Spec.ID]; r != nil {
		r.cancel()
	}
	if j.Child != "" {
		_ = s.plans.stop(j.Child)
	}
}
func (s *station) pauseChild(j *coopJob) {
	if j.Child != "" {
		_ = s.setPaused(j.Child, j.Paused)
	}
}
func coopInviteUntil() int64 { return time.Now().Add(24 * time.Hour).UnixMilli() }

func (s *station) startCoop(q coopCommand) (string, error) {
	if q.Project && q.Mode != "joint" || q.Mode != "joint" && q.Mode != "simple" || len(q.Parties) < 1 || len(q.Parties) > 64 || strings.TrimSpace(q.Goal) == "" || !cleanCoop(q.Goal, 8000) {
		return "", c.ErrInvalid
	}
	self := s.host.Node
	if q.Mode == "simple" && (len(q.Parties) != 1 || q.Parties[0].Peer == self) {
		return "", c.ErrInvalid
	}
	if q.Mode == "joint" && !slices.ContainsFunc(q.Parties, func(p coopParty) bool { return p.Peer == self }) {
		q.Parties = append([]coopParty{{Peer: self}}, q.Parties...)
	}
	if q.Mode == "joint" && (len(q.Parties) < 2 || len(q.Parties) > 64) {
		return "", c.ErrInvalid
	}
	spec := coopSpec{Project: q.Project, ID: "C-" + rand.Text(), Origin: self, Mode: q.Mode, Goal: q.Goal, Round: 1, Parties: q.Parties, Until: coopInviteUntil()}
	j := &coopJob{Spec: spec, Index: -1, Phase: "draft", Gathering: q.Mode == "joint", Reports: make([]coopReport, len(q.Parties))}
	if q.Project {
		j.Build = newCoopBuild(len(q.Parties))
		j.Build.Root = s.engine.PlanRoot()
		if j.Build.Root == "" {
			return "", errors.New("请先设置工程工作区")
		}
	}
	owners := map[string]bool{}
	for i, p := range q.Parties {
		owner, _, _ := strings.Cut(p.Peer, "/")
		epoch := s.coopEpoch(p.Peer)
		if epoch == "" || owners[owner] || !cleanCoop(p.Role, 1024) || !cleanCoop(p.Preference, 512) {
			return "", c.ErrDenied
		}
		owners[owner] = true
		// The planner will populate Role. Preserve only the user's original
		// selections, so an automatic assignment does not become a directive.
		if q.Mode == "joint" && (p.Role != "" || p.Preference != "") {
			j.Requested = append(j.Requested, coopParty{Peer: p.Peer, Role: p.Role, Preference: p.Preference})
		}
		if p.Peer == self {
			j.Index = i
		}
		j.Pins = append(j.Pins, epoch)
		j.Spec.Parties[i].Depends = nil
	}
	b := &s.coop
	b.Lock()
	defer b.Unlock()
	if q.Previous != "" {
		prev := b.state.Jobs[q.Previous]
		if prev == nil || prev.Spec.Origin != self || !prev.terminal() || prev.Spec.Mode != q.Mode || prev.Spec.Project != q.Project {
			return "", c.ErrDenied
		}
		j.Previous = prev.Spec.ID
		j.Spec.Round = prev.Spec.Round + 1
		if q.Inherit {
			j.Notes = slices.Clone(prev.Notes)
			j.NoteBy = prev.authorsFor(j.Spec)
			if !q.Project && q.Mode == "joint" && prev.Spec.Goal == q.Goal {
				for i, p := range q.Parties {
					for k, old := range prev.Spec.Parties {
						rp := prev.Reports[k]
						if p.Peer == old.Peer && j.Pins[i] == prev.Pins[k] && rp.State == "done" && len(rp.Outputs) == 0 && rp.Version == len(prev.Notes) && old.Preference == p.Preference && len(old.Depends) == 0 && (p.Role == "" || p.Role == old.Role) {
							rp.Reused = true
							j.Reports[i] = rp
							j.Spec.Parties[i].Role = old.Role
						}
					}
				}
			}
			if !q.Project {
				if prev.Answer != "" {
					j.Inputs = []string{prev.Answer}
				} else if prev.Phase != "done" {
					j.Inputs = slices.Clone(prev.Inputs)
				}
			}
			// File I/O must not stall other chats or the collaboration poller.
			snapshot := coopCopy(prev)
			b.Unlock()
			var err error
			if q.Project {
				err = s.inheritCode(j, snapshot)
			} else {
				err = s.inheritOutputs(j, snapshot)
			}
			b.Lock()
			if err != nil {
				return "", err
			}
			if b.state.Jobs[q.Previous] != prev || !prev.terminal() {
				return "", c.ErrConflict
			}
			for i, p := range j.Spec.Parties {
				if s.coopEpoch(p.Peer) != j.Pins[i] {
					return "", c.ErrDenied
				}
			}
		}
	}
	b.state.Jobs[spec.ID] = j
	if err := b.change(j); err != nil {
		return "", err
	}
	r := b.run(j)

	b.spawn(func() { s.driveCoop(spec.ID, r) })
	return spec.ID, nil
}

func coopNotesFit(notes []string, extra string) bool {
	if extra != "" {
		notes = append(slices.Clone(notes), extra)
	}
	raw, _ := json.Marshal(notes)
	return len(raw) <= 128<<10
}

// Restore the polling origin, or an accepted but not yet started recipient.
// Never replay an indeterminate local invocation.
func (s *station) resumeSimple(j *coopJob) bool {
	if !s.resumeCommitted || j.Spec.Mode != "simple" || j.Spec.Project || j.terminal() || len(j.Spec.Parties) != 1 || len(j.Reports) != 1 || j.Child != "" && (j.Index != 0 || j.Reports[0].State != "done" && !s.canAttachChild(j)) {
		return false
	}
	if j.Spec.Origin == s.host.Node {
		return j.Index == -1 && len(j.Pins) == 1 && j.Pins[0] != "" && s.coopEpoch(j.Spec.Parties[0].Peer) == j.Pins[0] && (j.Phase == "asking" || j.Phase == "preparing" || j.Phase == "binding" || j.Phase == "running" || j.Phase == "review")
	}
	if j.Index != 0 || j.OriginPin == "" || j.OriginPin != s.coopEpoch(j.Spec.Origin) {
		return false
	}
	r := j.Reports[0]
	if j.Receiving {
		return j.Child == "" && j.Bound && j.Phase == "running" && r.State == "running" &&
			r.Version >= 0 && r.Version <= len(j.Notes) && validStoredSpec(j.Spec) &&
			j.Spec.Parties[0].Peer == s.host.Node && len(j.Inherited) != 0 && validInheritance(j.Spec, j.Inherited)
	}
	return slices.Contains([]string{"accepted", "preparing", "ready", "bound", "done"}, r.State) || r.State == "running" && j.Child != ""
}
