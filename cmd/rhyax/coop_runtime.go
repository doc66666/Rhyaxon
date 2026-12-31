package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func (s *station) setPaused(id string, on bool) error {
	v := s.plans.get(id)
	if v == nil {
		return c.ErrNotFound
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.view.Phase != "running" && v.view.Phase != "review" && v.view.Phase != "planning" {
		return c.ErrConflict
	}
	if v.view.Paused == on {
		return nil
	}
	if err := v.persistPause(on); err != nil {
		return err
	}
	if p := v.view; p.Project && p.Home != "" && p.Parent == "" && v.recovery.Serial > 0 && v.recovery.Discover && !v.recovery.Explicit && managedOwner(s.host.Owner) {
		data, _ := json.Marshal(struct {
			Term   uint64
			Paused bool
		}{p.Term, on})
		if _, err := s.callDesk(context.Background(), p.Home, deskRequest{Action: "project.pause", ID: p.ID, Data: data}); err != nil {
			return errors.Join(errProjectFence, err, v.persistPause(!on))
		}
	}
	if on {
		v.pause = make(chan struct{})
	} else {
		close(v.pause)
		v.pause = nil
	}
	v.view.Paused = on
	v.view.Updated = time.Now().UnixMilli()
	return nil
}
func (v *voyage) awaitResume(ctx context.Context) error {
	for {
		v.mu.Lock()
		wake := v.pause
		v.mu.Unlock()
		if wake == nil {
			return ctx.Err()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wake:
		}
	}
}

// The planner has finished, but no work may start until the origin has
// distributed the approved graph and released this branch's dependencies.
func coopGraph(steps []c.PlanStep) []coopStep {
	graph := make([]coopStep, len(steps))
	for i, st := range steps {
		graph[i].Name = st.ID
		for _, key := range st.Depends {
			graph[i].Needs = append(graph[i].Needs, slices.IndexFunc(steps, func(k c.PlanStep) bool { return key == k.ID }))
		}
	}
	return graph
}

func (g *coopGate) barrier(ctx context.Context, v *voyage, steps []c.PlanStep) error {
	// The parent must never advertise a graph it cannot reattach after a crash.
	v.mu.Lock()
	v.view.Round = 1
	v.view.Phase = "running"
	v.recovery.AwaitCoop = true
	err := v.saveLocked()
	v.mu.Unlock()
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case g.ready <- coopGraph(steps):
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case input := <-g.start:
		v.mu.Lock()
		defer v.mu.Unlock()
		v.recovery.AwaitCoop = false
		if input != "" {
			v.view.Goal += "\n" + input
			for i := range steps {
				if len(steps[i].Depends) == 0 && !evidenceStep(steps[i]) {
					steps[i].Check += "\n" + input
					v.view.Steps[i].Check = steps[i].Check
				}
			}
		}
	}
	return nil
}

func (s *station) coopAsk(ctx context.Context, role, prompt string, body any) (string, error) {
	return s.coopAskWithDocuments(ctx, role, prompt, body, nil)
}
func (s *station) coopAskWithDocuments(ctx context.Context, role, prompt string, body any, docs *reconciliation) (string, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	lane := s.engine.NewPlanLane()
	defer lane.Close()
	if docs != nil && len(docs.Documents) > 1 {
		prompt += ` 返回 JSON {"answer":"正文","versions":[]}。versions 为二维数组，每组是不同分支交付的同一文档的等价版本 ID，首项为主版本。互补成果和用户要求的不同版本保留独立。`
	} else if role == "profile" || role == "reconcile" {
		prompt += " 返回 JSON {\"answer\":\"正文\"}。"
	}
	ch, err := lane.Start(ctx, role, prompt, string(data))
	if err != nil {
		return "", err
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case result := <-ch:
		if result.Err != nil {
			return "", result.Err
		}
		answer := strings.TrimSpace(result.Text)
		if role == "profile" || role == "reconcile" {
			var v struct {
				Answer   string
				Versions json.RawMessage
			}
			if json.Unmarshal([]byte(answer), &v) == nil && v.Answer != "" {
				answer = v.Answer
				if docs != nil {
					var groups [][]int
					if json.Unmarshal(v.Versions, &groups) == nil {
						docs.Versions = groups
					}
				}
			}
		}
		if answer == "" || !cleanCoop(answer, 32<<10) {
			return "", c.ErrInvalid
		}
		return answer, nil
	}
}

