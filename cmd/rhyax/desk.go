package main

import (
	"context"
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
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Membership alone never grants access to another device's resident user.
// Both ends opt in, and re-pairing invalidates the grant even for the same key.
type deskLink interface{ ownerEpochs() map[string]string }
type deskChoice struct {
	Node    string `json:"node"`
	Pin     string `json:"pin"`
	Version uint64 `json:"version"`
	Writer  string `json:"writer"`
}
type deskNotice struct {
	rhyax.TimerRun
	Source string `json:"source"`
}
type deskState struct {
	Copies       map[string]planCopy     `json:",omitempty"`
	Departed     map[string]string       `json:",omitempty"`
	Interrupted  map[string]planProgress `json:",omitempty"`
	RemovedBy    string                  `json:",omitempty"`
	DeviceNames  map[string]string       `json:",omitempty"` // local labels scoped to Allow's pairing epochs
	PauseOwnWork bool                    `json:",omitempty"`
	Methods      methodState
	Chat         map[string]string `json:",omitempty"`
	Routes       routeState
	GPU          bool                      `json:",omitempty"`
	GPUPrivate   bool                      `json:",omitempty"`
	GPUDevice    string                    `json:",omitempty"`
	Embedding    map[string]string         `json:",omitempty"`
	Projects     map[string]projectJournal `json:",omitempty"`
	Local        string
	Choice       deskChoice
	Allow        map[string]string
	Inbox        map[string][]deskNotice
	Remote       map[string]planProgress
	Ack          map[string]map[string]string
	Retired      map[string]string
	Submitted    map[string]deskSubmission
	Issued       map[string]deskSubmission
}
type deskBook struct {
	standby     map[string]*standbyWatch
	copyAck     map[string]map[string]string
	sealed      map[string]planCopy
	windows     map[string]windowRequest
	methods     map[string]*methodInbox
	hints       map[string]routeHints
	introducing sync.Mutex
	issue       sync.Mutex
	mu          sync.Mutex
	file        string
	state       deskState
	sending     map[string]bool
	retry       map[string]time.Time
}

func (s *station) openDesk(dir string) error {
	d := &s.desk
	d.file = filepath.Join(dir, "owner-desk.json")
	d.sending = map[string]bool{}
	d.copyAck = map[string]map[string]string{}
	d.sealed = map[string]planCopy{}
	d.retry = map[string]time.Time{}
	d.state = deskState{Local: s.fingerprint, Choice: deskChoice{s.host.Node, s.fingerprint, 1, s.host.Node}, Allow: map[string]string{}, Inbox: map[string][]deskNotice{}, Remote: map[string]planProgress{}, Ack: map[string]map[string]string{}, Retired: map[string]string{}, Submitted: map[string]deskSubmission{}}
	raw, err := os.ReadFile(d.file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, &d.state) != nil || d.state.Local != s.fingerprint || d.state.Allow == nil || d.state.Inbox == nil || d.state.Ack == nil || d.state.Remote == nil || d.state.Retired == nil {
		return c.ErrInvalid
	}
	return nil
}

// Private device state. Project journals include task-scoped receipt and
// worker grant references. Only compact projections go into desk deltas.
func (d *deskBook) update(fn func(*deskState)) error {
	old, err := json.Marshal(d.state)
	if err != nil {
		return err
	}
	fn(&d.state)
	if d.file == "" {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(d.file), ".desk-*")
	if err == nil {
		defer os.Remove(f.Name())
		err = json.NewEncoder(f).Encode(d.state)
		if err == nil {
			err = f.Sync()
		}
		if ex := f.Close(); err == nil {
			err = ex
		}
		if err == nil {
			err = os.Rename(f.Name(), d.file)
		}
	}
	if err != nil {
		d.state = deskState{}
		_ = json.Unmarshal(old, &d.state)
	}
	return err
}
func (s *station) joinDesk(raw []byte) error {
	var inv struct {
		JoinerAudience string
		Inviter        struct{ Node string }
	}
	if json.Unmarshal(raw, &inv) != nil || inv.JoinerAudience != "own-device" {
		return nil
	}
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.state.Choice.Version != 1 || d.state.Choice.Node != s.host.Node || len(d.state.Allow) > 1 {
		return nil
	}
	// The inviter's published setting supersedes this initial hint.
	return d.update(func(st *deskState) {
		st.Choice = deskChoice{inv.Inviter.Node, s.link.Pin(inv.Inviter.Node), 0, inv.Inviter.Node}
	})
}
func (s *station) ownerEpochs() map[string]string {
	if l, ok := s.link.(deskLink); ok {
		return l.ownerEpochs()
	}
	return nil
}
func (s *station) grantedLocked(id string) bool {
	return s.desk.state.Allow[id] != "" && s.ownerEpochs()[id] == s.desk.state.Allow[id]
}
func (s *station) grantDesk(id string, yes bool) error {
	epoch := s.ownerEpochs()[id]
	if epoch == "" {
		return c.ErrDenied
	}
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.retry, id)
	err := d.update(func(st *deskState) {
		if !yes || st.Allow[id] != epoch {
			delete(st.DeviceNames, id)
			delete(st.Inbox, id)
			delete(st.Ack, id)
			delete(d.copyAck, id)
			for k, p := range st.Remote {
				if p.Coordinator == id || st.Copies[k].via() == id {
					delete(st.Remote, k)
					delete(st.Copies, k)
				}
			}
		}
		if yes {
			st.Allow[id] = epoch
		} else {
			delete(st.Allow, id)
		}
	})
	if !yes && err == nil {
		s.closeWindowLocked(id)
		s.lesson.revokeAccess(id)
	}
	return err
}
func (s *station) leaderPin(id string) string {
	if id == s.host.Node {
		return s.fingerprint
	}
	if s.link != nil && s.grantedLocked(id) {
		return s.link.Pin(id)
	}
	return ""
}
func (s *station) chooseLeader(id string, version uint64) error {
	d := &s.desk
	d.mu.Lock()
	allowed := s.leaderPin(id) != ""
	stale := d.state.Choice.Version != version
	d.mu.Unlock()
	if stale {
		return c.ErrConflict
	}
	if !allowed || !s.eligibleLeader(id) {
		return c.ErrDenied
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.state.Choice.Version != version {
		return c.ErrConflict
	}
	pin := s.leaderPin(id)
	if pin == "" || s.link == nil {
		return c.ErrDenied
	}
	return d.update(func(st *deskState) { st.Choice = deskChoice{id, pin, max(1, version) + 1, s.host.Node} })
}

type deskPeer struct {
	Executable bool     `json:"executable"`
	Window     string   `json:"window,omitempty"`
	LabReview  bool     `json:"labReview,omitempty"`
	Chat       bool     `json:"chat,omitempty"`
	Routes     bool     `json:"routes,omitempty"`
	Hints      []string `json:"hints,omitempty"`
	Embedding  bool     `json:"embedding,omitempty"`
	Node       string   `json:"node"`
	Allowed    bool     `json:"allowed"`
	Online     bool     `json:"online"`
	Name       string   `json:"name,omitempty"`
	Slots      int      `json:"slots"`
}
type deskIndex struct {
	Methods    []methodCard     `json:"methods,omitempty"`
	Knowledge  []routeNote      `json:"knowledge,omitempty"`
	Experience []string         `json:"experience,omitempty"`
	Vectors    *embeddingStatus `json:"vectors,omitempty"`
	Node       string           `json:"node"`
	Peers      []deskPeer       `json:"peers"`
	Choice     deskChoice       `json:"choice"`
	Notices    []deskNotice     `json:"notices"`
}

func (s *station) deskIndex() deskIndex {
	var status *embeddingStatus
	if s.vectors != nil {
		info := s.vectors.status()
		status = &info
	}
	own := s.host.Node
	runs := s.engine.TimerRuns()
	epochs := s.ownerEpochs()
	var peers []localPeer
	if len(epochs) > 0 {
		peers = s.deviceNetwork().Peers
	}
	d := &s.desk
	d.mu.Lock()
	defer d.mu.Unlock()
	index := deskIndex{Node: own, Choice: d.state.Choice, Vectors: status}
	now := time.Now()
	index.Experience = routeTitles(d.state.Routes.Seen, now)
	index.Methods = d.methodCards(epochs, now)
	index.Knowledge = routeNotes(own, d.state.Routes.Seen, now)
	if index.Choice.Node == "" {
		index.Choice.Node = own
	}
	for _, r := range runs {
		index.Notices = append(index.Notices, deskNotice{r, own})
	}
	for _, p := range peers {
		if epochs[p.Node] == "" {
			continue
		}
		item := deskPeer{Executable: s.offersExecution(p, "plan"), Node: p.Node, Name: p.DisplayName, Online: p.Online || p.Connected, Allowed: epochs[p.Node] == d.state.Allow[p.Node]}
		if req, ok := d.windows[p.Node]; ok {
			if item.Allowed && req.epoch == epochs[p.Node] && now.Before(req.until) {
				item.Window = req.id
			} else {
				s.closeWindowLocked(p.Node)
			}
		}
		item.LabReview = item.Allowed && s.lesson.hasAccess(p.Node, epochs[p.Node])
		item.Embedding = epochs[p.Node] == d.state.Embedding[p.Node]
		item.Chat = epochs[p.Node] == d.state.Chat[p.Node]
		item.Routes = epochs[p.Node] == d.state.Routes.Share[p.Node]
		if hint := d.hints[p.Node]; item.Routes && hint.epoch == epochs[p.Node] && now.Before(hint.until) {
			item.Hints = routeTitles(hint.seen, now)
			index.Knowledge = append(index.Knowledge, routeNotes(p.Node, hint.seen, now)...)
		}
		for _, grant := range p.Shares {
			if grant.Profile != nil {
				item.Slots = grant.Profile.Slots
				break
			}
		}
		index.Peers = append(index.Peers, item)
		if item.Allowed {
			index.Notices = append(index.Notices, d.state.Inbox[p.Node]...)
		}
	}
	slices.SortFunc(index.Notices, func(a, b deskNotice) int {
		if a.At > b.At {
			return -1
		}
		if a.At < b.At {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return index
}

type deskRequest struct {
	Action string
	ID     string          `json:",omitempty"`
	Step   string          `json:",omitempty"`
	Worker string          `json:",omitempty"`
	Data   json.RawMessage `json:",omitempty"`
	Choice *deskChoice     `json:",omitempty"`
	Delta  *deskDelta      `json:",omitempty"`
}

func (s *station) callDesk(ctx context.Context, peer string, q deskRequest) (any, error) {
	if peer == "" || peer == s.host.Node {
		return s.serveDesk(ctx, s.host.Node, q)
	}
	d := &s.desk
	d.mu.Lock()
	ok, epoch := s.grantedLocked(peer), d.state.Allow[peer]
	d.mu.Unlock()
	if !ok {
		return nil, c.ErrDenied
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var body json.RawMessage
	if err := s.host.Call(ctx, s.link, peer, bridge.Share{Task: "directory"}, "directory.desk", q, &body); err != nil {
		return nil, err
	}
	d.mu.Lock()
	ok = s.grantedLocked(peer) && d.state.Allow[peer] == epoch
	d.mu.Unlock()
	if !ok {
		return nil, c.ErrDenied
	}
	return body, nil
}

func (s *station) deskAction(ctx context.Context, a request) (any, error) {
	switch a.Op {
	case "desk.window", "desk.windowStop", "desk.windowStatus":
		return s.callDesk(ctx, a.Peer, deskRequest{Action: strings.TrimPrefix(a.Op, "desk."), ID: a.ID})
	case "desk.windowAllow", "desk.windowDeny":
		return s.acceptWindow(ctx, a.Peer, a.ID, a.Op == "desk.windowAllow")
	case "desk.index":
		return s.deskIndex(), nil
	case "desk.chatAllow", "desk.chatRevoke":
		return true, s.grantChat(a.Peer, a.Op == "desk.chatAllow")
	case "desk.allow", "desk.revoke":
		return true, s.grantDesk(a.Peer, a.Op == "desk.allow")
	case "desk.labAllow", "desk.labRevoke":
		return true, s.grantLab(a.Peer, a.Op == "desk.labAllow")
	case "desk.lab":
		if a.Peer == "" || a.Peer == s.host.Node || a.Task != "" || a.ID != "" {
			return nil, c.ErrDenied
		}
		return s.callDesk(ctx, a.Peer, deskRequest{Action: "lab", Data: a.Payload})
	case "desk.choose":
		return true, s.chooseLeader(a.Peer, a.AfterSeq)
	case "desk.takeover":
		return s.takeoverDesk(ctx, a.ID)
	case "desk.schedule", "desk.view", "desk.result", "desk.send", "desk.file", "desk.plan", "desk.offers":
		out, err := s.callDesk(ctx, a.Peer, deskRequest{Action: strings.TrimPrefix(a.Op, "desk."), ID: a.ID, Data: a.Payload})
		if err == nil && a.Op == "desk.result" && a.Peer != "" && a.Peer != s.host.Node {
			d := &s.desk
			d.mu.Lock()
			defer d.mu.Unlock()
			err = d.update(func(st *deskState) {
				for i, n := range st.Inbox[a.Peer] {
					if n.ID == a.ID {
						st.Inbox[a.Peer][i].Read = true
					}
				}
			})
		}
		return out, err
	}
	return nil, c.ErrUnsupported
}

func (s *station) serveDesk(ctx context.Context, actor string, q deskRequest) (any, error) {
	d := &s.desk
	if actor != s.host.Node {
		d.mu.Lock()
		ok := s.grantedLocked(actor)
		d.mu.Unlock()
		if !ok {
			return nil, c.ErrDenied
		}
	}
	switch q.Action {
	case "window", "windowStop", "windowStatus":
		return s.windowAction(actor, q)
	case "lab":
		return s.serveLab(ctx, actor, q.Data)
	case "project.input":
		return s.mirroredInput(actor, q)
	case "project.pause":
		return s.pauseMirror(actor, q)
	case "project.prepare":
		return s.prepareStandby(ctx, actor, q)
	case "project.pulse":
		v := s.plans.get(q.ID)
		if v == nil {
			return false, nil
		}
		p := v.snapshot()
		return p.Home == actor && !p.Resumable && p.Phase != "cancelled" && p.Phase != "failed", nil
	case "project.recover", "project.bundle", "project.save", "project.publish", "project.check", "project.activate", "project.owner":
		return s.projectRPC(ctx, actor, q)
	case "sync":
		return true, s.receiveDeskSync(ctx, actor, q.Delta)
	case "schedule":
		var state struct {
			Timers []struct {
				ID, Goal string
				Next     int64
				Relay    *struct{ Paused bool }
			}
		}
		if json.Unmarshal(s.engine.Console(), &state) != nil {
			return nil, c.ErrInvalid
		}
		entries := make([]map[string]any, 0, len(state.Timers))
		for _, t := range state.Timers {
			entries = append(entries, map[string]any{"title": deskClip(workspace.Redact(t.Goal), 180), "task": t.ID, "next": t.Next, "paused": t.Relay != nil && t.Relay.Paused})
		}
		return entries, nil
	case "view":
		return s.deviceView(q.ID)
	case "mobile.view":
		return s.mobileSnapshot(q.ID == "studio")
	case "mobile.studio":
		var query mobileRequest
		if decodeLocal(q.Data, &query) != nil {
			return nil, c.ErrInvalid
		}
		return s.serveMobile(ctx, actor, query)
	case "file":
		data, err := s.engine.Delivery(q.ID)
		if err != nil || len(data) > 512<<10 {
			return nil, c.ErrInvalid
		}
		return data, nil
	case "result":
		r, err := s.engine.OpenTimerRun(q.ID)
		if err != nil {
			return nil, c.ErrNotFound
		}
		return r, err
	case "send":
		if s.communicationOnly() {
			return nil, c.ErrDisabled
		}
		var input rhyax.DeviceInput
		if decodeLocal(q.Data, &input) != nil {
			return nil, c.ErrInvalid
		}
		return s.engine.SubmitDevice(actor, input)
	case "plan.copy":
		return true, s.receivePlanCopy(actor, q.Data)
	case "plan.copy.detail", "plan.copy.output":
		return s.servePlanCopy(ctx, actor, q)
	case "plan.detail", "plan.output":
		return s.planOutput(ctx, actor, q)
	case "plan":
		v := s.plans.get(q.ID)
		if v == nil {
			return nil, c.ErrNotFound
		}
		return v.snapshot(), nil
	case "plan.available":
		if s.communicationOnly() || s.ownWorkPaused() {
			return false, nil
		}
		free, queueable, _ := s.engine.Capacity()
		return free > 0 || queueable, nil
	case "offers":
		if s.link == nil {
			return nil, c.ErrDisabled
		}
		return s.ownerOffers(ctx)
	case "start", "stopPlan", "pausePlan", "resumePlan", "editPlan", "guidePlan", "retire":
		return s.servePlan(ctx, actor, q)
	}
	return nil, c.ErrUnsupported
}

// Whitelist projection fields. Never send model configuration, approvals,
// hidden prompts, archive contents, pending cleanup or workspace credentials.
func (s *station) deviceView(since string) (any, error) {
	var v struct {
		Version   uint64 `json:"version"`
		Workspace string `json:"workspace"`
		Messages  []struct {
			ID      string `json:"id"`
			Role    string `json:"role"`
			Text    string `json:"text"`
			At      int64  `json:"at"`
			ReplyTo string `json:"replyTo,omitempty"`
			RunID   string `json:"runId,omitempty"`
			Card    *struct {
				Kind string `json:"kind"`
			} `json:"card,omitempty"`
		} `json:"messages"`
		Tasks  []struct{ Request, Goal, Status string } `json:"tasks"`
		Timers []struct {
			ID, When, Goal string
			Next           int64
		} `json:"timers"`
		Deliveries  []rhyax.Delivery    `json:"deliveries"`
		Preferences map[string][]string `json:"preferences"`
	}
	if json.Unmarshal(s.engine.Console(), &v) != nil {
		return nil, c.ErrInvalid
	}
	token := fmt.Sprint(v.Version)
	if since == token {
		return map[string]any{"token": token, "resources": s.localResources()}, nil
	}
	v.Messages = v.Messages[max(0, len(v.Messages)-60):]
	for i := range v.Messages {
		m := &v.Messages[i]
		m.Text = deskClip(workspace.Redact(m.Text), 2400)
		if m.Card != nil && m.Card.Kind != "timer" {
			m.Card = nil
		}
	}
	v.Deliveries = v.Deliveries[max(0, len(v.Deliveries)-40):]
	return map[string]any{"token": token, "view": v, "resources": s.localResources()}, nil
}
func deskClip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
