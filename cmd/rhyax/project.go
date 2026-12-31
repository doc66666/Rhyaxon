package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	mc "github.com/doc66666/Rhyaxon/internal/extensions/mcp"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/sandbox"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

var projectStages = map[string]string{
	"navigator":  `本次是离线 Node.js 工程。按最新消息的 stage 操作。所有回复只给一个 JSON 对象。navigator 按设备身份、可用资源和能力分工，输出 {"steps":[{"id":"步骤名","node":"设备全名","check":"该设备收到的任务","depends":[],"requires":{"tags":[]}}]}。depends 是直接依赖。不同步骤不能写同名文件。有并行下游时上游可见分工摘要，依赖文件按需读取。司南在合并后运行 node --test。`,
	"reschedule": `reschedule 收到连接或执行权变化时，由你决定 affected 步骤的接手设备。currentDevices 是最新授权与负载快照，优先于初始 devices。仅从 eligible 为真的设备中选择，输出 {"node":"完整设备名","reason":"简短理由"}，需等待时输出 {"wait":true,"reason":"原因"}。保留原步骤、依赖和需求版本，上游资料自动按需直传。`,
	"reconcile":  `本次是离线 Node.js 工程。按最新消息的 stage 操作。所有回复只给一个 JSON 对象。runtimeTakeovers 是你已生效的改派，deliveredRevision 表示接手设备交付的版本。返工意见只发给步骤的当前执行者。reconcile 根据目标、changes、results 和 integration 返回 {"answer":"交付说明"}，需要返工则返回 {"redo":"责任步骤名","feedback":"具体差异"}。默认重做责任步骤及下游。已通过集成且仅纠正文档、不影响行为时可附 "docsOnly":true 保留下游。workerBlock 是节点报告的工作阻碍，需要从该步或其上游选出责任步骤并给出缺失信息。路径冲突从 pathConflict.owners 选一方。受阻返回 {"blocked":"原因"}。`,
}

const developerPolicy = `你在离线 Node.js 沙箱中执行 instruction，用工具交付自己的文件。changes 和本次补充优先于旧要求，feedback 是返工意见，inputs 为上游摘要，files 是只读目录。consumers 是依赖本步的并行分工摘要，仅供接口对齐。只用内置模块，禁用子进程。读文件时按需获取，运行时自动加载静态本地依赖，动态路径先用 read_file。全局验收命令是 node --test。分工不含全部需求，共用接口或业务信息不完整时可用 read_task 查本项目原始要求。依赖阻塞时返回 BLOCKED: 和具体差异。交接给下游时简述用法、结果或阻碍。`

func probeProject(ctx context.Context) error {
	f := rhyax.ProjectFiles{"ready.test.cjs": "require('node:test')('ready',()=>{})"}
	out, code, err := f.Run(ctx, "node --test")
	if err != nil {
		return fmt.Errorf("工程沙箱不可用：%w", err)
	}
	if code != 0 || !workspace.AssessProject("node --test", out, code, nil).Passed {
		return errors.New("沙箱需要支持 --permission 和 --test-isolation 的 Node.js，请检查运行环境")
	}
	return nil
}

var errProjectTools = fmt.Errorf("project tools: %w", c.ErrUnsupported)

type noProjectWorker struct{ tool string }

func (e noProjectWorker) Unwrap() error { return c.ErrDenied }
func (e noProjectWorker) Error() string {
	label := "Node.js"
	switch e.tool {
	case "python":
		label = "Python"
	case "go":
		label = "Go"
	}
	return "暂时没有可接单的 " + label + " 设备。请确认同一子网有其他设备在线，已启用模型并完成工程环境自检。"
}

