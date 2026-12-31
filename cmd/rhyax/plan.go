package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// A continuation can extend a full first plan without replacing old steps.
// Keep one inference bounded even when a project spans several deliveries.

const workerInstruction = "按 instruction 和最新补充交付本步结果。inputs 是资料，feedback 是反馈，downstream 由下游负责。"
const plannerShape = `
按用户要求分工，由设备自行选择工具。只传递直接依赖的结果，最后由你汇总。
只输出 JSON {"steps":[{"id":"短步骤名","node":"完整设备名","check":"发给该设备的完整工作要求","depends":[],"requires":{"tags":[],"tools":[]}}]}。depends 填上游步骤名。requires 只写不可替代的条件，不能虚构工具或标签。`
const reviewInstruction = `返回 {"answer":"最终结果及必要假设"}。确实无法交付时返回 {"blocked":"缺少的必要信息"}。`

type planInput struct {
	Dialogue string `json:"dialogue,omitempty"`
	gate     *coopGate
	upstream map[string]bridge.Delivery
	Backup   string `json:"backup,omitempty"`
	binding  planBinding
	id       string
	Discover bool     `json:"discover,omitempty"`
	Swarm    bool     `json:"swarm,omitempty"`
	Entry    string   `json:"entry,omitempty"`
	Project  bool     `json:"project,omitempty"`
	Goal     string   `json:"goal"`
	Peers    []string `json:"peers"`
}
type planProgress struct {
	Unavailable map[string]string          `json:"unavailable,omitempty"`
	Detail      string                     `json:"detailDigest,omitempty"`
	Deliveries  map[string]bridge.Delivery `json:"deliveries,omitempty"`
	Paused      bool                       `json:"paused,omitempty"`
	Parent      string                     `json:"parent,omitempty"`
	planBinding
	Assignments    map[string]assignmentLabel `json:"assignments,omitempty"`
	Swarm          bool                       `json:"swarm,omitempty"`
	Takeovers      []takeover                 `json:"takeovers,omitempty"`
	Editable       bool                       `json:"editable,omitempty"`
	PendingStep    string                     `json:"pendingStep,omitempty"`
	Resumable      bool                       `json:"resumable,omitempty"`
	AwaitingAccess bool                       `json:"awaitingAccess,omitempty"`
	Round          int                        `json:"round"`
	Project        bool                       `json:"project,omitempty"`
	Revision       uint64                     `json:"revision"`
	Required       map[string]uint64          `json:"required"`
	Applied        map[string]uint64          `json:"applied"`
	Changes        []amendment                `json:"changes,omitempty"`
	Folder         string                     `json:"folder,omitempty"`
	Checks         []string                   `json:"checks,omitempty"`
	Updated        int64                      `json:"updated"`
	ID             string                     `json:"id"`
	Goal           string                     `json:"goal"`
	Phase          string                     `json:"phase"`
	Steps          []c.PlanStep               `json:"steps"`
	State          map[string]string          `json:"state"`
	Targets        map[string]string          `json:"targets,omitempty"`
	Events         []string                   `json:"events"`
	Partial        map[string]string          `json:"partial,omitempty"`
	Answer         string                     `json:"answer"`
}
type planBook struct {
	children map[string]*voyage // startup only, inert until adopted by the exact parent
	dir      string
	mu       sync.Mutex
	items    []*voyage
}
type guideRoute struct {
	localGuide func(string) error
	mu         sync.Mutex
	request    c.Request
}
type voyage struct {
	departed     string
	collected    map[string]c.Request
	targets      map[string]string
	targetNames  map[string]string
	unavailable  map[string]string
	minNodes     int
	pause        chan struct{}
	gate         *coopGate
	probing      bool
	probeNext    time.Time
	probeDelay   time.Duration
	recovered    string
	restartReady bool
	restored     bool
	userStopped  bool
	station      *station
	autoText     bool
	unmatched    []string
	editMu       sync.Mutex
	path         string
	recovery     continuation
	next         uint64
	origins      map[string]bridge.Share
	files        map[string]rhyax.ProjectFiles
	root         string
	leader       *rhyax.PlanLane
	swarmOptions []candidate // authorization-time hints only, always recheck the selected owners
	swarmReads   map[string]*swarmRead
	active       map[string]*guideRoute
	mu           sync.Mutex
	upstream     map[string]bridge.Delivery
	archived     bool
	view         planProgress
	cancel       context.CancelFunc
	done         chan struct{}
}

func (p planProgress) canAmendBlock() bool {
	return p.Phase == "blocked" && p.Resumable && !p.Project && !p.Swarm && slices.ContainsFunc(p.Steps, func(step c.PlanStep) bool {
		return step.Delivery != "" && p.State[step.ID] == "failed"
	})
}

func (v *voyage) snapshot() planProgress {
	v.mu.Lock()
	defer v.mu.Unlock()
	p := v.view
	if !v.archived {
		p.Assignments = v.labelsLocked()
	}
	p.Editable = !v.archived && p.Parent == "" && (p.Phase == "running" || !p.Swarm && p.Phase == "completed" || p.canAmendBlock()) && v.recovery.active(time.Now()) && v.recovery.Edit == nil
	p.Resumable = p.Resumable && v.recovery.active(time.Now())
	p.Applied = maps.Clone(p.Applied)
	p.Required = maps.Clone(p.Required)
	p.Changes = slices.Clone(p.Changes)
	p.Takeovers = slices.Clone(p.Takeovers)
	p.Checks = slices.Clone(p.Checks)
	p.Targets = map[string]string{}
	for step, route := range v.active {
		p.Targets[step] = route.request.AttemptID
	}
	p.Events = slices.Clone(p.Events)
	p.State = maps.Clone(p.State)
	p.Partial = maps.Clone(p.Partial)
	p.Deliveries = maps.Clone(p.Deliveries)
	p.Unavailable = maps.Clone(p.Unavailable)
	if p.Phase != "completed" {
		delete(p.Deliveries, "")
	}
	if p.Swarm {
		for id, raw := range p.Partial {
			var d swarmDecision
			if json.Unmarshal([]byte(raw), &d) == nil && d.Action != "" {
				p.Partial[id] = d.Text
			}
		}
	}
	p.Steps = slices.Clone(p.Steps)
	return p
}
func (b *planBook) list() []planProgress {
	b.mu.Lock()
	items := slices.Clone(b.items)
	b.mu.Unlock()
	out := make([]planProgress, 0, len(items))
	for _, v := range items {
		out = append(out, v.snapshot())
	}
	return out
}
func (b *planBook) stop(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, v := range b.items {
		if v.view.ID == id {
			v.mu.Lock()
			v.userStopped = true
			for _, req := range v.recovery.Pending {
				if req.To != v.station.host.Node {
					go func() { _, _ = v.station.controlTurn(context.Background(), req, bridge.StopCapability, 0) }()
				}
			}
			if v.view.Phase == "blocked" && v.view.Resumable {
				v.view.Phase, v.view.Answer = "cancelled", "已取消计划"
				v.view.Resumable, v.view.Paused = false, false
				v.view.Updated = time.Now().UnixMilli()
				err := v.archiveLocked()
				v.mu.Unlock()
				return err
			}
			v.cancel()
			v.mu.Unlock()
			return nil
		}
	}
	return c.ErrNotFound
}
func (v *voyage) mark(step, node, state, why string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.markLocked(step, node, state, why)
}
func (v *voyage) markLocked(step, node, state, why string) {
	if step != "" && v.view.Swarm && v.view.State[step] == "cancelled" {
		return
	}
	if v.view.Phase == "blocked" || v.view.Phase == "cancelled" || v.view.Phase == "completed" {
		return
	}
	v.view.Updated = time.Now().UnixMilli()
	if step != "" {
		v.view.State[step] = state
		if state == "queued" {
			delete(v.view.Applied, step)
		}
		if node != "" {
			for i, s := range v.view.Steps {
				if s.ID == step {
					v.view.Steps[i].Node = node
				}
			}
		}
	} else {
		v.view.Phase = state
	}
	if why != "" {
		v.view.Events = append(v.view.Events, strings.TrimSpace(step+" "+v.nodeLabelLocked(node)+" "+why))
	}
}
func (s *station) startPlan(in planInput) (string, error) {
	if s.communicationOnly() {
		return "", errors.New("移动端仅支持通信，请由可执行设备接单")
	}
	in.Goal = strings.TrimSpace(in.Goal)
	var grants map[string]string
	autoText := in.Discover && !in.Project && !in.Swarm
	if in.Swarm && in.Discover && in.Entry == "" && len(in.Peers) == 0 && s.link != nil {
		in.Entry = s.swarmEntry()
		if in.Entry == "" {
			return "", errors.New("蜂群没有已启用模型且允许接单的设备")
		}
		in.Peers = []string{in.Entry}
	}
	if in.Swarm && in.Discover && (s.link == nil || len(in.Peers) != 1 || in.Peers[0] != in.Entry) {
		return "", c.ErrInvalid
	}
	if autoText && (s.link == nil || len(in.Peers) != 0) {
		return "", c.ErrInvalid
	}
	explicit := len(in.Peers) > 0
	if in.Discover && in.Project {
		if in.Swarm || s.link == nil {
			return "", c.ErrInvalid
		}
		var err error
		in.Peers, grants, err = s.projectScope(in.Peers, projectLanguage(in.Goal))
		if err != nil {
			return "", err
		}
	}
	if in.Goal == "" || !autoText && len(in.Peers) == 0 || workspace.Redact(in.Goal) != in.Goal {
		return "", c.ErrInvalid
	}
	if in.Swarm && (in.Project || !slices.Contains(in.Peers, in.Entry)) || !in.Swarm && in.Entry != "" {
		return "", c.ErrInvalid
	}
	pins := map[string]string{}
	own := s.ownerEpochs()
	for _, id := range in.Peers {
		if id == s.host.Node && in.Project && !in.Discover || id != s.host.Node && managedOwner(s.host.Owner) && own[id] == "" {
			return "", c.ErrDenied
		}
		if owner, _, ok := strings.Cut(id, "/"); in.Swarm && (!ok || owner != s.host.Owner) {
			return "", c.ErrDenied
		}
		pin := s.planPin(id)
		if pin == "" || pins[id] != "" {
			return "", c.ErrDenied
		}
		pins[id] = pin
	}
	b := &s.plans
	b.mu.Lock()
	defer b.mu.Unlock()
	if s.leaving.Load() {
		return "", c.ErrDisabled
	}
	if in.id != "" {
		for _, old := range b.items {
			p := old.snapshot()
			if p.ID == in.id {
				if p.Creator != in.binding.Creator || p.Goal != in.Goal || p.Coordinator != s.host.Node {
					return "", c.ErrConflict
				}
				return p.ID, nil
			}
		}
	}
	// Completed plans are durable receipts. A new submission must not
	// delete one: old retries, late observers and edits need the original ID.
	id := in.id
	if id == "" {
		id = "S-" + rand.Text()
	}
	if in.binding.Creator == "" {
		in.binding = planBinding{Creator: s.host.Node, Coordinator: s.host.Node, Generation: 1}
	}
	v := &voyage{
		autoText: autoText,
		next:     1, root: s.engine.PlanRoot(), files: map[string]rhyax.ProjectFiles{},
		active: map[string]*guideRoute{},
		view: planProgress{planBinding: in.binding, Swarm: in.Swarm, ID: id, Goal: in.Goal, Phase: "planning", Project: in.Project, Revision: 1,
			Required: map[string]uint64{}, Applied: map[string]uint64{}, State: map[string]string{}, Partial: map[string]string{}},
	}
	v.recovery = continuation{Dialogue: in.Dialogue, Queued: true, AutoText: autoText, Local: s.fingerprint, Pins: pins, Grants: map[string]string{}, Pending: map[string]c.Request{}, Fixes: map[string]string{}}
	v.view.Deadline = v.recovery.deadline()
	if in.Discover && in.Project {
		v.recovery.Explicit = explicit
		v.recovery.Discover = true
		v.recovery.Grants = grants
	}
	if in.Swarm {
		v.recovery.Swarm = &swarmLedger{Entry: in.Entry, Moves: map[string]bridge.Hop{}, Auto: in.Discover}
	}
	v.path = b.checkpointPath(id)
	if in.gate != nil {
		v.view.Parent = in.gate.parent
		v.upstream = in.upstream
		if !in.Swarm {
			v.gate = in.gate
		}
	}
	v.station = s
	// Durably accept before publishing an ID or waiting for an Axon.
	v.view.Updated = time.Now().UnixMilli()
	if err := v.saveLocalLocked(); err != nil {
		return "", err
	}
	b.items = append(b.items, v)
	s.launch(v)
	return id, nil
}

