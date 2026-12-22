//go:build mesh && plantrial

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

const harvestGoal = `我们给多家社区团购门店做生鲜日结。请交付一个可在本地使用的日结工具，输入是营业日期、各门店的期初批次库存和当天按顺序发生的销售及退款流水，金额用整数分。每批有商品编号、批号、到期日和数量。每笔销售有门店、订单号、多行商品（商品编号不重复，含单价和件数）以及一张订单抵扣券。每笔退款指定门店、原订单、商品编号和本次退货件数。
同店同一流水号只处理第一次，失败也算，跨店互不影响。同店不能重复成交同一订单。到期当天仍能卖，先扣最早到期的批次，同日按批号升序。任意商品不足整单拒绝，不能影响后续订单。优惠最多抵到零，按行原价占比分摊到分，先取整，剩余按小数余数从大到小分，同余按商品编号升序。每单优惠后未满5000分加收600分配送费，否则免配送。
支持分次退货。单行累计应退金额为该行实付乘累计退货件数除以原件数，向下取整，本次退差额。库存按该行原先扣批次的逆序退回，整单全退时才退还实收配送费。超退、找不到订单或商品都拒绝且不改账。
要能查到每笔流水处理结果和拒绝原因、每笔成交各行分摊和批次去向、每笔退款金额和退回批次、各店与全场的成交原价、优惠、实收配送费、退款总额和净收，以及所有批次期末数量（包括过期和零库存）。日结能重复回放，不能改动原始数据。提供可导入的入口、可运行样例和自行设计的自动化测试。`

// Reload the observed graph and blocker, never a synthetic topology or
// model-written source. All workers use fresh grants and execute for real.
func retryHarvest(t *testing.T, s *station, peers []string, archive string) string {
	t.Helper()
	raw, err := os.ReadFile(archive)
	mustPlan(t, err)
	var old planProgress
	for _, line := range strings.Split(string(raw), "\n") {
		if text, ok := strings.CutPrefix(line, "plan="); ok {
			mustPlan(t, json.Unmarshal([]byte(text), &old))
		}
	}
	if old.Goal != harvestGoal || old.Phase != "blocked" || old.Revision != 1 || !old.Project || len(old.Steps) == 0 || len(old.Steps) > 8 {
		t.Fatal("expected first blocked harvest record")
	}
	block := &projectBlock{Reason: old.Answer}
	for _, st := range old.Steps {
		if old.State[st.ID] == "failed" && strings.Contains(old.Answer, st.ID) {
			block.Step = st.ID
		}
	}
	if block.Step == "" {
		t.Fatal("no identified blocker")
	}
	pins := map[string]string{}
	for _, peer := range peers {
		pins[peer] = s.link.Pin(peer)
	}
	grants := map[string]string{}
	id := "S-" + rand.Text()
	roster := s.available(t.Context(), id, pins)
	var visible []c.VisiblePeer
	for _, p := range roster {
		if !p.project {
			continue
		}
		grants[p.Node] = p.grant
		visible = append(visible, c.VisiblePeer{Node: p.Node, Online: true, Capabilities: []c.Capability{{Name: bridge.ProjectCapability, Online: true}}})
	}
	mustPlan(t, bridge.ValidatePlan(c.AssignmentPlan{TaskID: id, Version: 1, Boss: s.host.Node, Mode: c.Plan, Steps: old.Steps}, c.Flow{Snapshot: c.Snapshot{TaskID: id}}, s.host.Node, visible, time.Now()))
	p := planProgress{ID: id, Phase: "blocked", Goal: old.Goal, Steps: old.Steps, Round: 1, Project: true, Revision: 1, Resumable: true, State: map[string]string{}, Applied: map[string]uint64{}, Required: map[string]uint64{}, Partial: map[string]string{}}
	for _, st := range p.Steps {
		if grants[st.Node] == "" || len(eligible(roster, st, time.Now())) == 0 {
			t.Fatal("missing original worker", st.ID)
		}
		p.Required[st.ID] = 1
		p.State[st.ID] = "queued"
	}
	v := &voyage{view: p, next: 1, root: s.engine.PlanRoot(), files: map[string]rhyax.ProjectFiles{}, path: s.plans.checkpointPath(id), changes: map[string][]string{}, active: map[string]*guideRoute{}, done: make(chan struct{}), cancel: func() {}, leader: s.engine.NewPlanLane()}
	v.recovery = continuation{Until: time.Now().Add(12 * time.Minute), Local: s.fingerprint, Pins: pins, Grants: grants, Pending: map[string]c.Request{}, Fixes: map[string]string{}}
	verdict, err := v.reviewBlock(t.Context(), block, old.Partial)
	v.leader.Close()
	mustPlan(t, err)
	fmt.Printf("replay prior=%s steps=%d blocked=%s owner=%s feedback=%s\n", old.ID, len(old.Steps), block.Step, verdict.Redo, verdict.Feedback)
	v.recovery.Fixes[verdict.Redo] = verdict.Feedback
	close(v.done)
	s.plans.mu.Lock()
	s.plans.items = append(s.plans.items, v)
	s.plans.mu.Unlock()
	mustPlan(t, s.resumePlan(id))
	return id
}