func projectDiagnostic(err error) string {
	var missing noProjectWorker
	if errors.As(err, &missing) {
		return missing.Error()
	}
	if errors.Is(err, errProjectTools) {
		return "工程工具未就绪。请使用完整桌面版，或选择已具备工程环境的设备。聊天和文件传输仍可使用。"
	}
	if !errors.Is(err, sandbox.ErrUnavailable) {
		return ""
	}
	var hr sandbox.AppContainerError
	if errors.As(err, &hr) {
		if hr == 0x80070005 {
			return "工程沙箱不可用。Windows 拒绝创建隔离环境（" + hr.Error() + "）。请从本人桌面正常启动客户端后重试。仍失败时请改用其他设备执行工程。"
		}
		return "工程沙箱不可用。Windows 未能创建隔离环境（" + hr.Error() + "）。请改用其他设备执行工程。"
	}
	if detail := sandbox.Diagnostic(err); detail != "" {
		return "工程沙箱不可用。自检失败于" + detail + "。修复后将自动恢复工程接单。"
	}
	return "工程沙箱不可用。请在支持隔离执行的环境中重试，或改用其他设备执行工程。"
}

func (s *station) checkProject(ctx context.Context) error {
	if !supportsProjects(s.localResources().Tools) {
		return errProjectTools
	}
	return sandbox.Probe(ctx)
}

func (s *station) allowProject(ctx context.Context, peer string, tags []string) (bridge.Share, error) {
	if err := s.checkProject(ctx); err != nil {
		return bridge.Share{}, err
	}
	return s.host.AllowProject(ctx, peer, tags)
}

func (s *station) shareSource(ctx context.Context, peer string, files rhyax.ProjectFiles) (bridge.Share, error) {
	raw, err := encodeProjectSource(files)
	if err != nil {
		return bridge.Share{}, err
	}
	return s.host.ShareProject(ctx, peer, raw)
}
func encodeProjectSource(files rhyax.ProjectFiles) ([]byte, error) {
	if err := files.Validate(); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(files)
	if err != nil || len(raw) > workspace.MaxBundle || len(files) == 0 {
		return nil, errSource
	}
	return raw, nil
}

func (s *station) receiveSource(ctx context.Context, node string, share *bridge.Share) (rhyax.ProjectFiles, error) {
	b, err := s.receiveBundle(ctx, node, share)
	if err != nil {
		return nil, err
	}
	var files rhyax.ProjectFiles
	if json.Unmarshal(b, &files) != nil || len(files) == 0 || files.Validate() != nil {
		return nil, errSource
	}
	return files, nil
}

func (s *station) receiveBundle(ctx context.Context, node string, share *bridge.Share) ([]byte, error) {
	if share == nil || !share.Project || share.Artifact == nil || share.Artifact.Bytes < 1 || share.Artifact.Bytes > workspace.MaxBundle || len(share.Artifact.SHA256) != 64 {
		return nil, errSource
	}
	peer, ok := s.link.Identity(node)
	if !ok || peer.Node != node {
		return nil, c.ErrDenied
	}
	// A transfer retry uses the same approved share and durable cursor. No
	// new worker invocation. Authorization, digest or content failures stop.
	receipt, err := s.host.Receive(ctx, s.link, peer, *share)
	for _, delay := range []time.Duration{250 * time.Millisecond, 750 * time.Millisecond, 1500 * time.Millisecond} {
		if !errors.Is(err, c.ErrOffline) && !errors.Is(err, context.DeadlineExceeded) {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
		receipt, err = s.host.Receive(ctx, s.link, peer, *share)
	}
	if err != nil {
		return nil, err
	}
	peer.TaskID = receipt.TaskID
	file, err := s.host.Inbox.OpenCommitted(ctx, peer, receipt.Operation)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, workspace.MaxBundle+1))
	if err != nil || int64(len(b)) != share.Artifact.Bytes {
		return nil, errSource
	}
	return b, nil
}

// This closure belongs to one authenticated grant, task and step. A retry
// reuses only its own files. Incoming sources can never become writable.
func (s *station) openText() bridge.TextWorker {
	return s.openWithSkills(s.skillSnapshot(), nil)
}