func (s *station) refreshOnPair() {
	// On the desktop, compute the cross-user summary when it is requested.
	// Adding a device or retrying its receipt should not incur model calls.
	if s.networkSetup {
		return
	}
	if s.link == nil || !managedOwner(s.host.Owner) || s.card.version() == 0 {
		return
	}
	b := &s.coop
	b.Lock()
	b.spawn(func() { s.coopCard(b.ctx) })
	b.Unlock()
}
func (s *station) coopCard(ctx context.Context) coopProfile {
	// Only membership, approved capability versions and devices enter this
	// fingerprint. Live scores, check timestamps and load must not cause calls.
	type fact struct {
		Pin, Role            string
		Tags, Tools, Devices []string
		Revision             uint64
	}
	facts := []fact{}
	add := func(pin string, r c.Resources) {
		f := fact{Pin: pin, Role: r.Role, Tags: r.Tags, Tools: r.Tools, Revision: r.ProfileVersion}
		for _, d := range r.Devices {
			f.Devices = append(f.Devices, bridge.DeviceCapability(d))
		}
		sort.Strings(f.Devices)
		facts = append(facts, f)
	}
	add(s.fingerprint, s.localResources())
	for _, p := range s.link.localPeers().Peers {
		if p.Subject != s.host.Owner {
			continue
		}
		var res c.Resources
		for _, g := range p.Shares {
			if g.Profile != nil && g.Peer == s.host.Node && (g.Kind == "profile" || g.Kind == "plan" || g.Kind == "swarm") {
				res = *g.Profile
				break
			}
		}
		add(s.link.Pin(p.Node), res)
	}
	slices.SortFunc(facts, func(a, b fact) int { return strings.Compare(a.Pin, b.Pin) })
	hash := coopSum(facts)
	b := &s.coop
	b.Lock()
	if b.state.Topology == hash || b.ctx.Err() != nil {
		p := b.state.Profile
		b.Unlock()
		return p
	}
	if ready := b.profiling; ready != nil {
		b.Unlock()
		select {
		case <-ctx.Done():
		case <-ready:
		}
		b.Lock()
		defer b.Unlock()
		return b.state.Profile
	}
	b.profiling = make(chan struct{})
	b.Unlock()
	for i := range facts {
		facts[i].Pin = ""
	}
	output, err := s.coopAsk(ctx, "profile", "将本子网可承接的工作概括为至多四个短语，单行。只基于已知能力，不含设备名称或内部标识。", facts)
	b.Lock()
	defer b.Unlock()
	if err == nil {
		words := []rune(strings.Join(strings.Fields(output), " "))
		b.state.Profile.Summary = string(words[:min(96, len(words))])
		b.state.Topology = hash
		_ = b.save()
	}
	close(b.profiling)
	b.profiling = nil
	return b.state.Profile
}

