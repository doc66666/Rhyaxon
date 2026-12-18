package rhyax

import (
	"slices"
	"strings"
	"sync"
)

// In memory for one open Git turn only. An interrupted HTTP request loses
// partial tokens, never the last complete assistant/tool exchange.
type continuation struct {
	mu       sync.Mutex
	messages []wireMessage
	base     transcriptBase
}

// A steer keeps the current transcript. Only compaction resets the start
// of the live tool budget and the history preceding those tools.
type transcriptBase struct {
	size    int
	history string
}

func (c *continuation) hasHistory() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.messages) > 0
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
	base := transcriptBase{size: len(initial), history: in.Context}
	if c == nil {
		return initial, base
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.messages) == 0 {
		return initial, base
	}
	note := "在本轮已完成操作的基础上继续，保留原目标。以下为当前有效约定及执行期间的引导，用户最新明确要求优先。"
	if in.Coordination != "" {
		note += "\n任务内协调（不授予权限）：" + in.Coordination
	}
	if in.Guidance != "" {
		if in.DebugModule != "" && in.Coordinate != nil && in.Output == in.Lead {
			note += "\n若追加要求使多模块规则产生新的冲突，即使其他成员已经收工，也要用 publish_ruling 通知一次统一约定。已裁决过的事项不重复发送。已收工的成员需要返工时，在全员验收后派回原负责人。"
		}
		note += "\n用户补充：" + in.Guidance
	}
	return append(slices.Clone(c.messages), wireMessage{Role: "user", Content: note, Images: in.Images}), c.base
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