func externalTools(handles []mc.Handle) []rhyax.ExternalTool {
	var methods []rhyax.ExternalTool
	for _, h := range handles {
		if h.Current() {
			run := h.Call
			if h.Capability == "time.convert" {
				// Keep the clock's value distinct from the receiving node's wall time.
				run = func(ctx context.Context, args json.RawMessage) (string, error) {
					text, err := h.Call(ctx, args)
					if err != nil {
						return "", err
					}
					var value any = text
					if json.Valid([]byte(text)) {
						value = json.RawMessage(text)
					}
					b, err := json.Marshal(map[string]any{"source": h.Tag, "receivedAtUTC": time.Now().UTC(), "result": value})
					return string(b), err
				}
			}
			methods = append(methods, rhyax.ExternalTool{Version: h.Version(), Name: h.Name, Description: h.Description, Parameters: h.Schema, Available: h.Current, Run: run})
		}
	}
	return methods
}

func (s *station) bindText(tags []string) (bridge.TextBinding, error) {
	current := s.skillSnapshot()
	if !current.acceptsTags(tags) {
		return bridge.TextBinding{}, c.ErrDenied
	}
	handles, err := s.allMCP().Bind(tags, false)
	if err != nil {
		return bridge.TextBinding{}, c.ErrDenied
	}
	pinned := current.approved(tags)
	var hints []c.SkillHint
	for _, id := range pinned.names() {
		sk := pinned[id]
		if !sk.shareDescription {
			continue
		}
		if desc := skillDescription(sk.body); desc != "" && validCardText("", "", desc) {
			hints = append(hints, c.SkillHint{Tag: "skill." + id + "." + sk.revision, Description: desc})
		}
	}
	binding := bridge.TextBinding{Open: func() bridge.TextWorker { return s.openWithSkills(pinned, handles) }, Skills: hints}
	binding.SkillLive = func(tag string) bool {
		for id, sk := range pinned {
			if tag == "skill."+id+"."+sk.revision {
				return s.skillCurrent(id, sk)
			}
		}
		return false
	}
	if len(handles) > 0 {
		binding.MCP = func() []c.ToolHint {
			var out []c.ToolHint
			for _, h := range handles {
				if h.Current() {
					out = append(out, c.ToolHint{Tag: h.Tag, Description: h.Description, Capability: bridge.CapabilityID(h.Capability)})
				}
			}
			return out
		}
	}
	return binding, nil
}

