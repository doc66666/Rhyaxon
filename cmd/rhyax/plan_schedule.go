package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// Match the whole ready set. A general task can move to a second choice
// when the first device is the only one able to run another ready task.
func assignReady(steps []c.PlanStep, ready []int, peers []candidate, occupied map[string]bool, rejected map[string]map[string]bool, busy map[string]time.Time) map[int]candidate {
	now := time.Now()
	options := map[int][]candidate{}
	for _, i := range ready {
		st := steps[i]
		for _, p := range eligible(peers, st, now) {
			if !occupied[p.Node] && !rejected[st.ID][p.Node] && !now.Before(busy[p.Node]) {
				options[i] = append(options[i], p)
			}
		}
	}
	choice := map[int]candidate{}
	taken := map[string]int{}
	var place func(int, map[string]bool) bool
	place = func(i int, seen map[string]bool) bool {
		// Retain earlier preferences when a free candidate is available.
		for _, p := range options[i] {
			if _, used := taken[p.Node]; !used && !seen[p.Node] {
				choice[i], taken[p.Node] = p, i
				return true
			}
		}
		for _, p := range options[i] {
			if seen[p.Node] {
				continue
			}
			seen[p.Node] = true
			if place(taken[p.Node], seen) {
				choice[i], taken[p.Node] = p, i
				return true
			}
		}
		return false
	}
	for _, i := range ready {
		place(i, map[string]bool{})
	}
	return choice
}

