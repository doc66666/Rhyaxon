//go:build mesh && plantrial

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// One explicitly selected case per process. Only the natural-language goal
// is submitted to the station. No test oracle, operation sequence or roster.
func liveRouteModels(t *testing.T, scenario string, observers ...func(string, []byte)) func(string) rhyax.Model {
	t.Helper()
	if os.Getenv("RHYAX_ROUTE_TRIAL") != scenario {
		t.Skip("opt in to one paid routing trial")
	}
	key := os.Getenv("RHYAX_API_KEY")
	os.Unsetenv("RHYAX_API_KEY")
	if key == "" {
		t.Fatal("missing credential")
	}
	useTrialProxy(t)
	var mu sync.Mutex
	var calls, reported, input, output, cached int
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		fmt.Printf("usage totals calls=%d reported=%d input=%d cached=%d output=%d\n", calls, reported, input, cached, output)
	})
	return func(name string) rhyax.Model {
		m, err := rhyax.NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", key)
		mustPlan(t, err)
		m.UseResponses(true)
		mustPlan(t, m.Configure("", "high", false))
		m.ObservePlanTrial(func(raw []byte) func(rhyax.PlanTrialReceipt) {
			for _, observe := range observers {
				observe(name, raw)
			}
			mu.Lock()
			calls++
			if scenario == "unified-skill" {
				fmt.Printf("scope %s tool=%t rules=%t\n", name, strings.Contains(string(raw), "load_skill"), strings.Contains(string(raw), "团体票按成人每人"))
			}
			mu.Unlock()
			if strings.Contains(string(raw), privateCanary) || strings.Contains(string(raw), `\"ticket\":`) {
				t.Error("private metadata in request")
			}
			return func(r rhyax.PlanTrialReceipt) {
				mu.Lock()
				defer mu.Unlock()
				hits := 0
				if r.Usage.InputDetails.Cached != nil {
					hits = *r.Usage.InputDetails.Cached
				}
				if r.Usage.Input > 0 {
					reported++
				}
				input += r.Usage.Input
				cached += hits
				output += r.Usage.Output
				if strings.HasPrefix(scenario, "wide-") {
					written, short, long := -1, -1, -1
					if d := r.Usage.InputDetails; d.Written != nil {
						written = *d.Written
					}
					if d := r.Usage.InputDetails.Writes; d != nil {
						short, long = d.Short, d.Long
					}
					fmt.Printf("billing %s tier=%q model=%q written=%d short=%d long=%d finish=%q\n", name, r.Tier, r.Model, written, short, long, r.Finish)
				}
				fmt.Printf("usage %s http=%d ms=%d input=%d cached=%d output=%d tools=%v\n", name, r.HTTP, r.Elapsed, r.Usage.Input, hits, r.Usage.Output, r.Tools)
			}
		}, nil)
		return m
	}
}

type routeDevice struct {
	name, role, point, book, version, body string
}

func prepareRouteDevice(t *testing.T, n *station, spec routeDevice, grant *request) {
	t.Helper()
	if spec.point != "" {
		sensor, err := n.registerPoint(t.Context(), spec.point)
		mustPlan(t, err)
		grant.Devices = []string{sensor.Ref}
		go n.peripherals.watch(t.Context())
	}
	if spec.book != "" {
		dir := t.TempDir()
		manifest, _ := json.Marshal(map[string]any{"collection": spec.book, "current": spec.version, "guides": map[string]string{spec.version: "current.md"}})
		mustPlan(t, os.WriteFile(filepath.Join(dir, "guides.json"), manifest, 0600))
		mustPlan(t, os.WriteFile(filepath.Join(dir, "current.md"), []byte("# "+spec.book+"\n\n## 1.1 "+spec.book+"\n\n"+spec.body+"\n"), 0600))
		mustPlan(t, os.WriteFile(filepath.Join(dir, "private.md"), []byte(privateCanary), 0600))
		unmount, err := n.mountGuides(t.Context(), filepath.Join(dir, "guides.json"))
		mustPlan(t, err)
		t.Cleanup(unmount)
		grant.Material = n.localResources().Material
	}
}

