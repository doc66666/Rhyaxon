package rhyax

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type Approval struct {
	ID      string `json:"id"`
	Tool    string `json:"tool"`
	Reason  string `json:"reason"`
	Preview string `json:"preview"`
}

var errDenied = errors.New("操作被拒绝，已停止本次执行")

type Preview struct {
	Session string `json:"session"`
	ID      string `json:"id"`
	Text    string `json:"text"`
}

func (e *Engine) Streaming() (Preview, <-chan struct{}) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.preview, e.stream
}
func (e *Engine) setPreview(p Preview) {
	e.preview = p
	close(e.stream)
	e.stream = make(chan struct{})
}
func (e *Engine) partial(j *job, text string) {
	// Each preview is a complete prefix. Coalesce rapid token bursts before
	// contending for the scheduler lock. Final text is always committed.
	if time.Since(j.previewAt) < 32*time.Millisecond {
		return
	}
	j.previewAt = time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.stopped && e.running[j.key] == j {
		e.setPreview(Preview{Session: j.session, ID: j.message, Text: text})
	}
}

func toolSpec(canCompact bool) []any {
	tools := []any{}
	spec := func(name, description string, args ...string) {
		properties := map[string]any{}
		var required []string
		for _, arg := range args {
			if !strings.HasSuffix(arg, "?") {
				required = append(required, arg)
			}
			arg = strings.TrimSuffix(arg, "?")
			t := "string"
			if arg == "start" {
				t = "integer"
			}
			properties[arg] = map[string]string{"type": t}
		}
		params := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
		if len(required) > 0 {
			params["required"] = required
		}
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
			"name": name, "description": description, "parameters": params,
		}})
	}
	spec("list_files", "列出相对目录的直接子项，根目录为 .", "path?")
	if canCompact {
		spec("compress_context", "压缩本次上下文并生成可回退的 Git 版本。text 保留目标、约束、已有成果与下一步。", "text")
	}
	spec("suggest_preference", "仅在用户明确表达习惯或纠正重复失败时，请前台询问是否为当前执行器保留偏好。text 为给用户确认的简短建议，不得包含文件内容。", "text")
	spec("search_text", "在指定目录下按关键词检索文件，返回路径和行号", "query", "path?")
	spec("read_file", "读取相对路径的 UTF-8 文本。start 从第 1 行起，最多 120 行", "path", "start?")
	spec("make_dir", "创建工作区内的目录", "path")
	spec("write_file", "新建文本或申请整篇覆盖，text 为完整内容", "path", "text")
	spec("edit_file", "在已有文本中将唯一匹配的 old 片段精确替换为 text", "path", "old", "text")
	spec("trash_file", "仅在用户明确要求时申请将单个文件移入回收区", "path")
	spec("run_command", "申请运行一条本机系统命令。Windows 使用 PowerShell，其余使用 sh。仅在其他工具无法完成时使用", "command")
	return tools
}

// Shortcuts are parsed exclusively from the human task, never from tool output.
func directTool(goal string) (functionCall, bool) {
	op, rest, _ := strings.Cut(goal, " ")
	args := workspace.Args{}
	var name string
	switch op {
	case "列出文件":
		name = "list_files"
		args.Path = rest
	case "读取文件":
		name = "read_file"
		args.Path = rest
	case "搜索文本":
		name = "search_text"
		args.Query = rest
	case "运行命令":
		name = "run_command"
		args.Command = rest
	default:
		return functionCall{}, false
	}
	data, _ := json.Marshal(args)
	return functionCall{Name: name, Arguments: string(data)}, true
}

// A pending approval lives only with its current job. The scheduler releases
// its slot and reacquires capacity before waking the waiting call.
func (e *Engine) decideTool(c Command) (string, error) {
	x := e.state.session(c.Session)
	if x == nil {
		return "", errors.New("找不到会话")
	}
	a, j := x.axon(c.Target), e.running[c.Target]
	if a == nil || a.Status != "approval" || a.Approval == nil || a.Approval.ID != c.Confirm || j == nil || j.gate == nil || j.epoch != a.Epoch || j.ctx.Err() != nil {
		return "", errors.New("审批已失效或请求不匹配")
	}
	j.accepted = c.Op == "approve"
	if !j.accepted {
		j.finishing = true
	}
	a.Approval = nil
	a.Status = "accepted"
	x.event("用户", a.ID, map[bool]string{true: "同意本次操作", false: "拒绝本次操作"}[j.accepted])
	if err := e.schedule(); err != nil {
		return "", err
	}
	return x.ID, nil
}
func (e *Engine) authorize(j *job, action workspace.Action) (chan bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.state.session(j.session)
	a := x.axon(j.key)
	if a == nil || e.running[j.key] != j || a.Epoch != j.epoch || a.Status != "running" || e.stopped || j.ctx.Err() != nil || len(a.Inbox) != j.seen {
		return nil, context.Canceled
	}
	if a.Actions >= 24 {
		return nil, errors.New("本任务累计工具预算已用完")
	}
	a.Actions++
	if action.Reason != "" {
		j.gate = make(chan bool, 1)
		a.Status = "approval"
		a.Approval = &Approval{ID: e.state.id("P"), Tool: action.Label(), Reason: action.Reason, Preview: action.Preview}
		x.event(a.ID, "用户", "待确认 · "+action.Label())
	} else {
		x.event(a.ID, "本机", "执行 · "+action.Label())
	}
	if err := e.schedule(); err != nil {
		j.gate = nil
		return nil, err
	}
	return j.gate, nil
}