// Caller holds the plan book lock. Only one runner owns a plan at a time.
func (s *station) launch(v *voyage) {
	v.departed = ""
	ctx, cancel := v.recovery.runContext()
	ctx = context.WithValue(ctx, planLifetime{}, ctx.Done())
	v.cancel, v.done = cancel, make(chan struct{})
	v.leader = s.engine.NewPlanLane()
	v.view.Updated = time.Now().UnixMilli()
	go func() {
		defer v.leader.Close()
		defer cancel()
		var answer string
		err := v.awaitResume(ctx)
		v.mu.Lock()
		publish := v.recovery.Publication
		v.mu.Unlock()
		if err == nil && publish != nil {
			var tree rhyax.ProjectFiles
			tree, err = v.collect("")
			if err == nil {
				answer, err = s.finishPublication(ctx, v, tree, publish.Answer)
			}
		} else if err == nil {
			answer, err = s.navigate(ctx, v, v.recovery.Pins)
		}
		if waitErr := v.awaitResume(ctx); waitErr != nil {
			err = waitErr
		}
		v.mu.Lock()
		switch {
		case v.departed != "":
			v.view.Phase = "blocked"
			answer = "执行设备已退网。已保存进度，请核对未确认的操作后再继续。"
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			v.view.Phase = "blocked"
			answer = "计划超时，已停止派发。已接单的设备可能仍在完成当前步骤。"
		case ctx.Err() != nil:
			v.view.Phase = "cancelled"
			answer = "已停止计划。已接单的设备可能仍在完成当前步骤。"
		case err != nil:
			v.view.Phase = "blocked"
			answer = err.Error()
		default:
			v.view.Phase = "completed"
		}
		v.view.AwaitingAccess = ctx.Err() == nil && errors.Is(err, errAwaitAccess)
		v.view.Paused = false
		var wait admissionWait
		if ctx.Err() == nil && errors.As(err, &wait) && len(v.recovery.Pending) == 0 {
			pin := v.recovery.Pins[wait.node]
			if pin == "" && v.autoText {
				pin = s.planPin(wait.node)
			}
			if pin != "" {
				v.recovery.WaitNode, v.recovery.WaitPin = wait.node, pin
			}
		}
		v.pause = nil
		v.recovery.Planning = v.autoText && len(v.view.Steps) == 0 && errors.Is(err, errAwaitPeer)
		// A settled refusal can be amended without replaying completed siblings.
		// Unknown operations still need the original receipt protocol.
		needsInput := err != nil && len(v.recovery.Pending) == 0 && !v.view.Project && !v.view.Swarm && slices.ContainsFunc(v.view.Steps, func(st c.PlanStep) bool {
			return st.Delivery != "" && v.view.State[st.ID] == "failed"
		})
		v.view.Resumable = v.view.Parent == "" && (v.departed != "" || ctx.Err() == nil && (needsInput || v.view.AwaitingAccess || errors.Is(err, errUncertain) || errors.Is(err, errAttemptEnded) || errors.Is(err, errAwaitPeer))) && v.recovery.active(time.Now())
		if v.recovery.Publication != nil && ctx.Err() == nil && !v.userStopped && v.view.Phase == "blocked" && v.recovery.active(time.Now()) {
			v.view.Resumable = true
		}
		if v.view.Folder != "" {
			answer += "\n已保存到工作区的 " + v.view.Folder + " 目录。"
		}
		v.view.Updated = time.Now().UnixMilli()
		if v.view.Phase != "completed" {
			for k, state := range v.view.State {
				if state == "running" || state == "recovering" {
					v.view.State[k] = "uncertain"
				}
				if state == "queued" {
					v.view.State[k] = "blocked"
				}
			}
		}
		// Keep a completed project editable through the original permission
		// window. It is never a runnable checkpoint and cannot publish twice.
		v.view.Answer = answer
		// A lost connection is not a cancellation by the user. Keep the last
		// acknowledged ticket. Resume must still verify the coordinator term.
		keepTicket := v.view.Home != "" && !v.userStopped && (v.view.Phase == "cancelled" || errors.Is(err, errProjectFence))
		if v.view.Resumable || v.view.Project && v.view.Phase == "completed" {
			var saveErr error
			if v.recovery.Publication != nil {
				// A local terminal receipt must survive the witness going offline
				// immediately after granting publication.
				if v.view.Phase == "completed" {
					v.recovery.Publication = nil
					saveErr = v.saveLocalLocked()
					if saveErr == nil {
						_ = v.syncProjectLocked(false)
					}
				} else {
					saveErr = v.saveLocalLocked()
				}
			} else {
				saveErr = v.saveLocked()
			}
			if saveErr != nil {
				answer += " 恢复记录写入失败，本次仅可在本机进程内继续。"
			}
		} else if !keepTicket && !(v.view.Parent != "" && v.view.Phase == "cancelled") {
			// A settled blocker must not look like an orphaned running
			// task to the standby when the user closes the client later.
			if v.view.Home != "" && v.view.Round > 0 && (v.userStopped && v.view.Phase == "cancelled" || v.view.Phase == "blocked" && v.recovery.Discover && !v.recovery.Explicit) {
				_ = v.syncProjectLocked(false)
			}
			if v.archiveLocked() != nil {
				answer += " 本机终态记录写入失败。"
			}
		}
		v.view.Answer = answer

		var skills []string
		if v.view.Phase == "completed" && managedOwner(s.host.Owner) {
			skills = completedCapabilities(v.view)
		}
		// A completed plan must no longer keep idle connections alive when
		// observers see done, even if posting the chat notice takes time.
		cancel()
		if !v.view.Project && (!v.view.Resumable || !v.view.Swarm && len(v.view.Steps) == 0) {
			s.host.CloseLocalPlan(v.view.ID)
		}
		completed := v.view
		close(v.done)
		v.mu.Unlock()
		if len(skills) > 0 {
			_ = s.rememberCapabilities(skills)
		}
		s.projectChatTurn(completed, false)
	}()
}
func (s *station) guidePlan(ctx context.Context, id, step, peer, attempt, text string) error {
	return s.steer(ctx, id, step, peer, attempt, text, s.host.Node, bridge.PlanEdit{}, func() bool { return true })
}
func (s *station) steer(ctx context.Context, id, step, peer, attempt, text, author string, edit bridge.PlanEdit, authorized func() bool) error {
	text = strings.TrimSpace(text)
	if len(text) == 0 || workspace.Redact(text) != text {
		return c.ErrInvalid
	}
	s.plans.mu.Lock()
	var plan *voyage
	for _, v := range s.plans.items {
		if v.view.ID == id {
			plan = v
			break
		}
	}
	s.plans.mu.Unlock()
	if plan == nil {
		return c.ErrNotFound
	}
	if err := s.checkProjectOwner(ctx, plan.snapshot()); err != nil {
		return err
	}
	plan.mu.Lock()
	route := plan.active[step]
	plan.mu.Unlock()
	if route == nil {
		return c.ErrConflict
	}
	// An in-flight guide holds up only its own receipt. Other steps and
	// snapshots remain live even if this device disconnects.
	route.mu.Lock()
	defer route.mu.Unlock()
	plan.mu.Lock()
	current := plan.active[step] == route && plan.view.Phase == "running" && plan.recovery.Edit == nil && (edit.ID == "" || edit.Revision == plan.view.Revision)
	plan.mu.Unlock()
	req := route.request
	if !current || peer != req.To || attempt != req.AttemptID {
		return c.ErrConflict
	}
	plan.mu.Lock()
	if !authorized() {
		plan.mu.Unlock()
		return c.ErrDenied
	}
	plan.next++
	revision := plan.next
	plan.mu.Unlock()
	if route.localGuide != nil {
		if err := route.localGuide(text); err != nil {
			return err
		}
	} else {
		raw, _ := json.Marshal(bridge.PlanGuide{Revision: revision, Operation: req.OperationID, Text: text})
		req.CapabilityVersion = 1
		req.ExpiresAt = time.Now().Add(s.admissionWindow(req.To))
		req.OperationID, req.MessageID, req.Capability, req.Arguments = bridge.PlanPrefix+rand.Text(), rand.Text(), bridge.GuideCapability, raw
		who := s.host.OwnerFor(id)
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		rec, err := s.sendPlan(ctx, who, req)
		if err != nil && ctx.Err() == nil {
			rec, err = s.queryPlan(ctx, who, req.Operation())
		}
		if err != nil {
			return err
		}
		if rec.Operation != req.Operation() || rec.TaskID != id || rec.Status != c.Committed {
			return c.ErrConflict
		}
	}
	plan.mu.Lock()
	plan.applyChange(revision, step, text)
	plan.attribute(revision, author, "guide")
	plan.rememberEdit(author, edit)
	saveErr := plan.saveLocked()
	plan.mu.Unlock()
	if saveErr != nil {
		plan.mark(step, req.To, "running", "补充已生效，本机恢复记录尚未更新")
	}
	plan.mark(step, req.To, "running", "已收到补充："+text)
	return nil
}

