package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

var errAttemptEnded = errors.New("请核对执行记录后继续")
var errAwaitPeer = errors.New("暂无满足条件的空闲设备，设备就绪后可继续")
var errCheckpoint = errors.New("无法保存恢复记录，已停止新派发")

// A saved operation is a query ticket, never an outbox. Do not store the
// original arguments, temporary transfer grant or the model transcript.
// Zero Until means there is no user deadline. Existing finite records
// retain their original authority, including imported handoff records.
func (r *continuation) active(now time.Time) bool { return r.Until.IsZero() || now.Before(r.Until) }
func (r continuation) deadline() int64 {
	if r.Until.IsZero() {
		return 0
	}
	return r.Until.UnixMilli()
}
func (r continuation) runContext() (context.Context, context.CancelFunc) {
	if r.Until.IsZero() {
		return context.WithCancel(context.Background())
	}
	return context.WithDeadline(context.Background(), r.Until)
}

// A failed pre-admission lookup names the one device to probe. Never
// replay a model decision or a pending operation to test connectivity.
type admissionWait struct{ node, why string }

func (w admissionWait) Error() string { return w.why }
func (w admissionWait) Unwrap() error { return errAwaitPeer }

type actionReceipt struct {
	Inputs   string
	Result   string
	Delivery bridge.Delivery
}

type continuation struct {
	AwaitCoop           bool                       `json:"awaitCoop,omitempty"`
	Publication         *projectPublication        `json:"publication,omitempty"`
	Actions             map[string]actionReceipt   `json:"actions,omitempty"`
	Dialogue            string                     `json:"dialogue,omitempty"`
	Explicit            bool                       `json:"explicit,omitempty"`
	WaitNode            string                     `json:"waitNode,omitempty"`
	WaitPin             string                     `json:"waitPin,omitempty"`
	Queued              bool                       `json:"queued,omitempty"`
	AutoText            bool                       `json:"autoText,omitempty"`
	Planning            bool                       `json:"planning,omitempty"`
	Serial              uint64                     `json:"serial,omitempty"`
	Search              *pendingSearch             `json:"search,omitempty"`
	Profiles            map[string]planningProfile `json:"profiles,omitempty"`
	Discover            bool                       `json:"discover,omitempty"`
	Swarm               *swarmLedger               `json:"swarm,omitempty"`
	Edit                *recordedEdit
	Seen                map[string]bridge.PlanEdit
	Until               time.Time
	Local               string
	Pins, Grants, Fixes map[string]string
	Direct              map[string]bool `json:"direct,omitempty"`
	PlannedSlots        map[string]int  `json:"plannedSlots,omitempty"`
	Effort              map[string]int  `json:"effort,omitempty"`
	Pending             map[string]c.Request
}

type planRecord struct {
	Version int
	Resume  continuation
	View    planProgress
	Root    string
	Files   map[string]rhyax.ProjectFiles
}

func (b *planBook) checkpointPath(id string) string {
	if b.dir == "" {
		return ""
	}
	return filepath.Join(b.dir, id+".json")
}

// Serialize with receipt completion and guide acceptance. Persist before
// Send so that a crash at either side of Send can only lead to Query.
func (v *voyage) saveLocked() error {
	if len(v.view.Steps) > 0 || v.view.AwaitingAccess || v.recovery.Planning {
		v.recovery.Queued = false
	}
	if err := v.syncProjectLocked(false); err != nil {
		return err
	}
	if err := v.saveLocalLocked(); err != nil {
		return err
	}
	// Never acknowledge a reply until the coordinator checkpoint includes it.
	for id, r := range v.collected {
		if v.view.Partial[id] == "" || v.recovery.Pending[id].OperationID != "" {
			continue
		}
		delete(v.collected, id)
		if r.To == v.station.host.Node {
			_, _ = v.station.controlTurn(context.Background(), r, bridge.CollectedCapability, 0)
		} else {
			go func() { _, _ = v.station.controlTurn(context.Background(), r, bridge.CollectedCapability, 0) }()
		}
	}
	return nil
}
func (v *voyage) saveLocalLocked() error {
	return v.writeRecordLocked(planRecord{1, v.recovery, v.view, v.root, v.files})
}

