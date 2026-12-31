package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/jpeg"
	"slices"
	"strings"
	"sync"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const ChunkSize = c.MaxChunkSize

// Share is a live, recipient-specific grant. No grant is restored on restart.
type Share struct {
	FileName      string        `json:"fileName,omitempty"` // display name only, never used for addressing or disk access
	Automatic     bool          `json:"automatic,omitempty"`
	Branch        bool          `json:"branch,omitempty"` // single-recipient checkpoint, verified by grant ID
	Reuse         *ProjectReuse `json:"reuse,omitempty"`
	LocalReceipts bool          `json:"localReceipts,omitempty"`
	Tags          []string      `json:"tags,omitempty"` // explicit introduction only
	Project       bool          `json:"project,omitempty"`
	ViewVersion   uint64        `json:"viewVersion,omitempty"`
	Profile       *c.Resources  `json:"profile,omitempty"`
	ID            string        `json:"id"`
	Peer          string        `json:"peer"`
	Kind          string        `json:"kind"`
	BoundTask     string        `json:"boundTask,omitempty"`
	Task          string        `json:"task"`
	Guide         bool          `json:"guide,omitempty"`
	Artifact      *c.Artifact   `json:"artifact,omitempty"`
	Expires       time.Time     `json:"expires"`
}
type live struct {
	ownEpoch    string
	skillLive   func(string) bool
	mcp         func() []c.ToolHint
	openText    func() TextWorker
	predecessor string
	readerKey   []byte
	issuerPin   string
	offers      map[string]swarmAcceptance
	device      string
	fileLife    context.Context
	revokeFile  context.CancelFunc
	cache       *ProjectCache
	brief       string
	parent      string
	parts       map[string]string
	Share
	bound   string
	turns   map[string]*turn
	workers map[string]TextWorker
	data    []byte
	updated time.Time
}

// The watch grant exposes one coordinator's graph. It is independent of
// a worker's permission to take jobs, upload files or execute tools.
const PlanWatch = "sinan"

type PlanEdit struct {
	ID       string `json:"id"`
	Step     string `json:"step"`
	Revision uint64 `json:"revision"`
	Attempt  string `json:"attempt,omitempty"`
	Kind     string `json:"kind"`
	Text     string `json:"text"`
}

type Host struct {
	receiptDir, receiptBoot string
	OwnExtensions           func() []string
	stoppedWork             map[workKey]bool
	OwnOffers               func(context.Context, c.Principal)
	OwnEpoch                func(c.Principal) string
	CollabRPC               func(context.Context, c.Principal, c.Request) (any, error)
	EmbeddingRPC            func(context.Context, c.Principal, c.Request) (any, error)
	DirectoryRPC            func(context.Context, c.Principal, c.Request) (any, error)
	ProjectPin              func(string) string
	ProjectEdge             func(issuer, peer, pin string, key []byte) bool
	PlanGraph               func(string) (json.RawMessage, error)
	ChangePlan              func(context.Context, string, string, PlanEdit, func() bool) error
	OpenText                func() TextWorker
	// BindText pins the receiver's local catalog for the grant, never on the wire.
	BindText func([]string) (TextBinding, error)
	Profile  func() c.Resources
	// The actual host inventory is independent of the editable public card.
	Inventory func() []string
	Node      string
	Owner     string
	Store     c.FlowStore
	Inbox     *Inbox
	mu        sync.Mutex
	live      map[string]*live
}

func (h *Host) OwnerFor(task string) c.Principal {
	return c.Principal{Subject: h.Owner, Node: h.Node, TaskID: task, Audience: "owner"}
}
func (h *Host) prune() {
	for id, v := range h.live {
		// Only an owned live worker can carry its cache window past expiry.
		// Explicit invitations still expire and revocation always wins.
		if (v.Automatic || v.Peer == h.Node) && v.Profile != nil && time.Until(v.Expires) < ownTaskWindow/2 {
			for _, t := range v.turns {
				if t.receipt.Status == c.Accepted {
					v.refreshWork()
					break
				}
			}
		}
		if !v.Expires.After(time.Now()) {
			h.drop(id)
		}
	}
}
func (h *Host) Share(ctx context.Context, peer, kind, task string, guide bool, data []byte) (Share, error) {
	return h.share(ctx, peer, kind, task, guide, data, normalShare)
}