// Keep business roles and capability IDs. Tool aliases, versions and
// method descriptions remain on the authenticated roster for local checks.
func planningTags(tags []string) []string {
	return slices.DeleteFunc(slices.Clone(tags), func(tag string) bool {
		return strings.HasPrefix(tag, "mcp.") || strings.HasPrefix(tag, "skill.")
	})
}

func planningResources(r c.Resources) c.Resources {
	r.CapabilityIDs = bridge.CapabilityIDs(r)
	r.Tags = planningTags(r.Tags)
	r.Skills, r.MCP = nil, nil
	return r
}

func planningDevices(roster []c.Resources) []c.Resources {
	out := make([]c.Resources, 0, len(roster))
	for _, r := range roster {
		out = append(out, planningResources(r))
	}
	return out
}

func (v *voyage) think(ctx context.Context, role string, data map[string]any, output any) error {
	return v.decide(ctx, role, data, output, nil)
}

func (v *voyage) nativeSteps() bool {
	return v.station != nil && !v.view.Project && (v.autoText || managedOwner(v.station.host.Owner)) && v.station.engine.SupportsStepTools()
}

// Keep the identity stable. Send only the protocol for this decision in
// the current turn, allowing the same leader lane to retain its history.
func (v *voyage) decide(ctx context.Context, role string, data map[string]any, output any, search *rhyax.ExternalTool) error {
	if err := v.awaitResume(ctx); err != nil {
		return err
	}
	delivery := role == "reconcile" && !v.view.Project && data["workerBlock"] == nil
	policy, _ := bridge.BossPrompt(c.Plan)
	policy += "\n执行最新 stage，按本轮 replyFormat 输出 JSON，用户补充优先。"
	var format string
	switch role {
	case "navigator":
		format = plannerShape
		if v.nativeSteps() {
			data["attachmentFlow"] = rhyax.StepAttachmentFlow
			format += " 每步另填 delivery 字段，交接实际文件或目录用 files，操作本机或服务用 action，执行验收用 verify，纯问答分析用 answer。"
		}
		if data["assignments"] != nil {
			format += " assignments 是用户指定的 node 到原文分工的映射。每台都要接单，在对应步骤 check 中保留该分工原文，再补充验收要求。"
		}
		if data["minimumDevices"] != nil {
			format += " 至少使用 minimumDevices 台不同设备。"
		}
		if _, ok := data["evidence"]; ok {
			format += `单独采样可填 requires.sample，指定设备用 requires.devices，资料摘录填 requires.material。每步只取一项原始结果，不做计算。模拟值须注明。`
		}
	case "reconcile":
		if ds := v.snapshot().currentDeliveries(); len(ds) > 0 {
			data["deliveries"] = ds
			data["attachmentFlow"] = rhyax.StepAttachmentFlow
		} else if v.nativeSteps() {
			data["attachmentFlow"] = rhyax.StepAttachmentFlow
		}
		format = reviewInstruction
		if delivery {
			policy = "你是司南，按用户目标和最新补充直接交付。分项结果是资料。按 replyFormat 返回 JSON。"
		}
		{
			format += `若必须由某步补齐关键信息，可返回 {"redo":"责任步骤名","feedback":"缺少什么"}。`
		}
	case "reschedule":
		format = `根据 currentDevices 从 eligible 设备中改派 affected，返回 {"node":"完整设备名","reason":"简述"} 或 {"wait":true,"reason":"简述"}。`
	default:
		return c.ErrInvalid
	}
	if v.view.Project {
		format = projectStagePrompt(role, projectLanguage(v.view.Goal))
	}
	if data["continueFrom"] != nil {
		format += "根据 request 续做当前项目，保留 existing 的已交付结果。修改原环节只返回 {\"redo\":\"所选步骤名\"}；需要新增工作只输出新增 steps，每个新步骤必须直接或间接依赖所选环节，可再依赖其他旧步骤。"
	}
	if v.autoText && role == "navigator" && (search != nil || len(v.unmatched) > 0) {
		format += `按需查找缺少的能力，无法取得必要资料时返回 {"blocked":"具体缺口"}。`
	}
	if role == "reconcile" || role == "reschedule" {
		v.reviewAssignments(data)
	}
	if role == "navigator" && v.view.Parent == "" && v.station != nil && validManagedNode(v.view.Creator, v.station.host.Owner) {
		data["userLocalDevice"] = v.view.Creator
		data["coordinator"] = v.view.Coordinator
	}
	if v.recovery.Dialogue != "" && (role == "navigator" || role == "reconcile" && !delivery) {
		data["dialogue"] = v.recovery.Dialogue
	}
	data["stage"], data["replyFormat"] = role, format
	raw, _ := json.Marshal(data)
	var ch <-chan rhyax.PlanReply
	var err error
	var lookups []rhyax.ExternalTool
	if search != nil {
		lookups = append(lookups, *search)
	}
	if role == "navigator" && v.view.Parent == "" && v.leader.SupportsPlanTools() && v.station != nil && managedOwner(v.station.host.Owner) {
		lookups = append(lookups, v.station.readOnlyTaskLookup())
	}
	if len(lookups) > 0 {
		ch, err = v.leader.StartNavigator(ctx, policy, string(raw), lookups...)
	} else if delivery {
		ch, err = v.leader.StartDelivery(ctx, policy, string(raw))
	} else {
		ch, err = v.leader.Start(ctx, role, policy, string(raw))
	}
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case r := <-ch:
		if r.Err != nil {
			return r.Err
		}
		text := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(r.Text, "```json"), "```"))
		if final, ok := output.(*planVerdict); ok && role == "reconcile" && data["workerBlock"] == nil {
			decision, err := finalVerdict(text)
			if err != nil {
				return err
			}
			*final = decision
			return nil
		}
		return json.Unmarshal([]byte(text), output)
	}
}

