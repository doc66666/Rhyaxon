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

var errReadLost = errors.New("只读操作的资源已撤权或来源设备已确认离线")

func evidenceGone(st c.PlanStep, peers []candidate) bool {
	for _, p := range peers {
		if p.Node != st.Node {
			continue
		}
		n := st.Requires
		if n.Material != "" {
			return p.Material != n.Material
		}
		for _, d := range p.Devices {
			if d.Online && !d.ViewOnly && (n.Sample != "" && d.Sample == n.Sample || slices.Contains(n.Devices, d.Ref)) {
				return false
			}
		}
	}
	return true
}

func evidenceStep(st c.PlanStep) bool { return st.Requires != nil && st.Requires.Evidence() }

// Do not consume the "missing peer" timeout while a compatible executor
// remains reachable and is explicitly advertising a queue.
func waitingOnAxon(st c.PlanStep, peers []candidate, profile planningProfile, rejected map[string]bool) bool {
	if !slices.ContainsFunc(peers, func(p candidate) bool { return p.Queueable }) {
		return false
	}
	fixed := st.Pinned || profile.Version > 0 || evidenceStep(st)
	wait := false
	for _, p := range planChoices(peers, st, time.Now()) {
		if rejected[p.Node] || fixed && st.Node != p.Node {
			continue
		}
		if !p.Queueable {
			return false
		}
		wait = true
	}
	return wait
}

const availabilityInterval = 750 * time.Millisecond

