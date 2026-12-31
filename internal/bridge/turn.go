package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

const PlanPrefix = "plan/"
const PlanCapability = "plan.text"
const ProjectCapability = "plan.project"
const GuideCapability = "plan.guide"

type TextWorker struct {
	Start func(context.Context, string, TextWork, func(string, *Share, error)) error
	Guide func(string) error
	Close func()
}
type PlanGuide struct {
	Revision  uint64 `json:"revision"`
	Operation string `json:"operation"`
	Text      string `json:"text"`
}

type Delivery struct {
	Kind   string   `json:"kind"`
	Folder string   `json:"folder,omitempty"`
	Digest string   `json:"digest,omitempty"`
	Files  []string `json:"files,omitempty"`
	Checks []string `json:"checks,omitempty"`
}
type Handoff struct {
	Local  string   `json:"local,omitempty"`
	Names  []string `json:"names,omitempty"`
	Digest string   `json:"digest"`
	Ticket *Share   `json:"ticket,omitempty"`
}
type TextWork struct {
	OriginTask string             `json:"-"` // context from the accepted request, never model-authored
	Standby    string             `json:"standby,omitempty"`
	BeforeTool func() error       `json:"-"`
	Dialogue   string             `json:"dialogue,omitempty"`
	Delivery   string             `json:"delivery,omitempty"`
	Handoffs   map[string]Handoff `json:"handoffs,omitempty"`
	Proof      *Delivery          `json:"-"`

	Durable     bool     `json:"durable,omitempty"`
	UserRequest string   `json:"userRequest,omitempty"`
	Downstream  []string `json:"downstreamSteps,omitempty"`
	// Supplied only by the receiver, never from the wire.
	GrantedTags    []string                 `json:"-"`
	GrantedDevices []c.Peripheral           `json:"-"`
	DeviceAllowed  func(string, bool) bool  `json:"-"`
	Local          map[string]LocalEvidence `json:"local,omitempty"`
	Swarm          *SwarmTurn               `json:"swarm,omitempty"`
	Reads          map[string]EvidenceRead  `json:"reads,omitempty"`
	LeaseUntil     int64                    `json:"leaseUntil,omitempty"`
	Consumers      map[string]string        `json:"consumers,omitempty"`
	Cache          *ProjectCache            `json:"-"`
	Index          *ProjectIndex            `json:"index,omitempty"`
	Files          []string                 `json:"files,omitempty"`
	Revision       uint64                   `json:"revision"`
	Project        bool                     `json:"project,omitempty"`
	Source         *Share                   `json:"source,omitempty"`
	Changes        []string                 `json:"changes,omitempty"`
	Instruction    string                   `json:"instruction"`
	Inputs         map[string]string        `json:"inputs,omitempty"`
	Requires       c.Needs                  `json:"requires,omitempty"`
	Feedback       string                   `json:"feedback,omitempty"`
}
type WorkResult struct {
	Proof    *Delivery `json:"proof,omitempty"`
	Retained bool      `json:"retained,omitempty"`
	Bytes    int       `json:"bytes,omitempty"`
	Digest   string    `json:"digest,omitempty"`
	Revision uint64    `json:"revision"`
	Output   *Share    `json:"output,omitempty"`
}
type turn struct {
	standby               string
	retained, grantDigest string
	projection            *c.Receipt
	operationAttempt      string
	usedDevices           map[string]bool
	swarmWorker           bool
	device                string
	evidence              bool
	attempt               string
	lease                 time.Time
	timer                 *time.Timer
	revision              uint64
	file                  string
	step                  string
	author                c.Principal
	digest                string
	cancel                context.CancelFunc
	receipt               c.Receipt
}

