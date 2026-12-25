package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

func (s *station) driveCoop(id string, run *coopRun) {
	b := &s.coop
	ctx := run.ctx
	defer func() {
		b.Lock()
		j := b.state.Jobs[id]
		if !j.terminal() && b.ctx.Err() == nil {
			s.hangLocked(j, "已超过本轮有效期")
		}
		last := coopCopy(j)
		b.Unlock()
		run.cancel()
		if last.Phase == "done" || last.Phase == "stopped" || last.Phase == "hung" {
			action := "stop"
			if last.Phase == "done" {
				action = "finish"
			}
			last.Paused = false
			for i, p := range last.Spec.Parties {
				if i == last.Index || p.Peer == s.host.Node || last.Reports[i].State == "left" {
					continue
				}
				call, cancel := context.WithTimeout(b.ctx, 4*time.Second)
				_, _ = s.coopSend(call, last, i, coopWire{Action: action})
				cancel()
			}
		}
	}()
	b.Lock()
	j := b.state.Jobs[id]
	initial := coopCopy(j)
	b.Unlock()
	if err := s.coopPropose(ctx, initial); err != nil {
		b.Lock()
		if !j.terminal() {
			s.hangLocked(j, err.Error())
		}
		b.Unlock()
		return
	}
	b.Lock()
	if j.terminal() || ctx.Err() != nil {
		b.Unlock()
		return
	}
	j.Spec = initial.Spec
	j.Phase = "asking"
	if j.Index >= 0 && !j.Reports[j.Index].Reused {
		j.Reports[j.Index].State = "accepted"
	}
	_ = b.change(j)
	b.Unlock()
	offered := make([]bool, len(j.Spec.Parties))
	knownNotes := make([]int, len(offered))
	for ctx.Err() == nil {
		b.Lock()
		if j.terminal() {
			b.Unlock()
			return
		}
		snap := coopCopy(j)
		b.Unlock()
		for i, part := range snap.Spec.Parties {
			if i == snap.Index {
				continue
			}
			if ctx.Err() != nil {
				return
			}
			rp := snap.Reports[i]
			m := coopWire{Action: "poll", SameNotes: knownNotes[i] == len(snap.Notes)}
			if offered[i] {
				m.Known = coopSum(rp)
			}
			if !offered[i] {
				m.Action = "offer"
			} else if !snap.Paused {
				switch snap.Phase {
				case "preparing":
					if rp.Reused && rp.State == "accepted" {
						m.Action = "reuse"
						m.Previous = snap.Previous
					} else if rp.State == "accepted" {
						m.Action = "prepare"
					}
				case "binding":
					if rp.State == "ready" || rp.Reused && rp.State == "done" {
						m.Action = "bind"
						for _, r := range snap.Reports {
							m.Graphs = append(m.Graphs, r.Graph)
						}
					}
				case "running":
					if snap.Spec.Project {
						work, err := snap.codeWork(i)
						b.Lock()
						if err != nil {
							s.hangLocked(j, err.Error())
							b.Unlock()
							return
						}
						if work != nil && !j.terminal() && !j.Paused {
							m.Action = "code"
							m.Work = work
							j.Build.Allowed[i] = work.allowed()
						}
						b.Unlock()
					} else if input, ok := snap.depends(i); ok && rp.State == "bound" {
						m.Action = "run"
						m.Inputs = input
					}
				}
			}
			// Keep the old revision valid until refreshed upstream inputs are
			// ready. Never let a dependent certify an edit against stale data.
			if !snap.Spec.Project && !m.SameNotes && len(part.Depends) > 0 && (rp.State == "running" || rp.State == "done") {
				if updated, ready := snap.depends(i); ready && !snap.Paused {
					m.Action = "revise"
					m.Inputs = updated
				} else {
					m.SameNotes = true
				}
			}
			call, cancel := context.WithTimeout(ctx, 6*time.Second)
			next, err := s.coopSend(call, snap, i, m)
			cancel()
			b.Lock()
			if j.terminal() || ctx.Err() != nil {
				b.Unlock()
				return
			}
			if err != nil {
				if errors.Is(err, c.ErrDenied) || errors.Is(err, c.ErrInvalid) || errors.Is(err, c.ErrConflict) {
					s.hangLocked(j, fmt.Sprintf("%s 拒绝协作更新 %s · %v", part.Peer, m.Action, err))
					b.Unlock()
					return
				}
				if reason := "等待连接恢复 · " + part.Peer; reason != j.Reason {
					j.Reason = reason
					_ = b.change(j)
				}
				b.Unlock()
				continue
			}
			if !m.SameNotes {
				knownNotes[i] = len(snap.Notes)
			}
			offered[i] = true
			if m.Work != nil && next.Code != nil && next.Code.Pass >= m.Work.Pass && j.Build.Target == i {
				j.Build.Target = -1
				j.Build.Repair = ""
			}
			if next.State == "left" || next.State == "failed" {
				// An exit can overtake the last transfer. Only the previously
				// verified tree is safe to hand off to the replacement.
				if next.State == "left" && j.Spec.Project {
					next.Code = j.Reports[i].Code
				}
				j.Reports[i] = next
				s.hangLocked(j, part.Peer+" 已退出或受阻 "+next.Reason)
				b.Unlock()
				return
			}
			if rp.Reused && snap.Phase == "asking" {
				// A copied output still needs affirmative consent from its producer.
				if j.Reports[i].State != next.State {
					j.Reports[i].State = next.State
					_ = b.change(j)
				}
			} else if !rp.Reused || next.State == "done" || snap.Phase == "running" {
				if coopSum(j.Reports[i]) != coopSum(next) {
					j.Reports[i] = next
					_ = b.change(j)
				}
			}
			if j.Reason == "等待连接恢复 · "+part.Peer {
				j.Reason = ""
				_ = b.change(j)
			}
			b.Unlock()
		}
		b.Lock()
		if j.terminal() {
			b.Unlock()
			return
		}
		if j.Index >= 0 {
			r := &j.Reports[j.Index]
			if r.State == "failed" {
				s.hangLocked(j, "本子网执行失败 "+j.Reason)
				b.Unlock()
				return
			}
		}
		if !j.Paused && j.Reason == "" {
			last := j.Phase
			switch last {
			case "asking":
				if j.every("accepted", "done") {
					j.Phase = "preparing"
					if j.Index >= 0 && !j.Reports[j.Index].Reused {
						j.Reports[j.Index].State = "preparing"
						b.spawn(func() { s.coopWorker(ctx, id, run.gate) })
					}
				}
			case "preparing":
				if j.every("ready", "done") {
					j.Phase = "binding"
					if j.Index >= 0 && !j.Reports[j.Index].Reused {
						j.Reports[j.Index].State = "bound"
					}
				}
			case "binding":
				if j.every("bound", "done") {
					j.Phase = "running"
					j.Bound = true
				}
			case "running":
				if j.Spec.Project {
					work, err := j.codeWork(j.Index)
					if err == nil && work != nil {
						err = s.startCodeLocked(j, run, work)
						if j.Build.Target == j.Index {
							j.Build.Target = -1
							j.Build.Repair = ""
						}
					}
					if err != nil {
						s.hangLocked(j, err.Error())
						b.Unlock()
						return
					}
				} else if j.Index >= 0 {
					r := &j.Reports[j.Index]
					if input, ok := j.depends(j.Index); ok && r.State == "bound" {
						r.Version = len(j.Notes)
						r.State = "running"
						run.gate.start <- coopContext(j.Notes, input)
					}
					if _, ready := j.depends(j.Index); ready && r.State == "done" && r.Version < len(j.Notes) {
						r.State = "running"
						prev, v := r.Text, r.Version
						b.spawn(func() { s.coopAmend(ctx, id, prev, v) })
					}
				}
				done := j.every("done") && (j.Build == nil || j.Build.Target < 0)
				for _, r := range j.Reports {
					done = done && r.Version == len(j.Notes)
				}
				if done {
					snapshot := coopCopy(j)
					j.Phase = "review"
					b.spawn(func() { s.coopFinish(ctx, snapshot) })
				}
			}
			if last != j.Phase {
				_ = b.change(j)
			}
		}
		delay := 350 * time.Millisecond
		if j.Paused || j.Phase == "asking" && snap.Phase == "asking" || j.Reason != "" {
			delay = 1500 * time.Millisecond
		}
		b.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (j *coopJob) depends(i int) ([]string, bool) {
	var inputs []string
	for _, d := range j.Spec.Parties[i].Depends {
		r := j.Reports[d]
		if r.State != "done" || r.Version != len(j.Notes) {
			return nil, false
		}
		inputs = append(inputs, r.Text)
	}
	if len(j.Inputs) > 0 {
		inputs = append(inputs, j.Inputs[0])
	}
	return inputs, true
}
func (j *coopJob) every(states ...string) bool {
	for _, r := range j.Reports {
		if !slices.Contains(states, r.State) {
			return false
		}
	}
	return true
}
func (s *station) coopFinish(ctx context.Context, snap *coopJob) {
	if snap.Spec.Project {
		s.checkCode(ctx, snap)
		return
	}
	answer := snap.Reports[0].Text
	var err error
	if snap.Spec.Mode == "joint" {
		answers := map[string]string{}
		for i, part := range snap.Spec.Parties {
			answers[part.Peer] = snap.Reports[i].Text
		}
		answer, err = s.coopAsk(ctx, "reconcile", "据各方交付和用户补充合并为最终成果。可下载的文本文件用标明格式的代码块交付。", map[string]any{"goal": snap.Spec.Goal, "changes": snap.Notes, "results": answers})
	}
	b := &s.coop
	for {
		b.Lock()
		j := b.state.Jobs[snap.Spec.ID]
		if ctx.Err() != nil || j.terminal() {
			b.Unlock()
			return
		}
		if j.Paused {
			b.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-time.After(150 * time.Millisecond):
			}
			continue
		}
		if len(j.Notes) != len(snap.Notes) {
			j.Phase = "running"
			b.Unlock()
			return
		}
		if err != nil {
			s.hangLocked(j, err.Error())
			b.Unlock()
			return
		}
		j.Answer = answer
		j.Phase = "done"
		s.coopDeliverLocked(j)
		_ = b.change(j)
		b.Unlock()
		return
	}
}