// Terminal views are receipts, not runnable checkpoints. Do not keep model
// context, private grants, pending RPCs or worker sessions just to serve them.
func (v *voyage) archiveLocked() error {
	p := v.view
	// Bridge the interval between a child completing and its parent durably
	// recording the staged outputs. This receipt can only be collected, never run.
	if p.Parent != "" && p.Phase == "completed" && !p.Project && !p.Resumable {
		p.Assignments = v.labelsLocked()
		return v.writeRecordLocked(planRecord{Version: 2, View: p, Root: v.root, Resume: continuation{Local: v.recovery.Local}})
	}
	if p.Parent != "" || !validDeskPlanID(p.ID) || p.CoordinatorPin == "" || p.Resumable || (p.Phase != "completed" && p.Phase != "cancelled" && p.Phase != "failed" && p.Phase != "blocked") {
		return v.forget()
	}
	p.Assignments = v.labelsLocked()
	p.Editable = false
	return v.writeRecordLocked(planRecord{Version: 2, View: p, Root: v.root, Resume: continuation{Local: v.recovery.Local}})
}

func (v *voyage) writeRecordLocked(record planRecord) error {
	if v.path == "" {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(v.path), ".plan-")
	if err != nil {
		return errCheckpoint
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(record)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errCheckpoint
	}
	if os.Rename(f.Name(), v.path) != nil {
		return errCheckpoint
	}
	return nil
}

func (v *voyage) forget() error {
	if v.path != "" {
		_ = os.Remove(v.path + ".paused")
	}
	if v.path != "" {
		if err := os.Remove(v.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errCheckpoint
		}
	}
	return nil
}

func (s *station) restorePlans(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	s.plans.dir = dir
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(), "S-") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		name := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil || info.Size() > workspace.MaxBundle*2+(32<<20) {
			continue
		}
		raw, err := os.ReadFile(name)
		var d planRecord
		if err != nil || json.Unmarshal(raw, &d) != nil || (d.Version != 1 && d.Version != 2) || d.View.ID+".json" != entry.Name() || d.Resume.Local != s.fingerprint {
			continue
		}
		if d.Version == 2 && d.View.Parent == "" {
			p := d.View
			if !validDeskPlanID(p.ID) || p.Parent != "" || p.Coordinator != s.host.Node || p.CoordinatorPin != s.fingerprint || p.Resumable || p.Project && p.Phase == "completed" || (p.Phase != "completed" && p.Phase != "cancelled" && p.Phase != "failed" && p.Phase != "blocked") || s.engine == nil || d.Root != s.engine.PlanRoot() {
				continue
			}
			v := &voyage{station: s, view: p, path: name, root: d.Root, archived: true, done: make(chan struct{}), cancel: func() {}}
			close(v.done)
			s.plans.items = append(s.plans.items, v)
			continue
		}
		if !d.Resume.active(time.Now()) {
			_ = os.Remove(name)
			continue
		}

		v := &voyage{station: s, view: d.View, path: name, recovery: d.Resume, root: d.Root, files: d.Files, next: d.View.Revision,
			active: map[string]*guideRoute{}, done: make(chan struct{}), cancel: func() {}}
		// Partial is omitted from JSON until the first successful handoff.
		if v.view.Partial == nil {
			v.view.Partial = map[string]string{}
		}
		if d.View.Parent != "" {
			if d.Version == 2 {
				v.archived = true
				close(v.done)
			}
			if !validCoopID.MatchString(d.View.Parent) || !v.validChildRecord(s.host.Node) {
				_ = v.forget()
				continue
			}
			// Keep detached children out of the normal scheduler and receipt
			// watcher. Only openCoop can attach them to a saved agreement.
			if s.plans.children == nil {
				s.plans.children = map[string]*voyage{}
			}
			s.plans.children[d.View.ID] = v
			continue
		}
		if d.Resume.AwaitCoop || !v.validRecord(s.host.Node) {
			continue
		}
		if v.view.Phase == "completed" {
			// A new user edit is required. No watcher grants, worker sessions,
			// or model jobs are restored from the previous instance.
			if s.engine == nil || v.root != s.engine.PlanRoot() {
				continue
			}
			close(v.done)
			s.plans.items = append(s.plans.items, v)
			continue
		}
		wasRunning := v.view.Phase != "blocked"
		v.view.Phase = "blocked"
		_, paused := os.Stat(name + ".paused")
		v.view.Paused = paused == nil
		v.autoText = d.Resume.AutoText
		v.restored = true
		v.restartReady = wasRunning
		v.view.Resumable = true
		if v.view.AwaitingAccess || v.recovery.Planning {
			v.autoText = true
		} else {
			v.view.Answer = "计划已恢复到上次记录。继续时先核对原回执，已完成的分工将保留。"
		}
		for _, st := range v.view.Steps {
			if _, ok := v.recovery.Pending[st.ID]; ok {
				v.view.State[st.ID] = "uncertain"
			} else if v.view.Partial[st.ID] == "" && !v.skippedSampleLocked(st) {
				v.view.State[st.ID] = "blocked"
			}
		}
		close(v.done)
		s.plans.items = append(s.plans.items, v)
	}
	return nil
}

