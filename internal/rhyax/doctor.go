package rhyax

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Fixed resident. Global inspection runs under the scheduler lock. Operation
// checks use only a bounded worker-local snapshot and never take that lock.
type doctorAxon struct{}

const patrolInterval = 48

var errStalled = errors.New("任务反复执行相同操作或持续失败，已暂停并保留进度。可以补充要求后恢复。")

// One observation per completed model operation. A shell command may produce
// many sandbox write-backs. Those have their own permission checks but count
// only once here. Steering and compaction share this window.
type operationPatrol struct {
	seen, requests map[[32]byte]struct{}
	// Only fingerprints of successful reads. Keep two preceding windows
	// because a large scan may not revisit a file in the very next one.
	reads, previous, earlier map[[32]byte]struct{}
	revisited                int
	changed                  bool
	count, failures          int
	warned, guide, paused    bool
	usage                    *Usage
	progress                 func()
}

func (in *Input) monitorOperations() {
	if in.patrol != nil || in.Role == "chat" || in.Role == "review" {
		return
	}
	p := &operationPatrol{usage: in.Usage, progress: in.onProgress, seen: make(map[[32]byte]struct{}, patrolInterval), requests: make(map[[32]byte]struct{}, patrolInterval)}
	in.patrol = p
	if tool := in.Tool; tool != nil {
		in.Tool = func(ctx context.Context, f functionCall) (string, error) {
			if p.paused {
				return "", errStalled
			}
			text, err := tool(ctx, f)
			if errors.Is(err, context.Canceled) || errors.Is(err, errDenied) {
				return text, err
			}
			if f.Name == "run_command" && in.lastTool != nil && in.lastTool.wrote {
				p.changed = true
			}
			// The task-relative and mounted names can identify the same read.
			// Use the resolved range only after a successful authorized read.
			if f.Name == "read_file" && err == nil && in.lastTool != nil && in.lastTool.path != "" {
				f.Arguments = fmt.Sprintf("%s\x00%d", in.lastTool.path, in.lastTool.start)
			}
			p.observe(f, text, err)
			return text, err
		}
	}
}

func (p *operationPatrol) observe(f functionCall, text string, err error) {
	if p == nil {
		return
	}
	failed := err != nil || f.Name == "run_command" && strings.HasPrefix(text, "exit ") && !strings.HasPrefix(text, "exit 0\n")
	if err != nil {
		text = err.Error()
	}
	if failed {
		p.failures++
	}
	// Avoid retaining command arguments, source text or provider reasoning.
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s", f.Name, f.Arguments)
	request := [32]byte(h.Sum(nil))
	_, seen := p.requests[request]
	if !seen && !failed && p.progress != nil && f.Name != "compress_context" {
		// Useful read-only investigations must also refresh the idle timer.
		p.progress()
	}
	p.requests[request] = struct{}{}
	fmt.Fprintf(h, "\x00%s", text)
	result := [32]byte(h.Sum(nil))
	p.seen[result] = struct{}{}
	if !failed {
		switch f.Name {
		case "read_file", "list_files", "search_text":
			if p.reads == nil {
				p.reads = make(map[[32]byte]struct{})
			}
			_, current := p.reads[result]
			_, previous := p.previous[result]
			_, earlier := p.earlier[result]
			if current || previous || earlier {
				p.revisited++
			}
			p.reads[result] = struct{}{}
		case "write_file", "edit_file", "trash_file":
			p.changed = true
		}
	}
	p.count++
	if p.count < patrolInterval {
		return
	}
	if p.usage != nil {
		p.usage.Patrols++
	}
	p.guide, p.paused = (doctorAxon{}).checkOperations(len(p.requests), len(p.seen), p.failures, p.warned)
	// A large rotating scan can have many distinct paths in each window
	// yet repeatedly return the same evidence after every compaction.
	if !p.changed && p.revisited >= patrolInterval*2/3 && !p.paused {
		p.guide, p.paused = !p.warned, p.warned
	}
	if p.guide || p.paused {
		if p.usage != nil {
			p.usage.Interventions++
		}
	}
	p.warned = p.guide
	p.earlier, p.previous, p.reads = p.previous, p.reads, nil
	p.revisited, p.changed = 0, false
	clear(p.seen)
	clear(p.requests)
	p.count, p.failures = 0, 0
}