func (s *station) openWithSkills(snapshot skillSet, handles []mc.Handle) bridge.TextWorker {
	lane := s.engine.NewPlanLane()
	own := rhyax.ProjectFiles{}
	start := func(ctx context.Context, peer string, work bridge.TextWork, finish func(string, *bridge.Share, error)) error {
		if len(work.Requires.Devices) > 0 || work.Requires.Material != "" {
			if work.Project || len(work.Requires.Devices) > 1 || work.Requires.Material != "" && len(work.Requires.Devices) > 0 {
				return c.ErrDenied
			}
			ch, err := lane.StartRead(ctx, func(call context.Context) (string, error) {
				if work.Requires.Material != "" {
					return s.readMaterial(call, work)
				}
				data, err := s.readPeripheral(call, work.Requires.Devices[0], false)
				return string(data), err
			})
			if err != nil {
				return err
			}
			go func() { r := <-ch; finish(r.Text, nil, r.Err) }()
			return nil
		}
		source, idx := work.Source, work.Index
		work.Source, work.Index = nil, nil // do not forward transport grants to a provider
		// Role and capability requirements select a worker. Only the local
		// grant and its live approvals decide which tools it may load.
		methods := externalTools(handles)
		tools, bind := s.delegatedResources(snapshot, work, methods...)
		// A routing fallback may contain every role on a legacy device. It
		// must not become a set of unrelated lookup requests in the worker.
		if len(methods) > 0 {
			work.Requires.Tags = slices.DeleteFunc(slices.Clone(work.Requires.Tags), func(tag string) bool {
				return !strings.HasPrefix(tag, "skill.") && !strings.HasPrefix(tag, "mcp.")
			})
		}
		// A date from the receiving device travels with the work, not in the
		// system prompt. This also anchors follow-ups after a clock handoff.
		var nodeDate string
		if work.Swarm != nil || len(methods) > 0 {
			nodeDate = time.Now().UTC().Format(time.DateOnly)
		}
		// The execution context retains tickets. The model sees only materialized paths.
		prompt := work
		prompt.Handoffs = nil
		raw, _ := json.Marshal(struct {
			bridge.TextWork
			NodeDateUTC string `json:"nodeDateUTC,omitempty"`
		}{prompt, nodeDate})
		var project *rhyax.ProjectTurn
		var ch <-chan rhyax.PlanReply
		var err error
		if work.Project {
			var directory rhyax.ProjectFiles
			if idx != nil {
				directory = rhyax.ProjectFiles{}
				for name := range idx.Parts {
					directory[name] = ""
				}
				work.Files = directory.Names()
			}
			// The planner already used capability requirements and performed admission.
			// Only forward information needed for the actual development step.
			raw, _ = json.Marshal(struct {
				Revision    uint64            `json:"revision"`
				Instruction string            `json:"instruction"`
				Changes     []string          `json:"changes,omitempty"`
				Feedback    string            `json:"feedback,omitempty"`
				Files       []string          `json:"files,omitempty"`
				Inputs      map[string]string `json:"inputs,omitempty"`
				Consumers   map[string]string `json:"consumers,omitempty"`
			}{work.Revision, work.Instruction, work.Changes, work.Feedback, work.Files, work.Inputs, work.Consumers})
			project = &rhyax.ProjectTurn{Own: maps.Clone(own), Load: func(ctx context.Context) (rhyax.ProjectFiles, error) {
				if idx != nil {
					return directory, nil
				}
				if source == nil {
					return rhyax.ProjectFiles{}, nil
				}
				return s.receiveSource(ctx, peer, source)
			}}
			if idx != nil {
				project.ReadTask = func(ctx context.Context) (string, error) { return s.projectGoal(ctx, peer, idx, work.Cache) }
				project.Fetch = func(ctx context.Context, name string) (string, error) {
					return s.pullProject(ctx, peer, idx, name, work.Cache)
				}
			}
			project.Tool = projectTool(work.Requires.Tools)
			ch, err = lane.StartDelegated(ctx, projectPrompt(developerPolicy, project.Tool), bind(raw), project, tools)
		} else {
			policy := workerInstruction
			if work.UserRequest != "" {
				policy = "按 instruction 分工交付本步。以 userRequest 原文和最新补充为准，inputs 是资料，feedback 是反馈。"
			}
			if work.Swarm != nil && work.Swarm.Kind == "worker" {
				policy = swarmInstruction
				if work.Swarm.Discover {
					catalog, _ := json.Marshal(bridge.CapabilityCatalog())
					policy += "\n查找协作者用 " + `{"action":"find","text":"工作摘要","needs":["标准标识"],"question":"要咨询的问题"}` + "。question 可省略，填写时仅查一项能力，唯一匹配时直接咨询。swarm.findHints 是近期线索。查询词表" + string(catalog)
				}
			}
			if work.Delivery != "" || len(work.Handoffs) > 0 {
				go s.startNativeStep(ctx, lane, peer, work, tools, policy, bind(raw), finish)
				return nil
			}
			ch, err = lane.StartDelegated(ctx, policy, bind(raw), nil, tools)
		}
		if err != nil {
			return err
		}
		go func() {
			r := <-ch
			if project == nil || r.Err != nil {
				finish(r.Text, nil, r.Err)
				return
			}
			if strings.HasPrefix(strings.TrimSpace(r.Text), "BLOCKED:") {
				finish(clipReport(r.Text), nil, nil)
				return
			}
			if len(project.Own) == 0 {
				finish("BLOCKED: 工程步骤没有生成文件。"+clipReport(r.Text), nil, nil)
				return
			}
			file, err := s.shareSource(ctx, peer, project.Own)
			if err != nil {
				finish("", nil, err)
				return
			}
			own = project.Own
			for path, body := range own {
				work.Cache.Remember(path, body)
			}
			text := clipReport(r.Text)
			if n := len(project.Commands); n > 0 {
				text += fmt.Sprintf(" [%s", project.Commands[n-1])
				if n > 1 || project.Reused > 0 {
					text += fmt.Sprintf("，执行%d次，复用%d次", n, project.Reused)
				}
				text += "]"
			}
			if text == "" {
				text = "文件已生成"
			}
			finish(text, &file, nil)
		}()
		return nil
	}
	return bridge.TextWorker{Guide: lane.Guide, Close: lane.Close, Start: func(ctx context.Context, peer string, work bridge.TextWork, finish func(string, *bridge.Share, error)) error {
		if len(work.Reads) == 0 {
			return start(ctx, peer, work, finish)
		}
		// Host.Start runs under the grant lock. Do all remote reads outside it.
		end, err := lane.BeginInputs(ctx)
		if err != nil {
			return err
		}
		go func() {
			err := s.loadEvidence(ctx, peer, &work)
			if err == nil {
				err = start(ctx, peer, work, finish)
			}
			end()
			if err != nil {
				finish("", nil, err)
			}
		}()
		return nil
	}}
}