func (v *voyage) validRecord(node string) bool {
	p, r := v.view, v.recovery
	if r.Queued {
		return p.Revision == 1 && len(p.Steps)+len(r.Pending)+len(p.Partial) == 0 && p.Required != nil && p.Applied != nil && p.State != nil &&
			r.Pending != nil && r.Pins != nil && r.Grants != nil && r.Fixes != nil && v.files != nil &&
			(!p.Swarm && r.Swarm == nil || p.Swarm && !p.Project && r.Swarm != nil && r.Pins[r.Swarm.Entry] != "" && r.Swarm.Moves != nil)
	}
	if r.Planning {
		return !p.AwaitingAccess && r.Search == nil && !p.Project && !p.Swarm && p.Resumable && p.Phase == "blocked" && p.Revision == 1 && len(p.Steps)+len(p.Partial)+len(r.Pending)+len(v.files) == 0 && p.State != nil && p.Applied != nil && p.Required != nil && r.Pending != nil && r.Fixes != nil && v.files != nil
	}
	if p.AwaitingAccess || r.Search != nil {
		return p.AwaitingAccess && p.Phase == "blocked" && p.Resumable && p.Revision == 1 &&
			!p.Swarm && !p.Project && !r.Discover && r.Swarm == nil && r.Edit == nil &&
			len(p.Steps)+len(p.Partial)+len(p.Changes)+len(r.Pending)+len(r.Pins)+len(r.Grants)+len(v.files) == 0 &&
			r.Pins != nil && r.Grants != nil && r.Pending != nil && r.Fixes != nil && v.files != nil &&
			p.State != nil && p.Required != nil && p.Applied != nil && r.Search.valid(node)
	}
	if r.Publication != nil && (!p.Project || p.Parent != "" || r.Edit != nil || len(r.Pending) != 0 || len(p.Partial) != len(p.Steps) || r.Publication.Revision != p.Revision || r.Publication.Term != p.Term || r.Publication.Serial == 0 || r.Publication.ID == "" || r.Publication.Digest == "" || r.Publication.Answer == "") {
		return false
	}
	if p.Swarm != (r.Swarm != nil) || (p.Swarm && (p.Project || r.Pins[r.Swarm.Entry] == "" || r.Swarm.Moves == nil || r.Edit != nil)) {
		return false
	}
	if len(p.Steps) == 0 || p.Round < 1 || p.Revision == 0 || p.State == nil || p.Applied == nil || p.Partial == nil || r.Pending == nil || r.Fixes == nil || v.files == nil {
		return false
	}
	finished := p.Phase == "completed"
	if finished {
		if !p.Project || p.Resumable || r.Edit != nil || len(r.Pending) != 0 || len(p.Partial) != len(p.Steps) || v.root == "" || !strings.HasPrefix(p.Folder, "sinan-") || filepath.Base(p.Folder) != p.Folder {
			return false
		}
	}
	if !finished && p.Phase != "running" && p.Phase != "review" && !(p.Phase == "blocked" && p.Resumable) {
		return false
	}
	var peers []c.VisiblePeer
	for id, g := range r.Grants {
		if r.Pins[id] == "" || g == "" {
			return false
		}
		peers = append(peers, c.VisiblePeer{Node: id, Online: true, Capabilities: []c.Capability{{Name: capability(v), Online: true}}})
	}
	mode := c.Plan
	if p.Swarm {
		mode = c.Swarm
	}
	plan := c.AssignmentPlan{TaskID: p.ID, Boss: node, Mode: mode, Version: 1, Steps: p.Steps}
	if bridge.ValidatePlan(plan, c.Flow{Snapshot: c.Snapshot{TaskID: p.ID}}, node, peers, time.Now()) != nil {
		return false
	}
	count := 0
	for _, st := range p.Steps {
		id := st.ID
		if finished && (p.State[id] != "completed" || p.Partial[id] == "" || r.Grants[st.Node] == "") {
			return false
		}
		if p.Required[id] == 0 || st.Capability != capability(v) {
			return false
		}
		req, pending := r.Pending[id]
		if p.Swarm && p.State[id] == "cancelled" && (!v.skippedSampleLocked(st) || pending || p.Partial[id] != "" || p.Applied[id] != 0) {
			return false
		}
		if pending {
			count++
			if req.TaskID != p.ID || req.StepID != id || req.From != node || req.To != st.Node || req.GrantRef != r.Grants[st.Node] || req.Capability != st.Capability || req.AttemptID == "" || !strings.HasPrefix(req.OperationID, bridge.PlanPrefix) || req.PlanVersion > p.Required[id] || p.Partial[id] != "" {
				return false
			}
		}
		if p.Partial[id] != "" {
			count++
			if p.Applied[id] != p.Required[id] || (p.Project && (len(v.files[id]) == 0 || v.files[id].Validate() != nil)) {
				return false
			}
		}
		if pending || p.Partial[id] != "" {
			for _, dep := range st.Depends {
				if p.Partial[dep] == "" {
					return false
				}
			}
		}
	}
	return count == len(r.Pending)+len(p.Partial)
}