type effect struct {
	version int
	output  string
}

// An input's location says nothing about where to put an output. In
// particular, "read from the root" must not make concurrent jobs share a
// destination. Only interpret root directives in an output clause.
const rootWords = `(?:工作区根目录|工作空间根目录|项目根目录|根目录|当前目录|工作目录|原位置|原文件)`
const outputWords = `(?:写入|写到|写在|保存|存入|存到|另存|放到|放在|输出|生成|创建|新建|覆盖|导出|落盘)`

var rootOutput = regexp.MustCompile(outputWords + `(?:到|在|至|为|于)?\s*` + rootWords + `|(?:在|往|向)\s*` + rootWords + `(?:中|下|里)?\s*` + outputWords)

func namedOutput(goal, raw string) bool {
	if raw == "" {
		return false
	}
	for _, clause := range strings.FieldsFunc(goal, func(r rune) bool {
		return strings.ContainsRune("，,。；;\n", r)
	}) {
		if anyText(clause, "不要", "禁止", "不允许", "别写", "不用") {
			continue
		}
		if strings.Contains(clause, "./"+raw) || (strings.Contains(raw, "/") && strings.Contains(clause, raw)) {
			return true
		}
		if rootOutput.MatchString(clause) && (strings.Contains(clause, raw) || !strings.Contains(clause, ".")) {
			return true
		}
	}
	return false
}

func (e *Engine) tool(ctx context.Context, j *job, f functionCall) (string, error) {
	var args workspace.Args
	dec := json.NewDecoder(strings.NewReader(f.Arguments))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return "", errors.New("无效的工具参数")
	}
	raw := strings.TrimPrefix(strings.ReplaceAll(args.Path, "\\", "/"), "./")
	args.Path = raw
	goal := strings.ReplaceAll(j.input.Goal+"\n"+j.instructions, "\\", "/")
	explicit := namedOutput(goal, raw)
	if f.Name == "run_command" {
		explicit = anyText(goal, "工作区根目录", "工作空间根目录", "项目根目录", "当前目录下", "当前目录中", "工作目录下", "在根目录")
	}
	if raw != "" && !strings.HasPrefix(raw, j.key+"/") && raw != j.key && !explicit {
		if f.Name == "write_file" || f.Name == "make_dir" {
			args.Path = j.key + "/" + raw
		} else if path := j.outputs[raw]; path != "" {
			args.Path = path
		} else if (f.Name == "read_file" || f.Name == "edit_file" || f.Name == "trash_file") && !strings.Contains(goal, raw) {
			if e.space.Exists(j.key + "/" + raw) {
				args.Path = j.key + "/" + raw
			}
		}
	}
	// Do not replay an identical side effect after a mid-turn correction.
	key := ""
	switch f.Name {
	case "write_file", "edit_file", "trash_file", "make_dir", "run_command":
		data, _ := json.Marshal(args)
		digest := sha256.Sum256(data)
		key = f.Name + string(digest[:])
		if old, ok := j.effects[key]; ok && old.version < j.seen {
			return "此前已执行，未重复操作。\n" + old.output, nil
		}
	}
	action, err := e.space.Prepare(f.Name, args)
	if err != nil {
		return "", err
	}
	if _, direct := directTool(j.input.Goal); direct && len(j.images) == 0 && f.Name == "run_command" && action.Reason != "" {
		action.Reason = "命令以当前用户权限运行，可访问工作区外文件和网络。此快捷指令的输出仅在本地显示。"
	}
	if f.Name == "run_command" && !explicit && action.Reason != "" {
		action.Directory = j.key
		action.Reason += " 工作目录为 " + j.key + "/。"
	}
	gate, err := e.authorize(j, action)
	if err != nil {
		return "", err
	}
	if gate != nil {
		select {
		case approved := <-gate:
			if !approved {
				return "", errDenied
			}
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// Linearization point: a newer directive wins before the operation
	// starts. After this point only an explicit pause/cancel can abort it.
	e.mu.Lock()
	current := e.state.session(j.session).axon(j.key)
	valid := current != nil && current.Epoch == j.epoch && len(current.Inbox) == j.seen && current.Status == "running" && !e.stopped
	e.mu.Unlock()
	if !valid {
		return "", context.Canceled
	}
	started := time.Now()
	text, err := e.space.Execute(j.ctx, action, gate != nil)
	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.state.session(j.session)
	a := x.axon(j.key)
	if a == nil || e.stopped {
		return "", context.Canceled
	}
	// Audit outcomes without copying file contents or command output into history.
	label := "完成"
	if err != nil {
		label = "未完成"
	} else if action.Tool == "trash_file" || action.Tool == "write_file" || action.Tool == "edit_file" {
		label = text
	}
	x.event("本机", a.ID, fmt.Sprintf("%s · %s · %d ms", action.Label(), label, time.Since(started).Milliseconds()))
	if saveErr := e.commit(); saveErr != nil {
		e.rollback()
		j.cancel()
		return "", saveErr
	}
	if a.Epoch != j.epoch {
		return "", context.Canceled
	}
	if err == nil && (f.Name == "write_file" || f.Name == "make_dir") {
		if j.outputs == nil {
			j.outputs = map[string]string{}
		}
		j.outputs[raw] = args.Path
		j.outputs[strings.TrimPrefix(args.Path, j.key+"/")] = args.Path
	}
	text = workspace.Redact(text)
	if err == nil && key != "" {
		if j.effects == nil {
			j.effects = map[string]effect{}
		}
		j.effects[key] = effect{j.seen, text}
	}
	return text, err
}
