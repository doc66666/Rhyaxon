package rhyax

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type ProjectFiles = workspace.ProjectFiles

// ProjectTrial is emitted by the executor, never parsed from assistant text.
// Probes run in a scratch overlay. The caller owns the immutable candidate.
type ProjectTrial struct {
	Command string
	Exit    int
	Result  workspace.ProjectCheck
	Output  string
	Scratch ProjectFiles
}
type ProjectTurn struct {
	ObserveTrial func(ProjectTrial)
	// Independent review binds the merged tree. Development only gets a temporary branch preview.
	BrowserTest func(context.Context, json.RawMessage) (string, error)
	// Checkpoint is called after validation, before acknowledging a tool write.
	// The receiver borrows a snapshot and must not retain the mutable map.
	Checkpoint func(context.Context, ProjectFiles) error
	Tool       string
	ReadTask   func(context.Context) (string, error)
	goal       string
	Own        ProjectFiles
	Load       func(context.Context) (ProjectFiles, error)
	// Upstream entries without loaded content reserve the path for its owner.
	Fetch      func(context.Context, string) (string, error)
	loaded     map[string]bool
	upstream   ProjectFiles
	Commands   []string
	checks     map[string]cachedProjectCheck
	record     string
	Reused     int
	repairHint string
	reminded   bool
}

func (l *PlanLane) StartProject(ctx context.Context, system, body string, p *ProjectTurn) (<-chan PlanReply, error) {
	if p == nil || p.Load == nil || p.Own == nil {
		return nil, errors.New("缺少工程作用域")
	}
	return l.start(ctx, "delegate", system, body, p)
}
func (p *ProjectTurn) tree() (ProjectFiles, error) {
	all := maps.Clone(p.upstream)
	if all == nil {
		all = ProjectFiles{}
	}
	return all, all.Merge(p.Own)
}

// BrowserSnapshot resolves only the authorized subtree being previewed. A
// reserved dependency is not an empty asset. The same fetch path as read_file
// tracks its digest for amendment and handoff invalidation.
func (p *ProjectTurn) BrowserSnapshot(ctx context.Context, entry string) (ProjectFiles, error) {
	entry = strings.TrimPrefix(entry, "./")
	all, err := p.tree()
	if err != nil {
		return nil, err
	}
	if _, ok := all[entry]; !ok {
		return nil, errors.New("当前分支没有该入口")
	}
	dir := path.Dir(entry)
	for name := range all {
		if dir != "." && !strings.HasPrefix(name, dir+"/") {
			delete(all, name)
			continue
		}
		if _, ok := p.upstream[name]; ok && p.Fetch != nil {
			body, err := p.fetch(ctx, name)
			if err != nil {
				return nil, err
			}
			all[name] = body
		}
	}
	return all, nil
}

type cachedProjectCheck struct {
	reply  string
	failed bool
}

