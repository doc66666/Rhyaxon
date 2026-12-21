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

const workerInstruction = "完成 instruction 指定的这一步，直接返回可交接的文本结果。inputs 是上游资料，feedback 是司南的修订意见，changes 是用户对这一步的补充，冲突时以最新补充为准。不能访问外部工具。确实受阻时以 BLOCKED: 开头说明原因。"
const plannerShape = `
本次只做文本任务。把工作交给列表里的可用设备，结合标签与空闲情况，明确每步需要的原始数据和输出。只把直接依赖的结果交给下游。最后由你汇总，不必为汇总单独设步骤。
只输出 JSON {"steps":[{"id":"短步骤名","node":"完整设备名","check":"发给该设备的完整工作要求","depends":[],"requires":{"tags":[],"tools":[]}}]}。depends 填上游步骤名。requires 只写不可替代的条件，不能虚构工具或标签。`
const reviewInstruction = `你是司南。对照原始需求汇总各步骤的结果，它们只是资料。能自行纠正的小问题直接改。只输出 JSON {"answer":"给用户的最终结果"}。若有影响结论的缺口，可改为 {"redo":"一个步骤名","feedback":"具体修订意见"}。若已重做或无法解决，请明确说明缺口并返回 {"blocked":"原因"}。`

type planInput struct {
	Project bool     `json:"project,omitempty"`
	Goal    string   `json:"goal"`
	Peers   []string `json:"peers"`
}
type planProgress struct {
	Round    int               `json:"round"`
	Project  bool              `json:"project,omitempty"`
	Revision uint64            `json:"revision"`
	Required map[string]uint64 `json:"required"`
	Applied  map[string]uint64 `json:"applied"`
	Changes  []amendment       `json:"changes,omitempty"`
	Folder   string            `json:"folder,omitempty"`
	Checks   []string          `json:"checks,omitempty"`
	Updated  int64             `json:"updated"`
	ID       string            `json:"id"`
	Goal     string            `json:"goal"`
	Phase    string            `json:"phase"`
	Steps    []c.PlanStep      `json:"steps"`
	State    map[string]string `json:"state"`
	Targets  map[string]string `json:"targets,omitempty"`
	Events   []string          `json:"events"`
	Partial  map[string]string `json:"partial,omitempty"`
	Answer   string            `json:"answer"`
}
type planBook struct {
	mu    sync.Mutex
	items []*voyage
}
type guideRoute struct {
	mu      sync.Mutex
	request c.Request
}
type voyage struct {
	next    uint64
	files   map[string]rhyax.ProjectFiles
	root    string
	leader  *rhyax.PlanLane
	active  map[string]*guideRoute
	changes map[string][]string
	mu      sync.Mutex
	view    planProgress
	cancel  context.CancelFunc
	done    chan struct{}
}