// Called under the same lock as acceptance and completion.
func (h *Host) drop(id string) {
	if v := h.live[id]; v != nil {
		if v.revokeFile != nil {
			v.revokeFile()
		}
		for _, worker := range v.workers {
			worker.Close()
		}
		for _, t := range v.turns {
			t.stopLease()
			t.cancel()
			if t.file != "" {
				h.drop(t.file)
			}
		}
	}
	delete(h.live, id)
	for key, item := range h.live {
		if id != "" && item.parent == id && item.Kind == readKind {
			delete(h.live, key)
		}
	}
}
func (h *Host) lookupTurn(ctx context.Context, p c.Principal, op c.Operation) (c.Receipt, error) {
	if ctx.Err() != nil {
		return c.Receipt{}, ctx.Err()
	}
	if op.To != h.Node || p.Node == "" || p.TaskID == "" {
		return c.Receipt{}, c.ErrDenied
	}
	epoch := h.receiptEpoch(p)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune()
	for _, v := range h.live {
		if (v.Kind == "plan" || v.Kind == "swarm") && v.bound == p.TaskID && v.Peer == p.Node {
			if t := v.turns[op.OperationID]; t != nil && t.author == p {
				t.checkLease()
				if v.Automatic || v.Peer == h.Node {
					v.refreshWork()
				}
				return t.wireReceipt(), nil
			}
		}
	}
	if t := h.retainedTurn(p, epoch, op.OperationID); t != nil && t.receipt.Operation == op {
		return t.wireReceipt(), nil
	}
	if rec, ok := h.interrupted(p, epoch, op); ok {
		return rec, nil
	}
	return c.Receipt{}, c.ErrNotFound
}
func (h *Host) acceptTurn(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if h.OpenText == nil || h.Profile == nil {
		return c.Receipt{}, c.ErrDisabled
	}
	var work TextWork
	if !strings.HasPrefix(r.OperationID, PlanPrefix) || len(r.OperationID) > 128 || len(r.StepID) > 128 || len(r.Arguments) > 256<<10 || r.Artifact != nil || json.Unmarshal(r.Arguments, &work) != nil || strings.TrimSpace(work.Instruction) == "" {
		return c.Receipt{}, c.ErrInvalid
	}
	if work.Revision == 0 && r.PlanVersion == 1 {
		work.Revision = 1
	}
	if len(work.Reads) > 0 {
		if work.Project || work.Requires.Material != "" || work.Requires.Sample != "" || len(work.Requires.Devices) > 0 {
			return c.Receipt{}, c.ErrDenied
		}
		for id, read := range work.Reads {
			if id == "" || len(id) > 128 || work.Inputs[id] != "" || read.Node == h.Node || read.Node == p.Node && (work.Swarm == nil || p.Subject != h.Owner || !sameSwarmOwner(h.Owner, p.Node)) || read.Task != r.TaskID || read.Attempt != r.AttemptID || read.Token == "" || read.Pin == "" || read.Bytes <= 0 || read.Bytes > workspace.AssetLimit || len(read.Digest) != 64 {
				return c.Receipt{}, c.ErrDenied
			}
		}
	}
	if work.Index != nil && (!work.Project || work.Source != nil || work.Index.Task != p.TaskID || work.Index.Attempt != r.AttemptID || !work.Index.valid()) {
		return c.Receipt{}, c.ErrInvalid
	}
	if work.Revision != r.PlanVersion || work.Project != (r.Capability == ProjectCapability) || work.Source != nil && !work.Project {
		return c.Receipt{}, c.ErrDenied
	}
	if (work.LeaseUntil != 0) != (r.CapabilityVersion == LeasedProject) {
		return c.Receipt{}, c.ErrInvalid
	}
	digest := fingerprint([]any{r.PlanVersion, r.StepID, r.AttemptID, work})
	profile := h.Profile()
	if profile.CommunicationOnly() {
		return c.Receipt{}, c.ErrDisabled
	}
	epoch := ""
	if h.OwnEpoch != nil {
		epoch = h.OwnEpoch(p)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune()
	v := h.live[r.GrantRef]
	if v == nil || v.Automatic && v.ownEpoch != epoch || !h.validSwarmTurn(v, r, work) || v.Peer != p.Node || v.Project != work.Project || v.Profile == nil || v.bound != "" && v.bound != p.TaskID {
		return c.Receipt{}, c.ErrDenied
	}

	if len(work.Reads) > 0 && !v.Profile.PeerReads {
		return c.Receipt{}, c.ErrDenied
	}
	for _, g := range h.live {
		if old := g.turns[r.OperationID]; old != nil && old.author == p {
			if v != g || old.digest != digest {
				return c.Receipt{}, c.ErrConflict
			}
			old.checkLease()
			return old.wireReceipt(), nil
		}
	}
	if len(work.Local) > 0 && !v.resolveLocal(p, r.StepID, &work) {
		return c.Receipt{}, c.ErrDenied
	}
	if work.Swarm != nil {
		for _, old := range v.turns {
			if old.step == r.StepID {
				return c.Receipt{}, c.ErrConflict
			}
		}
		if !v.localInputs(r.StepID, &work) {
			return c.Receipt{}, c.ErrDenied
		}
		work.Swarm.Ticket = ""
		work.Swarm.Self = h.Node
		work.Swarm.Roles = v.Profile.Tags
	}
	for _, old := range v.turns {
		old.checkLease()
		if old.step == r.StepID && (old.receipt.Status == c.Accepted || old.revision > r.PlanVersion) {
			return c.Receipt{}, c.ErrConflict
		}
	}
	// A remote request can never opt itself into an owner workstation.
	if !work.Project && (p.Node == h.Node || (v.Automatic && epoch != "" && p.Subject == h.Owner && v.ownEpoch == epoch)) {
		work.Proof = &Delivery{}
		work.OriginTask = r.TaskID
	}
	if (work.Delivery != "" || len(work.Handoffs) > 0) && work.Proof == nil {
		return c.Receipt{}, c.ErrDenied
	}
	profile = h.admissionProfile(v, profile)
	work.GrantedTags = append([]string(nil), profile.Tags...)
	if work.Swarm != nil {
		work.Swarm.Material = ""
		work.Swarm.Samples = nil
		if work.Swarm.Kind == "worker" {
			work.Swarm.Material = profile.Material
			for _, d := range profile.Devices {
				if d.Sample != "" && d.Online && !d.Busy && !d.ViewOnly {
					work.Swarm.Samples = append(work.Swarm.Samples, d.Sample)
				}
			}
		}
	}
	if work.Project && work.Requires.Evidence() {
		return c.Receipt{}, c.ErrDenied
	}
	if !matchAdmission(profile, work.Requires, work.Project) {
		return c.Receipt{}, c.ErrConflict
	}
	if ctx.Err() != nil {
		return c.Receipt{}, ctx.Err()
	}
	// A short RPC acknowledges admission. The grant, not the socket, owns
	// the running turn. Never infer cancellation from a lost reply.
	// An own-device offer can sit in the directory for most of its lifetime.
	// Start its task window on the first accepted turn. Never renew an explicit
	// invitation, change the frozen profile, or extend the execution lease.
	expires := v.Expires
	if v.Automatic || v.Peer == h.Node {
		expires = time.Now().Add(ownTaskWindow)
	}
	var run context.Context
	var cancel context.CancelFunc
	switch {
	case !work.Durable: // v0.5.0 request, including its execution deadline
		run, cancel = context.WithDeadline(context.Background(), minTime(expires, r.ExpiresAt))
	case v.Peer == h.Node || v.Automatic:
		run, cancel = context.WithCancel(context.Background())
	default: // Explicit one-off grants cannot be extended by the caller.
		run, cancel = context.WithDeadline(context.Background(), expires)
	}
	initial := c.Receipt{Operation: r.Operation(), TaskID: p.TaskID, Status: c.Accepted}
	t := &turn{operationAttempt: r.AttemptID, swarmWorker: work.Swarm != nil && work.Swarm.Kind == "worker", device: DeviceRef(profile.Devices, work.Requires, time.Now()), evidence: v.Profile.PeerReads, author: p, digest: digest, cancel: cancel, receipt: initial, step: r.StepID, revision: r.PlanVersion}
	if work.LeaseUntil != 0 {
		if work.Project && v.Automatic && p.Subject == h.Owner && p.Audience == "own-device" {
			t.standby = work.Standby
			if work.Index != nil {
				work.Index.Standby = t.standby
			}
		}
		work.Standby = ""
		t.attempt = r.AttemptID
		if !h.armLease(t, time.UnixMilli(work.LeaseUntil)) {
			cancel()
			return c.Receipt{}, c.ErrConflict
		}
	}
	if work.Requires.Sample != "" {
		if t.device == "" {
			cancel()
			return c.Receipt{}, c.ErrConflict
		}
		work.Requires.Devices = []string{t.device}
		work.Requires.Sample = ""
	}
	lane := v.laneKey(r.StepID)
	if !work.Project && !work.Requires.Evidence() && len(profile.Devices) != 0 {
		for _, d := range profile.Devices {
			if !d.ViewOnly {
				work.GrantedDevices = append(work.GrantedDevices, d)
			}
		}
		// The worker calls this after admission, before each access. Withdrawal
		// races either deny the call here or cancel its turn and discard the result.
		work.DeviceAllowed = func(ref string, markUsed bool) bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			if run.Err() != nil || h.live[v.ID] != v || t.receipt.Status != c.Accepted {
				return false
			}
			for _, d := range v.Profile.Devices {
				if d.Ref == ref && !d.ViewOnly {
					if !markUsed {
						return true
					}
					if t.usedDevices == nil {
						t.usedDevices = map[string]bool{}
					}
					t.usedDevices[ref] = true
					return true
				}
			}
			return false
		}
	}
	worker, existing := v.workers[lane]
	if !existing {
		open := v.openText
		if open == nil {
			open = h.OpenText
		}
		worker = open()
	}
	if work.Project {
		if v.cache == nil {
			v.cache = &ProjectCache{}
		}
		work.Cache = v.cache
	}
	scope := epoch
	if v.Peer == h.Node {
		scope = "local"
	}
	if work.Durable && (v.Automatic || v.Peer == h.Node) && work.Proof != nil && work.Delivery != "" && (work.Swarm == nil || v.Peer == h.Node) && !work.Requires.Evidence() {
		barrier, e := h.recordAdmission(p, scope, r.OperationID, work.Revision)
		if e != nil {
			cancel()
			if !existing {
				worker.Close()
			}
			return c.Receipt{}, e
		}
		work.BeforeTool = barrier
	}
	cleanup := func() {
		if work.BeforeTool != nil && work.BeforeTool() == nil {
			_ = os.Remove(h.receiptPath(p, scope, r.OperationID) + ".start.executing")
		}
	}
	// Only admission runs under the grant lock. Completion is asynchronous.
	err := worker.Start(run, p.Node, work, func(out string, file *Share, err error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		defer cancel()
		defer cleanup()
		if file != nil {
			defer func() {
				if t.receipt.Status != c.Committed {
					delete(h.live, file.ID)
				}
			}()
		}
		if h.live[v.ID] != v || v.turns[r.OperationID] != t {
			return
		}
		if work.Durable && (v.Automatic || v.Peer == h.Node) {
			v.refreshWork()
		}
		t.checkLease()
		t.stopLease()
		if t.receipt.Status != c.Accepted {
			return
		}
		if err != nil || run.Err() != nil || strings.TrimSpace(out) == "" {
			t.receipt.Status = c.Cancelled
			t.receipt.Code = "worker_failed"
			switch {
			case run.Err() != nil:
				t.receipt.Code = "operation_cancelled"
			case errors.Is(err, c.ErrDenied):
				t.receipt.Code = "resource_denied"
			case errors.Is(err, c.ErrInvalid):
				t.receipt.Code = "invalid_output"
			case errors.Is(err, c.ErrOffline):
				t.receipt.Code = "resource_offline"
			case errors.Is(err, c.ErrBusy):
				t.receipt.Code = "resource_busy"
			case err == nil:
				t.receipt.Code = "invalid_output"
			}
			return
		}
		if why, blocked := strings.CutPrefix(out, "BLOCKED:"); blocked {
			t.receipt.Status = c.Cancelled
			t.receipt.Code = "worker_blocked"
			t.receipt.Result = &c.Result{Summary: strings.TrimSpace(why)}
			return
		}
		t.receipt.Status = c.Committed
		if file != nil {
			t.file = file.ID
			if work.Project && v.predecessor != "" {
				// The sandbox may have started before the coordinator changed.
				if current := h.live[file.ID]; current != nil {
					current.Peer = v.Peer
					current.Expires = minTime(current.Expires, v.Expires)
					copy := current.Share
					file = &copy
				}
			}
		}
		info := WorkResult{Revision: t.revision, Output: file}
		if work.Proof != nil && work.Proof.Kind != "" {
			info.Proof = work.Proof
		}
		durable := work.Durable && !work.Project && file == nil && (v.Automatic || v.Peer == h.Node)
		info.Retained = durable && h.receiptDir != ""
		data, _ := json.Marshal(info)
		t.receipt.Result = &c.Result{Summary: out, Data: data}
		if work.Durable {
			if info.Retained {
				if !h.retain(t, v.ID, scope) {
					info.Retained = false
					t.receipt.Result.Data, _ = json.Marshal(info)
				}
			}
			t.projectText(info)
		}
	})
	if err != nil {
		cleanup()
		t.stopLease()
		cancel()
		if !existing {
			worker.Close()
		}
		return c.Receipt{}, err
	}
	if v.turns == nil {
		v.turns = map[string]*turn{}
		v.workers = map[string]TextWorker{}
	}
	v.workers[lane] = worker
	if expires.After(v.Expires) {
		v.refreshWork()
	}
	v.bound = p.TaskID
	v.turns[r.OperationID] = t
	return initial, nil
}