// Cache only validation commands for this worker turn and exact file tree.
// New turns load their own upstream files. An ordinary program can be
// nondeterministic, so it always runs. Coordinator verification is separate.
func (p *ProjectTurn) run(ctx context.Context, all ProjectFiles, cmd string) (string, error) {
	args, parseErr := workspace.ProjectArgs(cmd)
	if parseErr != nil {
		return "", parseErr
	}
	if len(args) < 2 || p.Tool != "" && args[0] != p.Tool && !(p.Tool == "python" && args[0] == "python3") {
		return "", errors.New("命令与本次工程工具授权不符")
	}
	check := (args[0] == "node" && (args[1] == "--test" || args[1] == "--check")) || args[0] == "go" && args[1] == "test" || strings.HasPrefix(cmd, "python -m unittest")
	if check && args[0] == "node" && len(args) == 3 {
		args[2] = strings.TrimPrefix(args[2], "./")
	}
	command := strings.TrimSpace(cmd)
	if check && !strings.ContainsAny(command, "\"'") {
		command = strings.Join(args, " ")
	}
	if prev, ok := p.checks[command]; ok {
		p.Reused++
		advice := "文件未变，复用自测结果。"
		if prev.failed {
			return strings.SplitN(prev.reply, "\n", 2)[0] + "\n同一失败未重跑。先修改文件，或报告上游问题。", nil
		}
		return prev.reply + "\n" + advice, nil
	}
	if p.Fetch != nil {
		if err := p.stage(ctx, all, args); err != nil {
			return "", err
		}
	}
	out, code, err := all.Run(ctx, command)
	if err != nil && !errors.Is(err, workspace.ErrProjectTimeout) {
		return "", err
	}
	report := workspace.AssessProject(command, out, code, err)
	if p.ObserveTrial != nil {
		p.ObserveTrial(ProjectTrial{Command: command, Exit: code, Result: report, Output: out, Scratch: maps.Clone(p.Own)})
	}
	p.record = fmt.Sprintf("%s exit %d\n%s", command, code, out)
	if err != nil {
		p.record += err.Error()
	}
	reply := fmt.Sprintf("exit %d\n%s", code, report.Brief)
	summary := fmt.Sprintf("%s exit %d", command, code)
	if !report.Passed {
		summary += " " + report.Kind
	}
	p.Commands = append(p.Commands, summary)
	if check {
		if p.checks == nil {
			p.checks = make(map[string]cachedProjectCheck)
		}
		p.checks[command] = cachedProjectCheck{reply: reply, failed: !report.Passed}
		if report.Kind == "child" || report.Kind == "timeout" {
			p.repairHint = clip(report.Brief, 180)
		} else if report.Passed && command == workspace.ProjectTest(args[0]) {
			p.repairHint = ""
		}
	}
	return reply, nil
}

// Give the current worker one chance to correct an unchanged sandbox
// failure before handing it back. A new tool result stays in the same turn.
func (p *ProjectTurn) repair() string {
	if p == nil || p.ObserveTrial != nil || p.reminded || p.repairHint == "" || len(p.Own) == 0 {
		return ""
	}
	p.reminded = true
	return "上次自测问题仍未解决。若问题来自自己的文件，保留业务断言并修正后验证。上游错误直接交接。\n" + p.repairHint
}
func (p *ProjectTurn) changed() {
	clear(p.checks)
	p.repairHint = ""
}

