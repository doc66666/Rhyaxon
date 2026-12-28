package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"
)

// No arguments, provider transcript or tool output are persisted here.
type turnReceipt struct {
	Calls  int    `json:"calls,omitempty"`
	Tokens int    `json:"tokens,omitempty"`
	Issue  string `json:"issue,omitempty"`
}

func (in Input) recordIssue(reason string) {
	if in.receipt != nil && in.receipt.Issue == "" {
		in.receipt.Issue = reason
	}
}

// Check the entire reply before starting even the first operation. A repeated
// call ID must never be retried as a fresh invocation.
func checkCalls(calls []toolCall, seen map[string]bool) bool {
	batch := make(map[string]bool, len(calls))
	for _, c := range calls {
		if strings.TrimSpace(c.ID) == "" || seen[c.ID] || batch[c.ID] || c.Type != "function" || c.Function.Name == "" {
			return false
		}
		batch[c.ID] = true
	}
	maps.Copy(seen, batch)
	return true
}

// Providers sometimes issue the same lookup under a fresh ID after receiving
// its result. Compare only within this foreground turn, never across tasks.
func checkFrontArgs(calls []toolCall, invoked map[functionCall]bool) string {
	for _, call := range calls {
		s := strings.TrimSpace(call.Function.Arguments)
		if s != "" && (!strings.HasPrefix(s, "{") || !json.Valid([]byte(s))) {
			return "工具参数不完整，该批未执行"
		}
		if s == "" {
			s = "{}"
		}
		key := functionCall{Name: call.Function.Name, Arguments: s}
		if invoked[key] {
			return "相同的工具请求已出现，本批未执行，请使用已有信息"
		}
		invoked[key] = true
	}
	return ""
}

// Permit one text-only answer when a tool cannot be used. Don't replay an
// invalid assistant message or repeat a side effect. No network retry loop.
func (m *ChatModel) finishConversation(ctx context.Context, in Input, payload map[string]any, history []wireMessage, reason string) (string, error) {
	in.recordIssue(reason)
	last := maps.Clone(payload)
	delete(last, "tools")
	delete(last, "native_web")
	delete(last, "tool_choice")
	delete(last, "parallel_tool_calls")
	if limit, ok := last["max_tokens"].(int); ok && limit > 3072 {
		last["max_tokens"] = 3072
	}
	last["messages"] = append(history, wireMessage{Role: "user", Content: "运行时反馈（仅限本轮）：" + reason + "。本轮不再调用工具。请依据已有信息直接回答原问题，或只问最必要的缺失信息。不能编造实时数据、声称未执行的操作已完成，或要求用户安装插件。"})
	out, err := m.submitModel(ctx, last, in.Stream, in.Usage, false)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("%s。补充回答失败：%w", reason, err)
	}
	if len(out.Calls) > 0 || strings.TrimSpace(out.Content) == "" {
		return "", errors.New(reason + "。已停止继续请求模型")
	}
	return out.Content, nil
}

// Captured under the scheduler lock. Look up the request by ReplyTo so a
// concurrent worker completing later isn't mistaken for the failed turn.
func (e *Engine) recentChatIssues(now time.Time) string {
	x := e.owner()
	var rows []string
	seenTask := make(map[string]bool)
	cutoff := now.Add(-30 * time.Minute).UnixMilli()
	for i := len(x.Messages) - 1; i >= 0 && len(rows) < 4; i-- {
		r := x.Messages[i]
		if r.At < cutoff || r.Archived {
			continue
		}
		var issue string
		if r.Version != "" && r.ReplyTo != "" {
			if seenTask[r.ReplyTo] {
				continue
			}
			seenTask[r.ReplyTo] = true
			if r.Failed {
				issue = fmt.Sprintf("任务 %s 未完成，请查看该任务的执行记录", r.ReplyTo)
			}
		} else if r.Failed {
			if r.Text == "这次没能完成，工具请求格式无效或重复" {
				issue = "旧记录显示工具调用未通过格式或重复校验，未记录具体工具名"
			} else {
				issue = "对话请求失败，详见对应回复"
			}
			if q := x.messageByID(r.ReplyTo); q != nil && q.Turn != nil && q.Turn.Issue != "" {
				continue
			}
		} else if r.Turn != nil {
			issue = r.Turn.Issue
		}
		if issue != "" {
			rows = append(rows, fmt.Sprintf("%s %s", time.UnixMilli(r.At).Format("15:04:05"), issue))
		}
	}
	return strings.Join(rows, "；")
}

func (in Input) runtimeReport() string {
	var facts []string
	if in.recentIssues != "" {
		facts = append(facts, "近期对话异常："+in.recentIssues)
	}
	if in.Health != "" {
		facts = append(facts, in.Health)
	}
	if len(facts) == 0 {
		facts = append(facts, "近期没有记录到对话或后台异常，不能据此判断某次操作成功。")
	}
	return strings.Join(facts, "\n") + "\n这是只读状态快照，没有修改任务。请结合原问题解释已知情况，区分历史错误与当前状态。"
}