func (s *station) executePlan(ctx context.Context, v *voyage, steps []c.PlanStep, results map[string]string) error {
	ctx, stop := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() { stop(); workers.Wait() }()
	done := make(chan finishedStep, len(steps))
	running, occupied, held := map[string]bool{}, map[string]bool{}, map[string]bool{}
	rejected := map[string]map[string]bool{}
	busy := map[string]time.Time{}
	var isolated, blocked error
	idle := time.Now()
	// Recovery starts with read-only lookups, even when the worker is busy.
	// Never assign an unknown operation to an alternative device.
	pending := maps.Clone(v.recovery.Pending)
	launch := func(i int, p candidate, req c.Request) {
		st := steps[i]
		// Admit the step and publish its state under the same lock as edits.
		// Operations admitted earlier are drained, including recovered tickets.
		v.mu.Lock()
		if req.OperationID == "" {
			if v.recovery.Edit != nil {
				v.mu.Unlock()
				return
			}
			note := "接手"
			if p.Node != st.Node {
				note = "替代 " + st.Node
			}
			v.markLocked(st.ID, p.Node, "running", note)
		}
		changes, revision := v.requirements(st.ID)
		v.mu.Unlock()
		occupied[p.Node], running[st.ID] = true, true
		work := bridge.TextWork{Revision: revision, Project: v.view.Project, Instruction: st.Check, Feedback: v.recovery.Fixes[st.ID], Changes: changes, Inputs: map[string]string{}}
		for _, dep := range st.Depends {
			work.Inputs[dep] = results[dep]
		}
		if st.Requires != nil {
			work.Requires = *st.Requires
		}
		workers.Go(func() {
			result, err := s.dispatch(ctx, v, st, p, work, req)
			done <- finishedStep{i, p.Node, result, err}
		})
	}
	for i, st := range steps {
		if req, ok := pending[st.ID]; ok {
			launch(i, candidate{Resources: c.Resources{Node: req.To}, grant: req.GrantRef}, req)
		}
	}
	for len(results) < len(steps) {
		if err := ctx.Err(); err != nil {
			return err
		}
		v.mu.Lock()
		editing := v.recovery.Edit != nil
		v.mu.Unlock()
		if editing && len(running) == 0 {
			if isolated != nil {
				return isolated
			}
			return nil
		}
		var ready []int
		for i, st := range steps {
			if editing || running[st.ID] || held[st.ID] || results[st.ID] != "" {
				continue
			}
			if !slices.ContainsFunc(st.Depends, func(dep string) bool { return results[dep] == "" }) {
				ready = append(ready, i)
			}
		}
		if len(ready) > 0 {
			peers := slices.DeleteFunc(s.available(ctx, v.view.ID, v.recovery.Pins), func(p candidate) bool {
				return v.recovery.Grants[p.Node] != p.grant || p.project != v.view.Project
			})
			v.mu.Lock()
			editing = v.recovery.Edit != nil
			v.mu.Unlock()
			if editing {
				continue
			}
			assigned := assignReady(steps, ready, peers, occupied, rejected, busy)
			for _, i := range ready {
				if p, ok := assigned[i]; ok {
					launch(i, p, c.Request{})
				}
			}
			// Recheck availability while independent work is running. Never wait
			// for an unrelated long step before assigning a newly free specialist.
			if len(running) == 0 && len(assigned) > 0 {
				continue // an edit arrived before admission
			}
			if len(assigned) == len(ready) {
				ready = nil
			}
		}
		var wake <-chan time.Time
		if len(running) == 0 {
			if len(ready) == 0 || time.Since(idle) > 5*time.Second {
				if isolated != nil {
					return isolated
				}
				if blocked != nil {
					return blocked
				}
				return errAwaitPeer
			}
		}
		if len(ready) > 0 {
			wake = time.After(750 * time.Millisecond)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wake:
			continue
		case d := <-done:
			id := steps[d.index].ID
			delete(running, id)
			delete(occupied, d.node)
			if !errors.Is(d.err, c.ErrConflict) {
				idle = time.Now()
			}
			if errors.Is(d.err, errCheckpoint) {
				return d.err
			}
			if d.err == nil {
				steps[d.index].Node = d.node
				results[id] = d.result
				v.mark(id, d.node, "completed", "已交付")
			}
			v.mu.Lock()
			if !errors.Is(d.err, errUncertain) && !errors.Is(d.err, errSource) && !errors.Is(d.err, errRevision) {
				delete(v.recovery.Pending, id)
			}
			v.view.Partial = maps.Clone(results)
			saveErr := v.saveLocked()
			v.mu.Unlock()
			if saveErr != nil {
				return saveErr
			}
			if d.err == nil {
				continue
			}
			var collision *pathConflict
			if errors.Is(d.err, errUncertain) || errors.Is(d.err, errSource) || errors.Is(d.err, errRevision) || errors.As(d.err, &collision) {
				held[id] = true
				state := "failed"
				if errors.Is(d.err, errUncertain) {
					state = "uncertain"
					occupied[d.node] = true
				}
				v.mark(id, d.node, state, d.err.Error())
				// Never let a repairable filename conflict mask an invalid
				// delivery and cause it to be dispatched again in a new round.
				if isolated == nil || errors.Is(d.err, errUncertain) ||
					(collision == nil && !errors.Is(isolated, errUncertain)) {
					isolated = fmt.Errorf("%s 的%s：%w", d.node, id, d.err)
				}
				continue
			}
			if rejected[id] == nil {
				rejected[id] = map[string]bool{}
			}
			why := "执行异常，重新匹配"
			if errors.Is(d.err, c.ErrConflict) {
				busy[d.node] = time.Now().Add(time.Second)
				why = "设备繁忙或资源不匹配，重新匹配"
				if time.Since(idle) > 5*time.Second {
					held[id] = true
				}
			} else {
				rejected[id][d.node] = true
				if b, ok := d.err.(workerBlock); ok {
					blocked = fmt.Errorf("%s %s。当前没有可接替的设备。", id, b.Error())
					why = b.Error() + "，重新匹配"
				} else if errors.Is(d.err, c.ErrDenied) {
					why = "授权已变化，重新匹配"
				}
			}
			v.mark(id, d.node, "failed", why)
		}
	}
	return nil
}