type candidate struct {
	linkBenefit float64
	c.Resources
	reuse         *bridge.ProjectReuse
	localReceipts bool
	automatic     bool
	grant         string
	project       bool
}

func (s *station) available(ctx context.Context, task string, pins map[string]string) []candidate {
	return s.availableFor(ctx, task, pins, false)
}
func (s *station) availableFor(ctx context.Context, task string, pins map[string]string, project bool) []candidate {
	if project {
		return s.availableKind(ctx, task, pins, "project")
	}
	return s.availableKind(ctx, task, pins, "plan")
}
func (s *station) availableKind(ctx context.Context, task string, pins map[string]string, kind string) []candidate {
	return s.inspectCandidates(ctx, task, pins, kind, nil)
}
func (s *station) inspectCandidates(ctx context.Context, task string, pins map[string]string, kind string, unavailable map[string]string) []candidate {
	var whyMu sync.Mutex
	report := func(id, reason string) {
		if unavailable != nil {
			whyMu.Lock()
			unavailable[id] = reason
			whyMu.Unlock()
		}
	}
	routes := map[string]string{}
	if s.link != nil && len(pins) > 0 {
		for _, p := range s.link.localPeers().Peers {
			routes[p.Node] = p.Route
		}
	}
	ready := make(chan candidate, len(pins))
	var wg sync.WaitGroup
	var peers []candidate
	for id, pin := range pins {
		wg.Go(func() {
			if id == s.host.Node {
				if (kind == "plan" || kind == "swarm" || kind == "project") && pin != "" && pin == s.fingerprint {
					if p, ok := s.localCandidate(ctx, task, kind); ok {
						ready <- p
					} else if s.ownWorkPaused() {
						report(id, "本机已暂停接单")
					} else {
						report(id, "本机执行槽位或模型不可用")
					}
				}
				return
			}
			wait := s.directoryWait(id)
			p, ok := s.link.Identity(id)
			if !ok || pin == "" || pin != s.link.Pin(id) || p.Node != id {
				report(id, "身份或配对已变化")
				return
			}
			var shares []bridge.Share
			want := kind
			if kind == "project" {
				want = "plan"
			}
			filter := bridge.DirectoryFilter{Kind: want}
			if want == "plan" {
				filter.ProjectTask = task
			}
			probe := func(limit time.Duration) error {
				call, cancel := context.WithTimeout(ctx, limit)
				defer cancel()
				shares = nil
				return s.host.Call(call, s.link, id, bridge.Share{Task: "directory"}, "share.list", filter, &shares)
			}
			err := probe(wait)
			// An introduction may be racing transport establishment. Retry only the
			// read-only lookup, within the caller's lifetime and the same pairing.
			if (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, c.ErrOffline)) && ctx.Err() == nil && s.link.Pin(id) == pin {
				err = probe(max(2*wait, s.directoryWait(id)))
			}
			if err == nil && s.link.Pin(id) != pin {
				err = c.ErrDenied
			}
			if err != nil {
				report(id, directoryReason(err))
				return
			}
			// An additional approval may coexist with the current task's grant.
			// Directory order and expiry timestamps must not select the next one.
			if task != "" {
				if i := slices.IndexFunc(shares, func(g bridge.Share) bool { return g.BoundTask == task }); i > 0 {
					shares[0], shares[i] = shares[i], shares[0]
				}
			}
			for _, g := range shares {
				if g.Kind != want || g.Project != (kind == "project") || g.ID == "" || g.Peer != s.host.Node || g.Profile == nil || !g.Expires.After(time.Now()) || g.BoundTask != "" && g.BoundTask != task {
					continue
				}
				r := *g.Profile
				if mobilePlatform(r.OS) {
					report(id, "移动端仅通信，不参与执行")
					continue
				}
				if r.Slots < 1 {
					report(id, "执行槽位已满")
				}
				if !validCardText(r.DisplayName, r.Role, r.Description) {
					continue
				}
				r.Devices = bridge.DeviceView(r.Devices, false)
				if !bridge.ValidMaterial(r.Material) {
					r.Material = ""
				}
				tags, err := bridge.Labels(r.Tags)
				if err != nil {
					continue
				}
				tools, err := bridge.Labels(r.Tools)
				if err != nil {
					continue
				}
				r.Node, r.Subject, r.Fingerprint = id, p.Subject, pin
				r.Tools, r.Tags, r.Files, r.Expires, r.Online, r.Route = tools, tags, nil, g.Expires, true, routes[id]
				if r.Route == "" || r.Route == "offline" || r.Route == "stale" {
					r.Route = "unknown"
				}
				if len(r.Skills) > len(tags) {
					r.Skills = nil
				}
				if len(r.MCP) > len(tags) {
					r.MCP = nil
				}
				r.MCP = slices.DeleteFunc(r.MCP, func(h c.ToolHint) bool {
					return !strings.HasPrefix(h.Tag, "mcp.") || !slices.Contains(tags, h.Tag) || !validCardText("", "", h.Description) || bridge.CapabilityID(h.Capability) != h.Capability
				})
				r.Skills = slices.DeleteFunc(r.Skills, func(h c.SkillHint) bool {
					return !strings.HasPrefix(h.Tag, "skill.") || !slices.Contains(tags, h.Tag) || !validCardText("", "", h.Description)
				})
				r.CapabilityIDs = bridge.CapabilityIDs(r)
				pick := candidate{Resources: r, grant: g.ID, project: g.Project, localReceipts: g.LocalReceipts, automatic: g.Automatic}
				if g.Project && task != "" && g.BoundTask == task {
					pick.reuse = g.Reuse
				}
				ready <- pick
				return
			}
			// A withdrawn automatic share carries no reason. Ask only on
			// an admission miss, over the existing authenticated desk RPC.
			if unavailable != nil && kind == "plan" && s.workEpoch(p) != "" {
				var status workStatus
				if err := s.host.Call(ctx, s.link, id, bridge.Share{Task: "directory"}, "directory.desk", deskRequest{Action: "own.workStatus"}, &status); err == nil && s.link.Pin(id) == pin {
					report(id, status.reason())
				}
			}
		})
	}
	wg.Wait()
	close(ready)
	for p := range ready {
		if score, ok := s.link.(interface{ planBenefit(string) float64 }); ok && p.Node != s.host.Node {
			p.linkBenefit = score.planBenefit(p.Node)
		}
		peers = append(peers, p)
	}
	slices.SortFunc(peers, func(a, b candidate) int { return strings.Compare(a.Node, b.Node) })
	return peers
}

