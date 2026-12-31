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
		b.Unlock()
		run.cancel()
	}()
	b.Lock()
	j := b.state.Jobs[id]
	initial := coopCopy(j)
	b.Unlock()
	if !initial.Bound && initial.Phase == "draft" {
		if err := s.coopPropose(ctx, initial); err != nil {
			b.Lock()
			if !j.terminal() && ctx.Err() == nil {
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
		j.assignSeeds()
		j.Phase = "asking"
		if j.Index >= 0 && !j.Reports[j.Index].Reused {
			j.Reports[j.Index].State = "accepted"
		}
		_ = b.change(j)
		b.Unlock()
	}
	offered := make([]string, len(initial.Spec.Parties))
	pending := make([]*codeWork, len(offered))
	invites := make([]*coopSpec, len(offered))
	knownMoves := make([]int, len(offered))
	knownNotes := make([]int, len(offered))
	lastStates := make([][]string, len(offered))
	if initial.Bound || initial.Phase != "draft" {
		for i, p := range initial.Spec.Parties {
			if initial.Reports[i].State != "" {
				offered[i] = p.Peer
			}
			if initial.Build != nil {
				pending[i] = initial.Build.Pending[i]
			}
		}
	}
	for ctx.Err() == nil {
		b.Lock()
		if j.terminal() {
			b.Unlock()
			return
		}
		j.settleInputs()
		snap := coopCopy(j)
		b.Unlock()
		states := snap.publicStates()
		for i, part := range snap.Spec.Parties {
			if i == snap.Index || snap.Reports[i].State == "left" {
				continue
			}
			if ctx.Err() != nil {
				return
			}
			rp := snap.Reports[i]
			m := coopWire{Action: "poll", SameNotes: knownNotes[i] == len(snap.Notes)}
			if offered[i] == part.Peer {
				m.Known = coopSum(rp)
				if rp.SharedView && !slices.Equal(states, lastStates[i]) {
					m.PeerStates = states
				}
				if snap.Build != nil && knownMoves[i] != len(snap.Build.Moves) {
					for _, p := range snap.Spec.Parties {
						m.Roster = append(m.Roster, p.Peer)
					}
				}
			} else {
				pending[i] = nil
				// Keep the offer byte-stable across retries even if a second slot moves.
				if invites[i] == nil || invites[i].Parties[i].Peer != part.Peer {
					invites[i] = &snap.Spec
					if snap.Build != nil {
						knownMoves[i] = len(snap.Build.Moves)
					}
				}
				m.Spec = invites[i]
				lastStates[i] = nil
				knownNotes[i] = 0
				m.SameNotes = false
				m.Action = "offer"
			}
			if m.Action != "offer" && !snap.Paused && pending[i] == nil {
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
						if rp.State == "accepted" {
							m.Action = "prepare"
							break
						}
						if rp.State == "ready" {
							m.Action = "bind"
							for _, r := range snap.Reports {
								m.Graphs = append(m.Graphs, r.Graph)
							}
							break
						}
						b.Lock()
						if !j.currentWriter(i, part.Peer, snap.Pins[i]) || j.terminal() || j.Paused || len(j.Notes) != len(snap.Notes) {
							b.Unlock()
							continue
						}
						j.settleInputs()
						work, err := j.codeWork(i)
						if err != nil {
							s.hangLocked(j, err.Error())
							b.Unlock()
							return
						}
						if work != nil {
							m.Action = "code"
							m.Work = work
							pending[i] = work
							j.Build.Allowed[i] = work.allowed()
							if j.Build.Pending == nil {
								j.Build.Pending = map[int]*codeWork{}
							}
							j.Build.Pending[i] = work
							// Journal before sending. A restarted origin polls for this exact
							// receipt before ever issuing a second turn.
							if b.change(j) != nil {
								b.Unlock()
								return
							}
						}
						b.Unlock()
					} else if input, ok := snap.depends(i); ok && rp.State == "bound" {
						m.Action = "run"
						m.Inputs = input
						m.Dependencies = snap.dependencyFiles(i)
					}
				}
			}
			// Keep the old revision valid until refreshed upstream inputs are
			// ready. Never let a dependent certify an edit against stale data.
			if !snap.Spec.Project && !m.SameNotes && len(part.Depends) > 0 && (rp.State == "running" || rp.State == "done") {
				if updated, ready := snap.depends(i); ready && !snap.Paused {
					m.Action = "revise"
					m.Inputs = updated
					m.Dependencies = snap.dependencyFiles(i)
				} else {
					m.SameNotes = true
				}
			}
			call, cancel := context.WithTimeout(ctx, 6*time.Second)
			next, err := s.coopSend(call, snap, i, m)
			cancel()
			if err == nil && !snap.Spec.Project && next.State == "done" && next.Version == len(snap.Notes) && len(next.Outputs) != 0 {
				err = s.pullOutputs(ctx, snap, i, next)
			}
			b.Lock()
			if j.terminal() || ctx.Err() != nil {
				b.Unlock()
				return
			}
			if !j.currentWriter(i, part.Peer, snap.Pins[i]) {
				b.Unlock()
				continue
			}
			if j.Bound && j.Spec.Project && s.coopEpoch(part.Peer) != snap.Pins[i] {
				// Revocation can race an otherwise successful response. Retire
				// this writer before adopting even a cached checkpoint.
				s.departLocked(j, i)
				b.Unlock()
				continue
			}
			if err != nil {
				if errors.Is(err, c.ErrDenied) || errors.Is(err, c.ErrInvalid) || errors.Is(err, c.ErrConflict) {
					s.hangLocked(j, fmt.Sprintf("%s 拒绝协作更新 %s · %v", part.Peer, m.Action, err))
					b.Unlock()
					return
				}
				if j.Bound && j.Spec.Project {
					if j.noteLink(i, false, time.Now()) {
						_ = b.change(j)
					}
				} else if reason := "等待连接恢复 · " + part.Peer; reason != j.Reason {
					j.Reason = reason
					_ = b.change(j)
				}
				b.Unlock()
				continue
			}
			if j.noteLink(i, true, time.Now()) {
				_ = b.change(j)
			}
			if len(m.PeerStates) > 0 {
				lastStates[i] = m.PeerStates
			}
			if !m.SameNotes && m.Action != "offer" {
				knownNotes[i] = len(snap.Notes)
			}
			offered[i] = part.Peer
			invites[i] = nil
			if len(m.Roster) > 0 {
				knownMoves[i] = len(snap.Build.Moves)
			}
			if next.State == "left" {
				s.departLocked(j, i)
				b.Unlock()
				continue
			}
			// After a lost reply first poll the worker. Only a matching request can
			// acknowledge that turn, even if user guidance arrived in the meantime.
			if j.Spec.Project && j.Bound {
				w := pending[i]
				if !validCodeReply(rp, next, w) {
					s.hangLocked(j, "工程分支回执与派发内容不一致")
					b.Unlock()
					return
				}
				if w != nil && next.Code != nil && next.Code.Pass == w.Pass && j.Build.Target == i {
					j.Build.Target = -1
					j.Build.Repair = ""
				}
				pending[i] = nil
				delete(j.Build.Pending, i)
			}
			if j.Bound && j.Spec.Project && len(next.Graph) == 0 {
				next.Graph = rp.Graph
			}
			if next.State == "failed" {
				j.Reports[i] = next
				reason := part.Peer + " · " + next.Reason
				if i == j.Index && j.Reason != "" {
					reason = j.Reason
				}
				s.hangLocked(j, reason)
				b.Unlock()
				return
			}
			if rp.Reused && snap.Phase == "asking" {
				// A copied output still needs affirmative consent from its producer.
				if j.Reports[i].State != next.State || j.Reports[i].SharedView != next.SharedView {
					j.Reports[i].SharedView = next.SharedView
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
		if !j.Paused && (j.Reason == "" || j.Spec.Project && j.Bound && j.Phase == "running") {
			s.wakeCoopChildLocked(j, run)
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
					if err := s.wakeProjectLocked(j, run); err != nil {
						s.hangLocked(j, err.Error())
						b.Unlock()
						return
					}
					j.settleInputs()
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
						if b.change(j) != nil {
							b.Unlock()
							return
						}
						run.gate.start <- coopContext(j.Notes, input)
					}
					if _, ready := j.depends(j.Index); ready && r.State == "done" && r.Version < len(j.Notes) {
						r.State = "running"
						if b.change(j) != nil {
							b.Unlock()
							return
						}
						prev, v := r.Text, r.Version
						b.spawn(func() { s.coopAmend(ctx, id, prev, v) })
					}
				}
				done := j.every("done") && (j.Build == nil || j.Build.Target < 0 && len(j.Build.Refresh) == 0 && len(j.Build.Missing) == 0 && len(j.Build.Pending) == 0 && j.Reason == "")
				for _, r := range j.Reports {
					done = done && r.Version == len(j.Notes)
				}
				if done {
					snapshot := coopCopy(j)
					j.Phase = "review"
					review, cancelReview := context.WithCancel(ctx)
					run.cancelReview = cancelReview
					b.spawn(func() { defer cancelReview(); s.coopFinish(review, snapshot) })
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
		if r.State != "done" || r.Version != len(j.Notes) || j.Build != nil && j.Build.Refresh[d] {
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
	var docs reconciliation
	var err error
	if snap.Spec.Mode == "joint" {
		answers := map[string]string{}
		for i, part := range snap.Spec.Parties {
			answers[fmt.Sprintf("分支 %d · %s", i+1, part.Role)] = snap.Reports[i].Text
		}
		docs, err = s.reconcileDocuments(snap)
		if err == nil {
			body := map[string]any{"goal": snap.Spec.Goal, "changes": snap.Notes, "results": answers}
			if len(docs.Documents) > 1 {
				body["documents"] = docs.Documents
			}
			answer, err = s.coopAskWithDocuments(ctx, "reconcile", "据各方交付和用户补充合并为最终成果。", body, &docs)
		}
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
			_ = b.change(j)
			b.Unlock()
			return
		}
		if err != nil {
			s.hangLocked(j, err.Error())
			b.Unlock()
			return
		}
		if err = s.publishOutputs(j); err != nil {
			s.hangLocked(j, "交付文件未能验证或保存："+err.Error())
			b.Unlock()
			return
		}
		docs.apply(j)
		j.Answer = answer
		j.Phase = "done"
		s.coopDeliverLocked(j)
		_ = b.change(j)
		b.Unlock()
		return
	}
}