func TestLiveRouteIntake(t *testing.T) {
	liveRoutePlan(t, "intake", "做一份模拟到货结算单。LX13 在 S3 共 37 箱其中破损 4 箱，LX17 在 S5 共 24 箱其中破损 2 箱。请到货质检依据两处模拟温度探头最新补测和现行入库规程分别判定放行与隔离箱数，再请运费核算员按运费附表把放行的货合车送走。写清读数、规程和附表版本、判定理由、合计箱数、用车数和费用明细。预付了 330 元，还要补款还是退款，差额多少？", []routeDevice{
		{name: "north", role: "温度测量", point: "S3"}, {name: "south", role: "温度测量", point: "S5"},
		{name: "rules", role: "入库规程", book: "入库规程", version: "R8", body: "入库规程 R8：库位温度达到或超过 31.0 °C 时整批隔离（含破损箱，不重复计算），低于时仅隔离破损箱，其余全部放行。"},
		{name: "rates", role: "运费附表", book: "运费附表", version: "F4", body: "运费附表 F4：每车最多装 16 箱，不满一车按一车，车费每辆 85 元，另按实发箱数每箱收 1.50 元装卸费。"},
		{name: "qc", role: "来料检验"}, {name: "billing", role: "运费核算"},
	}, []string{"LX13", "LX17", "29.9", "31.4", "R8", "F4", "33", "28", "304.5", "25.5", "退"})
}

func TestLiveRouteAudit(t *testing.T) {
	liveRoutePlan(t, "audit", "请根据现行《维保工单》和《阶梯结算条款》做本月维保费用审计。请数据分析员核对三台设备的停机净分钟、超时分钟、计费档数，请财务对账，列出各台封顶前后金额、优惠前后合计、与预付 250 元的差额和退款方向。请注明两份资料的版本，以便复核。", []routeDevice{
		{name: "orders", role: "资料检索", book: "维保工单", version: "W7", body: "维保工单 W7：本月三台设备各一次故障，同日报修到恢复，A 为 09:05 至 10:10 批准暂停 15 分钟，B 为 13:25 至 15:05 批准暂停 10 分钟，C 为 18:00 至 18:32 批准暂停 2 分钟。"},
		{name: "terms", role: "资料检索", book: "阶梯结算条款", version: "P6", body: "阶梯结算条款 P6：停机扣除批准暂停后每台免 30 分钟，超时部分每开始 15 分钟计一档，每档 45 元，每台最高 150 元，先逐台封顶再按总额打九折。"},
		{name: "stats", role: "数据分析"}, {name: "accounts", role: "财务对账"},
	}, []string{"W7", "P6", "50", "90", "30", "180", "150", "240", "216", "34", "退"})
}

func TestLiveRouteSwarmFreight(t *testing.T) {
	liveFreight(t, "freight")
}

func TestLiveRouteSwarmBusy(t *testing.T) {
	liveFreight(t, "busy")
}

func liveFreight(t *testing.T, scenario string) {
	model := liveRouteModels(t, scenario)
	goal := "帮我出今天的收货与运费结算单。北库 S3 有 42 箱，其中破损 3 箱。南库 S5 有 28 箱，其中破损 1 箱。按两个库位最新模拟测温和现行入库规程处理，放行的箱子合并装车。按运费附表算运费，预付了 350 元，应补还是应退？列出每个库位的测温、隔离和放行数量，注明两份文件的版本、用车数和各项费用。"
	specs := []routeDevice{
		{name: "north", role: "温度测量", point: "S3"}, {name: "south", role: "温度测量", point: "S5"},
		{name: "rules", role: "入库规程", book: "入库规程", version: "R9", body: "入库规程 R9：收货时温度达到或超过 31.0 °C 时整批隔离，已包含破损箱。温度低于 31.0 °C 时仅隔离破损箱，其余放行。"},
		{name: "rates", role: "运费附表", book: "运费附表", version: "F7", body: "运费附表 F7：放行货物合并装车。每车最多 17 箱，不足一车按一车，车费每辆 85 元，另按实发箱数每箱收 1.50 元装卸费。"},
	}
	liveSwarmBooks(t, model("reader"), goal, specs, []string{"29.9", "31.4", "模拟", "R9", "F7", "28", "39", "255", "58.5", "313.5", "36.5", "退"}, scenario == "busy")
}

