//go:build mesh && plantrial

package main

import (
	"crypto/rand"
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

const theatreGoal = `我们有几家小剧场，希望做一个可以在本地反复回放的多场次售票和日结工具。输入是各演出场次的初始座位票价和按发生顺序排列的购票、退票、取消候补流水。每场开始时座位全空，每排给一串整数分票价，0 是过道，同场各排长度可能不同。排和座从 1 开始，过道也占位置。

购票有场次、订单号、人数和一张整单抵扣券。必须在同排坐在一起，不能隔过道。选择整组原价最低的空位，价格相同时选座位组中心最靠近所在排中点的一组，再按排号、起始座号升序。没有符合条件的座位就进入该场候补，不收钱。抵扣不能超过原价，按座位原价占比分摊到分，先取整再按小数余数降序补分，余数相同座号小的优先。所有金额用整数分。

支持按场次、原订单和一组具体座位部分退票，按每张票当初的实付金额退款。请求里的座位只要有一个重复、已退或不属于该订单，整笔拒绝。每次退票成功后，立刻按入队顺序扫描该场候补，能连坐的自动成交，沿用原券；暂时放不下的大单可以跳过，没转正的保留原顺序。可以取消仍在候补的订单。不能退候补，不能取消已成交的订单。所有操作限本场，找不到的订单拒绝。

同场每个流水号只认第一次，失败也占号。订单号在本场一旦成交或入队就不能再用于购票，全部退完、取消候补后也一样。不同场次可以重名。拒绝不改变其他业务状态。每笔流水要给出受理结果或拒绝原因，能查到每次成交的座位、原价、抵扣和实付，逐笔退款及该笔促成的候补成交。日结能查各场剩余空位和排队顺序，按场次及全场汇总累计成交原价、抵扣、实收票款、退款、净收、拒绝笔数及候补转正订单数。实收票款按成交时统计，退款单列。不能修改输入。给我一个可导入的入口、可跑的样例和你自己设计的自动化测试。`
const theatreAmend = "活动规则改了，单笔订单最多只能抵扣该笔原价的八成，不足一分的部分舍去，候补转正也遵守这个上限。"

const chargeGoal = `我们运营几个电动车充电站，想把一天的预约、充电和对账做成可以离线反复回放的小工具。每站有若干充电桩，每桩有编号、每分钟电量（整数瓦时）、一组维修时段。时段用一天内起止分钟表示，左闭右开。站内有全日连续覆盖的分时电价（整数分/千瓦时）以及超时占位费（每分钟整数分）。

按业务发生顺序读取预约、撤销和结算流水。预约带站、订单号、最早开始、最晚结束、目标电量。为每个桩计算达到目标电量所需的完整分钟数，最后一分钟只充到目标，不能跨越维修或与已占用时段相交。选择可行方案中最早结束的，若相同比较该方案实际电费，再按桩号字典序。没有可行方案就拒绝。撤销只能针对未结算的有效预约，释放该时段。

结算给出实际离开分钟，必须晚于预约开始，不超过当天结束。自预约开始每分钟充电，达到目标就停，可提前离开，电费按每分钟实际电量和所在档电价累加，整单最后四舍五入到分，不逐分钟取整。晚于预约结束离开的时间计占位费。如超时与同桩另一订单或维修时段冲突则整笔拒绝，原预约保持有效。结算后该桩只保留从预约开始到实际离开的占用，空出时间可再预约。

每个站流水号首次处理后即占用，拒绝也算。订单号在站内成功预约过就不得再次使用。拒绝不影响已有业务。逐笔列出成功详情或失败原因，日结按站和全网汇总有效未结算单数、结算电量、电费、占位费、实收、撤销数、拒绝数，并能查各桩按时间排序的占用。所有金额用整数分，输入不可修改。给我可导入的入口、可跑样例和你设计的自动化测试。`
const chargeAmend = "调整超时收费政策，每单前 7 分钟超时免占位费，超过 7 分钟只收超出部分，免费时段也必须算实际占用并检查冲突。"

const partsGoal = `我们是多仓的维修备件中心，想做一个可以在本机回放的领料、退料和盘点工具。给定各仓初始批次，每批有仓号、料号、批号、件数、单件成本分和到期日，同仓批号唯一。再给定按日期非降序排列的业务流水，日期是正整数天。过期批次不能领，到期当天可用。每仓各料号有安全库存下限。

领料单含仓号、单号、多行料号和数量。合并重复料号后按先到期先出、同日按批号字典序分配，分配后每种料的可用库存都不能低于安全下限。任一行不满足整单进入本仓等待队列，不允许部分扣减。可取消等待单。补货是一个新批次，到期日在当前日之前或批号已用过都要拒绝。允许按已发单的料号和数量部分退料，按该料当初实际分配的逆序还到原批次，沿用原成本，已过期的也允许退回但不能再发。超过未退数量整笔拒绝。

每次成功补货或退料后按入队顺序扫描本仓等待队列，能满足的立即发料，暂时不行的可以跳过，未发的保留相对顺序。每个仓的流水号第一次处理就占用，失败也占用。成功领料或入队后单号不能重复使用，全部退完或取消后也一样。不同仓可重名。拒绝不能改变其他状态。每笔流水给出结果或拒绝原因、实际涉及的批次、件数、成本和本次促成的等待单发料。最后一天按仓和料号盘点可用与过期数量及库存成本，列出等待顺序，按仓和全局汇总发料成本、退料成本、净成本、等待转正数、拒绝数。输入保持不变，需要可导入入口、可运行示例和你设计的自动化测试。`
const partsAmend = "新增一条业务规则，等待单入队当天算第 1 天，到第 4 天开始自动失效。处理当天第一笔流水前所有仓都要清掉到期等待单，并按仓和全局单列失效数，失效单号也不能复用。"

// No plan or fixture is injected. The test waits for overlapping provider
// calls on different peers before the shutdown or network partition.
func TestLiveTheatreFailover(t *testing.T) {
	if os.Getenv("RHYAX_THEATRE_TRIAL") != "1" || os.Getenv("RHYAX_NAV_TRIAL") != "openai" {
		t.Skip("explicit opt-in required")
	}
	key := os.Getenv("RHYAX_API_KEY")
	os.Unsetenv("RHYAX_API_KEY")
	if key == "" {
		t.Fatal("missing provider key")
	}
	scenario := os.Getenv("RHYAX_FAILOVER_SCENARIO")
	goal, amend := theatreGoal, theatreAmend
	effort := "low"
	switch scenario {
	case "", "theatre":
		scenario = "theatre"
	case "studio":
		goal, amend, effort = studioGoal, studioAmend, "high"
	case "charge":
		goal, amend = chargeGoal, chargeAmend
	case "parts":
		goal, amend = partsGoal, partsAmend
	default:
		t.Fatal("unknown scenario")
	}
	root, err := filepath.Abs(filepath.Join(".local", scenario+"-"+rand.Text()[:9]))
	mustPlan(t, err)
	fmt.Printf("root=%s\n", root)
	var mu sync.Mutex
	var requests, reported, input, output, cached int
	var start time.Time
	var coordinator *station
	inflight := map[string]time.Time{}
	newNode := func(name string) *station {
		m, err := rhyax.NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", key)
		mustPlan(t, err)
		m.UseResponses(true)
		mustPlan(t, m.Configure("", effort, false))
		m.ObservePlanTrial(func(b []byte) func(rhyax.PlanTrialReceipt) {
			mu.Lock()
			defer mu.Unlock()
			// A failed review must not destroy the only inspectable version of
			// a sandbox-tested project. Keep a test-only data snapshot, never
			// publish it as an approved delivery or include it in a provider call.
			if name == "sinan" && coordinator != nil {
				latest, nameStage := -1, ""
				for _, stage := range []string{"navigator", "reschedule", "reconcile"} {
					if pos := strings.LastIndex(string(b), `\"stage\":\"`+stage+`\"`); pos > latest {
						latest, nameStage = pos, stage
					}
				}
				fmt.Printf("boss_call=%d stage=%s ms=%d\n", requests+1, nameStage, time.Since(start).Milliseconds())
				for _, p := range coordinator.plans.list() {
					if p.Phase != "review" || len(p.Checks) == 0 {
						continue
					}
					v := coordinator.plans.get(p.ID)
					if files, err := v.collect(""); err == nil && len(files) > 0 {
						body, err := json.Marshal(files)
						path := filepath.Join(root, fmt.Sprintf("review-%d.json", p.Round))
						if err == nil {
							err = os.WriteFile(path, body, 0600)
						}
						if err != nil {
							t.Error(err)
						}
					}
				}
			}
			requests++
			if scenario == "studio" {
				var meta struct {
					Reasoning struct {
						Effort string `json:"effort"`
					} `json:"reasoning"`
				}
				_ = json.Unmarshal(b, &meta)
				fmt.Printf("effort %d %s %s\n", requests, name, meta.Reasoning.Effort)
			}
			inflight["lab/"+name] = time.Now()
			n, ms := requests, time.Since(start).Milliseconds()
			return func(r rhyax.PlanTrialReceipt) {
				mu.Lock()
				defer mu.Unlock()
				delete(inflight, "lab/"+name)
				hit := 0
				if r.Usage.InputDetails.Cached != nil {
					hit = *r.Usage.InputDetails.Cached
				}
				if r.Usage.Input > 0 {
					reported++
				}
				input += r.Usage.Input
				output += r.Usage.Output
				cached += hit
				fmt.Printf("usage %d %s %d %d %d %s %d %d %d\n", n, name, ms, r.Elapsed, r.HTTP, r.Finish, r.Usage.Input, r.Usage.Output, hit)
			}
		}, nil)
		return projectStation(t, name, m, filepath.Join(root, name))
	}
	leader := newNode("sinan")
	coordinator = leader
	viewer := planNode(t, "console", offline{})
	pairPlan(t, leader, viewer)
	nodes := []*station{leader, viewer}

	var freed atomic.Bool
	roles := []struct {
		name string
		tags []string
	}{
		{"reed", []string{"票务交易", "业务集成"}},
		{"cedar", []string{"连座选座", "座位管理"}},
		{"tide", []string{"票价分摊", "退款"}},
		{"pine", []string{"日结对账", "经营汇总"}},
		{"pier", []string{"候补队列", "订单状态"}},
		{"iris", []string{"自动化测试", "使用示例"}},
	}
	switch scenario {
	case "studio":
		for i, tags := range [][]string{{"播客制作", "业务集成"}, {"剪辑区间", "时间映射"}, {"字幕排版", "转写清洗"}, {"章节定位", "检索索引"}, {"素材解析", "敏感信息处理"}, {"自动化测试", "使用示例"}} {
			roles[i].tags = tags
		}
	case "charge":
		for i, tags := range [][]string{{"充电业务", "业务集成"}, {"预约排程", "冲突检查"}, {"分时计费", "电费结算"}, {"日结对账", "经营汇总"}, {"订单状态", "撤销结算"}} {
			roles[i].tags = tags
		}
	case "parts":
		for i, tags := range [][]string{{"备件管理", "业务集成"}, {"批次分配", "库存管理"}, {"退料成本", "成本核算"}, {"盘点对账", "经营汇总"}, {"等待队列", "订单状态"}} {
			roles[i].tags = tags
		}
	}
	var tags []string
	for _, role := range roles {
		tags = append(tags, role.tags...)
	}
	for _, name := range []string{"ash", "willow", "full", "bare"} {
		roles = append(roles, struct {
			name string
			tags []string
		}{name, tags})
	}
	var ids []string
	workers := map[string]*station{}
	for _, role := range roles {
		var node *station
		name := role.name
		if name == "full" || name == "bare" {
			node = planNode(t, name, modelFunc(hold))
			if name == "full" {
				blockSlots(t, node)
			} else {
				node.tools = []string{"git"}
			}
		} else {
			node = newNode(name)
			for _, w := range workers {
				pairPlan(t, w, node)
			}
			workers[node.host.Node] = node
			if name == "ash" || name == "willow" {
				// Both are authorized before the plan. Model local load clearing
				// independently of the coordinator, not a scheduler override.
				node.host.Profile = func() c.Resources {
					p := node.localResources()
					if !freed.Load() {
						p.Slots = 0
					} else if name == "ash" {
						p.Slots = min(p.Slots, 1)
					}
					return p
				}
			}
		}
		grantProject(t, leader, node, role.tags...)
		ids = append(ids, node.host.Node)
		nodes = append(nodes, node)
		p := node.host.Profile()
		fmt.Printf("resource %s slots=%d tools=%v tags=%v\n", p.Node, p.Slots, p.Tools, role.tags)
	}
	m := &traffic{}
	for _, node := range nodes {
		m.attach(node)
	}
	start = time.Now()
	m.start = start
	id, err := leader.startPlan(planInput{Project: true, Goal: goal, Peers: ids})
	mustPlan(t, err)
	v := leader.plans.get(id)
	defer func() {
		v.mu.Lock()
		cancel := v.cancel
		v.mu.Unlock()
		cancel()
	}()
	watch, err := leader.action(t.Context(), request{Op: "sharePlan", Task: id, Peer: viewer.host.Node, Guide: true})
	mustPlan(t, err)
	var amended, returned bool
	var victim, step string
	if scenario == "studio" {
		runStudio(t, leader, viewer, v, watch.(bridge.Share), start)
	} else {

		var last string
		var old c.Request
		ticker := time.NewTicker(125 * time.Millisecond)
		defer ticker.Stop()
		for done := false; !done; {
			select {
			case <-v.done:
				done = true
			case <-ticker.C:
				p := v.snapshot()
				state := fmt.Sprint(p.Phase, p.State)
				if state != last {
					fmt.Printf("progress %d %s\n", time.Since(start).Milliseconds(), state)
					last = state
				}
				if victim != "" && scenario != "theatre" && !returned && len(p.Takeovers) > 0 && p.Targets[step] != "" {
					m.mu.Lock()
					m.until = time.Time{}
					m.record(trafficEvent{Kind: "reconnect", From: victim, Step: step})
					m.mu.Unlock()
					returned = true
					r, e := leader.link.Query(t.Context(), leader.host.OwnerFor(id), old.Operation())
					v.mu.Lock()
					current := v.recovery.Pending[step]
					stale := v.ownsAttemptLocked(old)
					v.mu.Unlock()
					denied := leader.guidePlan(t.Context(), id, step, victim, old.AttemptID, "stale")
					fmt.Printf("reconnect_ms=%d step=%s old=%s/%s stale=%v guide=%v new=%s changed=%t\n", time.Since(start).Milliseconds(), step, r.Status, r.Code, stale, denied, current.To, current.AttemptID != old.AttemptID)
					if e != nil || scenario == "parts" && r.Status != c.Committed || scenario == "charge" && (r.Status != c.Cancelled || r.Code != bridge.LeaseExpired) || stale || !errors.Is(denied, c.ErrConflict) || current.To == victim || current.AttemptID == old.AttemptID {
						t.Error("old owner re-entered", e)
					}
				}
				if len(p.Targets) == 0 || victim != "" {
					continue
				}
				if !amended {
					graph, err := viewer.action(t.Context(), request{Op: "planGraph", Peer: leader.host.Node, Share: watch.(bridge.Share)})
					mustPlan(t, err)
					g := graph.(planProgress)
					for _, st := range g.Steps {
						attempt := g.Targets[st.ID]
						if attempt == "" {
							continue
						}
						if len(st.Depends) == 0 && len(g.Targets) > 1 && st.Node != "lab/tide" && !strings.Contains(st.Check, "优惠") {
							continue
						}
						mu.Lock()
						since, active := inflight[st.Node]
						mu.Unlock()
						if !active || time.Since(since) < 700*time.Millisecond {
							continue
						}
						edit := bridge.PlanEdit{ID: rand.Text(), Step: st.ID, Attempt: attempt, Revision: g.Revision, Kind: "guide", Text: amend}
						body, _ := json.Marshal(edit)
						_, err = viewer.action(t.Context(), request{Op: "editPlan", ID: id, Peer: leader.host.Node, Share: watch.(bridge.Share), Payload: body})
						fmt.Printf("amend_ms=%d step=%s err=%v text=%s\n", time.Since(start).Milliseconds(), st.ID, err, amend)
						mustPlan(t, err)
						amended = true
						break
					}
					continue
				}
				var live []c.PlanStep
				mu.Lock()
				for _, st := range p.Steps {
					if since, ok := inflight[st.Node]; ok && p.Targets[st.ID] != "" && time.Since(since) > 450*time.Millisecond {
						live = append(live, st)
					}
				}
				mu.Unlock()
				if len(live) < 2 {
					continue
				}
				target := live[0]
				for _, st := range live {
					if scenario == "theatre" && st.Node == "lab/tide" || scenario == "charge" && st.Node == "lab/cedar" || scenario == "parts" && st.Node == "lab/pier" {
						target = st
						break
					}
				}
				victim, step = target.Node, target.ID
				var active []string
				for _, st := range live {
					active = append(active, st.Node)
				}
				fmt.Printf("armed_ms=%d node=%s step=%s overlapping=%v\n", time.Since(start).Milliseconds(), victim, step, active)
				v.mu.Lock()
				old = v.recovery.Pending[step]
				v.mu.Unlock()
				if scenario == "parts" {
					// Lose the final receipt only after the worker has finished, then
					// return that committed receipt while another owner is active.
					m.mu.Lock()
					m.cutOnCommit = old.OperationID
					m.mu.Unlock()
					for {
						m.mu.Lock()
						cut := m.cutOnCommit == ""
						m.mu.Unlock()
						if cut {
							break
						}
						select {
						case <-time.After(25 * time.Millisecond):
						case <-v.done:
							t.Fatal("commit loss did not fire", v.snapshot().Answer)
						}
					}
				}
				fmt.Printf("cut_ms=%d node=%s step=%s overlapping=%v\n", time.Since(start).Milliseconds(), victim, step, active)
				if scenario == "theatre" {
					stopProjectNode(t, workers[victim], leader.host.Node)
				} else if scenario == "charge" {
					m.mu.Lock()
					m.offline, m.until = victim, time.Now().Add(12*time.Minute)
					m.record(trafficEvent{Kind: "disconnect", From: victim, Step: step})
					m.mu.Unlock()
				}
				freed.Store(true)
				fmt.Printf("offline_ms=%d ash=%d willow=%d\n", time.Since(start).Milliseconds(), workers["lab/ash"].host.Profile().Slots, workers["lab/willow"].host.Profile().Slots)
			}
		}
	}
	p := v.snapshot()
	b, _ := json.Marshal(p)
	fmt.Printf("plan=%s\n", b)
	m.mu.Lock()
	raw, _ := json.Marshal(m.events)
	fmt.Printf("flow=%s\n", raw)
	for _, e := range m.events {
		if e.Kind == "eager" || e.Kind == "assignment" && (e.To == "lab/full" || e.To == "lab/bare") {
			t.Error(e)
		}
	}
	m.mu.Unlock()
	mu.Lock()
	fmt.Printf("result active_ms=%d requests=%d reported=%d input=%d output=%d cached=%d folder=%s\n", time.Since(start).Milliseconds(), requests, reported, input, output, cached, p.Folder)
	mu.Unlock()
	if scenario == "studio" {
		if p.Phase != "completed" || p.Folder == "" || !v.aligned() {
			t.Fatal("studio not integrated", p.Answer)
		}
		if len(p.Changes) != 2 || p.Revision != 3 || p.Changes[0].Action != "redo" ||
			p.Changes[1].Action != "continue" || !slices.ContainsFunc(p.Checks, func(x string) bool { return strings.Contains(x, "exit 0") }) {
			t.Fatal("studio needs both remote edits and a successful integration check")
		}
		return
	}
	if scenario != "theatre" && (!returned || len(p.Takeovers) == 0 || p.Takeovers[0].Returned == 0) {
		t.Error("return reconciliation missing")
	}
	if victim == "" || !amended || len(p.Changes) != 1 || p.Revision != 2 {
		t.Error("fault or edit not exercised")
	}
	if len(p.Takeovers) == 0 || p.Takeovers[0].From != victim || p.Takeovers[0].Step != step || p.Takeovers[0].To == victim || p.Takeovers[0].To == "lab/bare" || p.Takeovers[0].To == "lab/full" {
		t.Error("unexpected takeover", p.Takeovers)
	}
	if p.Phase != "completed" || p.Folder == "" || !v.aligned() || !slices.ContainsFunc(p.Checks, func(x string) bool { return strings.Contains(x, "exit 0") }) {
		t.Fatal("not integrated", p.Answer)
	}
}