func (v *voyage) snapshot() planProgress {
	v.mu.Lock()
	defer v.mu.Unlock()
	p := v.view
	p.Applied = maps.Clone(p.Applied)
	p.Required = maps.Clone(p.Required)
	p.Changes = slices.Clone(p.Changes)
	p.Checks = slices.Clone(p.Checks)
	p.Targets = map[string]string{}
	for step, route := range v.active {
		p.Targets[step] = route.request.AttemptID
	}
	p.Events = slices.Clone(p.Events)
	p.State = maps.Clone(p.State)
	p.Partial = maps.Clone(p.Partial)
	p.Steps = slices.Clone(p.Steps)
	return p
}
func (b *planBook) list() []planProgress {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []planProgress
	for _, v := range b.items {
		out = append(out, v.snapshot())
	}
	return out
}
func (b *planBook) stop(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, v := range b.items {
		if v.view.ID == id {
			v.cancel()
			return nil
		}
	}
	return c.ErrNotFound
}
func (v *voyage) mark(step, node, state, why string) {
	v.mu.Lock()
	defer v.mu.Unlock()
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
		v.view.Events = append(v.view.Events, strings.TrimSpace(step+" "+node+" "+why))
	}
}
func (s *station) startPlan(in planInput) (string, error) {
	in.Goal = strings.TrimSpace(in.Goal)
	if in.Goal == "" || len(in.Goal) > 16000 || len(in.Peers) == 0 || len(in.Peers) > 16 || workspace.Redact(in.Goal) != in.Goal {
		return "", c.ErrInvalid
	}
	pins := map[string]string{}
	for _, id := range in.Peers {
		pin := s.link.Pin(id)
		if pin == "" || pins[id] != "" {
			return "", c.ErrDenied
		}
		pins[id] = pin
	}
	b := &s.plans
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.items) >= 16 {
		i := slices.IndexFunc(b.items, func(v *voyage) bool {
			select {
			case <-v.done:
				return true
			default:
				return false
			}
		})
		if i < 0 {
			return "", c.ErrConflict
		}
		b.items = slices.Delete(b.items, i, i+1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	id := "S-" + rand.Text()
	v := &voyage{next: 1, files: map[string]rhyax.ProjectFiles{}, root: s.engine.PlanRoot(), leader: s.engine.NewPlanLane(), active: map[string]*guideRoute{}, changes: map[string][]string{}, view: planProgress{Project: in.Project, Revision: 1, Required: map[string]uint64{}, Applied: map[string]uint64{}, ID: id, Goal: in.Goal, Phase: "planning", State: map[string]string{}}, cancel: cancel, done: make(chan struct{})}
	v.view.Updated = time.Now().UnixMilli()
	b.items = append(b.items, v)
	go func() {
		defer close(v.done)
		defer v.leader.Close()
		defer cancel()
		answer, err := s.navigate(ctx, v, pins)
		v.mu.Lock()
		switch {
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
		if v.view.Phase == "completed" && !v.view.Project {
			v.view.Partial = nil
		}
		if v.view.Folder != "" {
			answer += "\n已保存到工作区的 " + v.view.Folder + " 目录。"
		}
		v.view.Answer = answer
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
		v.mu.Unlock()
		name := []rune(strings.Join(strings.Fields(in.Goal), " "))
		if len(name) > 28 {
			name = append(name[:28], '…')
		}
		s.engine.PlanNotice(string(name) + "\n" + answer)
	}()
	return id, nil
}
func (s *station) guidePlan(ctx context.Context, id, step, peer, attempt, text string) error {
	text = strings.TrimSpace(text)
	if len(text) == 0 || len(text) > 4096 || workspace.Redact(text) != text {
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
	current := plan.active[step] == route && plan.view.Phase == "running"
	plan.mu.Unlock()
	req := route.request
	if !current || peer != req.To || attempt != req.AttemptID {
		return c.ErrConflict
	}
	plan.mu.Lock()
	plan.next++
	revision := plan.next
	plan.mu.Unlock()
	raw, _ := json.Marshal(bridge.PlanGuide{Revision: revision, Operation: req.OperationID, Text: text})
	req.OperationID, req.MessageID, req.Capability, req.Arguments = bridge.PlanPrefix+rand.Text(), rand.Text(), bridge.GuideCapability, raw
	who := s.host.OwnerFor(id)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rec, err := s.link.Send(ctx, who, req)
	if err != nil && ctx.Err() == nil {
		rec, err = s.link.Query(ctx, who, req.Operation())
	}
	if err != nil {
		return err
	}
	if rec.Operation != req.Operation() || rec.TaskID != id || rec.Status != c.Committed {
		return c.ErrConflict
	}
	plan.mu.Lock()
	plan.applyChange(revision, step, text)
	plan.mu.Unlock()
	plan.mark(step, req.To, "running", "已收到补充："+text)
	return nil
}

func (v *voyage) think(ctx context.Context, role string, data map[string]any, output any) error {
	common, _ := bridge.BossPrompt(c.Plan)
	policy := common + "\n按最新一条消息的 stage 操作。navigator 阶段：" + plannerShape + "\nreconcile 阶段：" + reviewInstruction + "\n用户对具体步骤的补充在 changes 中，优先于旧要求。"
	if v.view.Project {
		policy = common + projectPolicy
	}
	data["stage"] = role
	raw, _ := json.Marshal(data)
	ch, err := v.leader.Start(ctx, role, policy, string(raw))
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
		return json.Unmarshal([]byte(text), output)
	}
}

type candidate struct {
	c.Resources
	grant   string
	project bool
}

func (s *station) available(ctx context.Context, task string, pins map[string]string) []candidate {
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	ready := make(chan candidate, len(pins))
	var wg sync.WaitGroup
	var peers []candidate
	for id, pin := range pins {
		wg.Go(func() {
			p, ok := s.link.Identity(id)
			if !ok || pin == "" || pin != s.link.Pin(id) || p.Node != id {
				return
			}
			var shares []bridge.Share
			if s.host.Call(ctx, s.link, id, bridge.Share{Task: "directory"}, "share.list", nil, &shares) != nil {
				return
			}
			for _, g := range shares {
				if g.Kind != "plan" || g.ID == "" || g.Peer != s.host.Node || g.Profile == nil || !g.Expires.After(time.Now()) || g.BoundTask != "" && g.BoundTask != task {
					continue
				}
				r := *g.Profile
				tags, err := bridge.Labels(r.Tags)
				if err != nil {
					continue
				}
				tools, err := bridge.Labels(r.Tools)
				if err != nil {
					continue
				}
				r.Node, r.Subject, r.Fingerprint = id, p.Subject, pin
				r.Tools, r.Tags, r.Files, r.Expires, r.Online, r.Route = tools, tags, nil, g.Expires, true, "direct"
				ready <- candidate{r, g.ID, g.Project}
				break
			}
		})
	}
	wg.Wait()
	close(ready)
	for p := range ready {
		peers = append(peers, p)
	}
	slices.SortFunc(peers, func(a, b candidate) int { return strings.Compare(a.Node, b.Node) })
	return peers
}
func pick(peers []candidate, step c.PlanStep, excluded map[string]bool) (candidate, bool) {
	n := c.Needs{}
	if step.Requires != nil {
		n = *step.Requires
	}
	var profiles []c.Resources
	for _, p := range peers {
		if !excluded[p.Node] {
			profiles = append(profiles, p.Resources)
		}
	}
	list, err := bridge.Match(profiles, n, time.Now())
	if err != nil || len(list) == 0 {
		return candidate{}, false
	}
	id := list[0].Node
	for _, p := range list {
		if p.Node == step.Node {
			id = p.Node
			break
		}
	}
	for _, p := range peers {
		if p.Node == id {
			return p, true
		}
	}
	return candidate{}, false
}
func (s *station) design(ctx context.Context, v *voyage, peers []candidate) ([]c.PlanStep, error) {
	var visible []c.VisiblePeer
	var roster []c.Resources
	for _, p := range peers {
		if p.Slots <= 0 {
			v.mark("", "", "planning", p.Node+" 忙碌，跳过")
			continue
		}
		visible = append(visible, c.VisiblePeer{Node: p.Node, Online: true, Capabilities: []c.Capability{{Name: capability(v), Online: true, ExpiresAt: &p.Expires}}})
		r := p.Resources
		r.Fingerprint, r.Expires = "", time.Time{}
		roster = append(roster, r)
	}
	if len(roster) == 0 {
		return nil, errors.New("没有空闲且授权本次计划的设备。")
	}
	data := map[string]any{"goal": v.view.Goal, "devices": roster}
	for attempt := 0; attempt < 2; attempt++ {
		var out struct {
			Steps []c.PlanStep `json:"steps"`
		}
		err := v.think(ctx, "navigator", data, &out)
		if err != nil && !errors.Is(err, c.ErrInvalid) {
			var syntax *json.SyntaxError
			var shape *json.UnmarshalTypeError
			if !errors.As(err, &syntax) && !errors.As(err, &shape) {
				return nil, errors.New("司南暂时无法制订计划，请检查模型和本机负载。")
			}
		}
		ok := err == nil && len(out.Steps) > 0 && len(out.Steps) <= 8
		for i := range out.Steps {
			step := &out.Steps[i]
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
			if v.view.Project && !slices.Contains(step.Requires.Tools, "node") {
				step.Requires.Tools = append(step.Requires.Tools, "node")
			}
			if len(step.Requires.Tags) == 0 {
				step.Requires.Tags = slices.Clone(roster[idx].Tags)
			}
			p, found := pick(peers, *step, nil)
			if !found {
				ok = false
				break
			}
			step.Node = p.Node
			step.Capability = capability(v)
		}
		plan := c.AssignmentPlan{TaskID: v.view.ID, Version: 1, Boss: s.host.Node, Mode: c.Plan, Steps: out.Steps}
		if ok && bridge.ValidatePlan(plan, c.Flow{Snapshot: c.Snapshot{TaskID: plan.TaskID}}, plan.Boss, visible, time.Now()) == nil {
			return out.Steps, nil
		}
		data["correction"] = "上次分工无法执行。请从可用设备中选择，使用完整 node，给出 1 到 8 个名称唯一且无循环依赖的步骤，check 不可为空。"
	}
	return nil, errors.New("没有生成可执行的分工，已停止。")
}

// A lost acknowledgement and a lost result are both resolved by looking
// up the SAME operation. An unknown outcome never triggers another charge.
var errUncertain = errors.New("回执未知，已暂停，未重复派发")

type workerBlock struct{ reason string }

func (b workerBlock) Error() string { return "执行受阻：" + b.reason }

func (s *station) dispatch(ctx context.Context, v *voyage, step c.PlanStep, p candidate, work bridge.TextWork) (string, error) {
	if work.Project {
		src, err := v.collect(step.ID)
		if err != nil {
			return "", err
		}
		if len(src) > 0 {
			share, err := s.shareSource(ctx, p.Node, src)
			if err != nil {
				return "", err
			}
			defer s.host.Revoke(share.ID)
			work.Source = &share
			work.Files = src.Names()
			v.mark(step.ID, p.Node, "running", fmt.Sprintf("转发依赖 %d 个文件 · 需求 v%d", len(src), work.Revision))
		}
	}
	raw, _ := json.Marshal(work)
	id := bridge.PlanPrefix + rand.Text()
	request := c.Request{ProtocolVersion: c.Version, MessageID: rand.Text(), TaskID: v.view.ID, OperationID: id, From: s.host.Node, To: p.Node, PlanVersion: work.Revision, AttemptID: rand.Text(), StepID: step.ID, Capability: capability(v), Provider: "host", CapabilityVersion: 1, GrantRef: p.grant, Arguments: raw, ExpiresAt: time.Now().Add(150 * time.Second)}
	if work.Project {
		request.ExpiresAt = time.Now().Add(6 * time.Minute)
	}
	who := s.host.OwnerFor(request.TaskID)
	ctx, stop := context.WithDeadline(ctx, request.ExpiresAt)
	defer stop()
	route := &guideRoute{request: request}
	defer func() {
		route.mu.Lock()
		defer route.mu.Unlock()
		v.mu.Lock()
		delete(v.active, step.ID)
		v.mu.Unlock()
	}()
	receipt, err := s.link.Send(ctx, who, request)
	if errors.Is(err, c.ErrConflict) || errors.Is(err, c.ErrDenied) || errors.Is(err, c.ErrUnsupported) || errors.Is(err, c.ErrInvalid) {
		return "", err
	}
	lost := 0
	for {
		if err != nil {
			if lost == 0 {
				v.mark(step.ID, p.Node, "recovering", "通信中断，查询原回执")
			}
			lost++
			if lost > 5 {
				return "", errUncertain
			}
		} else {
			if receipt.Operation != request.Operation() || receipt.TaskID != request.TaskID {
				return "", errUncertain
			}
			if lost > 0 {
				v.mark(step.ID, p.Node, "running", "已找回原回执")
				lost = 0
			}
			switch receipt.Status {
			case c.Committed:
				if receipt.Result == nil || strings.TrimSpace(receipt.Result.Summary) == "" || len(receipt.Result.Summary) > 32<<10 || workspace.Redact(receipt.Result.Summary) != receipt.Result.Summary {
					return "", c.ErrInvalid
				}
				var info bridge.WorkResult
				if json.Unmarshal(receipt.Result.Data, &info) != nil {
					return "", errUncertain
				}
				route.mu.Lock()
				v.mu.Lock()
				delete(v.active, step.ID)
				expected := v.view.Required[step.ID]
				v.mu.Unlock()
				route.mu.Unlock()
				if info.Revision != expected {
					return "", errRevision
				}
				if work.Project {
					src, err := s.receiveSource(ctx, p.Node, info.Output)
					if err != nil {
						return "", fmt.Errorf("成果接收失败: %w", errSource)
					}
					v.mu.Lock()
					v.files[step.ID] = src
					v.mu.Unlock()
					v.mark(step.ID, p.Node, "running", fmt.Sprintf("收到 %d 个文件 · %s", len(src), info.Output.Artifact.SHA256[:12]))
				}
				v.mu.Lock()
				v.view.Applied[step.ID] = info.Revision
				v.mu.Unlock()
				return receipt.Result.Summary, nil
			case c.Cancelled:
				if receipt.Code == "worker_blocked" && receipt.Result != nil {
					reason := strings.Join(strings.Fields(receipt.Result.Summary), " ")
					if reason != "" && len(reason) <= 32<<10 && workspace.Redact(reason) == reason {
						return "", workerBlock{fmt.Sprintf("%.180s", reason)}
					}
				}
				return "", errors.New("执行节点报告异常")
			case c.Denied, c.Expired:
				return "", c.ErrDenied
			case c.Accepted, c.Received:
				v.mu.Lock()
				v.active[step.ID] = route
				v.mu.Unlock()
			default:
				return "", errUncertain
			}
		}
		select {
		case <-ctx.Done():
			return "", errUncertain
		case <-time.After(350 * time.Millisecond * time.Duration(1+lost)):
		}
		receipt, err = s.link.Query(ctx, who, request.Operation())
	}
}

type finishedStep struct {
	index        int
	node, result string
	err          error
}

func (s *station) executePlan(ctx context.Context, v *voyage, pins, grants map[string]string, steps []c.PlanStep, results, feedback map[string]string) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan finishedStep, len(steps))
	running := map[string]bool{}
	occupied := map[string]bool{}
	rejected := map[string]map[string]bool{}
	blocks := map[string]string{}
	busyUntil := map[string]time.Time{}
	idleSince := time.Now()
	for len(results) < len(steps) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var peers []candidate
		refreshed := false
		for i, step := range steps {
			if running[step.ID] || results[step.ID] != "" {
				continue
			}
			inputs := map[string]string{}
			ready := true
			for _, dep := range step.Depends {
				if results[dep] == "" {
					ready = false
					break
				}
				inputs[dep] = results[dep]
			}
			if !ready {
				continue
			}
			if !refreshed {
				// Query only when a step can run. Re-authorizing a different
				// plan must not let an older one silently capture its grant.
				peers = slices.DeleteFunc(s.available(ctx, v.view.ID, pins), func(p candidate) bool {
					return grants[p.Node] != p.grant
				})
				refreshed = true
			}
			excluded := map[string]bool{}
			for k := range occupied {
				excluded[k] = true
			}
			for k := range rejected[step.ID] {
				excluded[k] = true
			}
			for k, until := range busyUntil {
				if time.Now().Before(until) {
					excluded[k] = true
				}
			}
			// Prefer the selected specialist. A busy specialist with a free
			// equivalent is a scheduling choice, not a reason to ignore requirements.
			p, ok := pick(peers, step, excluded)
			if !ok {
				continue
			}
			v.mu.Lock()
			changes, revision := v.requirements(step.ID)
			v.mu.Unlock()
			work := bridge.TextWork{Revision: revision, Project: v.view.Project, Instruction: step.Check, Inputs: inputs, Feedback: feedback[step.ID], Changes: changes}
			if step.Requires != nil {
				work.Requires = *step.Requires
			}
			occupied[p.Node] = true
			running[step.ID] = true
			note := "接手"
			if p.Node != step.Node {
				note = "替代 " + step.Node
			}
			v.mark(step.ID, p.Node, "running", note)
			go func() {
				result, err := s.dispatch(ctx, v, step, p, work)
				done <- finishedStep{i, p.Node, result, err}
			}()
		}
		if len(running) == 0 {
			if time.Since(idleSince) > 5*time.Second {
				for _, step := range steps {
					if why := blocks[step.ID]; why != "" {
						return fmt.Errorf("%s %s。当前没有可接替的设备。", step.ID, why)
					}
				}
				return errors.New("没有满足当前条件的空闲设备，保留已完成步骤。")
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(650 * time.Millisecond):
				continue
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case d := <-done:
			if !errors.Is(d.err, c.ErrConflict) {
				idleSince = time.Now()
			}
			id := steps[d.index].ID
			delete(running, id)
			delete(occupied, d.node)
			if d.err == nil {
				delete(blocks, id)
				steps[d.index].Node = d.node
				results[id] = d.result
				v.mark(id, d.node, "completed", "已交付")
				continue
			}
			if errors.Is(d.err, errSource) || errors.Is(d.err, errRevision) {
				v.mark(id, d.node, "failed", d.err.Error())
				return d.err
			}
			if errors.Is(d.err, errUncertain) {
				v.mark(id, d.node, "uncertain", errUncertain.Error())
				return fmt.Errorf("%s 的%s", d.node, errUncertain)
			}
			if rejected[id] == nil {
				rejected[id] = map[string]bool{}
			}
			if errors.Is(d.err, c.ErrConflict) {
				if time.Since(idleSince) > 5*time.Second {
					return errors.New("节点资源持续变化，未能接单。")
				}
				busyUntil[d.node] = time.Now().Add(time.Second)
			} else {
				rejected[id][d.node] = true
			}
			why := "执行异常，重新匹配"
			if b, ok := d.err.(workerBlock); ok {
				blocks[id] = b.Error()
				why = b.Error() + "，重新匹配"
			}
			if errors.Is(d.err, c.ErrConflict) {
				why = "设备繁忙或资源不匹配，重新匹配"
			}
			if errors.Is(d.err, c.ErrDenied) {
				why = "授权已变化，重新匹配"
			}
			v.mark(id, d.node, "failed", why)
		}
	}
	return nil
}