// Project bundles use the same verified transfer, but are presented in
// the plan that owns them, not as unsolicited user chat attachments.
func (h *Host) ShareProject(ctx context.Context, peer string, data []byte) (Share, error) {
	return h.share(ctx, peer, "file", "", false, data, projectShare)
}

// ShareBranch reuses the artifact transport without giving the recipient
// a secondary project.delegate capability or publishing in the directory.
func (h *Host) ShareBranch(ctx context.Context, peer string, data []byte) (Share, error) {
	return h.share(ctx, peer, "file", "", false, data, branchShare)
}

type shareScope int

const (
	normalShare shareScope = iota
	projectShare
	branchShare
)

func (h *Host) share(ctx context.Context, peer, kind, task string, guide bool, data []byte, scope shareScope) (Share, error) {
	if peer == "" || peer == h.Node || h.Node == "" {
		return Share{}, c.ErrInvalid
	}
	s := Share{Project: scope != normalShare, Branch: scope == branchShare, ViewVersion: 1, ID: nonce(), Peer: peer, Kind: kind, Task: task, Expires: time.Now().Add(15 * time.Minute)}
	switch kind {
	case PlanWatch:
		if h.PlanGraph == nil {
			return Share{}, c.ErrDisabled
		}
		if _, err := h.PlanGraph(task); err != nil {
			return Share{}, err
		}
		s.Guide = guide
	case "task":
		if h.Store == nil {
			return Share{}, c.ErrDisabled
		}
		if _, err := h.Store.Snapshot(ctx, h.OwnerFor(task), task); err != nil {
			return Share{}, err
		}
		s.Guide = guide
	case "screen":
		s.Expires = time.Now().Add(24 * time.Hour)
		s.Task = s.ID
	case "file":
		if len(data) > MaxFile {
			return Share{}, c.ErrInvalid
		}
		if scope == normalShare {
			s.FileName = task
		}
		s.Task = s.ID
		s.Artifact = &c.Artifact{Ref: s.ID, SHA256: hash(data), Bytes: int64(len(data))}
	default:
		return Share{}, c.ErrUnsupported
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.live == nil {
		h.live = map[string]*live{}
	}
	h.prune()
	if kind == "file" {
		total := len(data)
		for _, v := range h.live {
			total += len(v.data)
		}
		if total > 2*MaxFile {
			return Share{}, c.ErrConflict
		}
	}
	if h.full() {
		return Share{}, c.ErrConflict
	}
	for id, existing := range h.live {
		if kind == existing.Kind && peer == existing.Peer && (kind == "screen" || (kind == "task" || kind == PlanWatch) && task == existing.Task) {
			delete(h.live, id)
		}
	}
	h.live[s.ID] = &live{Share: s, data: slices.Clone(data)}
	return s, nil
}

// Drop all grants from a retired relationship, including task-only readers.
// Already saved files are local copies and are never removed here.
func (h *Host) RetirePeer(peer string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, g := range h.live {
		if peer == "" || g.Peer == peer {
			h.drop(id)
		}
	}
}
func (h *Host) Revoke(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if v := h.live[id]; v != nil && (v.Kind == "swarm" || v.Kind == "plan") && h.OwnOffers != nil {
		if h.stoppedWork == nil {
			h.stoppedWork = make(map[workKey]bool)
		}
		key := workKey{v.Peer, v.Kind, v.Project}
		h.stoppedWork[key] = true
		for other, g := range h.live {
			if g.Automatic && g.bound == "" && g.Peer == key.peer && g.Kind == key.kind && g.Project == key.project {
				h.drop(other)
			}
		}
	}
	if v := h.live[id]; v != nil {
		for _, t := range v.turns {
			t.collected()
		}
	}
	h.drop(id)
}
func (h *Host) Frame(id string, data []byte) error {
	if len(data) > ChunkSize || len(data) == 0 {
		return c.ErrInvalid
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width > 1600 || cfg.Height > 1200 {
		return c.ErrInvalid
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	v := h.live[id]
	if v == nil || v.Kind != "screen" || time.Now().After(v.Expires) {
		return c.ErrDenied
	}
	v.data = slices.Clone(data)
	v.updated = time.Now()
	return nil
}

// DirectoryFilter is optional. Older peers may return the full authorized
// list, so clients still verify every grant and its kind locally.
type DirectoryFilter struct {
	Kind        string `json:"kind"`
	ProjectTask string `json:"projectTask,omitempty"`
}

func (h *Host) List(peer string) []Share {
	return h.listShares(peer, "")
}

func (h *Host) listShares(peer, projectTask string) []Share {
	var current c.Resources
	if h.Profile != nil {
		current = h.Profile()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune()
	out := []Share{}
	for _, v := range h.live {
		if v.Peer == h.Node || v.Kind == readKind || v.Branch {
			continue
		}
		if peer == "" || peer == v.Peer {
			s := v.Share
			s.BoundTask = v.bound
			s.Reuse = nil
			if peer != "" && projectTask != "" && v.Project && v.Kind == "plan" && v.bound == projectTask {
				s.Reuse = v.projectReuse()
			}
			if s.Profile != nil {
				r := *s.Profile
				r.Tags = slices.Clone(r.Tags)
				r.Skills = slices.Clone(r.Skills)
				scopeTools(v, &r)
				r.Tools = h.approvedTools(s.Profile)
				r.Slots, r.Queueable, r.Unlimited = current.Slots, current.Queueable, current.Unlimited
				if r.Material != current.Material {
					r.Material = ""
				}
				r.Devices = refreshedDevices(r.Devices, current.Devices)
				r.CapabilityIDs = CapabilityIDs(r)
				s.Profile = &r
			}
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b Share) int { return a.Expires.Compare(b.Expires) })
	return out
}
func (h *Host) files() External { return NewExternal(h.Node, h.Inbox) }
func (h *Host) Lookup(ctx context.Context, p c.Principal, op c.Operation) (c.Receipt, error) {
	if strings.HasPrefix(op.OperationID, PlanPrefix) {
		return h.lookupTurn(ctx, p, op)
	}
	if p.Subject != "" && p.Node != "" && p.Audience != "" && op.To == h.Node && op.OperationID != "" {
		for _, s := range h.List(p.Node) {
			if s.Kind == "task" && s.Task == p.TaskID {
				local := h.OwnerFor(s.Task)
				local.Subject = "peer/" + p.Node
				if book, ok := h.Store.(interface {
					Recorded(context.Context, c.Principal, string) bool
				}); ok && book.Recorded(ctx, local, op.OperationID) {
					return c.Receipt{TaskID: p.TaskID, Operation: op, Status: c.Committed}, nil
				}
			}
		}
	}
	if h.Inbox == nil {
		return c.Receipt{}, c.ErrDisabled
	}
	return h.files().Lookup(ctx, p, op)
}
func (h *Host) Cancel(ctx context.Context, p c.Principal, op c.Operation) (c.Receipt, error) {
	if h.Inbox == nil {
		return c.Receipt{}, c.ErrDisabled
	}
	return h.files().Cancel(ctx, p, op)
}
func (h *Host) Accept(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	if ctx.Err() != nil {
		return c.Receipt{}, ctx.Err()
	}
	if p.Node == "" || p.Node != r.From || p.Subject == "" || p.Audience == "" || p.TaskID != r.TaskID || r.To != h.Node || p.Node == h.Node {
		return c.Receipt{}, c.ErrDenied
	}
	if r.Capability == "artifact.import" {
		if h.Inbox == nil {
			return c.Receipt{}, c.ErrDisabled
		}
		return h.files().Accept(ctx, p, r)
	}
	if r.ProtocolVersion != c.Version || (r.CapabilityVersion != 1 && !(r.Capability == ProjectCapability && r.CapabilityVersion == LeasedProject)) || r.Provider != "host" {
		return c.Receipt{}, c.ErrUnsupported
	}
	if r.OperationID == "" || r.TaskID == "" || r.StepID == "" || r.AttemptID == "" || r.PlanVersion == 0 || r.MessageID == "" || !r.ExpiresAt.After(time.Now()) {
		return c.Receipt{}, c.ErrInvalid
	}
	result := func(x any) (c.Receipt, error) {
		raw, err := json.Marshal(x)
		if err != nil || len(raw) > 800<<10 {
			return c.Receipt{}, c.ErrInvalid
		}
		return c.Receipt{TaskID: r.TaskID, Operation: r.Operation(), Status: c.Committed, Result: &c.Result{Data: raw}}, nil
	}
	if r.TaskID == "collaboration" && strings.HasPrefix(r.Capability, "collab.") && h.CollabRPC != nil {
		if p.Audience != "member" || p.Subject == h.Owner || len(r.Arguments) > 384<<10 {
			return c.Receipt{}, c.ErrDenied
		}
		reply, err := h.CollabRPC(ctx, p, r)
		if err != nil {
			return c.Receipt{}, err
		}
		return result(reply)
	}
	if r.TaskID == "embedding" && strings.HasPrefix(r.Capability, "embedding.") && h.EmbeddingRPC != nil {
		if p.Subject != h.Owner || p.Audience != "own-device" || len(r.Arguments) > 32<<10 {
			return c.Receipt{}, c.ErrDenied
		}
		reply, err := h.EmbeddingRPC(ctx, p, r)
		if err != nil {
			return c.Receipt{}, err
		}
		return result(reply)
	}
	if h.OwnOffers != nil && r.TaskID == "directory" && r.Capability == "directory.sync" {
		h.OwnOffers(ctx, p)
	}
	if r.TaskID == "directory" && strings.HasPrefix(r.Capability, "directory.") && h.DirectoryRPC != nil {
		reply, err := h.DirectoryRPC(ctx, p, r)
		if err != nil {
			return c.Receipt{}, err
		}
		return result(reply)
	}
	if r.Capability == "share.list" && r.TaskID == "directory" {
		var filter DirectoryFilter
		if len(r.Arguments) != 0 && json.Unmarshal(r.Arguments, &filter) != nil {
			return c.Receipt{}, c.ErrInvalid
		}
		if filter.Kind != "plan" {
			filter.ProjectTask = ""
		}
		if h.OwnOffers != nil && (filter.Kind == "" || filter.Kind == "plan" || filter.Kind == "swarm") {
			h.OwnOffers(ctx, p)
		}
		shares := h.listShares(p.Node, filter.ProjectTask)
		if filter.Kind != "" {
			shares = slices.DeleteFunc(shares, func(s Share) bool { return s.Kind != filter.Kind })
		}
		return result(shares)
	}
	if r.Capability == PlanCapability || r.Capability == ProjectCapability {
		return h.acceptTurn(ctx, p, r)
	}
	if r.Capability == ProjectHandoffCapability {
		return h.handoffProject(ctx, p, r)
	}
	if r.Capability == LeaseCapability {
		return h.renewTurn(p, r)
	}
	if r.Capability == ResultCapability || r.Capability == StopCapability || r.Capability == CollectedCapability {
		return h.controlTurn(p, r)
	}
	if r.Capability == GuideCapability {
		return h.guideTurn(p, r)
	}
	h.mu.Lock()
	v := h.live[r.GrantRef]
	if v == nil || v.Peer != p.Node || v.Task != p.TaskID || !time.Now().Before(v.Expires) {
		h.mu.Unlock()
		return c.Receipt{}, c.ErrDenied
	}
	s, data, updated := v.Share, v.data, v.updated
	h.mu.Unlock()
	// Reading the store or encoding a large response can overlap revocation.
	deliver := func(x any) (c.Receipt, error) {
		receipt, err := result(x)
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.live[s.ID] != v || !time.Now().Before(s.Expires) {
			return c.Receipt{}, c.ErrDenied
		}
		return receipt, err
	}
	switch {
	case r.Capability == "swarm.offer" && s.Kind == "swarm":
		var q SwarmOffer
		if json.Unmarshal(r.Arguments, &q) != nil {
			return c.Receipt{}, c.ErrInvalid
		}
		token, err := h.offerSwarm(v, q)
		if err != nil {
			return c.Receipt{}, err
		}
		return deliver(token)
	case r.Capability == "plan.delegate" && (s.Kind == "plan" || s.Kind == "swarm") && !s.Project:
		var d EvidenceDelegation
		if json.Unmarshal(r.Arguments, &d) != nil {
			return c.Receipt{}, c.ErrInvalid
		}
		token, err := h.delegateEvidence(v, d)
		if err != nil {
			return c.Receipt{}, err
		}
		return deliver(token)
	case r.Capability == "project.release" && !v.Branch && s.Project && s.Kind == "file":
		var reader ProjectReader
		if json.Unmarshal(r.Arguments, &reader) != nil || reader.Attempt == "" || reader.Task == "" || reader.Peer == "" {
			return c.Receipt{}, c.ErrInvalid
		}
		h.mu.Lock()
		if h.live[s.ID] != v || !time.Now().Before(s.Expires) {
			h.mu.Unlock()
			return c.Receipt{}, c.ErrDenied
		}
		h.releaseReaderLocked(reader, p.Node)
		h.mu.Unlock()
		return result(true)
	case r.Capability == "project.delegate" && !v.Branch && s.Project && s.Kind == "file":
		var args ProjectReader
		if json.Unmarshal(r.Arguments, &args) != nil {
			return c.Receipt{}, c.ErrInvalid
		}
		ticket, err := h.delegateProject(v, args)
		if err != nil {
			return c.Receipt{}, err
		}
		if ticket.Introduce {
			return deliver(ticket)
		}
		return deliver(ticket.Token)
	case r.Capability == "project.goal" && s.Kind == readKind && v.brief != "":
		var attempt string
		var check GoalCheck
		if json.Unmarshal(r.Arguments, &attempt) != nil {
			if json.Unmarshal(r.Arguments, &check) != nil || len(check.Have) != 64 {
				return c.Receipt{}, c.ErrDenied
			}
			attempt = check.Attempt
		}
		if attempt == "" || attempt != v.bound {
			return c.Receipt{}, c.ErrDenied
		}
		if check.Have != "" && check.Have == hash([]byte(v.brief)) {
			return deliver("")
		}
		return deliver(v.brief)
	case r.Capability == "project.chunk" && s.Kind == readKind:
		var q ProjectChunk
		if json.Unmarshal(r.Arguments, &q) != nil || q.Attempt == "" || q.Attempt != v.bound || q.Offset < 0 || q.Offset%ChunkSize != 0 {
			return c.Receipt{}, c.ErrInvalid
		}
		text, ok := v.parts[q.Path]
		if !ok || q.Offset >= len(text) {
			return c.Receipt{}, c.ErrDenied
		}
		if q.Offset == 0 && q.Have != "" && q.Have == hash([]byte(text)) {
			return deliver([]byte{})
		}
		return deliver([]byte(text[q.Offset:min(q.Offset+ChunkSize, len(text))]))
	case r.Capability == "sinan.snapshot" && s.Kind == PlanWatch && h.PlanGraph != nil:
		graph, err := h.PlanGraph(s.Task)
		if err != nil {
			return c.Receipt{}, err
		}
		return deliver(graph)
	case r.Capability == "sinan.change" && s.Kind == PlanWatch && h.ChangePlan != nil:
		if !s.Guide {
			return c.Receipt{}, c.ErrDenied
		}
		var edit PlanEdit
		if len(r.Arguments) > 16384 || json.Unmarshal(r.Arguments, &edit) != nil || edit.ID != r.OperationID || edit.Step != r.StepID || edit.Revision != r.PlanVersion || (edit.Attempt != "" && edit.Attempt != r.AttemptID) {
			return c.Receipt{}, c.ErrInvalid
		}
		authorized := func() bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.live[s.ID] == v && time.Now().Before(s.Expires)
		}
		if err := h.ChangePlan(ctx, s.Task, p.Node, edit, authorized); err != nil {
			return c.Receipt{}, err
		}
		return result(true)
	case r.Capability == "screen.preview" && s.Kind == "screen":
		if time.Since(updated) > 4*time.Second {
			return c.Receipt{}, c.ErrOffline
		}
		return deliver(data)
	case r.Capability == "artifact.verify" && s.Branch && s.Kind == "file":
		// GrantRef, recipient, task and expiration were checked above.
		// An individual checkpoint must not be discoverable via share.list.
		return deliver(s)
	case r.Capability == "artifact.chunk" && s.Kind == "file":
		var start int
		if json.Unmarshal(r.Arguments, &start) != nil || start < 0 || start >= len(data) || start%ChunkSize != 0 {
			return c.Receipt{}, c.ErrInvalid
		}
		return deliver(data[start:min(start+ChunkSize, len(data))])
	case r.Capability == "task.events" && s.Kind == "task":
		var cursor c.EventCursor
		if json.Unmarshal(r.Arguments, &cursor) != nil || cursor.TaskID != s.Task || cursor.GrantRef != s.ID || cursor.ViewVersion != s.ViewVersion {
			return c.Receipt{}, c.ErrDenied
		}
		events, err := h.Store.After(ctx, h.OwnerFor(s.Task), s.Task, cursor.AfterSeq)
		if err != nil {
			return c.Receipt{}, err
		}
		for _, e := range events {
			if e.TaskID != s.Task || e.Seq == 0 || e.Seq != cursor.AfterSeq+1 {
				return c.Receipt{}, c.ErrGap
			}
			cursor.AfterSeq = e.Seq
		}
		receipt, err := deliver(events)
		if errors.Is(err, c.ErrInvalid) {
			return c.Receipt{}, c.ErrGap
		}
		return receipt, err
	case r.Capability == "task.snapshot" && s.Kind == "task":
		flow, err := h.Store.Flow(ctx, h.OwnerFor(s.Task), s.Task)
		if err != nil {
			return c.Receipt{}, err
		}
		return deliver(flow)
	case r.Capability == "task.annotate" && s.Kind == "task":
		var i c.Intent
		if json.Unmarshal(r.Arguments, &i) != nil || i.TaskID != s.Task || i.OperationID != r.OperationID || i.PlanVersion != r.PlanVersion || i.AttemptID != r.AttemptID || i.StepID != r.StepID {
			return c.Receipt{}, c.ErrInvalid
		}
		if i.Kind == "guide" && !s.Guide {
			return c.Receipt{}, c.ErrDenied
		}
		// Delegate only this validated operation. Attribute it to the pinned peer.
		local := h.OwnerFor(s.Task)
		local.Subject = "peer/" + p.Node
		snap, err := h.Store.Commit(ctx, local, i)
		if err != nil {
			return c.Receipt{}, err
		}
		return result(snap.Revision)
	}
	return c.Receipt{}, c.ErrUnsupported
}

// RPC uses P2's authenticated transport. The local API cannot supply an
// arbitrary capability name, principal or provider.
func (h *Host) Call(ctx context.Context, tr c.Transport, to string, s Share, op string, input, output any) error {
	if tr == nil {
		return c.ErrDisabled
	}
	id := nonce()
	r := c.Request{ProtocolVersion: c.Version, MessageID: id, OperationID: id, TaskID: s.Task, StepID: "view", AttemptID: id, PlanVersion: 1, From: h.Node, To: to, Provider: "host", Capability: op, CapabilityVersion: 1, GrantRef: s.ID, ExpiresAt: time.Now().Add(20 * time.Second)}
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		r.Arguments = raw
		if edit, ok := input.(PlanEdit); ok {
			r.OperationID, r.StepID, r.PlanVersion = edit.ID, edit.Step, edit.Revision
			if edit.Attempt != "" {
				r.AttemptID = edit.Attempt
			}
		}
		if i, ok := input.(c.Intent); ok {
			r.StepID = i.StepID
			r.AttemptID = i.AttemptID
			r.PlanVersion = i.PlanVersion
			r.OperationID = i.OperationID
		}
	}
	p := h.OwnerFor(r.TaskID)
	receipt, err := tr.Send(ctx, p, r)
	if errors.Is(err, c.ErrOffline) && op == "task.annotate" && ctx.Err() == nil {
		saved, checkErr := tr.Query(ctx, p, r.Operation())
		if checkErr == nil && saved.Status == c.Committed && saved.TaskID == p.TaskID && saved.Operation == r.Operation() {
			return nil
		}
	}
	if err != nil {
		return err
	}
	if receipt.TaskID != r.TaskID || receipt.Operation != r.Operation() || receipt.Status != c.Committed || receipt.Result == nil {
		return c.ErrConflict
	}
	if output == nil {
		return nil
	}
	if json.Unmarshal(receipt.Result.Data, output) != nil {
		return c.ErrInvalid
	}
	return nil
}

// Receive pulls immutable approved chunks. It never publishes partial data.
// The inbound grant is minted locally after an explicit accept on this device.
func (h *Host) Receive(ctx context.Context, tr c.Transport, peer c.Principal, s Share) (c.Receipt, error) {
	return h.ReceiveProgress(ctx, tr, peer, s, nil)
}

// ReceiveProgress reports offsets requested by the verified inbox. Only a
// successful return confirms the final digest and grant.
func (h *Host) ReceiveProgress(ctx context.Context, tr c.Transport, peer c.Principal, s Share, progress func(int64)) (c.Receipt, error) {
	// Only immutable file pulls may be replayed. A live mesh owns reconnection;
	// ordinary transports keep the existing fail-fast contract.
	link, ok := tr.(interface {
		TransferEpoch(string) string
		WaitForPeer(context.Context, string, string) error
	})
	if !ok {
		return h.receiveOnce(ctx, tr, peer, s, progress, nil)
	}
	epoch := link.TransferEpoch(peer.Node)
	if epoch == "" {
		return c.Receipt{}, c.ErrDenied
	}
	ctx, cancel := context.WithDeadline(ctx, s.Expires)
	defer cancel()
	valid := func() bool { return link.TransferEpoch(peer.Node) == epoch }
	for {
		if !valid() {
			return c.Receipt{}, c.ErrDenied
		}
		receipt, err := h.receiveOnce(ctx, tr, peer, s, progress, valid)
		if err == nil || ctx.Err() != nil || (!errors.Is(err, c.ErrOffline) && !errors.Is(err, context.DeadlineExceeded)) {
			return receipt, err
		}
		if err = link.WaitForPeer(ctx, peer.Node, epoch); err != nil {
			return c.Receipt{}, err
		}
	}
}
func (h *Host) receiveOnce(ctx context.Context, tr c.Transport, peer c.Principal, s Share, progress func(int64), valid func() bool) (c.Receipt, error) {
	if h.Inbox == nil || peer.Node == "" || s.Kind != "file" || s.Peer != h.Node || s.Task != s.ID || s.Artifact == nil || s.Artifact.Ref != s.ID || s.Artifact.Bytes > MaxFile || s.Artifact.Bytes < 0 || !s.Expires.After(time.Now()) {
		return c.Receipt{}, c.ErrInvalid
	}
	peer.TaskID = s.Task
	r := c.Request{ProtocolVersion: c.Version, MessageID: nonce(), OperationID: s.ID, TaskID: s.Task, StepID: "receive", PlanVersion: 1, AttemptID: s.ID, From: peer.Node, To: h.Node, Provider: "receiver", Capability: "artifact.import", CapabilityVersion: 1, Artifact: s.Artifact, ExpiresAt: s.Expires}
	if saved, err := h.Lookup(ctx, peer, r.Operation()); err == nil && saved.Status == c.Committed {
		if saved.Result == nil || saved.Result.Artifact == nil || *saved.Result.Artifact != *s.Artifact {
			return c.Receipt{}, c.ErrConflict
		}
		return saved, nil
	}
	// Older hosts issue immutable grants without an explicit view version.
	version := s.ViewVersion
	if version == 0 {
		version = 1
	}
	stream := c.StreamOpen{StreamID: fingerprint([]string{"file", peer.Node, h.Node, s.ID}), Kind: c.StreamArtifact, From: peer.Node, To: h.Node, TaskID: s.Task, AttemptID: r.AttemptID, OperationID: r.OperationID, GrantRef: s.ID, ViewVersion: version, ExpiresAt: s.Expires, Artifact: s.Artifact, ChunkSize: ChunkSize}
	check := func(ctx context.Context) error {
		if valid != nil && !valid() {
			return c.ErrDenied
		}
		var shares []Share
		if s.Branch {
			var item Share
			if err := h.Call(ctx, tr, peer.Node, s, "artifact.verify", nil, &item); err != nil {
				return err
			}
			if !item.Branch || !item.Project {
				return c.ErrDenied
			}
			shares = []Share{item}
		} else if err := h.Call(ctx, tr, peer.Node, Share{Task: "directory"}, "share.list", nil, &shares); err != nil {
			return err
		}
		for _, live := range shares {
			if live.ID == s.ID && live.Kind == "file" && live.Peer == h.Node && live.Task == s.Task && live.Expires.Equal(s.Expires) && live.ViewVersion == s.ViewVersion && live.Artifact != nil && *live.Artifact == *s.Artifact && (valid == nil || valid()) {
				return nil
			}
		}
		return c.ErrDenied
	}
	transport, _ := tr.(ArtifactTransport)
	pull := artifactPull{tr: transport, open: stream}
	defer pull.close()
	grant, err := h.Inbox.StageStream(ctx, peer, r, stream, check, func(ctx context.Context, cursor c.ArtifactCursor) (c.ArtifactChunk, error) {
		if valid != nil && !valid() {
			return c.ArtifactChunk{}, c.ErrDenied
		}
		if progress != nil {
			progress(cursor.NextOffset)
		}
		if pull.tr != nil {
			part, err := pull.next(ctx, cursor)
			if !errors.Is(err, c.ErrUnsupported) {
				return part, err
			}
			pull.tr = nil
		}
		var data []byte
		err := h.Call(ctx, tr, peer.Node, s, "artifact.chunk", cursor.NextOffset, &data)
		return c.ArtifactChunk{StreamID: cursor.StreamID, Offset: cursor.NextOffset, Data: data, Final: cursor.NextOffset+int64(len(data)) == s.Artifact.Bytes}, err
	})
	if err != nil {
		return c.Receipt{}, err
	}
	r.GrantRef = grant
	return h.Accept(ctx, peer, r)
}