func clipReport(s string) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) <= 320 {
		return string(r)
	}
	// Never splice two partial identifiers together. Keep the longest
	// complete prefix and explicitly send readers to the real files.
	const notice = "…（交接已省略部分内容，接口请核对文件）"
	prefix := r[:320-len([]rune(notice))]
	end := 0
	quoted := false
	for i, ch := range prefix {
		if ch == '`' {
			quoted = !quoted
		}
		if !quoted && strings.ContainsRune("。；，、！？ `", ch) {
			end = i + 1
		}
	}
	if end == 0 {
		return "交接过长，接口请直接核对工程文件。"
	}
	return strings.TrimSpace(string(prefix[:end])) + notice
}

// An ambiguous path is never merged by completion order. Report only
// the conflicting names and owners, not the source bodies.
type pathConflict struct {
	Owners [2]string `json:"owners"`
	Paths  [2]string `json:"paths"`
}

func (e *pathConflict) Error() string {
	return fmt.Sprintf("成果路径冲突：%s 的 %s 和 %s 的 %s", e.Owners[0], e.Paths[0], e.Owners[1], e.Paths[1])
}

func (v *voyage) collect(step string) (rhyax.ProjectFiles, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	files := rhyax.ProjectFiles{}
	deps := ancestors(v.view.Steps, step)
	type entry struct {
		step, name, prefix string
		file               bool
	}
	seen := map[string]entry{}
	for _, st := range v.view.Steps {
		id := st.ID
		if !deps[id] {
			continue
		}
		if v.view.Applied[id] != v.view.Required[id] || len(v.files[id]) == 0 {
			return nil, errRevision
		}
		for _, name := range v.files[id].Names() {
			prefix := ""
			for _, part := range strings.Split(name, "/") {
				prefix += part
				key := strings.ToLower(prefix)
				old, exists := seen[key]
				if exists && (old.file || prefix == name || old.prefix != prefix) {
					return nil, &pathConflict{[2]string{old.step, id}, [2]string{old.name, name}}
				}
				if !exists {
					seen[key] = entry{id, name, prefix, prefix == name}
				}
				prefix += "/"
			}
		}
		if err := files.Merge(v.files[id]); err != nil {
			return nil, fmt.Errorf("%w: %v", errSource, err)
		}
	}
	return files, nil
}

// A coordinator may keep a passed downstream build for a non-behavioural
// correction to an existing Markdown-only step. Never skip final integration.
type docRepair struct {
	owner    string
	revision uint64
	files    map[string]rhyax.ProjectFiles
	results  map[string]string
}

func onlyMarkdown(files rhyax.ProjectFiles) bool {
	if len(files) == 0 {
		return false
	}
	for name := range files {
		if !strings.HasSuffix(name, ".md") {
			return false
		}
	}
	return true
}
func (k *docRepair) restore(v *voyage, results map[string]string) {
	if v.view.Revision != k.revision || v.recovery.Edit != nil || !slices.Equal(k.files[k.owner].Names(), v.files[k.owner].Names()) {
		return
	}
	count := 0
	for id, summary := range k.results {
		if results[id] != "" {
			continue
		}
		v.files[id] = k.files[id]
		results[id] = summary
		v.view.Applied[id] = v.view.Required[id]
		v.view.State[id] = "completed"
		count++
	}
	if count > 0 {
		v.view.Events = append(v.view.Events, fmt.Sprintf("仅修订文档，保留 %d 项交付并重新验收", count))
	}
}