// A long search across different files is useful work even without writes.
// First redirect suspicious repetition. Pause a tight loop or two consecutive
// bad windows, without cancelling another task or executing a repair command.
func (doctorAxon) checkOperations(requests, distinct, failures int, warned bool) (guide, pause bool) {
	// A changing timestamp or counter does not make identical polling useful.
	suspect := requests <= 3 || distinct <= patrolInterval/4 || failures >= patrolInterval*3/4
	if distinct <= 3 || suspect && warned {
		return false, true
	}
	return suspect, false
}

func (doctorAxon) inspect(e *Engine, now time.Time, explicit bool) bool {
	var findings []string
	changed := false
	if q := e.delegates.queue; len(q) > 0 && now.Sub(q[0].submitted) >= time.Minute {
		findings = append(findings, fmt.Sprintf("有 %d 个协作请求排队，最早的已等待超过一分钟。正在处理的任务会继续，无需重复提交。", len(q)))
	}
	if len(e.state.ArchiveRetry) > 0 {
		findings = append(findings, fmt.Sprintf("%d 天的上下文归档待重试，保留原件。", len(e.state.ArchiveRetry)))
		if explicit {
			(contextAxon{}).rotate(e, now)
			changed = true
		}
	}
	if e.used() >= e.state.Limit && e.state.Limit > 0 {
		findings = append(findings, "上下文超过存储阈值，可查看清理建议。")
		if explicit && !e.hasCard("cleanup") && !e.hasCard("choose") {
			e.askCleanup(now, 0)
			changed = true
		}
	}
	if e.state.PendingCleanup != nil {
		findings = append(findings, "清理仍在收尾，已检查回收队列。")
		e.drainCleanup()
	}
	x := e.owner()
	if x.Usage.Fallbacks > e.lastFallback {
		findings = append(findings, "模型摘要暂不可用，已保留证据并使用本地摘录。")
		e.lastFallback = x.Usage.Fallbacks
	}
	for _, a := range x.Axons {
		if a.Status == "running" && e.running[a.ID] == nil {
			a.Status = "paused"
			a.Epoch++
			a.Approval = nil
			if t := e.project(a.Relay); t != nil {
				e.blockRelay(t, "执行实例已丢失，核对产物后再继续")
			}
			changed = true
			findings = append(findings, "「"+clip(a.Goal, 45)+"」执行中断，已暂停以避免重复运行。")
		}
		if a.Status == "failed" && a.LastActive > now.Add(-10*time.Minute).UnixMilli() {
			findings = append(findings, "「"+clip(a.Goal, 45)+"」最近执行失败，请检查任务详情。")
		}
	}
	for _, t := range e.state.Timers {
		if t.Relay != nil && t.Relay.Paused && t.Relay.Reason != "已手动暂停" {
			findings = append(findings, "「"+clip(t.Goal, 45)+"」已暂停，需确认后恢复。")
		}
	}
	if explicit {
		if recent := e.recentChatIssues(now); recent != "" {
			findings = append(findings, "近期请求记录："+recent)
		}
	}
	report := strings.Join(findings, "\n")
	if explicit || report != e.health {
		e.health = report
		if report != "" || explicit {
			if report == "" {
				report = "上下文、归档和任务状态未发现异常。"
			}
			text := "排障提示 · " + report
			if rows := e.owner().Messages; len(rows) > 0 {
				last := rows[len(rows)-1]
				if last.Notice && last.Text == text && now.UnixMilli()-last.At < 30000 {
					return changed
				}
			}
			e.notice(text, nil)
			changed = true
		}
	}
	return changed
}
func (e *Engine) SetNetwork(description string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.network = clip(description, 1500)
}