// Match the whole ready set. A general task can move to a second choice
// when the first device is the only one able to run another ready task.
func assignReady(steps []c.PlanStep, ready []int, peers []candidate, occupied map[string]bool, rejected map[string]map[string]bool, busy map[string]time.Time, profiles map[string]planningProfile) map[int]candidate {
	now := time.Now()
	options := map[int][]candidate{}
	for _, i := range ready {
		st := steps[i]
		for _, p := range eligible(peers, st, now) {
			if (profiles[st.Node].Version > 0 || st.Capability == bridge.ProjectCapability || evidenceStep(st)) && st.Node != p.Node {
				continue // A pinned step needs an explicit reassignment.
			}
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
	// Preserve the spread from the matching pass. Unmatched independent
	// text steps may share a worker when it advertises spare capacity.
	// Projects and hardware reads still require exclusive resources.
	used := map[string]int{}
	exclusive := map[string]bool{}
	for i, p := range choice {
		used[p.Node]++
		exclusive[p.Node] = p.project || evidenceStep(steps[i])
	}
	for _, i := range ready {
		if _, ok := choice[i]; ok || evidenceStep(steps[i]) {
			continue
		}
		for _, p := range options[i] {
			if p.project || exclusive[p.Node] || used[p.Node] >= p.Slots {
				continue
			}
			choice[i] = p
			used[p.Node]++
			break
		}
	}
	return choice
}

// A common predecessor needs to know which interfaces its immediate
// consumers own. Skip transitive consumers, file bodies and node metadata.
func parallelConsumers(steps []c.PlanStep, id string) map[string]string {
	var out map[string]string
	for _, st := range steps {
		if !slices.Contains(st.Depends, id) || slices.ContainsFunc(st.Depends, func(dep string) bool { return dep != id && ancestors(steps, dep)[id] }) {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[st.ID] = clipReport(st.Check)
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// Repair feedback is not a new instruction to perform an external action.
// Match the actual input artifacts (or text-only results) and user revision.
// Never substitute receipts across destinations, plans or changed inputs.
func (v *voyage) actionInputsLocked(st c.PlanStep, results map[string]string) string {
	inputs := make(map[string]string, len(st.Depends))
	for _, dep := range st.Depends {
		if digest := v.view.Deliveries[dep].Digest; digest != "" {
			inputs[dep] = "file:" + digest
		} else {
			inputs[dep] = "text:" + results[dep]
		}
	}
	return stampDesk([]any{v.view.ID, st.ID, st.Node, st.Check, v.view.Required[st.ID], inputs})
}
func (v *voyage) reuseActionLocked(st c.PlanStep, results map[string]string) bool {
	a, ok := v.recovery.Actions[st.ID]
	if !ok || st.Delivery != "action" || a.Result == "" || a.Delivery.Kind != "action" || len(a.Delivery.Checks) == 0 || a.Inputs != v.actionInputsLocked(st, results) {
		return false
	}
	if v.view.Deliveries == nil {
		v.view.Deliveries = map[string]bridge.Delivery{}
	}
	v.view.Deliveries[st.ID] = a.Delivery
	v.view.Applied[st.ID] = v.view.Required[st.ID]
	results[st.ID] = a.Result
	v.view.Partial = maps.Clone(results)
	v.markLocked(st.ID, st.Node, "completed", "输入未变，沿用已核验的执行回执")
	return true
}

func (s *station) executePlan(ctx context.Context, v *voyage, steps []c.PlanStep, results map[string]string, keep *docRepair, watchReturn func(c.Request)) error {
	ctx, stop := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() { stop(); workers.Wait() }()
	done := make(chan finishedStep, len(steps))
	inflight := map[string]int{}
	exclusiveOwner := map[string]bool{}
	running, occupied, held := map[string]bool{}, map[string]bool{}, map[string]bool{}
	rejected := map[string]map[string]bool{}
	busy := map[string]time.Time{}
	var isolated, blocked, failure error
	var issue *projectBlock
	// Recovery starts with read-only lookups, even when the worker is busy.
	// A failed probe may nominate a sandbox attempt for replacement. Keep
	// its original ticket until an eligible peer is actually selected.
	missing := map[string]c.Request{}
	causes := map[string]string{}
	decisions := make(chan assignmentDecision, 1)
	deciding := false
	approved := map[string]assignmentDecision{}
	waiting := map[string]map[string]int{}
	// A load review precedes admission. Unlike an interrupted operation,
	// it permits keeping the originally planned worker.
	loadReview := map[string]bool{}
	// Only ask about an optional split once per queued step. A wait, a
	// failed suggestion or no free specialist keeps the original order.
	considered, splitting := map[string]bool{}, map[string]bool{}
	planned := maps.Clone(v.recovery.PlannedSlots)
	waitingForCapacity := map[string]bool{}
	var admissionErr error
	pending := maps.Clone(v.recovery.Pending)
	launch := func(i int, p candidate, req c.Request) {
		st := steps[i]
		old, replacing := missing[st.ID]
		// Admit the step and publish its state under the same lock as edits.
		// Operations admitted earlier are drained, including recovered tickets.
		v.mu.Lock()
		if req.OperationID == "" {
			if v.holdForEdit() {
				v.mu.Unlock()
				return
			}
			note := "准备派发"
			if p.Node != st.Node {
				note = "替代 " + v.nodeLabelLocked(st.Node)
			}
			if replacing {
				d, ok := approved[st.ID]
				if !ok || d.Node != p.Node || v.view.Required[st.ID] != d.revision || (old.OperationID != "" && !v.ownsAttemptLocked(old)) || (!loadReview[st.ID] && (old.To == p.Node || !v.view.Project && !evidenceStep(st))) {
					v.mu.Unlock()
					admissionErr = errCheckpoint
					return
				}
				delete(v.recovery.Pending, st.ID)
				delete(missing, st.ID)
				delete(causes, st.ID)
				delete(approved, st.ID)
				rebalanced := loadReview[st.ID]
				delete(splitting, st.ID)
				delete(loadReview, st.ID)
				steps[i].Node = p.Node
				if old.To != p.Node {
					v.view.Takeovers = append(v.view.Takeovers, takeover{Step: st.ID, From: old.To, To: p.Node, Revision: v.view.Required[st.ID], Slots: p.Slots, At: time.Now().UnixMilli(), Reason: d.Reason, Rebalanced: rebalanced})
					note = fmt.Sprintf("司南决定接管 %s 的分工，空闲槽位 %d，需求 v%d", old.To, p.Slots, v.view.Required[st.ID])
				} else {
					note = "司南核对负载后保留原分工 " + d.Reason
				}
			}
			delete(planned, st.ID)
			delete(v.recovery.PlannedSlots, st.ID)
			v.markLocked(st.ID, p.Node, "queued", note)
			if replacing {
				if err := v.saveLocked(); err != nil {
					v.mu.Unlock()
					admissionErr = err
					return
				}
			}
		}
		changes, revision := v.requirements(st.ID)
		// A continuation is already decomposed in the new checks. Do not
		// forward the global request to a lookup as a second, conflicting job.
		if evidenceStep(st) {
			changes = nil
			for _, a := range v.view.Changes {
				if a.Action != "continue" && slices.Contains(a.Affected, st.ID) {
					changes = append(changes, a.Text)
				}
			}
		}
		// The planner owns the assignment, not a paraphrase of the user's
		// data. Keep isolated lookups and cross-user scopes unchanged.
		var original, dialogue string
		if !v.view.Project && !v.view.Swarm && v.view.Parent == "" && !evidenceStep(st) && p.Subject == s.host.Owner && (p.Node == s.host.Node || managedOwner(s.host.Owner) && validManagedNode(p.Node, s.host.Owner)) {
			original, dialogue = v.view.Goal, v.deviceDialogueLocked(p.Node)
		}
		v.mu.Unlock()
		inflight[p.Node]++
		if v.view.Project || evidenceStep(st) {
			exclusiveOwner[p.Node] = true
		}
		occupied[p.Node], running[st.ID] = true, true
		work := bridge.TextWork{UserRequest: original, Dialogue: dialogue, Revision: revision, Project: v.view.Project, Instruction: st.Check, Feedback: v.recovery.Fixes[st.ID], Changes: changes, Inputs: map[string]string{}}
		if work.Project {
			work.Consumers = parallelConsumers(steps, st.ID)
		} else if !evidenceStep(st) {
			// A user edit may mention several jobs. Show only the immediate
			// handoff labels, not another executor's prompt, resources or data.
			for _, next := range steps {
				if slices.Contains(next.Depends, st.ID) {
					work.Downstream = append(work.Downstream, next.ID)
				}
			}
		}
		// An isolated lookup consumes no upstream payload. Its dependency
		// edges can still impose an ordering constraint.
		if !evidenceStep(st) {
			for _, dep := range st.Depends {
				work.Inputs[dep] = results[dep]
			}
		}
		if st.Requires != nil {
			work.Requires = *st.Requires
		}
		if replacing && old.OperationID != "" {
			if v.view.Project {
				workers.Go(func() { s.releaseAttempt(ctx, v, old) })
			}
			watchReturn(old)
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
		editing := v.holdForEdit()
		v.mu.Unlock()
		if editing && len(running) == 0 && !deciding {
			if len(missing) > 0 {
				return errUncertain
			}
			if isolated != nil {
				return isolated
			}
			return nil
		}
		var ready []int
		reused := false
		for i, st := range steps {
			if editing || running[st.ID] || held[st.ID] || results[st.ID] != "" {
				continue
			}
			if _, lost := missing[st.ID]; lost && deciding {
				continue
			}
			if v.view.Project && occupied[st.Node] && !splitting[st.ID] && (len(missing) > 0 || considered[st.ID] || v.recovery.Effort[st.ID] < 2) {
				continue
			}
			if !slices.ContainsFunc(st.Depends, func(dep string) bool { return results[dep] == "" }) {
				if st.Delivery == "action" {
					v.mu.Lock()
					hit := !v.holdForEdit() && v.reuseActionLocked(st, results)
					if hit {
						if err := v.saveLocked(); err != nil {
							v.mu.Unlock()
							return err
						}
					}
					v.mu.Unlock()
					if hit {
						reused = true
						continue
					}
				}
				ready = append(ready, i)
			}
		}
		if reused {
			continue
		}
		if len(ready) > 0 {
			if v.view.Project && len(ready) > 1 {
				prioritize(ready, steps, bottomLevels(steps, v.recovery.Effort, results))
			}
			pins := v.candidatePins(missing)
			// A fallback must not issue another query to an owner already
			// checked in this dispatch pass. Never carry load across passes.
			checked := map[string]bool{}
			changedGrant := map[string]bool{}
			var observed []candidate
			fetch := func(nodes map[string]string) []candidate {
				pending := map[string]string{}
				for id, pin := range nodes {
					if !checked[id] {
						pending[id] = pin
						checked[id] = true
					}
				}
				for _, p := range s.availableFor(ctx, v.view.ID, pending, v.view.Project) {
					if v.currentOffer(p) {
						observed = append(observed, v.assignedProfile(p))
					} else if v.view.Project && p.project && p.grant != "" && v.recovery.Grants[p.Node] != "" {
						// An online worker has a new admission window but the
						// plan is pinned to the previous one. Never substitute
						// a new grant or mistake this for a busy slot.
						changedGrant[p.Node] = true
					}
				}
				return observed
			}
			// Refresh just the selected owners when they can all accept work.
			// Ask for alternatives only on contention, loss or a pending takeover.
			var peers []candidate
			owners := map[string]string{}
			preferred := steps
			// After a decision, verify the selected peer against the live
			// grant. A second full-directory sweep adds no information
			// unless this choice has become stale or contested.
			if len(approved) > 0 {
				preferred = slices.Clone(steps)
			}
			for _, i := range ready {
				id := steps[i].ID
				if _, lost := missing[id]; lost {
					d, ok := approved[id]
					if !ok {
						break
					}
					preferred[i].Node = d.Node
				}
				node := preferred[i].Node
				if pin := pins[node]; pin != "" {
					owners[node] = pin
				}
			}
			if len(owners) == len(ready) && len(owners) < len(pins) {
				peers = fetch(owners)
				matches := assignReady(preferred, ready, peers, occupied, rejected, busy, v.recovery.Profiles)
				if slices.ContainsFunc(ready, func(i int) bool {
					id, node := preferred[i].ID, preferred[i].Node
					minSlots := planned[id]
					if d, ok := approved[id]; ok {
						minSlots = d.available[node]
					}
					return matches[i].Node != node || matches[i].Slots < minSlots
				}) {
					peers = nil
				}
			}
			if peers == nil {
				scope := pins
				if v.recovery.Discover {
					var needs []c.PlanStep
					for _, i := range ready {
						needs = append(needs, preferred[i])
					}
					scope = s.projectShortlist(v, pins, needs, false)
					for _, i := range ready {
						id := preferred[i].Node
						if pins[id] != "" {
							scope[id] = pins[id]
						}
					}
				}
				peers = fetch(scope)
			}
			v.mu.Lock()
			editing = v.holdForEdit()
			v.mu.Unlock()
			if editing {
				continue
			}
			var ordinary []int
			for _, i := range ready {
				st := steps[i]
				if _, lost := missing[st.ID]; lost {
					continue
				}
				if waitingOnAxon(st, peers, v.recovery.Profiles[st.Node], rejected[st.ID]) {
					if !waitingForCapacity[st.ID] {
						waitingForCapacity[st.ID] = true
						v.mark(st.ID, st.Node, "queued", "等待空闲 Axon")
					}

					continue
				}
				delete(waitingForCapacity, st.ID)
				if st.Pinned && !occupied[st.Node] && len(eligible(peers, st, time.Now())) == 0 {
					blocked = admissionWait{st.Node, assignedName(v, st.Node) + " 当前无法接单，保留原步骤，未改派"}
					continue
				}
				if evidenceStep(st) && !occupied[st.Node] && evidenceGone(st, peers) {
					missing[st.ID] = c.Request{To: st.Node, StepID: st.ID, TaskID: v.view.ID, Capability: bridge.PlanCapability}
					causes[st.ID] = "原设备已离线、失去授权或不再提供所需资源"
					v.mark(st.ID, st.Node, "recovering", "只读资源不可用，已通知司南")
					continue
				}
				// A drop can matter even when the original peer still has a free
				// slot. Only ask Sinan when a matching, less loaded peer exists.
				if before := planned[st.ID]; !st.Pinned && before > 0 && !occupied[st.Node] {
					current := slices.IndexFunc(peers, func(p candidate) bool { return p.Node == st.Node })
					if current >= 0 && peers[current].Slots < before {
						slots := peers[current].Slots
						_, alternatives := replacementOptions(st, peers, occupied, rejected[st.ID], busy)
						for _, other := range alternatives {
							if other.Slots <= slots {
								continue
							}
							loadReview[st.ID] = true
							missing[st.ID] = c.Request{To: st.Node, StepID: st.ID, TaskID: v.view.ID, Capability: bridge.PlanCapability}
							causes[st.ID] = fmt.Sprintf("派发前原节点空闲槽位从 %d 降为 %d，请按实时条件确认分工", before, slots)
							v.mark(st.ID, st.Node, "recovering", causes[st.ID])
							break
						}
						if loadReview[st.ID] {
							continue
						}
					}
				}
				if v.view.Project && !occupied[st.Node] && !slices.ContainsFunc(peers, func(p candidate) bool { return p.Node == st.Node }) {
					// Planned but never admitted. A prior loss may have retired this peer.
					req := c.Request{To: st.Node, StepID: st.ID, TaskID: v.view.ID, Capability: bridge.ProjectCapability}
					if changedGrant[st.Node] || pins[st.Node] == "" || s.offlineProjectPeer(ctx, v, req) {
						missing[st.ID] = req
						causes[st.ID] = "原定设备在接单前离线或已退出本计划"
						if changedGrant[st.Node] {
							causes[st.ID] = "原设备在线，但本计划的执行许可已失效"
						}
						v.mark(st.ID, st.Node, "recovering", "原定设备不可用，已通知司南")
						continue
					}
				}
				ordinary = append(ordinary, i)
			}
			locks := occupied
			if !v.view.Project && !slices.ContainsFunc(ordinary, func(i int) bool { return evidenceStep(steps[i]) }) {
				locks = exclusiveOwner
			}
			assigned := assignReady(steps, ordinary, peers, locks, rejected, busy, v.recovery.Profiles)
			for _, i := range ordinary {
				if p, ok := assigned[i]; ok {
					launch(i, p, c.Request{})
				}
			}
			// Launch the critical branch first. Only the planner can trade
			// warm state for parallelism, and actual losses take precedence.
			if v.view.Project && !deciding && len(missing) == 0 {
				for _, i := range ordinary {
					st := steps[i]
					if running[st.ID] || !occupied[st.Node] || considered[st.ID] || v.recovery.Effort[st.ID] < 2 {
						continue
					}
					considered[st.ID] = true
					if _, free := replacementOptions(st, peers, occupied, rejected[st.ID], busy); len(free) == 0 {
						continue
					}
					splitting[st.ID], loadReview[st.ID] = true, true
					missing[st.ID] = c.Request{To: st.Node, StepID: st.ID, TaskID: v.view.ID, Capability: bridge.PlanCapability}
					causes[st.ID] = "原设备正在执行另一分支，当前步骤尚未派发。"
					break
				}
			}
			// Never match an interrupted step through the generic scheduler.
			// The same planning lane serializes decisions while peers keep running.
			for _, i := range ready {
				st := steps[i]
				if _, lost := missing[st.ID]; !lost || deciding {
					continue
				}
				if st.Pinned {
					blocked = waitReason(assignedName(v, st.Node) + " 正在等待原设备恢复接单，未改派")
					continue
				}
				match := st
				if loadReview[st.ID] {
					match.Node = "" // no retired owner, all authorized peers may compete
				}
				devices, valid := replacementOptions(match, peers, occupied, rejected[st.ID], busy)
				if d, ok := approved[st.ID]; ok {
					p, ok := valid[d.Node]
					stale := (!v.view.Project || v.recovery.Discover) && p.Slots < d.available[d.Node] && slices.ContainsFunc(devices, func(x deviceStatus) bool { return x.Eligible && x.Slots > p.Slots })
					if ok && !stale {
						launch(i, p, c.Request{})
						assigned[i] = p
						continue
					}
					delete(approved, st.ID)
					v.mark(st.ID, st.Node, "recovering", "接手设备状态变化，重新通知司南")
				}
				// Notify immediately even with no candidate. After an explicit
				// wait, only a new eligible set or load change warrants another call.
				if prior, ok := waiting[st.ID]; ok && maps.Equal(prior, availableSlots(devices)) {
					continue
				}
				delete(waiting, st.ID)
				deciding = true
				cause := causes[st.ID]
				workers.Go(func() { decisions <- v.reassign(ctx, i, st, devices, cause) })
			}
			if admissionErr != nil {
				return admissionErr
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
		if len(running) == 0 && !deciding {
			// Keep waiting while a compatible executor has a queue, or
			// a recent admission conflict is still backing off. Missing
			// authority and failed jobs have their own explicit outcomes.
			retry := false
			for _, i := range ready {
				if waitingForCapacity[steps[i].ID] {
					retry = true
				}
			}
			for _, until := range busy {
				if time.Now().Before(until) {
					retry = true
				}
			}
			if len(ready) == 0 || !retry {
				if len(missing) > 0 {
					if blocked != nil {
						return blocked
					}
					return errAwaitPeer
				}
				if isolated != nil {
					return isolated
				}
				if issue != nil {
					return issue
				}
				if failure != nil {
					return failure
				}
				if blocked != nil {
					return blocked
				}
				return errAwaitPeer
			}
		}
		if len(ready) > 0 {
			wake = time.After(availabilityInterval)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wake:
			continue
		case decision := <-decisions:
			deciding = false
			id := steps[decision.index].ID

			if splitting[id] && (decision.err != nil || decision.Wait || decision.Node == "") {
				delete(splitting, id)
				delete(loadReview, id)
				delete(missing, id)
				delete(causes, id)
				continue
			}
			if decision.err != nil || decision.Wait || decision.Node == "" || decision.Node == missing[id].To && !loadReview[id] {
				if decision.Wait && decision.err == nil {
					waiting[id] = decision.available
				} else {
					held[id] = true
				}
				why := "司南暂未选定接手设备"
				if decision.Wait && decision.Reason != "" {
					why += "，" + decision.Reason
				}
				v.mark(id, missing[id].To, "recovering", why)
				blocked = fmt.Errorf("%s %s，%w", id, why, errAwaitPeer)
			} else {
				approved[id] = decision
			}
		case d := <-done:
			id := steps[d.index].ID
			delete(running, id)
			inflight[d.node]--
			if inflight[d.node] == 0 {
				delete(occupied, d.node)
				delete(exclusiveOwner, d.node)
			}

			if errors.Is(d.err, errCheckpoint) {
				return d.err
			}
			if errors.Is(d.err, errProjectLost) || errors.Is(d.err, errLeaseEnded) || errors.Is(d.err, errReadLost) {
				v.mu.Lock()
				old, ok := v.recovery.Pending[id]
				if !ok || old.To != d.node || (!v.view.Project && !evidenceStep(steps[d.index])) {
					v.mu.Unlock()
					return errUncertain
				}
				missing[id] = old
				causes[id] = d.err.Error()
				v.markLocked(id, d.node, "recovering", "原执行权已失效，已通知司南决定接手设备")
				v.mu.Unlock()
				continue
			}
			if d.err == nil {
				steps[d.index].Node = d.node
				results[id] = d.result
				failure = nil
				v.mark(id, d.node, "completed", "已交付")
			}
			v.mu.Lock()
			if !errors.Is(d.err, errUncertain) && !errors.Is(d.err, errSource) && !errors.Is(d.err, errRevision) {
				delete(v.recovery.Pending, id)
			}
			if st := steps[d.index]; d.err == nil && st.Delivery == "action" {
				if v.recovery.Actions == nil {
					v.recovery.Actions = map[string]actionReceipt{}
				}
				v.recovery.Actions[id] = actionReceipt{Inputs: v.actionInputsLocked(st, results), Result: d.result, Delivery: v.view.Deliveries[id]}
			}
			if d.err == nil && keep != nil && id == keep.owner {
				keep.restore(v, results)
				keep = nil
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
			if errors.Is(d.err, errAwaitPeer) || errors.Is(d.err, errAttemptEnded) {
				held[id] = true
				v.mark(id, d.node, "blocked", d.err.Error())
				if isolated == nil {
					isolated = d.err
				}
				continue
			}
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
					isolated = fmt.Errorf("%s 的%s：%w", v.nodeLabel(d.node), id, d.err)
				}
				continue
			}
			// A missing business contract is shared by every alternative
			// executor. Let the coordinator resolve the owner, not the scheduler.
			if b, ok := d.err.(workerBlock); ok {
				if issue == nil {
					issue = &projectBlock{Step: id, Reason: b.reason}
				}
				held[id] = true
				v.mark(id, d.node, "failed", b.Error()+"，交给司南处理")
				continue
			}
			// A definitive project rejection or terminal worker error may
			// change the owner only through the same coordinator decision.
			if (v.view.Project || evidenceStep(steps[d.index])) && !errors.Is(d.err, c.ErrConflict) {
				if rejected[id] == nil {
					rejected[id] = map[string]bool{}
				}
				rejected[id][d.node] = true
				missing[id] = c.Request{TaskID: v.view.ID, To: d.node, StepID: id, Capability: steps[d.index].Capability}
				causes[id] = "原设备拒绝接单或报告执行失败"
				if errors.Is(d.err, c.ErrDenied) {
					causes[id] = "该资源授权已失效"
				} else if errors.Is(d.err, c.ErrOffline) {
					causes[id] = "资源已离线"
				}
				v.mark(id, d.node, "recovering", "当前设备无法执行，已通知司南")
				continue
			}
			if rejected[id] == nil {
				rejected[id] = map[string]bool{}
			}
			why := "执行异常，重新匹配"
			if errors.Is(d.err, c.ErrConflict) {
				busy[d.node] = time.Now().Add(time.Second)
				why = "设备繁忙或资源不匹配，重新匹配"
				v.mark(id, d.node, "queued", why)
				continue
			} else {
				rejected[id][d.node] = true
				if errors.Is(d.err, c.ErrDenied) {
					why = "授权已变化，重新匹配"
				}
				failure = fmt.Errorf("%s 的步骤 %s 无法执行（%v）：%w", d.node, id, d.err, errAttemptEnded)
			}
			v.mark(id, d.node, "failed", why)
		}
	}
	return nil
}