type integration struct {
	command      string
	files        rhyax.ProjectFiles
	check        workspace.ProjectCheck
	repeated     bool
	requirements string
}

func (v *voyage) integrate(ctx context.Context, last integration) (integration, error) {
	files, err := v.collect("")
	if err != nil {
		return integration{}, err
	}
	v.mu.Lock()
	goal := v.view.Goal
	changes := make([]string, 0, len(v.view.Changes))
	for _, a := range v.view.Changes {
		changes = append(changes, a.Text)
	}
	v.mu.Unlock()
	cur := integration{files: files, command: workspace.ProjectTest(projectLanguage(goal))}
	if len(changes) > 0 {
		cur.requirements = coopSum(changes)
	}
	var report string
	if !last.check.Passed && last.files != nil && last.requirements == cur.requirements && maps.Equal(files, last.files) {
		cur.check = last.check
		cur.repeated = true
		report = "文件与上轮失败版本相同，未重复执行。\n" + last.check.Brief
	} else {
		if err := v.awaitResume(ctx); err != nil {
			return integration{}, err
		}
		start := time.Now()
		output, code, err := files.Run(ctx, cur.command)
		if err != nil && !errors.Is(err, workspace.ErrProjectTimeout) {
			return integration{}, fmt.Errorf("集成沙箱未能运行：%w", err)
		}
		cur.check = workspace.AssessProject(cur.command, output, code, err)
		if err != nil {
			output = err.Error()
		}
		report = fmt.Sprintf("%s exit %d · %d ms\n%s", cur.command, code, time.Since(start).Milliseconds(), output)
		if cur.check.Passed {
			if err := v.awaitResume(ctx); err != nil {
				return integration{}, err
			}
			a, reviewErr := v.station.acceptProject(ctx, goal, changes, files)
			if reviewErr != nil {
				return integration{}, reviewErr
			}
			if a.site != nil {
				a.site.Close()
			}
			applyAcceptance(&cur.check, a)
			report += "\n独立验收 · " + a.summary()
		}
	}
	v.mu.Lock()
	v.view.Checks = append(v.view.Checks, report)
	v.view.Updated = time.Now().UnixMilli()
	v.mu.Unlock()
	return cur, nil
}

// Only an unambiguous runtime incompatibility may bypass a model review.
// Never infer business-logic ownership from a failed assertion's location.
func (v *voyage) childOwner(i integration) string {
	if i.check.Kind != "child" || i.repeated {
		return ""
	}
	owner := ""
	for step, files := range v.files {
		for name, body := range files {
			if strings.Contains(body, "child_process") && projectLocation(i.check.Brief, name) {
				if owner != "" && owner != step {
					return ""
				}
				owner = step
			}
		}
	}
	return owner
}
func projectLocation(log, name string) bool {
	for _, line := range strings.Split(log, "\n") {
		path, ok := strings.CutPrefix(strings.TrimSpace(line), "location:")
		if !ok {
			continue
		}
		path = strings.TrimLeft(strings.ReplaceAll(strings.ReplaceAll(path, `\\`, "/"), `\`, "/"), " '\"")
		if strings.HasPrefix(path, name+":") || strings.Contains(path, "/tasks/work/"+name+":") {
			return true
		}
	}
	return false
}
func (i integration) summary() string {
	if i.repeated {
		return "文件与失败版本相同，前次修订未解决问题。请重新归因，勿重复同一修订。\n" + i.check.Brief
	}
	if i.check.Passed {
		return "本轮合并后已实际运行 " + i.command + "，exit 0。" + i.check.Brief
	}
	if i.check.Kind == "acceptance" {
		return "独立验收需修订。" + i.check.Brief
	}
	return i.command + " 未通过。" + i.check.Brief
}

var errNotIntegrated = errors.New("集成测试没有通过，保留分项结果，未标记完成")