func (s *station) resumePlan(id string) error {
	if v := s.plans.get(id); v != nil && v.snapshot().Paused && !v.snapshot().Resumable {
		return s.setPaused(id, false)
	}
	return s.resumeIf(id, nil, "")
}
func (s *station) resumeIf(id string, expected *voyage, tickets string) error {
	return s.resumeChecked(id, expected, tickets, nil)
}
func (s *station) resumeChecked(id string, expected *voyage, tickets string, interrupted map[string]uint64) error {
	if s.leaving.Load() {
		return c.ErrDenied
	}
	var refresh []candidate
	var ownerDevices map[string]string
	if v := s.plans.get(id); v != nil {
		p := v.snapshot()
		if s.superseded(p) {
			return c.ErrConflict
		}
		if err := s.checkProjectOwner(context.Background(), p); err != nil {
			return err
		}
		// Only an explicit resume of a local project may obtain a fresh
		// automatic admission. Never change a pending operation's authority.
		if expected == nil && managedOwner(s.host.Owner) {
			v.mu.Lock()
			pins := map[string]string{}
			if v.view.Resumable && v.view.Phase == "blocked" && v.view.Project && v.view.Parent == "" && len(v.recovery.Pending) == 0 {
				for peer := range v.recovery.Grants {
					pins[peer] = v.recovery.Pins[peer]
				}
			}
			v.mu.Unlock()
			if len(pins) > 0 {
				ownerDevices = s.ownerEpochs()
				refresh = s.availableFor(context.Background(), id, pins, true)
			}
		}
	}
	b := &s.plans
	b.mu.Lock()
	defer b.mu.Unlock()
	i := slices.IndexFunc(b.items, func(v *voyage) bool { return v.view.ID == id })
	if i < 0 {
		return c.ErrNotFound
	}
	v := b.items[i]
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.view.Resumable || v.view.Phase != "blocked" || s.superseded(v.view) {
		return c.ErrConflict
	}
	if expected != nil && (v != expected || pendingKey(v) != tickets || !(tickets == "" && s.queuedRecovery(v) || tickets != "" && s.canProbeLocked(v, time.Now()) && v.recovered != tickets)) {
		return c.ErrConflict
	}
	if !v.recovery.active(time.Now()) || s.fingerprint != v.recovery.Local ||
		(v.view.Project && s.engine.PlanRoot() != v.root) {
		return c.ErrDenied
	}
	if v.recovery.Planning {
		v.recovery.Pins = map[string]string{}
		v.recovery.Grants = map[string]string{}
		v.recovery.Profiles = nil
	}
	for peer := range v.recovery.Pins {
		if s.planPin(peer) != v.recovery.Pins[peer] {
			return c.ErrDenied
		}
	}
	if len(interrupted) > 0 {
		if expected == nil || v.view.Project || v.view.Swarm {
			return c.ErrConflict
		}
		var reset []string
		for step, req := range v.recovery.Pending {
			if rev, ok := interrupted[req.OperationID]; ok {
				if rev != v.view.Required[step] || req.PlanVersion != rev || !v.recovery.Profiles[req.To].Automatic || v.view.Partial[step] != "" {
					return c.ErrConflict
				}
				reset = append(reset, step)
			}
		}
		if len(reset) != len(interrupted) {
			return c.ErrConflict
		}
		for _, step := range reset {
			delete(v.recovery.Pending, step)
			v.view.Events = append(v.view.Events, step+" 执行端重启，已核实尚未执行写入或命令，重新排队")
		}
	}
	for _, p := range refresh {
		if ownerDevices[p.Node] != "" && v.refreshOwnAdmission(s.host.Owner, p) {
			v.view.Events = append(v.view.Events, v.nodeLabelLocked(p.Node)+" 已重新确认本机工程执行能力")
		}
	}
	if v.view.Paused {
		if expected != nil {
			return c.ErrConflict
		}
		if err := v.persistPause(false); err != nil {
			return err
		}
		v.view.Paused = false
	}
	v.view.Resumable = false
	v.recovery.WaitNode, v.recovery.WaitPin = "", ""
	v.restored = false
	if expected != nil {
		v.recovered = tickets
	}
	v.probeDelay = 0
	v.probeNext = time.Time{}
	v.view.Phase = "running"
	v.view.Answer = ""
	for _, st := range v.view.Steps {
		if v.view.Partial[st.ID] == "" && !v.skippedSampleLocked(st) {
			v.view.State[st.ID] = "queued"
		}
	}
	if v.recovery.Publication != nil {
		v.view.Phase = "review"
		v.view.Events = append(v.view.Events, "恢复已验收的工程交付")
	} else if v.view.AwaitingAccess || v.recovery.Planning || v.recovery.Queued {
		v.view.AwaitingAccess = false
		v.recovery.Planning = false
		v.view.Phase = "planning"
		v.view.Events = append(v.view.Events, "继续原任务，核对设备状态")
	} else {
		v.view.Events = append(v.view.Events, "接续原计划，核对未确认的回执")
	}
	s.launch(v)
	return nil
}