// An amendment is bound to the original receipt. It cannot start new work
// or interrupt a later attempt that happened to reuse the same step name.
func (h *Host) guideTurn(p c.Principal, r c.Request) (c.Receipt, error) {
	var g PlanGuide
	if !strings.HasPrefix(r.OperationID, PlanPrefix) || len(r.OperationID) > 128 || r.Artifact != nil || json.Unmarshal(r.Arguments, &g) != nil || strings.TrimSpace(g.Text) == "" {
		return c.Receipt{}, c.ErrInvalid
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune()
	v := h.live[r.GrantRef]
	if v == nil || (v.Kind != "plan" && v.Kind != "swarm") || v.Peer != p.Node || v.bound != p.TaskID {
		return c.Receipt{}, c.ErrDenied
	}
	target := v.turns[g.Operation]
	if target == nil || target.author != p || target.step != r.StepID {
		return c.Receipt{}, c.ErrDenied
	}
	digest := fingerprint([]any{GuideCapability, r.StepID, g})
	if old := v.turns[r.OperationID]; old != nil {
		if old.author != p || old.digest != digest {
			return c.Receipt{}, c.ErrConflict
		}
		return old.wireReceipt(), nil
	}
	target.checkLease()
	if target.receipt.Status != c.Accepted || g.Revision <= target.revision {
		return c.Receipt{}, c.ErrConflict
	}
	if err := v.workers[v.laneKey(target.step)].Guide(g.Text); err != nil {
		return c.Receipt{}, err
	}
	target.revision = g.Revision
	ok := c.Receipt{Operation: r.Operation(), TaskID: p.TaskID, Status: c.Committed}
	v.turns[r.OperationID] = &turn{author: p, digest: digest, receipt: ok, cancel: func() {}}
	return ok, nil
}
func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