// Keep the planner's choice first and retain Match's ordering for backups.
// During planning a temporarily occupied executor can satisfy a named
// assignment. The execution pass still matches the real free count.
func planChoices(peers []candidate, step c.PlanStep, now time.Time) []candidate {
	candidates := slices.Clone(peers)
	for i, p := range candidates {
		if p.Queueable && p.Slots == 0 {
			candidates[i].Slots = 1
		}
	}
	return eligible(candidates, step, now)
}
func eligible(peers []candidate, step c.PlanStep, now time.Time) []candidate {
	var needs c.Needs
	if step.Requires != nil {
		needs = *step.Requires
	}
	profiles := make([]c.Resources, 0, len(peers))
	byID := make(map[string]candidate, len(peers))
	_, physical := bridge.SensorFor(needs.Sample)
	for _, p := range peers {
		if (physical || step.Pinned) && step.Node != "" && p.Node != step.Node {
			continue
		}
		profiles = append(profiles, p.Resources)
		byID[p.Node] = p
	}
	ranked, err := bridge.Match(profiles, needs, now)
	if err != nil {
		return nil
	}
	// Match already eliminated unavailable and incapable candidates.
	// Break equal capacity ties with actual route cost and warm state.
	slices.SortStableFunc(ranked, func(a, b c.Resources) int {
		if a.Slots != b.Slots || a.CPU != b.CPU {
			return 0
		}
		return comparePlanBenefit(byID[a.Node], byID[b.Node], step)
	})
	options := make([]candidate, 0, len(ranked))
	for _, p := range ranked {
		if p.Node == step.Node {
			options = slices.Insert(options, 0, byID[p.Node])
		} else {
			options = append(options, byID[p.Node])
		}
	}
	return options
}
func (s *station) design(ctx context.Context, v *voyage, peers []candidate, extension *recordedEdit, allowLookup bool) ([]c.PlanStep, error) {
	for i, p := range peers {
		peers[i] = v.assignedProfile(p)
	}
	var visible []c.VisiblePeer
	var roster []c.Resources
	granted := make(map[string]candidate)
	addProfile := func(p candidate) {
		granted[p.Node] = p
		visible = append(visible, c.VisiblePeer{Node: p.Node, Online: true, Capabilities: []c.Capability{{Name: capability(v), Online: true, ExpiresAt: &p.Expires}}})
		r := p.Resources
		r.Fingerprint, r.Expires = "", time.Time{}
		roster = append(roster, r)
	}
	if !v.view.Project {
		slices.SortStableFunc(peers, func(a, b candidate) int { return comparePlanBenefit(a, b, c.PlanStep{}) })
	}
	for _, p := range peers {
		if v.view.Project && !slices.Contains(p.Tools, projectLanguage(v.view.Goal)) {
			if extension == nil {
				v.mark("", "", "planning", v.nodeLabel(p.Node)+" 缺少 "+projectLanguage(v.view.Goal)+"，跳过")
			}
			continue
		}
		_, named := v.targets[p.Node]
		if p.Slots <= 0 && (!p.Queueable || !named && v.minNodes <= 1 && slices.ContainsFunc(peers, func(other candidate) bool { return other.Slots > 0 })) {
			if extension == nil {
				v.mark("", "", "planning", v.nodeLabel(p.Node)+" 忙碌，跳过")
			}
			continue
		}
		addProfile(p)
	}
	if len(roster) == 0 && !allowLookup {
		if extension != nil {
			return nil, errAwaitPeer
		}
		if v.view.Project {
			return nil, noProjectWorker{projectLanguage(v.view.Goal)}
		}
		if len(v.recovery.Pins) == 1 {
			for node := range v.recovery.Pins {
				return nil, admissionWait{node, "等待所选设备恢复接单"}
			}
		}
		return nil, errAwaitPeer
	}
	data := map[string]any{"goal": v.view.Goal, "devices": planningDevices(roster)}
	if extension == nil {
		if len(v.targets) > 0 {
			data["assignments"] = v.targets
		}
		if v.minNodes > 1 {
			data["minimumDevices"] = v.minNodes
		}
	}
	skillGoal := v.view.Goal
	if extension != nil {
		skillGoal = extension.Edit.Text
	}
	skillHosts, named := planSkills(roster, skillGoal)
	if len(named) > 0 {
		data["skillsByNode"] = namedSkills(skillHosts, named)
	}
	if extension == nil && len(v.unmatched) > 0 {
		data["unmatched"] = v.unmatched
	}
	if v.view.Project {
		devices := make([]deviceStatus, 0, len(roster))
		for _, r := range roster {
			d := deviceStatus{Resources: r}
			for _, peer := range peers {
				if peer.Node == r.Node {
					d.reuse = peer.reuse
					break
				}
			}
			devices = append(devices, d)
		}
		list, total := v.projectDevices(devices, "")
		data["devices"] = list
		if total > 0 {
			data["existingBytes"] = total
		}
	}
	if slices.ContainsFunc(roster, func(r c.Resources) bool { return len(r.Devices) > 0 || r.Material != "" }) {
		data["evidence"] = true
	}
	var lookup *rhyax.ExternalTool
	var searchErr error
	if allowLookup || v.leader.SupportsPlanTools() && slices.ContainsFunc(roster, func(r c.Resources) bool {
		return len(r.MCP) > 0 || len(r.Skills) > 0
	}) {
		lookup = s.planLookup(v, allowLookup, granted, func(found []candidate, err error) ([]c.Resources, error) {
			searchErr = err
			if err != nil {
				return nil, err
			}
			first, old := len(roster), len(peers)
			for _, p := range found {
				if slices.ContainsFunc(peers, func(prev candidate) bool { return prev.Node == p.Node }) {
					continue
				}
				peers = append(peers, p)
			}
			v.rememberCandidates(peers[old:])
			for i := old; i < len(peers); i++ {
				peers[i] = v.assignedProfile(peers[i])
				addProfile(peers[i])
			}
			skillHosts, named = planSkills(roster, skillGoal)
			return roster[first:], nil
		})
	}
	var base []c.PlanStep
	if extension != nil {
		base = slices.Clone(v.view.Steps)

		data["continueFrom"] = extension.Edit.Step
		data["request"] = extension.Edit.Text
		data["existing"] = base
		data["results"] = v.view.Partial
		data["changes"] = v.view.Changes
		// Existing results are inputs, not fresh assignments.
		for _, st := range base {
			visible = append(visible, c.VisiblePeer{Node: st.Node, Online: true, Capabilities: []c.Capability{{Name: capability(v), Online: true}}})
		}
	}
	// Validate the plan against the roster that the model actually saw.
	// Dispatch rechecks current identity, grant, resources and availability.
	observedAt := time.Now()
	invalid := map[string]bool{}
	for {
		var out struct {
			Steps      []c.PlanStep       `json:"steps"`
			Effort     json.RawMessage    `json:"effort"`
			Agreements []projectAgreement `json:"agreements"`
			Redo       string             `json:"redo"`
			Blocked    string             `json:"blocked"`
		}
		err := v.decide(ctx, "navigator", data, &out, lookup)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		key := stampDesk([]any{out, fmt.Sprint(err)})
		if invalid[key] {
			break
		}
		invalid[key] = true
		if err == nil && searchErr != nil && len(roster) == 0 && out.Blocked == "" {
			return nil, searchErr
		}
		if err == nil && v.autoText && strings.TrimSpace(out.Blocked) != "" {
			reason := "无法继续分工：" + clipReport(workspace.Redact(out.Blocked))
			if extension == nil && v.recovery.Search == nil {
				return nil, waitReason(reason)
			}
			return nil, errors.New(reason)
		}
		if err != nil && !errors.Is(err, c.ErrInvalid) {
			var syntax *json.SyntaxError
			var shape *json.UnmarshalTypeError
			if !errors.As(err, &syntax) && !errors.As(err, &shape) {
				return nil, errors.New("司南暂时无法制订计划，请检查模型和本机负载。")
			}
		}
		if err == nil && extension != nil && len(out.Steps) == 0 && out.Redo == extension.Edit.Step {
			return nil, nil
		}
		ok := err == nil && out.Redo == "" && len(out.Steps) > 0
		if ok && v.view.Project {
			ok = attachAgreements(out.Steps, out.Agreements)
		}
		for i := range out.Steps {
			step := &out.Steps[i]
			if v.nativeSteps() {
				switch step.Delivery {
				case "files", "verify", "action", "answer":
				default:
					ok = false
					continue
				}
			} else {
				step.Delivery = ""
			}
			step.Pinned = v.targets[step.Node] != "" || v.minNodes > 1
			idx := slices.IndexFunc(roster, func(p c.Resources) bool { return p.Node == step.Node })
			if idx < 0 || strings.TrimSpace(step.ID) == "" || len(step.ID) > 128 {
				ok = false
				break
			}
			// Some models select specialists by name but omit their tags.
			// Keep the selected role when resolving a later fallback.
			if step.Requires == nil {
				step.Requires = &c.Needs{}
			}
			if v.view.Project && step.Requires.Evidence() {
				ok = false
				break
			}
			if v.view.Project {
				tool := projectLanguage(v.view.Goal)
				step.Requires.Tools = append([]string{tool}, slices.DeleteFunc(step.Requires.Tools, func(t string) bool { return t == tool })...)
			}
			if len(step.Requires.Tags) == 0 && !step.Requires.Evidence() && roster[idx].ProfileVersion == 0 {
				// A role fallback must not silently select all installed Skills.
				step.Requires.Tags = planningTags(roster[idx].Tags)
			}
			choices := planChoices(peers, *step, observedAt)
			if len(choices) == 0 || (v.view.Project || step.Requires.Evidence()) && choices[0].Node != step.Node {
				ok = false
				break
			}
			step.Node = choices[0].Node
			step.Capability = capability(v)
		}
		if ok && extension == nil && !v.checkAssignments(out.Steps) {
			data["correction"] = "分工遗漏或错配了用户指定的设备、工作或设备数量。请核对 assignments 与 minimumDevices。"
			continue
		}
		if ok && !bindNamedSkill(out.Steps, skillHosts, named) {
			data["skillsByNode"] = namedSkills(skillHosts, named)
			data["correction"] = "分工遗漏了用户点名的技能，请核对 skillsByNode。"
			continue
		}
		plan := c.AssignmentPlan{TaskID: v.view.ID, Version: 1, Boss: s.host.Node, Mode: c.Plan, Steps: append(base, out.Steps...)}
		if ok && bridge.ValidatePlan(plan, c.Flow{Snapshot: c.Snapshot{TaskID: plan.TaskID}}, plan.Boss, visible, observedAt) == nil {
			if extension == nil || !slices.ContainsFunc(out.Steps, func(st c.PlanStep) bool { return !ancestors(plan.Steps, st.ID)[extension.Edit.Step] }) {
				if v.view.Project {
					v.mu.Lock()
					v.rememberEffort(out.Steps, out.Effort)
					v.mu.Unlock()
				}
				if !v.view.Project || v.recovery.Discover {
					v.mu.Lock()
					if v.recovery.PlannedSlots == nil {
						v.recovery.PlannedSlots = map[string]int{}
					}
					for _, step := range out.Steps {
						for _, p := range roster {
							if p.Node == step.Node {
								v.recovery.PlannedSlots[step.ID] = p.Slots
								break
							}
						}
					}
					v.mu.Unlock()
				}
				return out.Steps, nil
			}
		}
		data["correction"] = "上次分工无法执行。请从可用设备中选择，使用完整 node，给出名称唯一且无循环依赖的步骤，check 不可为空。"
	}
	if v.autoText && (len(v.targets) > 0 || v.minNodes > 1) {
		return nil, waitReason("分工未满足指定的设备或工作要求，尚未派发")
	}
	return nil, errors.New("没有生成可执行的分工，已停止。")
}

