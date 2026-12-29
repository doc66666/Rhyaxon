//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

const floodGoal = `我想给虚构的河谷乐园做一个离线山洪演练回放工具。给定园区的有向道路网、各处避难点和按时间顺序发生的团队登记、取消、道路封闭或恢复的记录。分钟和人数都是整数，同一分钟按输入顺序处理。希望把寻路、安置和复盘报表分成能独立复用的模块，同时能用一个入口把整天的记录放进去得到结果。给一个能直接运行的完整例子、简单的用法说明和你自己设计的自动化测试。

每条路有唯一编号、起点、终点、正整数通行分钟数和若干禁止通行的时间段，时间段含起点不含终点。允许在路口等待，实际走某条路的整段时间不能与禁行区间有交集，可以正好走完时开始禁行。支持给道路临时追加禁行时段，也可恢复指定区间，恢复只消除交集部分。变更只影响之后的决策。请给出实际经过的道路及每段出发和到达分钟。到达时间相同的路线优先路段少的，再按全程道路编号序列字典序。

团队有编号、起点、人数、红色或普通级别、最晚抵达分钟，以及是否需要无障碍。每个避难点有编号、位置、床位数和无障碍标记。整团入住同一处，需无障碍的只能去有条件的点。不能晚于截止时间。优先最早到达的合格避难点，同一时刻能到时选安置后剩余床位最少的，再按避难点编号字典序。起点就在避难点时可以零分钟入住。安置后立即占床，后续路况变化不改已作出的决定。

每次登记、成功取消或道路变化后，按红色优先、同级登记顺序依次尝试所有待安置团队，从当前分钟出发，放不下的队伍可跳过。到达截止分钟仍可以尝试，超过截止才过期。取消可针对等待或已安排的团队，立即释放其占用，已取消或过期不能再取消。每个流水号只处理第一次，失败也占用；成功登记过的团队编号不允许再用。错误流水需有明确原因，不能导致部分更新。保留每笔的安置变动和路线，最后列所有团队状态、各点剩余床位和入住人数、等待与过期人数、撤销人数、拒绝次数，以及仍被安置人员从登记到抵达的人均耗时，按人数加权保留两位小数，无人时为零。输入数据不能被修改。`
const floodExtra = "追加一条演练规则，每处避难点总床位的十分之一向上取整，作为红色团队专用余额。普通团队安置后剩余床位不能低于这个数，红色团队可用全部剩余床位。候补重试也要遵守，复盘中另列各点当前可供普通团队使用的床位数。"

type floodSpec struct {
	name       string
	tags       []string
	cpu, slots int
}