func (s *station) internalPeers(ctx context.Context, simple bool) []string {
	pins := map[string]string{}
	for _, p := range s.link.localPeers().Peers {
		id, ok := s.link.Identity(p.Node)
		if ok && id.Subject == s.host.Owner && (!managedOwner(s.host.Owner) || id.Audience == "own-device") {
			pins[p.Node] = s.link.Pin(p.Node)
		}
	}
	kind := "plan"
	if simple {
		kind = "swarm"
	}
	var ids []string
	for _, p := range s.availableKind(ctx, "", pins, kind) {
		if !p.project && p.Subject == s.host.Owner && p.Slots > 0 && (!simple || p.PeerReads) {
			ids = append(ids, p.Node)
		}
	}
	return ids
}
func (s *station) waitChild(ctx context.Context, id string) (planProgress, error) {
	v := s.plans.get(id)
	if v == nil {
		return planProgress{}, c.ErrNotFound
	}
	v.mu.Lock()
	done := v.done
	v.mu.Unlock()
	select {
	case <-ctx.Done():
		_ = s.plans.stop(id)
		return planProgress{}, ctx.Err()
	case <-done:
		p := v.snapshot()
		if p.Phase != "completed" {
			return p, errors.New(p.Answer)
		}
		return p, nil
	}
}

func (s *station) coopWorker(ctx context.Context, id string, gate *coopGate) {
	s.coopWorkerFrom(ctx, id, gate, nil)
}

