package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

const projectPolicy = `
本次是离线 Node.js 工程。按最新消息的 stage 操作。所有回复只给一个 JSON 对象。
navigator 阶段，按实际依赖、专长、空闲资源分配工程步骤。互不依赖的模块可分给不同设备同时做，共用接口先约定，汇合步骤列全直接依赖。约定路径、接口和文件归属，每步有独立文件。仅 depends 的上游文件能自动传入。集成测试由最后一步负责。每条 check 只写本步必要需求，不编写接口文档、测试清单或重复自测。输出 {"steps":[{"id":"短步骤名","node":"完整设备名","check":"本步要求","depends":[],"requires":{"tags":[]}}]}。
reconcile 阶段，按目标与最新 changes 核对 results 和独立测试 integration。补充覆盖旧要求。通过且符合需求返回 {"answer":"简要交付说明"}。失败时定位根因，返回 {"redo":"责任步骤名","feedback":"指出差异及修正方向"}，其下游会重做。出现 pathConflict 时先在给出的 owners 中裁定一个责任步骤，要求该步骤移走冲突文件、保留自己的功能并更新引用，再由下游汇合。禁止为通过而弱化断言。确实受阻才返回 {"blocked":"原因"}。`

const developerPolicy = `完成离线 Node.js 工程的 instruction，用工具直接写文件。changes 和用户中途更正优先于旧要求，feedback 是返工意见。files 是只读依赖，inputs 是上游说明。按需读取，能从接口判断时免读。只改自己负责的文件。
只用内置模块。测试用 node:test 和 .test.mjs 或 .test.cjs，直接导入被测模块。沙箱禁用子进程，示例用 node 文件名 单独执行。集成节点负责完整测试，其他步骤按需自查，不额外生成临时测试。文件没变不重复跑。自己引起的错误先修复，上游问题保留断言并报告。
交接只写实际导出和用法或测试结论，必要时说明未解决的差异。约 80 字，不复述源码、日志或需求。`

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
	return bridge.TextWorker{Guide: lane.Guide, Close: lane.Close, Start: func(ctx context.Context, peer string, work bridge.TextWork, finish func(string, *bridge.Share, error)) error {
		source := work.Source
		work.Source = nil // do not forward transport grants to a provider
		raw, _ := json.Marshal(work)
		var project *rhyax.ProjectTurn
		var ch <-chan rhyax.PlanReply
		var err error
		if work.Project {
			// The planner already used capability requirements and performed admission.
			// Only forward information needed for the actual development step.
			raw, _ = json.Marshal(struct {
				Revision    uint64            `json:"revision"`
				Instruction string            `json:"instruction"`
				Changes     []string          `json:"changes,omitempty"`
				Feedback    string            `json:"feedback,omitempty"`
				Files       []string          `json:"files,omitempty"`
				Inputs      map[string]string `json:"inputs,omitempty"`
			}{work.Revision, work.Instruction, work.Changes, work.Feedback, work.Files, work.Inputs})
			project = &rhyax.ProjectTurn{Own: maps.Clone(own), Load: func(ctx context.Context) (rhyax.ProjectFiles, error) {
				if source == nil {
					return rhyax.ProjectFiles{}, nil
				}
				return s.receiveSource(ctx, peer, source)
			}}
			ch, err = lane.StartProject(ctx, developerPolicy, string(raw), project)
		} else {
			ch, err = lane.Start(ctx, "delegate", workerInstruction, string(raw))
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
		return "node --test 已通过。" + i.check.Brief
	}
	return "node --test 未通过。" + i.check.Brief
}

var errNotIntegrated = errors.New("集成测试没有通过，保留分项结果，未标记完成")