// Optional local review files only contain a selected step and a business
// correction. No code, tests, plan or reference result is supplied to workers.
func TestLiveHarvestP2P(t *testing.T) {
	if os.Getenv("RHYAX_HARVEST_TRIAL") != "1" || os.Getenv("RHYAX_NAV_TRIAL") != "openai" {
		t.Skip("explicit opt-in required")
	}
	key := os.Getenv("RHYAX_API_KEY")
	os.Unsetenv("RHYAX_API_KEY")
	if key == "" {
		t.Fatal("missing provider key")
	}
	root, err := filepath.Abs(filepath.Join(".local", "harvest-"+rand.Text()[:9]))
	mustPlan(t, err)
	fmt.Printf("root=%s\n", root)
	var mu sync.Mutex
	var requests, reported, input, output, cached int
	var start time.Time
	newNode := func(name string) *station {
		m, err := rhyax.NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", key)
		mustPlan(t, err)
		m.UseResponses(true)
		mustPlan(t, m.Configure("", "low", false))
		m.ObservePlanTrial(func(b []byte) func(rhyax.PlanTrialReceipt) {
			mu.Lock()
			defer mu.Unlock()
			requests++
			n, ms := requests, time.Since(start).Milliseconds()
			return func(r rhyax.PlanTrialReceipt) {
				mu.Lock()
				defer mu.Unlock()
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
	viewer := planNode(t, "console", offline{})
	pairPlan(t, leader, viewer)
	nodes := []*station{leader, viewer}
	var workers []*station
	var ids []string
	for _, spec := range []struct {
		name string
		tags []string
	}{
		{"cedar", []string{"批次库存", "退库"}},
		{"tide", []string{"金额分摊", "退款"}},
		{"reed", []string{"订单履约", "业务集成"}},
		{"pine", []string{"财务对账", "汇总"}},
		{"iris", []string{"测试验证", "使用示例"}},
		{"full", []string{"订单履约", "测试验证", "金额分摊", "批次库存", "财务对账"}},
		{"bare", []string{"订单履约", "业务集成"}},
	} {
		var worker *station
		if spec.name == "full" || spec.name == "bare" {
			worker = planNode(t, spec.name, modelFunc(hold))
			if spec.name == "full" {
				blockSlots(t, worker)
			} else {
				worker.tools = []string{"git"}
			}
		} else {
			worker = newNode(spec.name)
			for _, w := range workers {
				pairPlan(t, w, worker)
			}
			workers = append(workers, worker)
		}
		grantProject(t, leader, worker, spec.tags...)
		nodes = append(nodes, worker)
		ids = append(ids, worker.host.Node)
		profile := worker.host.Profile()
		fmt.Printf("resource %s %s cpu=%d slots=%d tools=%v tags=%v\n", profile.Node, profile.Subject, profile.CPU, profile.Slots, profile.Tools, spec.tags)
	}
	amend := os.Getenv("RHYAX_HARVEST_AMEND") == "1"
	n := &traffic{outage: 2400 * time.Millisecond, cutTLS: amend}
	for _, s := range nodes {
		n.attach(s)
	}
	start = time.Now()
	n.start = start
	var id string
	if archive := os.Getenv("RHYAX_HARVEST_ARCHIVE"); archive != "" {
		id = retryHarvest(t, leader, ids, archive)
	} else {
		id, err = leader.startPlan(planInput{Project: true, Goal: harvestGoal, Peers: ids})
		mustPlan(t, err)
	}
	v := leader.plans.get(id)
	defer func() { v.cancel() }()
	grant, err := leader.action(t.Context(), request{Op: "sharePlan", Task: id, Peer: viewer.host.Node, Guide: true})
	mustPlan(t, err)
	if amend {
		const extra = "日结时，每家门店和全场还要分别列出被拒绝的流水笔数。同一流水号再次提交被拒绝，每次都计一笔。"
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		sent := false
		for !sent {
			select {
			case <-v.done:
				t.Error("no active target for amendment")
				sent = true
			case <-ticker.C:
				n.mu.Lock()
				ready := n.recovered > 0
				n.mu.Unlock()
				if !ready {
					continue
				}
				graph, err := viewer.action(t.Context(), request{Op: "planGraph", Peer: leader.host.Node, Share: grant.(bridge.Share)})
				mustPlan(t, err)
				snap := graph.(planProgress)
				for _, st := range snap.Steps {
					attempt := snap.Targets[st.ID]
					if attempt == "" {
						continue
					}
					edit := bridge.PlanEdit{ID: rand.Text(), Step: st.ID, Attempt: attempt, Revision: snap.Revision, Kind: "guide", Text: extra}
					body, _ := json.Marshal(edit)
					_, err = viewer.action(t.Context(), request{Op: "editPlan", ID: id, Peer: leader.host.Node, Share: grant.(bridge.Share), Payload: body})
					fmt.Printf("amend_ms=%d step=%s err=%v text=%s\n", time.Since(start).Milliseconds(), st.ID, err, extra)
					if err != nil {
						t.Error(err)
					}
					sent = true
					break
				}
			}
		}
		ticker.Stop()
	}
	var elapsed int64
	roundStart := start
	for i := 0; ; i++ {
		v.mu.Lock()
		done := v.done
		v.mu.Unlock()
		var last string
		for running := true; running; {
			select {
			case <-done:
				running = false
			case <-time.After(2 * time.Second):
				p := v.snapshot()
				state := fmt.Sprint(p.Phase, p.State, p.Events)
				if state != last {
					fmt.Printf("progress %d %s\n", time.Since(start).Milliseconds(), state)
					last = state
				}
			}
		}
		elapsed += time.Since(roundStart).Milliseconds()
		p := v.snapshot()
		b, _ := json.Marshal(p)
		fmt.Printf("plan=%s\n", b)
		n.mu.Lock()
		raw, _ := json.Marshal(n.events)
		fmt.Printf("flow=%s\n", raw)
		fmt.Printf("outage_ms=%d lost_queries=%d recovered=%d submissions=%d\n", n.outage.Milliseconds(), n.lost, n.recovered, n.sends[n.op])
		if amend {
			fmt.Printf("tls_cut=%t revision=%d\n", n.cutOK, p.Revision)
			streams := 0
			for _, evt := range n.events {
				if evt.Kind == "artifact.stream" {
					streams++
				}
				if evt.Kind == "artifact.chunk" {
					t.Error("unexpected artifact RPC fallback")
				}
			}
			if !n.cutOK || streams == 0 || len(p.Changes) != 1 || p.Revision != 2 {
				t.Error("incomplete mux or edit coverage")
			}
		}
		if n.recovered != 1 || n.sends[n.op] != 1 || n.lost == 0 {
			t.Error("missing recovery or duplicate submission")
		}
		for _, e := range n.events {
			if e.Kind == "eager" || e.Kind == "assignment" && (e.To == "lab/full" || e.To == "lab/bare") {
				t.Error(e)
			}
		}
		n.mu.Unlock()
		mu.Lock()
		fmt.Printf("result corrections=%d active_ms=%d requests=%d reported=%d input=%d output=%d cached=%d folder=%s\n", i, elapsed, requests, reported, input, output, cached, p.Folder)
		mu.Unlock()
		if p.Phase != "completed" || p.Folder == "" {
			t.Fatal("did not deliver", p.Answer)
		}
		if os.Getenv("RHYAX_HARVEST_REVIEW") != "1" || i == 2 {
			return
		}
		var review struct{ Step, Text string }
		ctx, stop := context.WithTimeout(t.Context(), 4*time.Minute)
		file := filepath.Join(root, fmt.Sprintf("review-%d.json", i+1))
		for ctx.Err() == nil {
			if b, err := os.ReadFile(file); err == nil && json.Unmarshal(b, &review) == nil {
				break
			}
			time.Sleep(400 * time.Millisecond)
		}
		stop()
		if review.Text == "" {
			return
		}
		roundStart = time.Now()
		body, _ := json.Marshal(bridge.PlanEdit{ID: rand.Text(), Step: review.Step, Text: review.Text, Revision: p.Revision, Kind: "redo"})
		_, err = viewer.action(t.Context(), request{Op: "editPlan", ID: id, Peer: leader.host.Node, Share: grant.(bridge.Share), Payload: body})
		mustPlan(t, err)
	}
}