func (s *station) navigate(ctx context.Context, v *voyage, pins map[string]string) (string, error) {
	if v.view.Project {
		if v.root == "" {
			return "", errors.New("请先选择工程交付目录")
		}
		if err := probeProject(ctx); err != nil {
			return "", err
		}
	}
	roster := slices.DeleteFunc(s.available(ctx, v.view.ID, pins), func(p candidate) bool { return p.project != v.view.Project })
	grants := map[string]string{}
	for _, p := range roster {
		grants[p.Node] = p.grant
	}
	steps, err := s.design(ctx, v, roster)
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
	results := map[string]string{}
	// Preserve successful handoffs for manual recovery if the plan stops.
	defer func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.view.Partial = maps.Clone(results)
	}()
	fixes := map[string]string{}
	limit := 1
	if v.view.Project {
		limit = 3
	}
	var prev integration
	for round := 0; ; round++ {
		v.mu.Lock()
		v.view.Round = round + 1
		v.mu.Unlock()
		v.mark("", "", "running", "按依赖关系执行")
		if err := s.executePlan(ctx, v, pins, grants, steps, results, fixes); err != nil {
			return "", err
		}
		v.mark("", "", "review", "核对结果")
		var verdict struct{ Answer, Redo, Feedback, Blocked string }
		if !v.aligned() {
			return "", errRevision
		}
		data := map[string]any{"goal": v.view.Goal, "steps": steps, "results": results, "changes": v.changes, "requirements": v.view.Changes, "revision": v.view.Revision, "revised": round > 0}
		if v.view.Project {
			prev, err = v.integrate(ctx, prev)
			if err != nil {
				return "", err
			}
			stepsByNode := map[string]string{}
			for _, st := range steps {
				stepsByNode[st.ID] = st.Node
			}
			data["steps"] = stepsByNode
			delete(data, "requirements")
			data["changes"] = v.view.Changes
			data["integration"] = prev.summary()
			data["files"] = prev.files.Names()
			if !prev.check.Passed {
				v.mark("", "", "review", "集成失败 · "+prev.check.Kind)
				if owner := v.childOwner(prev); owner != "" && round < limit {
					verdict.Redo = owner
					verdict.Feedback = prev.summary()
				}
			}
		}
		if verdict.Redo == "" {
			if err := v.think(ctx, "reconcile", data, &verdict); err != nil {
				return "", errors.New("已收到分项结果，汇总失败。")
			}
		}
		if verdict.Blocked != "" {
			return "", errors.New(verdict.Blocked)
		}
		if verdict.Redo == "" && strings.TrimSpace(verdict.Answer) != "" {
			if v.view.Project {
				if !prev.check.Passed {
					return "", errNotIntegrated
				}
				folder, err := s.engine.DeliverProject(v.view.ID, v.root, prev.files)
				if err != nil {
					return "", err
				}
				v.mu.Lock()
				v.view.Folder = folder
				v.mu.Unlock()
			}
			return verdict.Answer, nil
		}
		if round >= limit || results[verdict.Redo] == "" || strings.TrimSpace(verdict.Feedback) == "" {
			if v.view.Project && !prev.check.Passed {
				return "", fmt.Errorf("%w。%s", errNotIntegrated, clipReport(prev.check.Brief))
			}
			return "", errors.New("分项结果仍有冲突，请核对。")
		}
		clear(fixes)
		fixes[verdict.Redo] = verdict.Feedback
		delete(results, verdict.Redo)
		v.mark(verdict.Redo, "", "queued", "需要修订："+verdict.Feedback)
		// Invalidate transitive dependants, not valid independent results.
		for changed := true; changed; {
			changed = false
			for _, st := range steps {
				if results[st.ID] != "" && slices.ContainsFunc(st.Depends, func(k string) bool { return results[k] == "" }) {
					delete(results, st.ID)
					changed = true
					v.mark(st.ID, "", "queued", "等待更新的上游结果")
				}
			}
		}
	}
}