func (s *station) coopWorkerFrom(ctx context.Context, id string, gate *coopGate, saved *voyage) {
	b := &s.coop
	b.Lock()
	j := b.state.Jobs[id]
	spec := coopCopy(j.Spec)
	idx := j.Index
	preparing := j.Reports[idx].State == "preparing"
	b.Unlock()
	simple := spec.Mode == "simple"
	task := spec.Goal
	if !simple {
		task = "本次负责：" + spec.Parties[idx].Role + "\n全局背景：" + task
	}
	var failure error
	reason := "子任务执行失败"
	defer func() {
		b.Lock()
		defer b.Unlock()
		if failure != nil && ctx.Err() == nil && !j.terminal() {
			r := &j.Reports[idx]
			r.State = "failed"
			r.Reason = reason
			j.Reason = failure.Error()
			_ = b.change(j)
		}
	}()
	if spec.Project {
		if failure = probeLanguage(ctx, projectLanguage(spec.Goal)); failure != nil {
			return
		}
		b.Lock()
		defer b.Unlock()
		if ctx.Err() == nil && !j.terminal() {
			j.Reports[idx].Graph = []coopStep{{Name: "工程开发与自测"}}
			j.Reports[idx].State = "ready"
			_ = b.change(j)
		}
		return
	}
	var ids []string
	if saved == nil {
		ids = s.internalPeers(ctx, simple)
	}
	if len(ids) == 0 {
		ids = []string{s.host.Node}
	}
	var child string
	var upstream map[string]bridge.Delivery
	launch := func(goal string, g *coopGate) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		in := planInput{Goal: goal, Peers: ids, Swarm: simple, gate: g, upstream: upstream}
		if simple {
			in.Entry = ids[0]
		}
		var err error
		child, err = s.startPlan(in)
		if err != nil {
			return err
		}
		b.Lock()
		j.Child = child
		if err := b.change(j); err != nil {
			b.Unlock()
			_ = s.plans.stop(child)
			return err
		}
		if j.Paused {
			s.pauseChild(j)
		}
		b.Unlock()
		if ctx.Err() != nil {
			_ = s.plans.stop(child)
			return ctx.Err()
		}
		return nil
	}
	graph := []coopStep{{Name: "本地处理"}}
	if simple && ids[0] != s.host.Node {
		graph[0].Name = "子网协作"
	}
	var nested *coopGate
	if saved != nil && !preparing {
		child = saved.view.ID
	} else if !simple {
		nested = &coopGate{id, gate.ready, make(chan string, 1)}
		if saved != nil {
			child = saved.view.ID
			saved.gate = nested
			failure = s.launchSavedChild(ctx, j, saved)
			saved = nil
		} else {
			failure = launch(task, nested)
		}
		if failure != nil {
			return
		}
		v := s.plans.get(child)
		v.mu.Lock()
		done := v.done
		v.mu.Unlock()
		select {
		case <-ctx.Done():
			_ = s.plans.stop(child)
			return
		case <-done:
			failure = errors.New(v.snapshot().Answer)
			return
		case graph = <-gate.ready:
		}
	}
	b.Lock()
	if j.terminal() || ctx.Err() != nil {
		b.Unlock()
		return
	}
	r := &j.Reports[idx]
	// A restarted receiver may already have agreed to this graph.
	if !j.Bound && saved == nil {
		r.Graph = graph
		r.State = "ready"
		_ = b.change(j)
	}
	b.Unlock()
	var input string
	select {
	case <-ctx.Done():
		return
	case input = <-gate.start:
	}
	b.Lock()
	version := j.Reports[idx].Version
	b.Unlock()
	if input != "" {
		task += "\n" + input
	}
	if saved == nil || !saved.archived {
		incoming, err := s.coopDependencies(ctx, spec.ID, idx)
		if err != nil {
			if child != "" {
				_ = s.plans.stop(child)
			}
			reason = "交接文件未能接收或校验，未开始执行"
			failure = err
			return
		}
		if saved != nil {
			saved.upstream = incoming
			if saved.recovery.AwaitCoop {
				nested = &coopGate{id, gate.ready, make(chan string, 1)}
				saved.gate = nested
			}
		} else if simple {
			upstream = incoming
		} else if len(incoming) > 0 {
			v := s.plans.get(child)
			v.mu.Lock()
			v.upstream = incoming
			v.mu.Unlock()
		}
		if nested != nil {
			nested.start <- input
		}
	}
	if saved != nil && saved.archived {
		s.plans.mu.Lock()
		s.plans.items = append(s.plans.items, saved)
		s.plans.mu.Unlock()
	} else if saved != nil {
		if failure = s.recoverChildReceipts(ctx, saved); failure != nil {
			return
		}
		if failure = s.launchSavedChild(ctx, j, saved); failure != nil {
			return
		}
	} else if simple {
		// Only a receipt written before any child dispatch may restart the
		// transfer. Clear it durably before allowing a model or tool to run.
		b.Lock()
		if j.Receiving && !j.terminal() && ctx.Err() == nil {
			j.Receiving = false
			failure = b.change(j)
		}
		b.Unlock()
		if failure != nil {
			return
		}
		if failure = launch(task, gate); failure != nil {
			return
		}
	}
	p, err := s.waitChild(ctx, child)
	if err != nil {
		if p.Phase == "blocked" {
			reason = "执行受阻，协作者可在本机查看详情"
		}
		failure = err
		return
	}
	outputs, err := s.stageOutputs(spec.ID, &p)
	if err != nil {
		failure = err
		return
	}
	answer := p.Answer
	for {
		b.Lock()
		if ctx.Err() != nil || j.terminal() {
			b.Unlock()
			return
		}
		notes := slices.Clone(j.Notes)
		if !j.Paused && len(notes) == version {
			if !cleanCoop(answer, 32<<10) || answer == "" {
				failure = c.ErrInvalid
				b.Unlock()
				return
			}
			r := &j.Reports[idx]
			r.Text = answer
			r.Outputs = outputs
			r.State = "done"
			r.Version = version
			if b.change(j) == nil {
				if v := s.plans.get(child); v != nil {
					_ = v.forget()
				}
			}
			b.Unlock()
			return
		}
		paused := j.Paused
		inputs, ready := s.amendmentInputs(j)
		b.Unlock()
		if paused || !ready {
			select {
			case <-ctx.Done():
				return
			case <-time.After(150 * time.Millisecond):
			}
			continue
		}
		answer, outputs, failure = s.reviseCoop(ctx, spec, idx, answer, outputs, notes[version:], inputs)
		if failure != nil {
			return
		}
		version = len(notes)
	}
}

func coopContext(notes, inputs []string) string {
	if len(notes) == 0 && len(inputs) == 0 {
		return ""
	}
	data, _ := json.Marshal(map[string]any{"补充": notes, "上游成果": inputs})
	return fmt.Sprintf("交接信息 %s", data)
}