func (p *ProjectTurn) invoke(ctx context.Context, call functionCall) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	p.record = ""
	if call.Name == "browser_test" && p.BrowserTest != nil {
		out, err := p.BrowserTest(ctx, json.RawMessage(call.Arguments))
		if err == nil {
			p.record = call.Arguments + "\n" + out
		}
		return out, err
	}
	var a struct {
		Path, Command, Old string
		Text               *string
	}
	if json.Unmarshal([]byte(call.Arguments), &a) != nil {
		return "", errors.New("无效的工程参数")
	}
	name := strings.TrimPrefix(a.Path, "./")
	all, err := p.tree()
	if err != nil {
		return "", err
	}
	switch call.Name {
	case "read_task":
		if p.ReadTask == nil {
			return "", errors.New("未提供原始任务")
		}
		if p.goal == "" {
			goal, err := p.ReadTask(ctx)
			if err != nil {
				return "", err
			}
			p.goal = goal
		}
		return p.goal, nil
	case "list_files":
		data, _ := json.Marshal(map[string]any{"readonly": p.upstream.Names(), "writable": p.Own.Names()})
		return string(data), nil
	case "read_file":
		text, ok := all[name]
		if !ok {
			return "", errors.New("当前步骤没有此文件")
		}
		if _, upstream := p.upstream[name]; upstream && p.Fetch != nil {
			text, err = p.fetch(ctx, name)
			if err != nil {
				return "", err
			}
		}
		if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
			return fmt.Sprintf("二进制资源 %s，共 %d 字节，可在工程内使用脚本读取。", name, len(text)), nil
		}
		return text, nil
	case "edit_file", "write_file":
		if _, ok := p.upstream[name]; ok {
			return "", errors.New("依赖为只读，请向司南报告具体差异")
		}
		if a.Text == nil {
			return "", errors.New("缺少 text 参数")
		}
		text := *a.Text
		if call.Name == "edit_file" {
			body, ok := p.Own[name]
			first := strings.Index(body, a.Old)
			if !ok || a.Old == "" || first < 0 || first != strings.LastIndex(body, a.Old) {
				return "", errors.New("只能修改自己的文件，old 必须唯一匹配")
			}
			text = body[:first] + text + body[first+len(a.Old):]
		}
		if strings.TrimSpace(text) == "" && name != "__init__.py" && !strings.HasSuffix(name, "/__init__.py") {
			return "", errors.New("需要完整文件内容")
		}
		if p.Own[name] == text {
			return "内容未变", nil
		}
		all[name] = text
		if err := all.Validate(); err != nil {
			return "", err
		}
		if p.Checkpoint != nil {
			next := maps.Clone(p.Own)
			next[name] = text
			if err := p.Checkpoint(ctx, next); err != nil {
				return "", err
			}
		}
		p.changed()
		p.Own[name] = text
		return fmt.Sprintf("已保存 %s，%d 字节", name, len(text)), nil
	case "remove_file":
		if _, ok := p.Own[name]; !ok {
			return "", errors.New("只能移除当前步骤自己生成的文件")
		}
		if p.Checkpoint != nil {
			next := maps.Clone(p.Own)
			delete(next, name)
			if err := p.Checkpoint(ctx, next); err != nil {
				return "", err
			}
		}
		p.changed()
		delete(p.Own, name)
		return "已从本次交付移除 " + name, nil
	case "run_command":
		return p.run(ctx, all, a.Command)
	}
	return "", errors.New("没有该工程工具")
}

func projectTools() []any {
	var specs []any
	for _, spec := range []struct {
		name, description string
		keys              []string
	}{
		{"read_task", "读取当前工程的用户原始需求，补充和修订以本次任务所附要求为准。", []string{}},
		{"list_files", "列出工程文件。只读文件来自上游节点。", []string{}},
		{"read_file", "读取工程内 UTF-8 文件，path 为相对路径。", []string{"path"}},
		{"write_file", "创建或替换自己负责的完整文件，text 为全文。不能改动上游。", []string{"path", "text"}},
		{"edit_file", "局部修订自己的文件，将唯一匹配的 old 片段替换为 text，无需重写全文。", []string{"path", "old", "text"}},
		{"remove_file", "移除本步骤生成的临时文件，不影响上游或本机其他目录。", []string{"path"}},
		{"run_command", "在隔离副本运行本工程的命令。支持 node --test、node --check 文件、node 文件、python -m unittest discover、python 文件、go test ./... 或 go run .。运行程序可带参数，含空格的值加引号。", []string{"command"}},
	} {
		props := map[string]any{}
		for _, key := range spec.keys {
			props[key] = map[string]string{"type": "string"}
		}
		specs = append(specs, map[string]any{"type": "function", "function": map[string]any{
			"name": spec.name, "description": spec.description, "parameters": map[string]any{"type": "object", "properties": props, "required": spec.keys, "additionalProperties": false},
		}})
	}
	return specs
}

func (e *Engine) PlanRoot() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state.Workspace
}

// Serialize only installs of the same task. A replica racing a replay
// must observe the first writer's committed index before checking disk.
func (e *Engine) beginInstall(task string) func() {
	for {
		e.mu.Lock()
		if ch := e.publishing[task]; ch != nil {
			e.mu.Unlock()
			<-ch
			continue
		}
		if e.publishing == nil {
			e.publishing = map[string]chan struct{}{}
		}
		ch := make(chan struct{})
		e.publishing[task] = ch
		e.mu.Unlock()
		return func() {
			e.mu.Lock()
			delete(e.publishing, task)
			close(ch)
			e.mu.Unlock()
		}
	}
}