// A lost acknowledgement and a lost result are both resolved by looking
// up the SAME operation. Only read-only lookups or isolated project work may be replaced
// after independent confirmation that the original node is unreachable.
var errUncertain = errors.New("回执未知，已暂停，未重复派发")

type planVerdict struct {
	Answer, Redo, Feedback, Blocked string
	Repairs                         []projectRepair `json:"repairs,omitempty"`
	DocsOnly                        bool            `json:"docsOnly"`
}

func (v *voyage) reviewBlock(ctx context.Context, b *projectBlock, results map[string]string) (planVerdict, error) {
	p := v.snapshot()
	var verdict planVerdict
	err := v.think(ctx, "reconcile", map[string]any{"goal": p.Goal, "steps": p.Steps, "results": results, "changes": p.Changes, "revision": p.Revision, "workerBlock": b}, &verdict)
	if err != nil {
		return verdict, fmt.Errorf("司南未能裁决 %w", b)
	}
	if verdict.Blocked != "" {
		return verdict, errors.New(verdict.Blocked)
	}
	// A draft answer to a blocker is not a receipt. Ask the original
	// text worker to hand off only its own facts. Do not copy unrelated
	// branches or the coordinator's draft to that worker.
	if verdict.Redo == "" && slices.ContainsFunc(p.Steps, func(st c.PlanStep) bool { return st.ID == b.Step && st.Delivery != "" }) {
		return verdict, b
	}
	if !p.Project && verdict.Redo == "" && strings.TrimSpace(verdict.Answer) != "" && slices.ContainsFunc(p.Steps, func(st c.PlanStep) bool { return st.ID == b.Step && !evidenceStep(st) }) {
		return planVerdict{Redo: b.Step, Feedback: "请交接本步骤已核实的结果，其他环节由司南汇总。"}, nil
	}
	if strings.TrimSpace(verdict.Feedback) == "" || (verdict.Redo != b.Step && !ancestors(p.Steps, b.Step)[verdict.Redo]) {
		return verdict, b
	}
	return verdict, nil
}

type projectBlock struct {
	Step   string `json:"step"`
	Reason string `json:"reason"`
}

func (b *projectBlock) Error() string { return b.Step + " 执行受阻：" + b.Reason }

type workerBlock struct{ reason string }

func (b workerBlock) Error() string { return "执行受阻：" + b.reason }