func TestLiveRouteSwarmRepair(t *testing.T) {
	model := liveRouteModels(t, "repair")
	goal := "请核对上月《停机记录》和《维保结算条款》，算出两条生产线各自净停机分钟、计费档数、封顶前后扣款。客户预扣了 300 元，实际应该退回多少？注明两份资料的版本和折扣前后合计。"
	specs := []routeDevice{
		{name: "logbook", role: "资料检索", book: "停机记录", version: "W8", body: "停机记录 W8：A 线 08:56 停机，10:42 复工，其中获批暂停 11 分钟。B 线 22:50 停机，次日 00:10 复工，获批暂停 15 分钟。"},
		{name: "terms", role: "资料检索", book: "维保结算条款", version: "P8", body: "维保结算条款 P8：每条线停机总时长扣除获批暂停得到净停机分钟，再减免 30 分钟，超出部分每开始 15 分钟计一档。每档扣 45 元，每条线最高扣 160 元。逐条封顶后合计打九折。"},
	}
	liveSwarmBooks(t, model("reader"), goal, specs, []string{"W8", "P8", "95", "65", "225", "160", "135", "295", "265.5", "34.5", "退"}, false)
}

func liveSwarmBooks(t *testing.T, model rhyax.Model, goal string, specs []routeDevice, checks []string, busy bool) {
	t.Helper()
	a, b := planNode(t, "issuer", offline{}), planNode(t, "reader", model)
	pairPlan(t, a, b)
	deskDo(t, b, request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{"值班记录"}}, nil)
	nodes := []*station{a, b}
	for _, spec := range specs {
		n := planNode(t, spec.name, offline{})
		nodes = append(nodes, n)
		pairPlan(t, a, n)
		pairPlan(t, b, n)
		g := request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{spec.role, "资料检索"}}
		if spec.point != "" {
			g.Tags = g.Tags[:1]
		}
		prepareRouteDevice(t, n, spec, &g)
		deskDo(t, n, g, nil)
		mustPlan(t, a.link.refresh(t.Context(), n.host.Node))
	}
	trace := &swarmTrace{start: time.Now()}
	for _, n := range nodes {
		n.link = &swarmLink{n.link, trace}
	}
	if busy {
		fault := &busySampleLink{link: a.link, provider: "lab/north"}
		a.link = fault
		defer func() {
			fmt.Printf("sensor offers=%d dispatched=%d\n", fault.offers.Load(), fault.works.Load())
			if fault.offers.Load() != 2 || fault.works.Load() != 1 {
				t.Error("unrecovered or duplicate work")
			}
		}()
	}
	p := awaitSwarm(t, swarmStart(t, a, planInput{Goal: goal, Swarm: true, Discover: true, Entry: b.host.Node, Peers: []string{b.host.Node}}))
	fmt.Printf("auto-swarm elapsed=%v steps=%d direct=%d bytes=%d peak=%d queries=%d\n", time.Since(trace.start), len(p.Steps), trace.reads, trace.bytes, trace.peak, a.link.localPeers().Stats.FindQueries)
	if p.Phase != "completed" || trace.invalid || strings.Contains(p.Answer, privateCanary) {
		t.Fatal("invalid delivery", p.Phase)
	}
	for _, spec := range specs {
		seen := false
		for _, path := range trace.paths {
			if path == "lab/"+spec.name+"->lab/reader" {
				seen = true
			}
		}
		if !seen {
			t.Errorf("missing direct source %s", spec.name)
		}
	}
	for _, key := range checks {
		if !strings.Contains(strings.ToUpper(p.Answer), key) {
			t.Errorf("missing %s", key)
		}
	}
}

func TestLiveRouteMemory(t *testing.T) {
	model := liveRouteModels(t, "memory")
	runMemoryJourney(t, model("reader"), false)
}
func TestLiveRouteWithdrawal(t *testing.T) {
	model := liveRouteModels(t, "withdraw")
	runMemoryJourney(t, model("reader"), true)
}

func TestLiveRouteEarly(t *testing.T) {
	model := liveRouteModels(t, "early")
	runEquivalentSwarm(t, model("reader"))
}

func TestLiveRouteSensor(t *testing.T) {
	model := liveRouteModels(t, "sensor")
	runSensorSwarm(t, model("worker"))
}