// Pin the workspace before writing. Expose only the tested files with
// matching digests, never a peer-selected absolute path.
func (e *Engine) DeliverProject(task, root string, f ProjectFiles) (string, error) {
	if task == "" || len(f) == 0 {
		return "", errors.New("缺少任务或工程文件")
	}
	if err := f.Validate(); err != nil {
		return "", err
	}
	release := e.beginInstall(task)
	defer release()
	e.mu.Lock()
	if e.stopped || e.space == nil || root == "" || e.state.Workspace != root {
		e.mu.Unlock()
		return "", errors.New("工作目录已变化，未写入")
	}
	// Retrying a publication after losing the terminal acknowledgement must
	// reuse its exact file set. File names or an old digest alone do not prove
	// that the user has not edited or moved the installed copy.
	groups := map[string]map[string]string{}
	for _, d := range e.state.Deliveries {
		if d.Task != task || d.Root != root {
			continue
		}
		dir, name, ok := strings.Cut(d.Path, "/")
		if !ok || !strings.HasPrefix(dir, "sinan-") {
			continue
		}
		if groups[dir] == nil {
			groups[dir] = map[string]string{}
		}
		groups[dir][name] = d.Digest
	}
	w, err := e.space.FileView()
	e.mu.Unlock()
	if err != nil {
		return "", err
	}
	defer w.Close()
	hashes := make(map[string]string, len(f))
	for name, text := range f {
		digest := sha256.Sum256([]byte(text))
		hashes[name] = hex.EncodeToString(digest[:])
	}
	for dir, entries := range groups {
		if !maps.Equal(entries, hashes) {
			continue
		}
		intact := true
		for name, digest := range hashes {
			if _, err := w.Delivery(dir+"/"+name, digest); err != nil {
				intact = false
				break
			}
		}
		if intact {
			e.mu.Lock()
			ok := !e.stopped && e.space != nil && e.state.Workspace == root
			e.mu.Unlock()
			if !ok {
				return "", errors.New("工作目录已变化")
			}
			return dir, nil
		}
	}
	dir, err := w.SaveProject(f)
	if err != nil {
		return "", err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopped || e.state.Workspace != root {
		return "", errors.New("工作目录已变化")
	}
	for _, name := range f.Names() {
		e.state.Deliveries = append(e.state.Deliveries, Delivery{ID: rand.Text(), Task: task, Path: dir + "/" + name, Root: root, At: time.Now().UnixMilli(), Digest: hashes[name]})
	}
	if err = e.commit(); err != nil {
		e.rollback()
		return "", err
	}
	return dir, nil
}

func browserSpec() any {
	return map[string]any{"type": "function", "function": map[string]any{
		"name": "browser_test", "description": "在只读交付副本部署静态站，用全新 Chromium 打开并逐步实测。entry 为工程内 HTML 文件，所在目录作为站点根，mount 为挂载路径（如 /），width 为视口像素。steps 每项是浏览器内 async 函数体，可 await 并 return 观测值，抛错或返回 false 表示检查失败；单项 click 加空格及 CSS 选择器可实测控件是否被遮挡并按坐标点击，reload 真实刷新页面。返回 HTTP、页面异常与各步结果。仅站内资源。",
		"parameters": map[string]any{"type": "object", "properties": map[string]any{
			"entry": map[string]string{"type": "string"}, "mount": map[string]string{"type": "string"},
			"width": map[string]string{"type": "integer"}, "steps": map[string]any{"type": "array", "items": map[string]string{"type": "string"}},
		}, "required": []string{"entry", "mount", "width", "steps"}, "additionalProperties": false},
	}}
}
