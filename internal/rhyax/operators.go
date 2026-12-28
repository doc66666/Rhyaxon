package rhyax

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/sandbox"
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
	text = consoleText(text)
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.stopped && e.running[j.key] == j {
		e.setPreview(Preview{Session: j.session, ID: j.message, Text: text})
	}
}

// Completion of the first write batch is observable without another model
// turn. It triggers compilation, never a successful acceptance verdict.
func (j *job) initialSourcesWritten() bool {
	if len(j.modules) == 0 {
		return false
	}
	names, dir := j.modules, j.goDir
	if j.scope != nil {
		names, dir = j.ownedModules, j.scope.Home
	}
	if len(names) == 0 {
		return false
	}
	for _, name := range names {
		found := false
		for _, p := range j.outputs {
			if strings.HasPrefix(p, dir+"/"+name+"/") {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
func scopedTools(canCompact, project, isolated, inspect, fallback bool) []any {
	tools := []any{}
	spec := func(name, description string, args ...string) {
		if name == "run_command" && isolated {
			description = "在任务沙箱编译或调试。" + sandbox.Shell + "。一次执行一条命令，直接返回退出码，不要拼接 echo。"
			if inspect {
				description += " 复核时默认验收交付原件。试探环境和故意制造失败的反例必须标为 probe，限时 10 秒，不能用作通过证据。"
			}
		} else if inspect && !readOnlyTool(name) {
			return
		} else if project && !(fallback && name == "run_command") && !(isolated && name == "list_files") && !slices.Contains([]string{"read_file", "write_file", "edit_file", "compress_context"}, name) {
			return
		}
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
		if name == "run_command" && isolated {
			properties["cwd"] = map[string]string{"type": "string", "description": "省略时在自己任务目录运行。要运行其他成员的程序，直接指定对方的完整任务目录如 A12/T04，勿用 cd。已汇集的 Go 项目用 project。不会扩大写权限。"}
		}
		if name == "run_command" && inspect && isolated {
			properties["purpose"] = map[string]any{"type": "string", "enum": []string{"verify", "probe"}, "description": "默认 verify 验收原件。仅探测环境或反例使用 probe。"}
		}
		if len(required) > 0 {
			params["required"] = required
		}
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
			"name": name, "description": description, "parameters": params,
		}})
	}
	spec("list_files", "列出指定目录的直接子项，根目录为 .，按返回的 start 续页", "path?", "start?")
	if canCompact {
		spec("compress_context", "仅当用户明确要求压缩本次上下文时调用，生成可回退的版本。text 保留目标、约束、已有成果与下一步。", "text")
	}
	spec("suggest_preference", "仅在用户明确表达习惯或纠正重复失败时，请前台询问是否为当前执行器保留偏好。text 为给用户确认的简短建议，不得包含文件内容。", "text")
	spec("search_text", "在指定目录下按关键词检索文件，返回路径和行号，按返回的 start 续页", "query", "path?", "start?")
	spec("read_file", "读取 UTF-8 文本。按返回的 start 续读，超长行分段。二进制和大文件请使用可用的脚本环境处理。", "path", "start?")
	spec("make_dir", "创建目录", "path")
	spec("write_file", "新建文本或整篇覆盖，text 为完整内容。返回全文字符数、非空白字符数和汉字数，无需另用命令统计。", "path", "text")
	spec("edit_file", "在已有文本中将唯一匹配的 old 片段精确替换为 text。返回修改后全文字符数、非空白字符数和汉字数，无需另用命令统计。", "path", "old", "text")
	spec("trash_file", "仅在用户明确要求时将单个文件移入回收区", "path")
	spec("run_command", "申请运行一条本机系统命令。Windows 使用 PowerShell，其余使用 sh。仅在其他工具无法完成时使用", "command")
	return tools
}

// Shortcuts are parsed exclusively from the human task, never from tool output.
func directTool(goal string) (functionCall, bool) {
	if strings.ContainsAny(goal, "\r\n") {
		return functionCall{}, false
	}
	op, rest, _ := strings.Cut(goal, " ")
	args := workspace.Args{}
	var name string
	switch op {
	case "列出文件":
		name = "list_files"
		args.Path = rest
	case "/read":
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
	j.declined = !j.accepted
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
	if a == nil || e.running[j.key] != j || a.Epoch != j.epoch || a.Status != "running" || e.stopped || j.ctx.Err() != nil || e.superseded(j, a) {
		return nil, context.Canceled
	}
	if action.Tool == "write_file" || action.Tool == "edit_file" || action.Tool == "trash_file" {
		for _, timer := range e.state.Timers {
			r := timer.Relay
			if r == nil || r.Acceptance == nil || r.Root != e.state.Workspace {
				continue
			}
			for name := range r.Acceptance.Locked {
				if strings.EqualFold(action.Args.Path, filepath.Join(r.Acceptance.Dir, name)) {
					return nil, errors.New("验收基线测试已锁定，请修复实现，新增用例请另建测试文件")
				}
			}
		}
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
	return e.checkedTool(ctx, j, f, nil)
}

func (e *Engine) checkedTool(ctx context.Context, j *job, f functionCall, change *workspace.ShellEdit) (string, error) {
	host := f.Name == "run_command" && j.input.Unsandboxed
	if host && (j.review || j.input.Home == "" || j.scope != nil && (!j.scope.Unsandboxed || j.input.Lead != j.key)) {
		return "", errors.New("只有接手当前任务的执行者可申请本机命令")
	}
	if f.Name == "run_command" && !host {
		// The host shortcut is reserved for an exact, explicit local user
		// command. Generated commands never inherit this permission.
		direct, ok := directTool(j.input.Goal)
		if j.scope != nil || j.timer || !ok || direct != f || len(j.images) != 0 {
			if j.scope == nil && j.input.Home == "" {
				return "", errors.New("缺少沙箱任务目录")
			}
			return e.taskShell(ctx, j, f)
		}
	}
	var args workspace.Args
	if f.Name == "copy_file" {
		var err error
		args, err = e.prepareCopy(j, f)
		if err != nil {
			return "", err
		}
		f.Name = "write_file"
	} else {
		dec := json.NewDecoder(strings.NewReader(f.Arguments))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil {
			return "", errors.New("无效的工具参数")
		}
	}
	if change != nil {
		args.Raw = change.Raw
	}
	raw := strings.TrimPrefix(strings.ReplaceAll(args.Path, "\\", "/"), "./")
	space := e.space
	external := ""
	absolute := j.input.localFiles && f.Name != "run_command" && filepath.IsAbs(filepath.FromSlash(raw))
	if absolute {
		bound, rel, err := e.space.LocalTarget(raw)
		if err != nil {
			return "", err
		}
		if bound != e.space {
			defer bound.Close()
			space = bound
			external = filepath.Clean(filepath.FromSlash(raw))
		} else {
			raw = rel
		}
		args.Path = rel
	} else {
		args.Path = raw
	}
	goal := strings.ReplaceAll(j.input.Goal+"\n"+j.instructions, "\\", "/")
	explicit := absolute || namedOutput(goal, raw)
	home := j.input.Home
	if home == "" {
		home = j.key
	}
	if j.scope == nil && home != "" {
		dir, rest, _ := strings.Cut(raw, "/")
		sub, _, _ := strings.Cut(rest, "/")
		if (actorPath.MatchString(dir) || strings.EqualFold(dir, "timer")) && invocationPath.MatchString(sub) && !readOnlyTool(f.Name) && !strings.HasPrefix(raw, home+"/") {
			return "", errors.New("禁止修改其他任务的产物")
		}
	}
	if host {
		if args.Path != "" {
			return "", errors.New("本机命令目录固定为本人的任务目录")
		}
	} else if external != "" {
		// Absolute local inputs do not inherit the task's output prefix.
		// Strict verification still owns its source and test files.
		if !readOnlyTool(f.Name) && (len(j.modules) > 0 || j.goDir != "") {
			return "", errors.New("自动验收期间只允许在项目内修改源文件")
		}
	} else if j.scope != nil {
		resolved, err := j.scope.resolve(f.Name, raw)
		if err != nil {
			return "", err
		}
		args.Path = resolved
		explicit = true
	} else if j.goDir != "" {
		if f.Name == "run_command" {
			return "", errors.New("Go 自动验收期间由运行时执行编译与测试，请使用文件工具完成修改")
		}
		if strings.HasSuffix(raw, ".go") && !strings.Contains(raw, "/") {
			args.Path = filepath.ToSlash(filepath.Join(j.goDir, raw))
		}
		if len(j.modules) > 0 {
			if raw != j.goDir && !strings.HasPrefix(raw, j.goDir+"/") {
				args.Path = j.goDir + "/" + raw
			}
			switch f.Name {
			case "write_file", "edit_file", "read_file":
				if !workspace.ProjectSource(j.modules, strings.TrimPrefix(args.Path, j.goDir+"/")) {
					return "", fmt.Errorf("仅可读写 %s 下已声明的业务包 .go 文件，验收套件隔离", j.goDir)
				}
			default:
				return "", errors.New("项目结构已创建，仅支持业务源文件读写")
			}
		} else if f.Name == "write_file" || f.Name == "edit_file" || f.Name == "trash_file" {
			if filepath.ToSlash(filepath.Dir(args.Path)) != j.goDir {
				return "", fmt.Errorf("本次写入仅限单包验收目录 %s，请提供相对路径", j.goDir)
			}
		}
		explicit = true
	}
	if f.Name == "run_command" {
		explicit = anyText(goal, "工作区根目录", "工作空间根目录", "项目根目录", "当前目录下", "当前目录中", "工作目录下", "在根目录")
	}
	if raw != "" && raw != j.key && !explicit {
		if f.Name == "write_file" || f.Name == "make_dir" {
			if !strings.HasPrefix(args.Path, home+"/") && args.Path != home {
				args.Path = home + "/" + strings.TrimPrefix(raw, j.key+"/")
			}
		} else if path := j.outputs[raw]; path != "" {
			args.Path = path
		} else if !strings.HasPrefix(raw, j.key+"/") && (f.Name == "read_file" || f.Name == "edit_file" || f.Name == "trash_file") && !strings.Contains(goal, raw) {
			if e.space.Exists(home + "/" + raw) {
				args.Path = home + "/" + raw
			}
		}
	}
	// Do not replay an identical side effect after a mid-turn correction.
	key := ""
	switch f.Name {
	case "write_file", "edit_file", "trash_file", "make_dir", "run_command":
		data, _ := json.Marshal(args)
		if args.Raw != nil {
			h := sha256.Sum256(args.Raw)
			data = append(data, h[:]...)
		}
		digest := sha256.Sum256(data)
		key = f.Name + external + string(digest[:])
		if old, ok := j.effects[key]; ok && old.version < j.seen+j.teamVersion+len(j.guides) {
			return "此前已执行，未重复操作。\n" + old.output, nil
		}
	}
	action, err := space.Prepare(f.Name, args)
	if err != nil {
		return "", err
	}
	if change != nil && !change.Matches(action) {
		return "", errors.New("任务文件已变化，跳过写回，请重新核对")
	}
	var nextDigest string
	var own bool
	if external == "" && j.scope != nil && strings.HasPrefix(args.Path, j.scope.Home+"/") {
		e.mu.Lock()
		if t := e.project(j.input.TaskID); t != nil {
			nextDigest, own = action.Revision(t.Relay.Created[args.Path])
		}
		e.mu.Unlock()
	}
	if !j.input.localFiles && j.scope == nil && f.Name == "write_file" && action.Reason != "" && (len(j.modules) > 0 || j.outputs[raw] != "") && e.space.Exists(args.Path) {
		return "", errors.New("文件已存在，禁止整篇覆盖。请保留成功写入的模块，必要时读取后用 edit_file 局部修改")
	}
	if _, direct := directTool(j.input.Goal); direct && len(j.images) == 0 && f.Name == "run_command" && action.Reason != "" {
		action.Reason = "命令以当前用户权限运行，可访问工作区外文件和网络。此快捷指令的输出仅在本地显示。"
	}
	if f.Name == "run_command" && (!explicit || host) && action.Reason != "" {
		action.Directory = home
		action.Reason += " 工作目录为 " + home + "/。"
	}
	check := action
	if external != "" {
		check.Args.Path = external
	}
	autoFile := j.input.localFiles && !j.review
	if own || autoFile {
		check.Reason = ""
	}
	gate, err := e.authorize(j, check)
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
	valid := current != nil && current.Epoch == j.epoch && !e.superseded(j, current) && current.Status == "running" && !e.stopped
	e.mu.Unlock()
	if !valid {
		return "", context.Canceled
	}
	started := time.Now()
	if external != "" && !readOnlyTool(f.Name) {
		release, err := e.claimOutputs(j, []string{external})
		if err != nil {
			return "", err
		}
		defer release()
		e.localFileMu.Lock()
	}
	text, err := space.Execute(j.ctx, action, own || autoFile || gate != nil)
	if external != "" {
		if !readOnlyTool(f.Name) {
			e.localFileMu.Unlock()
		}
		action.Args.Path = external
		args.Path = external
		if err == nil && !readOnlyTool(f.Name) {
			text += "\n实际位置 " + external
		}
	}
	// Only use the actual resolved path, after task authorization and a fresh read.
	if err != nil && action.Tool == "read_file" && j.input.assetAccess() {
		err = fmt.Errorf("%w。请用 run_command 的 inputs 传入原路径，脚本处理 inputs/文件名，不必手动搬文件%s", err, documentGuide)
	}
	if err == nil && (action.Tool == "write_file" || action.Tool == "edit_file") {
		delete(j.unpublished, filepath.ToSlash(args.Path))
	}
	if err == nil && action.Tool == "read_file" {
		j.lastTool.path = filepath.ToSlash(filepath.Clean(action.Args.Path))
		j.lastTool.start = max(1, action.Args.Start)
	}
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
	// Record paths from successful tool calls, independent of the model's
	// report. Never infer file changes from a shell command or a narrative.
	if t := e.project(a.Relay); t != nil && a.Epoch == j.epoch {
		if err == nil && own {
			if t.Relay.Created == nil {
				t.Relay.Created = map[string]string{}
			}
			t.Relay.Created[args.Path] = nextDigest
		}
		if f.Name == "trash_file" && err == nil {
			delete(t.Relay.Created, args.Path)
		}
		t.Relay.observeCommand(action, text, err)
	}
	if err == nil && x == e.owner() && a.Epoch == j.epoch {
		e.recordDelivery(a, action)
	}
	if err == nil && external == "" && a.Relay != "" && a.Epoch == j.epoch {
		path := workspace.Redact(strings.ReplaceAll(action.Args.Path, "\\", "/"))
		switch action.Tool {
		case "write_file", "edit_file":
			if !slices.Contains(a.Files, path) {
				a.Files = append(a.Files, path)
			}
		case "trash_file":
			a.Files = slices.DeleteFunc(a.Files, func(s string) bool { return s == path })
		}
	}
	if saveErr := e.commit(); saveErr != nil {
		e.rollback()
		j.cancel()
		return "", saveErr
	}
	if a.Epoch != j.epoch {
		return "", context.Canceled
	}
	if err == nil && external == "" && (f.Name == "write_file" || f.Name == "make_dir") {
		if j.outputs == nil {
			j.outputs = map[string]string{}
		}
		j.outputs[raw] = args.Path
		j.outputs[strings.TrimPrefix(args.Path, home+"/")] = args.Path
	}
	text = workspace.Redact(text)
	if err == nil && key != "" {
		if j.effects == nil {
			j.effects = map[string]effect{}
		}
		j.effects[key] = effect{j.seen + j.teamVersion + len(j.guides), text}
	}
	return text, err
}
