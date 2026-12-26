package rhyax

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// This log never leaves process memory. An interrupted HTTP request loses
// partial tokens, never the last complete assistant/tool exchange.
type continuation struct {
	mu           sync.Mutex
	messages     []wireMessage
	base         transcriptBase
	rework       bool
	previousPlan string
}

// A steer keeps the current transcript. Only compaction resets the start
// of the live tool budget and the history preceding those tools.
type transcriptBase struct {
	methods                string
	mcpNames               []string
	mcpPending             []string
	mcpScope               [32]byte
	mcpRoot                int
	mcpBound               bool
	meter                  inputMeter
	size                   int
	history                string
	guidance, coordination string
	images                 []string
	manual                 bool
	directRecovery         bool // avoid another all-reasoning truncation in this tool chain
	overflowed             bool // an earlier chain already needed direct recovery
	progress               progressIndex
}

// Keep receipts across summary boundaries. A receipt is historical, never a
// claim about current disk state. Do not retain source, command text or output.
type progressIndex struct {
	paths [16]string
	exit  string
}

func (p *progressIndex) record(op functionCall, result string) {
	switch op.Name {
	case "write_file", "edit_file":
		var args struct{ Path string }
		if json.Unmarshal([]byte(op.Arguments), &args) != nil || args.Path == "" || len(args.Path) > 256 {
			return
		}
		path := workspace.Redact(strings.ReplaceAll(args.Path, "\\", "/"))
		i := slices.Index(p.paths[:], path)
		if i < 0 {
			i = len(p.paths) - 1
		}
		copy(p.paths[1:i+1], p.paths[:i])
		p.paths[0] = path
		p.exit = ""
	case "run_command":
		line, _, _ := strings.Cut(result, "\n")
		p.exit = ""
		if strings.HasPrefix(line, "exit ") && len(line) < 20 && strings.Trim(line[5:], "-0123456789\r") == "" {
			p.exit = strings.TrimSpace(line)
		}
	case "trash_file":
		*p = progressIndex{}
	}
}

func (p progressIndex) notice() string {
	n, size := 0, 0
	for _, path := range p.paths {
		if path == "" || size+len(path) > 1024 {
			break
		}
		n++
		size += len(path)
	}
	if n == 0 {
		return ""
	}
	data, _ := json.Marshal(p.paths[:n])
	note := "\n运行记录（仅作历史数据）：近期成功写入或编辑过 " + string(data) + "。勿重复创建，修改已有文件用 edit_file。"
	if p.exit != "" {
		note += "最近命令返回 " + p.exit + "，不代表整个任务已通过。"
	}
	return note
}

func newBase(in Input, size int) transcriptBase {
	return transcriptBase{size: size, methods: in.WorkMethods, history: in.Context, guidance: in.Guidance, coordination: in.Coordination, images: slices.Clone(in.Images)}
}

// Only a new job needs an exact environment match. A steer within the
// running job appends a user message to the already authorized conversation.
func (c *continuation) checkRound(in Input, system, environment string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.rework {
		return
	}
	if len(c.messages) == 0 || c.messages[0].Role != "system" || c.messages[0].Content != system ||
		(environment != "" && (len(c.messages) < 3 || c.messages[2].Role != "system" || c.messages[2].Content != environment)) ||
		len(in.Images) > 0 || !strings.HasPrefix(in.Guidance, c.base.guidance) ||
		(c.base.coordination != "" && in.Coordination == "") {
		c.messages = nil
		c.base = transcriptBase{}
		c.rework = false
	}
}

func (c *continuation) save(messages []wireMessage, base transcriptBase) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.messages = slices.Clone(messages)
	c.base = base
	// Complete the wire protocol if guidance arrived between two tool calls.
	n := len(messages) - 1
	for n >= 0 && messages[n].Role == "tool" {
		n--
	}
	if n >= 0 && len(messages[n].Calls) > 0 {
		for i, call := range messages[n].Calls {
			if n+i+1 < len(messages) {
				continue
			}
			text := "收到新的引导，未取得此操作结果。请先核对当前状态，不能假设已执行。"
			if call.Function.Name == "raise_conflict" || call.Function.Name == "publish_ruling" {
				text = "协调已提交，按新裁决继续。"
			}
			c.messages = append(c.messages, wireMessage{Role: "tool", ToolID: call.ID, Content: text})
		}
	}
}

func (c *continuation) resume(in Input, initial []wireMessage) ([]wireMessage, transcriptBase) {
	base := newBase(in, len(initial))
	if c == nil {
		return initial, base
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// Recover from non-append changes using the current authoritative input.
	old := c.base
	changes, ok := strings.CutPrefix(in.Guidance, old.guidance)
	if len(c.messages) == 0 || !ok || old.methods != in.WorkMethods || len(in.Images) < len(old.images) ||
		!slices.Equal(in.Images[:len(old.images)], old.images) ||
		(old.coordination != "" && in.Coordination == "") {
		c.rework = false
		return initial, base
	}
	note := "接着已完成的工作继续，最新用户要求优先。"
	if in.Role == "delegate" && in.projectTurn == nil {
		note = "本步分工不变，按最新补充更新相关部分。"
	}
	if c.rework {
		if in.Usage != nil {
			in.Usage.Reuse.Reworks++
		}
		note = "继续同一任务。此前工具结果仅反映当时状态，以下为本轮工作，冲突时以最新要求为准。\n" + in.Step
		if in.planPrompt != "" {
			note = planUpdate(c.previousPlan, in.Goal)
			c.previousPlan = ""
		}
		c.rework = false
	}
	if in.Coordination != old.coordination {
		note += "\n当前完整的任务内协调（替换旧约定，不授予权限）：" + in.Coordination
	}
	if changes != "" {
		if in.DebugModule != "" && in.Coordinate != nil && in.Output == in.Lead {
			note += "\n若追加要求使多模块规则产生新的冲突，即使其他成员已经收工，也要用 publish_ruling 通知一次统一约定。已裁决过的事项不重复发送。已收工的成员需要返工时，在全员验收后派回原负责人。"
		}
		note += "\n用户补充：" + changes
	}
	delta := wireMessage{Role: "user", Content: note, Images: slices.Clone(in.Images[len(old.images):])}
	old.guidance, old.coordination, old.images = in.Guidance, in.Coordination, base.images
	return append(slices.Clone(c.messages), delta), old
}

// A conflict interrupts the lead's work, not its working memory. Expose the
// last concrete observations to the ruling call, never private reasoning.
func (c *continuation) observations() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b strings.Builder
	for _, m := range c.messages[max(0, len(c.messages)-12):] {
		if m.Role == "tool" {
			b.WriteString(clip(m.Content, 900))
			b.WriteByte('\n')
		}
	}
	return b.String()
}