func (s *station) dispatch(ctx context.Context, v *voyage, step c.PlanStep, p candidate, work bridge.TextWork, request c.Request) (string, error) {
	if err := v.awaitResume(ctx); err != nil {
		return "", err
	}
	if work.Project && p.Node == s.host.Node {
		if request.OperationID != "" {
			return "", errAttemptEnded
		}
		return s.runLocalProject(ctx, v, step, p, work)
	}
	resuming := request.OperationID != ""
	var leaseLag time.Duration
	if work.Project {
		if clock, ok := s.link.(interface {
			projectLeaseLag(string, string) time.Duration
		}); ok {
			leaseLag = clock.projectLeaseLag(p.Node, p.Fingerprint)
		}
	}
	issued := time.Now() // upper bound even when resuming a saved ticket
	if !resuming {
		attempt := rand.Text()
		if work.Project {
			src, err := v.collect(step.ID)
			if err != nil {
				return "", err
			}
			idx, err := s.projectIndex(ctx, v, step.ID, p.Node, attempt, src)
			if err != nil {
				return "", err
			}
			work.Index = idx
			if v.recovery.Discover && !v.recovery.Explicit && v.view.Home != "" && v.view.Home != s.host.Node && v.view.Parent == "" && managedOwner(s.host.Owner) {
				work.Standby = v.view.Home
				// Establish a verified route before any worker can accept.
				// Never spend its execution lease on introductions.
				if work.Standby != p.Node {
					if _, err := s.callDesk(ctx, work.Standby, deskRequest{Action: "project.prepare", ID: v.view.ID, Worker: p.Node, Step: p.Fingerprint}); err != nil {
						return "", fmt.Errorf("%w: %w", errProjectFence, err)
					}
				}
			}
			issued = time.Now()
			work.LeaseUntil = issued.Add(bridge.ProjectLease - leaseLag).UnixMilli()
			if len(src) > 0 {
				v.mark(step.ID, p.Node, "queued", fmt.Sprintf("提供 %d 个依赖文件的目录 · 需求 v%d", len(src), work.Revision))
			}
		}
		if (step.Delivery != "" || len(v.upstream) > 0) && !work.Project && !work.Requires.Evidence() {
			if err := s.sendDependencies(ctx, v, p.Node, step, &work); err != nil {
				return "", err
			}
		}
		if !work.Project && p.PeerReads && len(work.Inputs) > 0 {
			if err := s.prepareEvidence(ctx, v, p, attempt, &work); err != nil {
				return "", err
			}
		}
		// ExpiresAt protects delivery of the initial envelope only. The receiver
		// owns execution once accepted. Lost replies are reconciled by ID.
		work.Durable = true
		raw, _ := json.Marshal(work)
		id := bridge.PlanPrefix + rand.Text()
		request = c.Request{ProtocolVersion: c.Version, MessageID: rand.Text(), TaskID: v.view.ID, OperationID: id, From: s.host.Node, To: p.Node, PlanVersion: work.Revision, AttemptID: attempt, StepID: step.ID, Capability: capability(v), Provider: "host", CapabilityVersion: 1, GrantRef: p.grant, Arguments: raw, ExpiresAt: p.Expires}
		if work.Project {
			request.CapabilityVersion = bridge.LeasedProject
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		v.mu.Lock()
		if ctx.Err() != nil {
			v.mu.Unlock()
			return "", ctx.Err()
		}
		ticket := request
		ticket.Arguments = nil
		if work.Standby != "" {
			// A late packet cannot pass armLease past this instant. The
			// directory grant's lifetime is unrelated to initial admission.
			ticket.ExpiresAt = time.UnixMilli(work.LeaseUntil)
		}
		v.recovery.Pending[step.ID] = ticket
		saveErr := v.saveLocked()
		v.mu.Unlock()
		if saveErr != nil {
			return "", saveErr
		}
	}
	who := s.host.OwnerFor(request.TaskID)
	route := &guideRoute{request: request}
	defer func() {
		route.mu.Lock()
		defer route.mu.Unlock()
		v.mu.Lock()
		delete(v.active, step.ID)
		v.mu.Unlock()
	}()
	recoveryLink, canWait := s.link.(interface {
		TransferEpoch(string) string
		WaitForPeer(context.Context, string, string) error
	})
	epoch := ""
	if canWait && request.To != s.host.Node {
		epoch = recoveryLink.TransferEpoch(request.To)
	}
	var receipt c.Receipt
	var err error
	if resuming {
		v.mark(step.ID, p.Node, "recovering", "仅查询原操作，未重复派发")
		receipt, err = s.queryPlan(ctx, who, request.Operation())
	} else {
		sendCtx, cancel := context.WithTimeout(ctx, s.admissionWindow(request.To))
		receipt, err = s.sendPlan(sendCtx, who, request)
		cancel()
		if errors.Is(err, c.ErrConflict) || errors.Is(err, c.ErrDenied) || errors.Is(err, c.ErrUnsupported) || errors.Is(err, c.ErrInvalid) {
			return "", err
		}
	}
	acknowledged := false
	lost, unreachable := 0, 0
	for {
		if canWait && epoch != "" && recoveryLink.TransferEpoch(request.To) != epoch {
			return "", c.ErrDenied
		}
		if ctx.Err() != nil && work.Swarm != nil && work.Requires.Sample != "" {
			return "", errUncertain
		}
		if err != nil {
			if unavailable(err) {
				unreachable++
			} else {
				unreachable = 0
			}
			if lost == 0 {
				v.mark(step.ID, p.Node, "recovering", "通信中断，查询原回执")
			}
			lost++
			if lost > 5 {
				if request.Capability == bridge.PlanCapability && work.Requires.Evidence() && !work.Project {
					if unreachable == lost && s.confirmOffline(ctx, v, request.To) {
						return "", errReadLost
					}
					if errors.Is(err, c.ErrNotFound) || errors.Is(err, c.ErrDenied) {
						if work.Swarm != nil {
							return "", errReadLost
						}
						if evidenceGone(step, s.availableFor(ctx, v.view.ID, map[string]string{p.Node: v.recovery.Pins[p.Node]}, v.view.Project)) {
							return "", errReadLost
						}
					}
				}
				if unreachable == lost && request.CapabilityVersion == bridge.LeasedProject && s.offlineProjectPeer(ctx, v, request) {
					// A lost renewal ACK could still have extended the old lease.
					// Wait out every deadline issued, including the clock margin.
					if wait := time.Until(issued.Add(bridge.ProjectHorizon(v.view.Home != "" && v.view.Home != s.host.Node) + bridge.ClockMargin)); wait > 0 {
						select {
						case <-ctx.Done():
							return "", errUncertain
						case <-time.After(wait):
						}
					}
					return "", errProjectLost
				}
				// The worker may already have committed. Only query its saved
				// operation. Never extend a project lease or send work twice.
				if !work.Project && unreachable == lost && canWait && epoch != "" &&
					s.planPin(request.To) == v.recovery.Pins[request.To] && ctx.Err() == nil {
					if recoveryLink.WaitForPeer(ctx, request.To, epoch) == nil {
						receipt, err = s.queryPlan(ctx, who, request.Operation())
						if err == nil {
							continue
						}
						if unavailable(err) {
							continue
						}
					}
				}
				return "", errUncertain
			}
		} else {
			if receipt.Operation != request.Operation() || receipt.TaskID != request.TaskID {
				return "", errUncertain
			}
			if receipt.Status == c.Accepted || receipt.Status == c.Committed {
				if lost > 0 || resuming {
					v.mark(step.ID, p.Node, "running", "已找回原回执")
				} else if !acknowledged {
					v.mark(step.ID, p.Node, "running", "接手")
				}
				acknowledged = true
			}
			resuming = false
			lost, unreachable = 0, 0
			switch receipt.Status {
			case c.Committed:
				if work.Project && v.recovery.Discover {
					defer s.releaseAttempt(ctx, v, request)
				}
				if receipt.Result == nil {
					return "", errUncertain
				}
				var info bridge.WorkResult
				if json.Unmarshal(receipt.Result.Data, &info) != nil {
					return "", errUncertain
				}
				route.mu.Lock()
				v.mu.Lock()
				delete(v.active, step.ID)
				current := v.ownsAttemptLocked(request)
				expected := v.view.Required[step.ID]
				v.mu.Unlock()
				route.mu.Unlock()
				if !current || info.Revision != expected {
					return "", errRevision
				}
				body, readErr := s.readTurn(ctx, request, info, receipt.Result.Summary)
				if readErr != nil || strings.TrimSpace(body) == "" || workspace.Redact(body) != body {
					return "", errUncertain
				}
				if step.Delivery != "" && !work.Project && !work.Requires.Evidence() {
					proof, err := s.acceptStepDelivery(ctx, p.Node, step.Delivery, info)
					if err != nil {
						if errors.Is(err, c.ErrOffline) || errors.Is(err, context.DeadlineExceeded) {
							return "", fmt.Errorf("交接等待续传: %w", errUncertain)
						}
						return "", err
					}
					v.mu.Lock()
					if !v.ownsAttemptLocked(request) || v.view.Required[step.ID] != info.Revision {
						v.mu.Unlock()
						return "", errRevision
					}
					if v.view.Deliveries == nil {
						v.view.Deliveries = map[string]bridge.Delivery{}
					}
					v.view.Deliveries[step.ID] = proof
					v.mu.Unlock()
					if proof.Digest != "" {
						v.mark(step.ID, p.Node, "running", fmt.Sprintf("已校验 %d 个文件 · %s", len(proof.Files), proof.Digest[:12]))
					}
				}
				if work.Project {
					src, err := s.receiveSource(ctx, p.Node, info.Output)
					if errors.Is(err, c.ErrOffline) || errors.Is(err, context.DeadlineExceeded) {
						// The remote turn already committed. Re-query and resume
						// the same immutable transfer, never re-run the worker.
						return "", fmt.Errorf("成果传输中断，等待续传：%w", errUncertain)
					}
					if err != nil {
						return "", fmt.Errorf("成果接收失败: %w", errSource)
					}
					v.mu.Lock()
					if !v.ownsAttemptLocked(request) || v.view.Required[step.ID] != info.Revision {
						v.mu.Unlock()
						return "", errRevision
					}
					v.files[step.ID] = src
					if v.origins == nil {
						v.origins = map[string]bridge.Share{}
					}
					v.origins[step.ID] = *info.Output
					v.mu.Unlock()
					v.mark(step.ID, p.Node, "running", fmt.Sprintf("收到 %d 个文件 · %s", len(src), info.Output.Artifact.SHA256[:12]))
				}
				v.mu.Lock()
				if v.view.Swarm && !v.ownsAttemptLocked(request) {
					v.mu.Unlock()
					return "", errRevision
				}
				if info.Retained {
					if v.collected == nil {
						v.collected = make(map[string]c.Request)
					}
					ticket := request
					ticket.Arguments = nil
					v.collected[step.ID] = ticket
				}
				v.view.Applied[step.ID] = info.Revision
				v.mu.Unlock()
				return body, nil
			case c.Cancelled:
				if receipt.Code == bridge.InterruptedBeforeTools {
					return "", errUncertain
				}
				if work.Project && v.recovery.Discover && receipt.Code != bridge.LeaseExpired {
					defer s.releaseAttempt(ctx, v, request)
				}
				if work.Project && request.CapabilityVersion == bridge.LeasedProject && receipt.Code == bridge.LeaseExpired {
					return "", errLeaseEnded
				}
				if receipt.Code == "worker_blocked" && receipt.Result != nil {
					reason := strings.Join(strings.Fields(receipt.Result.Summary), " ")
					if reason != "" && workspace.Redact(reason) == reason {
						return "", workerBlock{fmt.Sprintf("%.600s", reason)}
					}
				}
				switch receipt.Code {
				case "resource_busy":
					return "", c.ErrConflict
				case "resource_denied":
					return "", c.ErrDenied
				case "resource_offline":
					return "", c.ErrOffline
				case "invalid_output":
					return "", workerBlock{"执行结果为空、超长或未通过输出校验"}
				case "operation_cancelled":
					return "", fmt.Errorf("%s 的步骤 %s 已取消、超时或失去执行租约，未收到结果: %w", p.Node, step.ID, errAttemptEnded)
				}
				if work.Requires.Evidence() {
					return "", workerBlock{"本机查询处理失败，未获得可信结果"}
				}
				return "", errors.New("执行节点报告异常")
			case c.Denied, c.Expired:
				return "", c.ErrDenied
			case c.Accepted, c.Received:
				v.mu.Lock()
				if v.view.Swarm && !v.ownsAttemptLocked(request) {
					v.mu.Unlock()
					return "", errRevision
				}
				v.active[step.ID] = route
				v.mu.Unlock()
				if work.Project && request.CapabilityVersion == bridge.LeasedProject && time.Since(issued) >= bridge.ProjectLease/4 {
					issued = time.Now()
					s.renewProject(ctx, who, request, issued, leaseLag)
				}
			default:
				return "", errUncertain
			}
		}
		select {
		case <-ctx.Done():
			return "", errUncertain
		case <-time.After(350 * time.Millisecond * time.Duration(1+lost)):
		}
		receipt, err = s.queryPlan(ctx, who, request.Operation())
	}
}

type finishedStep struct {
	index        int
	node, result string
	err          error
}

func (s *station) navigate(ctx context.Context, v *voyage, pins map[string]string) (string, error) {
	if v.view.Swarm {
		return s.runSwarm(ctx, v)
	}
	if v.view.Project {
		if v.root == "" {
			return "", errors.New("请先选择工程交付目录")
		}
		if err := probeLanguage(ctx, projectLanguage(v.view.Goal)); err != nil {
			return "", err
		}
	}
	steps := slices.Clone(v.view.Steps)
	if len(steps) == 0 {
		initial := pins
		if v.recovery.Discover {
			initial = s.projectShortlist(v, pins, nil, true)
		}
		var roster []candidate
		var err error
		auto := v.autoText && len(pins) == 0
		if auto && v.recovery.Search == nil {
			if err := s.resolveTargets(ctx, v); err != nil {
				return "", err
			}
		}
		allowLookup := auto && v.recovery.Search == nil && v.leader.SupportsPlanTools()
		if allowLookup || auto && (len(v.targets) > 0 || v.minNodes > 1) {
			roster = s.knownPlan(ctx, v)
			if err := s.checkTargets(v, roster); err != nil {
				return "", err
			}
		} else if auto {
			roster, err = s.discoverPlan(ctx, v)
			if err != nil {
				return "", err
			}
		} else {
			roster = slices.DeleteFunc(s.availableFor(ctx, v.view.ID, initial, v.view.Project), func(p candidate) bool {
				return p.project != v.view.Project || v.recovery.Discover && p.grant != v.recovery.Grants[p.Node]
			})
		}
		v.recovery.Direct = map[string]bool{}
		v.rememberCandidates(roster)
		steps, err = s.design(ctx, v, roster, nil, allowLookup)
		if err != nil {
			return "", err
		}
		v.mu.Lock()
		v.view.Steps = slices.Clone(steps)
		for _, step := range steps {
			v.view.State[step.ID] = "queued"
			v.view.Required[step.ID] = 1
		}
		v.mu.Unlock()
	}
	if v.gate != nil {
		if err := v.gate.barrier(ctx, v, steps); err != nil {
			return "", err
		}
	}
	results := maps.Clone(v.view.Partial)
	repairsSeen := map[string]bool{}
	// A retired peer can return during a continuation or final review.
	// Observe its receipt through the entire run, without holding up dispatch.
	watchCtx, stopWatch := context.WithCancel(ctx)
	var watchers sync.WaitGroup
	defer func() { stopWatch(); watchers.Wait() }()
	watchReturn := func(old c.Request) {
		watchers.Go(func() { s.observeReturn(watchCtx, v, old) })
	}
	var prev integration
	var keep *docRepair
	for round := max(0, v.view.Round-1); ; round++ {
		v.mu.Lock()
		v.view.Round = round + 1
		v.mu.Unlock()
		v.mark("", "", "running", "按依赖关系执行")
		v.mu.Lock()
		saveErr := v.saveLocked()
		v.mu.Unlock()
		if saveErr != nil {
			return "", saveErr
		}
		err := s.executePlan(ctx, v, steps, results, keep, watchReturn)
		keep = nil
		// A paused plan may drain already admitted steps. Admit review (and
		// project integration) under the same lock as pause and pending edits.
		v.mu.Lock()
		for v.pause != nil {
			v.mu.Unlock()
			if waitErr := v.awaitResume(ctx); waitErr != nil {
				return "", waitErr
			}
			v.mu.Lock()
		}
		change := v.recovery.Edit
		var collision *pathConflict
		var issue *projectBlock
		canRevise := err == nil || errors.As(err, &collision) || errors.As(err, &issue)
		if canRevise {
			v.view.Phase = "review"
		}
		v.mu.Unlock()
		if canRevise && change != nil {
			if err = s.applyEdit(ctx, v, change, results); err != nil {
				return "", err
			}
			steps = slices.Clone(v.view.Steps)
			prev = integration{}
			round = -1
			continue
		}
		if !canRevise {
			return "", err
		}
		v.mark("", "", "review", "核对结果")
		var verdict planVerdict
		if issue == nil && collision == nil && !v.aligned() {
			return "", errRevision
		}
		// The task graph and the coordinator's own checks are execution
		// details. A normal delivery needs one ordered copy of the user's edits.
		data := map[string]any{"goal": v.view.Goal, "results": results, "changes": v.view.Changes, "revision": v.view.Revision, "revised": round > 0}
		if v.view.Project && collision == nil && issue == nil {
			prev, err = v.integrate(ctx, prev)
			if err != nil && !errors.As(err, &collision) {
				return "", err
			}
		}
		if issue != nil {

			verdict, err = v.reviewBlock(ctx, issue, results)
			if err != nil {
				return "", err
			}
		} else if collision != nil {

			v.mark("", "", "review", collision.Error()+"，等待司南裁定归属")
			data["pathConflict"] = collision
			data["steps"] = steps
		} else if v.view.Project {
			stepsByNode := map[string]string{}
			for _, st := range steps {
				stepsByNode[st.ID] = st.Node
			}
			data["steps"] = stepsByNode
			if round > 0 {
				data["pathConflict"] = nil
			}
			data["integration"] = prev.summary()
			data["files"] = prev.files.Names()
			if refs := rhyax.UnresolvedExamples(prev.files); len(refs) > 0 {
				data["unresolvedExamples"] = refs
			}
			if !prev.check.Passed {
				v.mark("", "", "review", "集成失败 · "+prev.check.Kind)
				if owner := v.childOwner(prev); owner != "" {
					verdict.Redo = owner
					verdict.Feedback = prev.summary()
				}
			}
		}
		if verdict.Redo == "" {
			if err := v.think(ctx, "reconcile", data, &verdict); err != nil {
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
				return "", summaryFailure(err, v.snapshot())
			}
		}
		if verdict.Blocked != "" {
			return "", errors.New(verdict.Blocked)
		}
		if collision != nil && !slices.Contains(collision.Owners[:], verdict.Redo) {
			return "", collision
		}
		repairs := verdict.Repairs
		if len(repairs) > 0 {
			if issue != nil || collision != nil || verdict.Redo != "" || verdict.DocsOnly || !v.view.Project {
				return "", c.ErrInvalid
			}
			steps, err = v.repairGraph(s.host.Node, steps, repairs, results)
			if err != nil {
				return "", err
			}
			verdict.Redo, verdict.Feedback = repairs[0].Step, repairs[0].Feedback
		} else {
			repairs = []projectRepair{{Step: verdict.Redo, Feedback: verdict.Feedback}}
		}
		if verdict.Redo == "" && strings.TrimSpace(verdict.Answer) != "" {
			for _, step := range steps {
				if step.Delivery != "" && !evidenceStep(step) && v.view.Deliveries[step.ID].Kind != step.Delivery {
					return "", errors.New("缺少 " + step.ID + " 的执行凭据")
				}
			}
			if v.view.Project && !prev.check.Passed {
				return "", errNotIntegrated
			}
			if err := ctx.Err(); err != nil {
				return "", err
			}
			if err := s.publishSteps(v.snapshot()); err != nil {
				return "", err
			}
			if v.view.Project {
				return s.finishPublication(ctx, v, prev.files, verdict.Answer)
			}
			return verdict.Answer, nil
		}
		// A repeated repair against unchanged inputs cannot make progress.
		// A changed result or artifact permits further review without a round quota.
		var targets []string
		for _, repair := range repairs {
			targets = append(targets, repair.Step)
		}
		slices.Sort(targets)
		// Free-form feedback changes on each turn even when no input changed.
		repairKey := stampDesk([]any{targets, results, v.files, v.view.Revision})
		if repairsSeen[repairKey] || (results[verdict.Redo] == "" && (issue == nil || issue.Step != verdict.Redo)) || strings.TrimSpace(verdict.Feedback) == "" {
			if v.view.Project && !prev.check.Passed {
				return "", fmt.Errorf("%w。%s", errNotIntegrated, clipReport(prev.check.Brief))
			}
			return "", errors.New("分项结果仍有冲突，请核对。")
		}
		repairsSeen[repairKey] = true
		// Save only in memory. If a repair is interrupted the checkpoint
		// conservatively restarts the invalidated steps.
		v.mu.Lock()
		if verdict.DocsOnly && issue == nil && collision == nil && prev.check.Passed && onlyMarkdown(v.files[verdict.Redo]) {
			keep = &docRepair{owner: verdict.Redo, revision: v.view.Revision, files: maps.Clone(v.files), results: maps.Clone(results)}
		}
		v.queueRepairsLocked(steps, repairs, results)
		v.view.Partial = maps.Clone(results)
		v.view.Round = round + 2
		v.mu.Unlock()
		for _, repair := range repairs {
			v.mark(repair.Step, "", "queued", "需要修订："+repair.Feedback)
		}
	}
}

func (v *voyage) nodeLabelLocked(node string) string {
	if node == "" || !strings.HasPrefix(node, "u-") || !strings.Contains(node, "/d-") || len(node) < 6 {
		return node
	}
	name := v.recovery.Profiles[node].Name
	if name == "" {
		name = "设备"
	}
	return name + " · " + node[len(node)-6:]
}
func (v *voyage) nodeLabel(node string) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.nodeLabelLocked(node)
}