func TestLiveRouteLocal(t *testing.T) {
	model := liveRouteModels(t, "local")
	a := planNode(t, "issuer", offline{})
	b := planNode(t, "worker", model("worker"))
	d := planNode(t, "backup", offline{})
	for _, p := range []*station{b, d} {
		pairPlan(t, a, p)
		_, err := p.action(t.Context(), request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{"数据分析"}})
		mustPlan(t, err)
	}
	start := time.Now()
	p := awaitSwarm(t, swarmStart(t, a, planInput{Goal: "明天活动有 93 位来宾，每桌最多 8 人。至少要几桌，空几个座位？一句话告诉我。", Swarm: true, Discover: true, Entry: b.host.Node, Peers: []string{b.host.Node}}))
	stats := a.link.localPeers().Stats
	fmt.Printf("local elapsed=%v steps=%d queries=%d\n", time.Since(start), len(p.Steps), stats.FindQueries)
	if p.Phase != "completed" || len(p.Steps) != 1 || stats.FindQueries != 0 || !regexp.MustCompile(`12|十二`).MatchString(p.Answer) || !regexp.MustCompile(`3|三`).MatchString(p.Answer) {
		t.Fatal("unexpected lookup or wrong answer", p.Answer)
	}
}

func liveRoutePlan(t *testing.T, scenario, goal string, specs []routeDevice, checks []string) {
	model := liveRouteModels(t, scenario)
	a := planNode(t, "issuer", model("issuer"))
	relays := []*station{planNode(t, "left", offline{}), planNode(t, "right", offline{})}
	trace := &profileTraffic{names: map[string]string{}, reads: map[string]int{}}
	for _, r := range relays {
		pairPlan(t, a, r)
		mustPlan(t, a.link.refresh(t.Context(), r.host.Node))
	}
	var nodes []*station
	for i, spec := range specs {
		n := planNode(t, spec.name, model(spec.name))
		pairPlan(t, a, n)
		for _, other := range nodes {
			// Give evidence consumers a direct route. Sources need no full mesh.
			if spec.point == "" && spec.book == "" {
				pairPlan(t, n, other)
			}
		}
		grant := request{Op: "allowPlan", Peer: a.host.Node, Tags: []string{spec.role}, PeerReads: true}
		prepareRouteDevice(t, n, spec, &grant)
		_, err := n.action(t.Context(), grant)
		mustPlan(t, err)
		// The last specialist has only a direct execution grant, no introduction.
		if i < len(specs)-1 {
			r := relays[i%2]
			pairPlan(t, r, n)
			_, err = n.action(t.Context(), request{Op: "allowIntro", Peer: r.host.Node, Tags: grant.Tags})
			mustPlan(t, err)
			mustPlan(t, r.link.refresh(t.Context(), n.host.Node))
		}
		nodes = append(nodes, n)
		trace.names[n.host.Node] = n.host.Node
	}
	for _, n := range nodes {
		n.link = &profileWire{n.link, trace}
	}
	payload, _ := json.Marshal(planInput{Goal: goal, Discover: true})
	start := time.Now()
	raw, err := a.action(t.Context(), request{Op: "plan", Payload: payload})
	mustPlan(t, err)
	v := a.plans.get(raw.(string))
	defer v.cancel()
	select {
	case <-v.done:
	case <-time.After(12 * time.Minute):
		t.Fatal("timeout")
	}
	p := v.snapshot()
	fmt.Printf("plan %s elapsed=%v phase=%s steps=%d firsthop=%d relayed=%d verified=%d events=%v\n", scenario, time.Since(start), p.Phase, len(p.Steps), a.link.localPeers().Stats.FindQueries, relays[0].link.localPeers().Stats.RelayedQueries+relays[1].link.localPeers().Stats.RelayedQueries, len(v.recovery.Pins), p.Events)
	for _, s := range p.Steps {
		fmt.Printf("step %s %s deps=%v state=%s\n", s.ID, s.Node, s.Depends, p.State[s.ID])
	}
	trace.mu.Lock()
	fmt.Printf("direct %v\n", trace.reads)
	trace.mu.Unlock()
	fmt.Printf("answer %s\n", p.Answer)
	if p.Phase != "completed" {
		t.Fatal("unfinished")
	}
	for _, f := range checks {
		match := strings.Contains(strings.ToUpper(p.Answer), f)
		if f[0] >= '0' && f[0] <= '9' {
			suffix := `(\.0+)?`
			if strings.Contains(f, ".") {
				suffix = `0*`
			}
			match = regexp.MustCompile(`(^|[^0-9.])` + regexp.QuoteMeta(f) + suffix + `([^0-9.]|$)`).MatchString(p.Answer)
		}
		if !match {
			t.Errorf("missing expected fact %s", f)
		}
	}
}