func floodRoles() []floodSpec {
	roles := []floodSpec{
		{"hub", []string{"业务集成", "输入校验", "演练回放"}, 8, 2},
		{"route", []string{"时间窗寻路", "图算法", "道路"}, 12, 2},
		{"lake", []string{"床位", "安置", "候补队列"}, 8, 2},
		{"maple", []string{"道路封闭", "区间合并", "时间窗"}, 6, 1},
		{"tally", []string{"复盘报表", "统计"}, 4, 1},
		{"quartz", []string{"自动化测试", "示例", "用法说明"}, 6, 2},
	}
	var all []string
	for _, r := range roles {
		all = append(all, r.tags...)
	}
	return append(roles, floodSpec{"spring", all, 14, 3}, floodSpec{"brook", all, 4, 1}, floodSpec{"busy", all, 20, 0}, floodSpec{"bare", all, 24, 3})
}
func runFlood(t *testing.T, root string, active func(string) bool, factory func(string) rhyax.Model) planProgress {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	nodes := map[string]*station{}
	gates := map[string]*floodGate{}
	a := &floodAudit{start: time.Now(), reads: map[string]int{}, files: map[string]int{}, grants: map[string]int{}, sent: map[string]int{}}
	add := func(name string, m rhyax.Model) *station {
		gate := newFloodGate(t)
		n := projectStationAt(t, name, m, filepath.Join(root, name), []string{gate.Addr().String()})
		id := n.host.Node
		nodes[id] = n
		gates[id] = gate
		raw := n.link.(*meshLink)
		gate.mu.Lock()
		gate.target = raw.Addr()
		gate.mu.Unlock()
		n.link = &floodLink{n.link, raw, gate, id, a}
		return n
	}
	leader := add("sinan", factory("sinan"))
	viewer := add("console", offline{})
	relay := add("relay", offline{})
	var released atomic.Bool
	roles := floodRoles()
	for _, spec := range roles {
		n := add(spec.name, factory(spec.name))
		if spec.name == "bare" {
			n.tools = []string{"git"}
		}
		n.host.Profile = func() c.Resources {
			p := n.localResources()
			p.CPU = spec.cpu
			p.Slots = min(p.Slots, spec.slots)
			if (spec.name == "spring" || spec.name == "brook") && !released.Load() {
				p.Slots = 0
			}
			return p
		}
	}
	count := 0
	pair := func(one, two *station) {
		if one.link.Pin(two.host.Node) == "" {
			pairPlan(t, one, two)
			count++
		}
	}
	pair(leader, relay)
	reserve := nodes["lab/spring"]
	pair(relay, reserve)
	_, err := reserve.action(ctx, request{Op: "allowIntro", Peer: relay.host.Node, Tags: []string{"应急支援"}})
	mustPlan(t, err)
	result, err := leader.link.lookup(ctx, searchSpec{Kind: "project", Tags: []string{"应急支援"}})
	mustPlan(t, err)
	if len(result.Hints) != 1 || result.Hints[0].Status != "needs_pairing" || result.Hints[0].Node != reserve.host.Node || leader.link.Pin(reserve.host.Node) != "" {
		t.Fatal(result)
	}
	a.event("intro before approval %v", result)
	// Test owner approves pairings and one project grant per worker before starting.
	// No participant list, role assignment or topology is supplied with the goal.
	pair(leader, viewer)
	for i, r := range roles {
		n := nodes["lab/"+r.name]
		pair(leader, n)
		if i > 0 && i < 8 {
			pair(n, nodes["lab/"+roles[i-1].name])
			if i != 5 {
				pair(n, nodes["lab/quartz"])
			}
		}
		if i >= 6 && i < 8 {
			pair(n, nodes["lab/hub"])
		}
		_, err := n.action(ctx, request{Op: "allowProject", Peer: leader.host.Node, Tags: r.tags})
		// A git-only peer stays paired but cannot accept a project grant.
		// Verify admission here, before discovering candidates for the task.
		if r.name == "bare" {
			if !errors.Is(err, c.ErrUnsupported) {
				t.Fatalf("git-only project grant: got %v, want unsupported", err)
			}
			continue
		}
		mustPlan(t, err)
	}
	for _, name := range []string{"archive1", "archive2", "archive3"} {
		pair(relay, add(name, offline{}))
	}
	for _, n := range nodes {
		n.link.maintain(ctx)
	}
	for range 4 {
		leader.link.maintain(ctx)
	}
	a.event("nodes=%d edges=%d possible=%d", len(nodes), count, len(nodes)*(len(nodes)-1)/2)
	var watchers sync.WaitGroup
	for _, s := range nodes {
		watchers.Go(func() { s.watch(ctx) })
	}
	defer func() { stop(); watchers.Wait() }()
	start := time.Now()
	payload, _ := json.Marshal(planInput{Project: true, Discover: true, Goal: floodGoal})
	resultID, err := leader.action(ctx, request{Op: "plan", Payload: payload})
	mustPlan(t, err)
	id := resultID.(string)
	v := leader.plans.get(id)
	defer v.cancel()
	grant, err := leader.action(ctx, request{Op: "sharePlan", Peer: viewer.host.Node, Task: id, Guide: true})
	mustPlan(t, err)
	watch := grant.(bridge.Share)
	a.event("submitted %s in %v", id, time.Since(start))
	clock := time.NewTicker(80 * time.Millisecond)
	defer clock.Stop()
	// The process running this fault injection owns its test budget.
	// A production plan has no implicit deadline.
	deadline := t.Context().Done()
	if end, ok := t.Deadline(); ok {
		guard, stop := context.WithDeadline(t.Context(), end.Add(-5*time.Second))
		defer stop()
		deadline = guard.Done()
	}
	saveRun := func(p planProgress) {
		if p.Phase != "completed" {
			v.mu.Lock()
			files, err := json.Marshal(v.files)
			v.mu.Unlock()
			mustPlan(t, err)
			mustPlan(t, os.WriteFile(filepath.Join(root, "partial.json"), files, 0600))
		}
		raw, err := json.MarshalIndent(p, "", "  ")
		mustPlan(t, err)
		mustPlan(t, os.WriteFile(filepath.Join(root, "result.json"), raw, 0600))
	}
	var old c.Request
	var victim, brief, last string
	var cutAt, shortAt, addedAt time.Time
	var amended, returned, restored bool
	maxParallel := 0

	for {
		select {
		case <-deadline:
			p := v.snapshot()
			saveRun(p)
			t.Fatal("deadline", p.Events)
		case <-clock.C:
			p := v.snapshot()
			state := fmt.Sprint(p.Phase, p.State)
			if state != last {
				last = state
				a.event("progress %s", state)
			}
			maxParallel = max(maxParallel, len(p.Targets))
			if brief != "" && !restored && time.Since(shortAt) > 1350*time.Millisecond {
				gates[brief].cut(false)
				restored = true
				a.event("short reconnect %s after %v", brief, time.Since(shortAt))
			}
			if victim != "" && !returned && slices.ContainsFunc(p.Takeovers, func(m takeover) bool { return m.From == victim && m.Step == old.StepID && !m.Rebalanced }) {
				gates[victim].cut(false)
				returned = true
				v.mu.Lock()
				stale := v.ownsAttemptLocked(old)
				v.mu.Unlock()
				if stale {
					t.Error("retired attempt regained ownership")
				}
				a.event("long reconnect %s after %v stale=%v", victim, time.Since(cutAt), stale)
			}
			if len(p.Targets) == 0 {
				continue
			}
			if !amended {
				view, err := viewer.action(ctx, request{Op: "planGraph", Peer: leader.host.Node, Share: watch})
				mustPlan(t, err)
				g := view.(planProgress)
				for _, st := range g.Steps {
					if g.Targets[st.ID] == "" {
						continue
					}
					edit := bridge.PlanEdit{ID: "reserve-rule", Step: st.ID, Attempt: g.Targets[st.ID], Revision: g.Revision, Kind: "guide", Text: floodExtra}
					body, _ := json.Marshal(edit)
					_, err = viewer.action(ctx, request{Op: "editPlan", Peer: leader.host.Node, Share: watch, ID: id, Payload: body})
					if errors.Is(err, c.ErrConflict) {
						break
					}
					mustPlan(t, err)
					amended = true
					addedAt = time.Now()
					a.event("remote change step=%s at=%v", st.ID, time.Since(start))
					break
				}
				continue
			}
			if victim != "" || time.Since(addedAt) < 250*time.Millisecond {
				continue
			}
			var working []c.PlanStep
			for _, st := range p.Steps {
				if p.Targets[st.ID] != "" && (active == nil || active(st.Node)) {
					working = append(working, st)
				}
			}
			if len(working) < 2 {
				continue
			}
			one, two := working[0], working[1]
			v.mu.Lock()
			old = v.recovery.Pending[one.ID]
			other := v.recovery.Pending[two.ID]
			v.mu.Unlock()
			if old.OperationID == "" || other.OperationID == "" || old.To == other.To {
				continue
			}
			victim, brief = old.To, other.To
			cutAt = time.Now()
			gates[victim].cut(true)
			released.Store(true)
			a.event("long outage %s step=%s parallel=%d active=%d", victim, one.ID, len(p.Targets), len(working))
			shortAt = time.Now()
			gates[brief].cut(true)
			a.event("short outage %s step=%s", brief, two.ID)
		case <-v.done:
			p := v.snapshot()
			saveRun(p)
			a.event("result elapsed=%v phase=%s revision=%d rounds=%d peak=%d folder=%s answer=%s", time.Since(start), p.Phase, p.Revision, p.Round, maxParallel, p.Folder, p.Answer)
			levels := bottomLevels(p.Steps, v.recovery.Effort, nil)
			for _, st := range p.Steps {
				a.event("step %s %s <- %v effort=%d path=%d", st.ID, st.Node, st.Depends, v.recovery.Effort[st.ID], levels[st.ID])
			}
			for _, move := range p.Takeovers {
				a.event("move %+v", move)
			}
			a.mu.Lock()
			a.event("audit assigned=%d direct=%d viaLeader=%d repeatedChunks=%d cacheHits=%d briefs=%d offered=%d outputs=%d repeatedOutput=%d eager=%d probes=%v", a.assignments, a.direct, a.backup, a.repeated, a.reused, a.brief, a.offers, a.output, a.repeatOutput, a.eager, a.grants)
			a.event("temporary dependency bytes=%d", a.temporary)
			if active == nil && (a.temporary != 33 || a.backup != 0) {
				t.Error("expected both unpaired producers to transfer directly")
			}
			if a.eager != 0 || a.repeated > 0 || a.repeatOutput > 0 {
				t.Error("unnecessary file transfer")
			}
			for _, n := range a.sent {
				if n > 1 {
					t.Error("duplicate assignment")
				}
			}
			a.mu.Unlock()
			for k, n := range nodes {
				stats := n.link.localPeers().Stats
				g := gates[k]
				g.mu.Lock()
				opened, dropped := g.accepted, g.dropped
				g.mu.Unlock()
				a.event("node %s incomingTCP=%d dropped=%d stats=%+v", k, opened, dropped, stats)
				if strings.Contains(k, "archive") && (opened != 0 || stats != (networkCounters{})) {
					t.Error("idle archive contacted", k)
				}
			}
			if !amended || p.Revision < 2 || !returned || !restored || !slices.ContainsFunc(p.Takeovers, func(m takeover) bool { return m.From == victim && m.Step == old.StepID && m.Returned != 0 }) {
				t.Error("missing change, outage, takeover or return")
			}
			if p.Phase != "completed" || !v.aligned() || p.Folder == "" || !slices.ContainsFunc(p.Checks, func(x string) bool { return strings.Contains(x, "exit 0") }) {
				t.Fatal("integration not complete", p.Events)
			}
			return p
		}
	}
}
