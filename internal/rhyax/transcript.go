package rhyax

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
)

// These are local observations, not provider cache hits or billed tokens.
type reuseStats struct {
	Reworks           int `json:"reworks,omitempty"`
	RetainedPairs     int `json:"retainedPairs,omitempty"`
	ReadReferences    int `json:"readReferences,omitempty"`
	ReadDeltas        int `json:"readDeltas,omitempty"`
	TrimmedBytes      int `json:"trimmedBytes,omitempty"`
	BudgetCompactions int `json:"budgetCompactions,omitempty"`
	LimitRecoveries   int `json:"limitRecoveries,omitempty"`
	EvidenceReuses    int `json:"evidenceReuses,omitempty"`
}

func (s *reuseStats) add(v reuseStats) {
	s.Reworks += v.Reworks
	s.RetainedPairs += v.RetainedPairs
	s.ReadReferences += v.ReadReferences
	s.ReadDeltas += v.ReadDeltas
	s.TrimmedBytes += v.TrimmedBytes
	s.BudgetCompactions += v.BudgetCompactions
	s.LimitRecoveries += v.LimitRecoveries
	s.EvidenceReuses += v.EvidenceReuses
}

// Group only the invariant portion of the system instruction. Never derive a
// routing key from the user's text, task IDs, credentials or filesystem paths.
func routingKey(payload map[string]any) string {
	messages, ok := payload["messages"].([]wireMessage)
	if !ok || len(messages) == 0 || messages[0].Role != "system" {
		return ""
	}
	template, _, _ := strings.Cut(messages[0].Content, "\n当前本机工作目录：")
	template, _, _ = strings.Cut(template, "\n当前任务 ")
	model, _ := payload["model"].(string)
	sum := sha256.Sum256([]byte(model + "\n" + template))
	return fmt.Sprintf("rhyax-v1-%x", sum[:12])
}

// A file observation belongs to a particular resolved range inside one
// transcript. No path or content cache is shared by different jobs.
type toolObservation struct {
	id, path string
	wrote    bool // a sandbox change actually passed the host write-back gate
	start    int
	digest   [32]byte
	original string // only when a shorter representation was sent
}

// Never memoize execution. Two calls with identical arguments may observe a
// change or have side effects. Only collapse a byte-identical long reply after
// it has been received, and only while the original remains in the transcript.
func (msg *wireMessage) reuseMCPResult(history []wireMessage, op functionCall, usage *Usage) {
	if len(msg.Content) < 512 {
		return
	}
	key := sha256.Sum256([]byte(op.Name + "\x00" + op.Arguments))
	msg.observation.digest = key
	for i := len(history) - 1; i >= 0; i-- {
		old := &history[i]
		if old.Role != "tool" || old.observation.digest != key || old.observation.original != "" {
			continue
		}
		if old.Content != msg.Content {
			return
		}
		msg.observation.original = msg.Content
		msg.Content = "本次调用已执行，返回内容与前面同一工具、相同参数的最近完整结果一致。"
		if usage != nil {
			usage.Reuse.ReadReferences++
			usage.Reuse.TrimmedBytes += len(old.Content) - len(msg.Content)
		}
		return
	}
}

func (msg *wireMessage) reuseRead(history []wireMessage, usage *Usage) {
	o := &msg.observation
	if o.id == "" || o.path == "" || len(msg.Content) < 384 {
		return
	}
	o.digest = sha256.Sum256([]byte(msg.Content))
	for i := len(history) - 1; i >= 0; i-- {
		prev := &history[i]
		p := prev.observation
		if p.path != o.path || p.start != o.start {
			continue
		}
		// Never make a chain of diffs, or refer to a result that left the prompt.
		if p.original != "" {
			if p.digest != o.digest {
				return
			}
			continue
		}
		var short string
		same := p.digest == o.digest && prev.Content == msg.Content
		if same {
			short = fmt.Sprintf("已重新核对，内容与上文调用 %s 的同一片段完全一致。", prev.ToolID)
		} else {
			short = changedLines(prev.Content, msg.Content, o.start, prev.ToolID)
		}
		if short == "" {
			return
		}
		short += " 需要完整片段时用 read_evidence，id=" + o.id + "。"
		if len(short)*2 < len(msg.Content) {
			if usage != nil {
				usage.Reuse.TrimmedBytes += len(msg.Content) - len(short)
				if same {
					usage.Reuse.ReadReferences++
				} else {
					usage.Reuse.ReadDeltas++
				}
			}
			o.original = msg.Content
			msg.Content = short
		}
		return
	}
}

// Only compact a local replacement. Insertion, deletion, truncation or
// anything that could make original line numbers ambiguous gets a full read.
func changedLines(before, after string, start int, call string) string {
	a, b := strings.Split(before, "\n"), strings.Split(after, "\n")
	if len(a) != len(b) || len(a) < 6 || strings.HasSuffix(before, "…") || strings.HasSuffix(after, "…") {
		return ""
	}
	first, last := 0, len(a)-1
	for first <= last && a[first] == b[first] {
		first++
	}
	if first > last {
		return ""
	}
	for last > first && a[last] == b[last] {
		last--
	}
	first = max(0, first-1)
	last = min(len(b)-1, last+1)
	return fmt.Sprintf("相对调用 %s 的同一片段，仅下面范围有变化。第 %d 至 %d 行的当前内容（含相邻行）：\n%s\n", call, start+first, start+last, strings.Join(b[first:last+1], "\n"))
}

func wireBytes(messages []wireMessage) int {
	n := 0
	for i := range messages {
		m := &messages[i]
		n += len(m.Content) + len(m.Reasoning) + len(m.ToolID) + len(m.additionalTools) + len(m.ServerCalls)
		for _, item := range m.responseItems {
			n += len(item)
		}
		for _, c := range m.Calls {
			n += len(c.Function.Arguments) + len(c.Function.Name) + len(c.ID)
		}
	}
	return n
}

// Preserve up to three recent complete tool exchanges. Bound each retained
// tail even if an individual read or a batch would fill the entire window.
// No user directives are copied: compose already uses the authoritative set.
func splitRecent(history []wireMessage, budget int) (older, recent []wireMessage, ids []string) {
	end := len(history)
	for groups := 0; groups < 3 && end > 0; groups++ {
		i := end - 1
		for i >= 0 && history[i].Role == "tool" {
			i--
		}
		if i < 0 || i == end-1 || history[i].Role != "assistant" || len(history[i].Calls) != end-i-1 {
			break
		}
		size := messageEstimate(history[i:end])
		valid := true
		for k, c := range history[i].Calls {
			reply := history[i+1+k]
			if c.ID == "" || reply.ToolID != c.ID || c.Function.Name == "compress_context" {
				valid = false
				break
			}
			if full := reply.observation.original; full != "" {
				size += estimatedText(full) - estimatedText(reply.Content)
			}
		}
		if !valid || size > budget {
			break
		}
		budget -= size
		end = i
	}
	recent = slices.Clone(history[end:])
	for i := range recent {
		obs := &recent[i].observation
		if obs.id != "" {
			ids = append(ids, obs.id)
		}
		// A shorter response might refer to a tool call before the cut.
		if obs.original != "" {
			recent[i].Content = obs.original
			obs.original = ""
		}
	}
	return history[:end], recent, ids
}