// Business JSON can also contain "action". Only interpret a valid swarm
// decision, including the fenced form used by older workers.
func contactAnswer(raw string) (string, error) {
	d, err := decodeSwarmDecision(raw)
	if err != nil {
		return raw, nil
	}
	if d.Action != "complete" {
		return "", c.ErrInvalid
	}
	return d.Text, nil
}

// Changes to file-bearing work need a new verified delivery, not a rewritten
// description of the old bytes. Only the worker's own prior snapshot is an input.
func (s *station) reviseCoop(ctx context.Context, spec coopSpec, idx int, previous string, old []string, notes, inputs []string) (string, []string, error) {
	data := map[string]any{"goal": spec.Goal, "role": spec.Parties[idx].Role, "previous": previous, "changes": notes, "inputs": inputs}
	if !s.engine.SupportsStepTools() {
		if len(old) != 0 {
			return "", nil, c.ErrConflict
		}
		text, err := s.coopAsk(ctx, "delegate", "按补充和最新上游成果更新职责内的内容。", data)
		return text, nil, err
	}
	dirs := []string{}
	for _, digest := range old {
		raw, err := s.output(spec.ID, digest)
		if err != nil {
			return "", nil, err
		}
		source, err := s.engine.NewStepRun("files")
		if err != nil {
			return "", nil, err
		}
		err = source.Import("", raw, digest)
		dirs = append(dirs, source.Space.Path())
		source.Space.Close()
		if err != nil {
			return "", nil, err
		}
	}
	data["previousFolders"] = dirs
	incoming, err := s.coopDependencies(ctx, spec.ID, idx)
	if err != nil {
		return "", nil, err
	}
	if len(incoming) > 0 {
		paths := map[string]string{}
		for k, d := range incoming {
			paths[k] = d.Folder
		}
		data["dependencyFolders"] = paths
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return "", nil, err
	}
	b := &s.coop
	b.Lock()
	j := b.state.Jobs[spec.ID]
	if ctx.Err() != nil || j == nil || j.terminal() {
		b.Unlock()
		return "", nil, c.ErrConflict
	}
	b.Unlock()
	child, err := s.startPlan(planInput{Goal: "按补充和上游成果修订负责部分，交付最新版本。\n" + string(raw), Peers: []string{s.host.Node}, Swarm: true, Entry: s.host.Node, gate: &coopGate{parent: spec.ID}})
	if err != nil {
		return "", nil, err
	}
	b.Lock()
	if ctx.Err() != nil || j.terminal() {
		b.Unlock()
		_ = s.plans.stop(child)
		return "", nil, c.ErrConflict
	}
	j.Child = child
	if j.Paused {
		s.pauseChild(j)
	}
	b.Unlock()
	p, err := s.waitChild(ctx, child)
	if err != nil {
		return "", nil, err
	}
	outputs, err := s.stageOutputs(spec.ID, &p)
	if err != nil {
		return "", nil, err
	}
	if len(old) > 0 && len(outputs) == 0 {
		return "", nil, fmt.Errorf("修订未交回文件")
	}
	if p.Answer == "" || !cleanCoop(p.Answer, 32<<10) {
		return "", nil, c.ErrInvalid
	}
	return p.Answer, outputs, nil
}

func (s *station) launchSavedChild(ctx context.Context, j *coopJob, saved *voyage) error {
	b := &s.coop
	// Model configuration can follow transport startup. Wait without
	// minting a new plan or discarding the accepted work.
	for {
		free, queue, _ := s.engine.Capacity()
		if free > 0 || queue {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(350 * time.Millisecond):
		}
	}
	b.Lock()
	if ctx.Err() != nil || j.terminal() {
		b.Unlock()
		return c.ErrConflict
	}
	saved.view.Paused = j.Paused
	if j.Paused {
		saved.pause = make(chan struct{})
	}
	s.plans.mu.Lock()
	s.plans.items = append(s.plans.items, saved)
	s.launch(saved)
	s.plans.mu.Unlock()
	b.Unlock()

	return nil
}