// The worker must still advertise automatic project access to this owner.
// Keep the same device, versioned role, task deadline and assignment graph.
func (v *voyage) refreshOwnAdmission(owner string, p candidate) bool {
	old, ok := v.recovery.Profiles[p.Node]
	if !ok || !p.automatic || !p.project || !v.view.Project || v.view.Parent != "" || len(v.recovery.Pending) != 0 ||
		p.Subject != owner || old.Subject != owner || old.Node != p.Node || old.Version == 0 || old.Version != p.ProfileVersion ||
		p.Fingerprint == "" || old.Fingerprint != p.Fingerprint || v.recovery.Pins[p.Node] != p.Fingerprint ||
		v.recovery.Grants[p.Node] == "" || p.grant == "" || p.grant == v.recovery.Grants[p.Node] || !p.Expires.After(time.Now()) {
		return false
	}
	v.recovery.Grants[p.Node] = p.grant
	return true
}

// Pause can race a long planning pass. A separate durable bit avoids
// serializing the planner's in-progress maps or overwriting a newer ticket.
func (v *voyage) persistPause(on bool) error {
	if v.path == "" {
		return nil
	}
	marker := v.path + ".paused"
	if on {
		return os.WriteFile(marker, nil, 0600)
	}
	err := os.Remove(marker)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
