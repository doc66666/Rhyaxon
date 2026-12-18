package rhyax

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

var errInspect = errors.New("inspect_runtime")

// Fixed resident, like contextAxon. Invoked under the scheduler lock, no
// permanent inference thread, no shell/mesh credentials or side-effect replay.
type doctorAxon struct{}

func (doctorAxon) inspect(e *Engine, now time.Time, explicit bool) bool {
	var findings []string
	changed := false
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
			findings = append(findings, a.Request+" 没有对应的执行实例，已暂停以避免重复执行。")
		}
		if a.Status == "failed" && a.LastActive > now.Add(-10*time.Minute).UnixMilli() {
			findings = append(findings, a.Request+" 最近执行失败，请检查任务详情。")
		}
	}
	for _, t := range e.state.Timers {
		if t.Relay != nil && t.Relay.Paused && t.Relay.Reason != "已手动暂停" {
			findings = append(findings, t.ID+" 已暂停，需确认后恢复。")
		}
	}
	report := strings.Join(findings, "\n")
	if explicit || report != e.health {
		e.health = report
		if report != "" || explicit {
			if report == "" {
				report = "上下文、归档和任务状态未发现异常。"
			}
			e.notice("排障 Axon · "+report, nil)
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
