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
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

const projectPolicy = `
本次是离线 Node.js 工程。按最新消息的 stage 操作。所有回复只给一个 JSON 对象。
navigator 按设备身份、可用资源和能力分工，输出 {"steps":[{"id":"步骤名","node":"设备全名","check":"该设备收到的任务","depends":[],"requires":{"tags":[]}}]}。最多八步，depends 是直接依赖。不同步骤不能写同名文件。有并行下游时上游可见分工摘要，依赖文件按需读取。司南在合并后运行 node --test。
reschedule 收到连接或执行权变化时，由你决定 affected 步骤的接手设备。currentDevices 是最新授权与负载快照，优先于初始 devices。仅从 eligible 为真的设备中选择，输出 {"node":"完整设备名","reason":"简短理由"}，需等待时输出 {"wait":true,"reason":"原因"}。保留原步骤、依赖和需求版本，上游资料自动按需直传。
runtimeTakeovers 是你已生效的改派，deliveredRevision 表示接手设备交付的版本。返工意见只发给步骤的当前执行者。
reconcile 根据目标、changes、results 和 integration 返回 {"answer":"交付说明"}，需要返工则返回 {"redo":"责任步骤名","feedback":"具体差异"}。默认重做责任步骤及下游。已通过集成且仅纠正文档、不影响行为时可附 "docsOnly":true 保留下游。workerBlock 是节点报告的工作阻碍，需要从该步或其上游选出责任步骤并给出缺失信息。路径冲突从 pathConflict.owners 选一方。受阻返回 {"blocked":"原因"}。`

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
func (s *station) allowProject(ctx context.Context, peer string, tags []string) (bridge.Share, error) {
	if err := probeProject(ctx); err != nil {
		return bridge.Share{}, err
	}
	return s.host.AllowProject(ctx, peer, tags)
}

func (s *station) shareSource(ctx context.Context, peer string, files rhyax.ProjectFiles) (bridge.Share, error) {
	if err := files.Validate(); err != nil {
		return bridge.Share{}, err
	}
	raw, err := json.Marshal(files)
	if err != nil || len(raw) > workspace.MaxBundle || len(files) == 0 {
		return bridge.Share{}, errSource
	}
	return s.host.ShareProject(ctx, peer, raw)
}

func (s *station) receiveSource(ctx context.Context, node string, share *bridge.Share) (rhyax.ProjectFiles, error) {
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
	var files rhyax.ProjectFiles
	if err != nil || int64(len(b)) != share.Artifact.Bytes || json.Unmarshal(b, &files) != nil || len(files) == 0 || files.Validate() != nil {
		return nil, errSource
	}
	return files, nil
}

// This closure belongs to one authenticated grant, task and step. A retry
// reuses only its own files. Incoming sources can never become writable.
func (s *station) openText() bridge.TextWorker {
	lane := s.engine.NewPlanLane()
	own := rhyax.ProjectFiles{}
	start := func(ctx context.Context, peer string, work bridge.TextWork, finish func(string, *bridge.Share, error)) error {
		if len(work.Requires.Devices) > 0 {
			if work.Project || len(work.Requires.Devices) != 1 {
				return c.ErrDenied
			}
			go func() {
				sample, err := s.sampleDevice(ctx, work.Requires.Devices[0])
				if err != nil {
					finish("", nil, err)
					return
				}
				data, err := json.Marshal(sample)
				finish(string(data), nil, err)
			}()
			return nil
		}
		source, idx := work.Source, work.Index
		work.Source, work.Index = nil, nil // do not forward transport grants to a provider
		raw, _ := json.Marshal(work)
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
			ch, err = lane.StartProject(ctx, developerPolicy, string(raw), project)
		} else {
			policy := workerInstruction
			if work.Swarm != nil && work.Swarm.Kind == "worker" {
				policy = swarmInstruction
			}
			ch, err = lane.Start(ctx, "delegate", policy, string(raw))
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
		if len(work.Reads) == 0 && work.Requires.Material == "" {
			return start(ctx, peer, work, finish)
		}
		// Host.Start runs under the grant lock. Do all remote reads outside it.
		go func() {
			if work.Requires.Material != "" {
				result, err := s.readMaterial(ctx, work)
				finish(result, nil, err)
				return
			}
			err := s.loadEvidence(ctx, &work)
			if err == nil {
				err = start(ctx, peer, work, finish)
			}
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
	files    rhyax.ProjectFiles
	check    workspace.ProjectCheck
	repeated bool
}

func (v *voyage) integrate(ctx context.Context, last integration) (integration, error) {
	files, err := v.collect("")
	if err != nil {
		return integration{}, err
	}
	cur := integration{files: files}
	var report string
	if !last.check.Passed && last.files != nil && maps.Equal(files, last.files) {
		cur.check = last.check
		cur.repeated = true
		report = "文件与上轮失败版本相同，未重复执行。\n" + last.check.Brief
	} else {
		start := time.Now()
		output, code, err := files.Run(ctx, "node --test")
		if err != nil && !errors.Is(err, workspace.ErrProjectTimeout) {
			return integration{}, fmt.Errorf("集成沙箱未能运行：%w", err)
		}
		cur.check = workspace.AssessProject("node --test", output, code, err)
		if err != nil {
			output = err.Error()
		}
		report = fmt.Sprintf("node --test exit %d · %d ms\n%s", code, time.Since(start).Milliseconds(), output)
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
		return "本轮合并后已实际运行 node --test，exit 0。" + i.check.Brief
	}
	return "node --test 未通过。" + i.check.Brief
}

var errNotIntegrated = errors.New("集成测试没有通过，保留分项结果，未标记完成")
