//go:build mesh && plantrial

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

const trialChange = "东店承担的优惠总额由6元更正为2元，替换原值。最终结算再分别列出两家门店的总成本。"

type planCall struct {
	NewTools                            []string `json:",omitempty"`
	ReplyBytes                          int      `json:",omitempty"`
	Node                                string
	StartMS, ElapsedMS                  int64
	Items, Prior, Prefix                int
	HasChange, HasOriginal, PriorAnswer bool
	Key, Explicit                       bool
	HTTP                                int
	Status, Model                       string
	Input, Output, Total                int
	Cached, Written                     *int
}

// One isolated provider run. The only messages sent to the app are the
// original settlement and a single mid-flight correction. No answer key
// or expected topology is given to the planner.
func TestLivePlanAmendment(t *testing.T) { runAmendmentTrial(t, false, false) }

const garage = "请几台设备一起交付一个无需第三方依赖的 Node.js 停车场日结小项目。计费、结算和集成测试分别由具备相应专长的设备负责，每个模块交付独立文件。停车按正整数分钟计，前15分钟免费，超出部分每开始30分钟收3元，单次封顶18元。结算模块要实际调用计费模块，处理有订单号、车牌、停车分钟数的记录，重复订单只认首次，按车牌汇总订单数和应收，并给出全场合计。提供可直接运行的示例，自行设计并运行覆盖边界和整条业务链的自动化测试。文件名、接口和测试数据由你们商定。"
const garageChange = "计费规则更正，免费时长改为20分钟，超出后每开始15分钟收2元，单次封顶10元，替换原规则。日结还要展示免费订单数，按车牌和全场分别统计，集成测试按新规则核对。"

func TestLiveProject(t *testing.T) { runAmendmentTrial(t, true, false) }

const shippingGoal = "请利用几台设备一起交付一个可直接运行的离线 Node.js 快递商户日结工具，不能依赖第三方包。运单包含单号、商户、正整数克重和非负整数申报价值，金额都用分。运费首千克 800 分，超出部分每开始 500 克加 180 分。保价费按申报价值的千分之三向上取整，声明价值为零时免费，否则最低 50 分、最高 1200 分。同一单号只认首次。请保留运费和保价费各自可复用的计算能力，日结要实际调用它们，输出逐单明细、每个商户和全场的单量、运费、保价费与应收合计。交付可导入的结算入口、运行示例及你们自行设计并执行的自动化测试，覆盖边界和整个结算过程。文件名、接口和分工由你们定。"
const shippingChange = "运费临时改价，首千克 720 分，超出部分每开始 250 克加 90 分，单票运费最多 1600 分，取代原运费规则。请同步更新相关示例和测试，保价规则不变。"

func TestLiveTopologyProject(t *testing.T) {
	if os.Getenv("RHYAX_TOPOLOGY_TRIAL") != "1" {
		t.Skip("separate topology trial opt-in")
	}
	runAmendmentTrial(t, true, true)
}

func runAmendmentTrial(t *testing.T, project, topology bool) {
	provider := os.Getenv("RHYAX_NAV_TRIAL")
	if provider == "" {
		t.Skip("requires explicit single-provider opt-in")
	}
	var model, base string
	switch provider {
	case "deepseek":
		model, base = "deepseek-flash", "https://api.deepseek.com"
	case "openai":
		model, base = "gpt-6.2-sol", "https://api.openai.com/v1"
	default:
		t.Fatal("bad provider")
	}
	key := os.Getenv("RHYAX_API_KEY")
	if key == "" {
		t.Fatal("no key")
	}
	os.Unsetenv("RHYAX_API_KEY")
	goal, change, first, second, last := settlement, trialChange, "east", "west", "finance"
	tags := []string{"东店", "西店", "财务"}
	deadline := 210 * time.Second
	root := ""
	if project {
		goal, change, first, second, last = garage, garageChange, "rules", "report", "qa"
		tags = []string{"计费", "结算", "集成测试"}
		if topology {
			goal, change, first, second, last = shippingGoal, shippingChange, "freight", "settle", "qa"
			tags = []string{"运费", "结算", "集成测试", "保价"}
		}
		deadline = 12 * time.Minute
		var err error
		root, err = filepath.Abs(filepath.Join(".local", "project-"+provider+"-"+rand.Text()[:8]))
		mustPlan(t, err)
		t.Logf("root=%s", root)
	}
	var start time.Time
	var mu sync.Mutex
	var calls []*planCall
	firstSent := make(chan time.Time, 1)
	var once sync.Once
	create := func(node string) *station {
		m, err := rhyax.NewChatModel(base, model, key)
		mustPlan(t, err)
		m.UseResponses(true)
		mustPlan(t, m.Configure("", "low", false))
		var written func()
		if node == first {
			written = func() { once.Do(func() { firstSent <- time.Now() }) }
		}
		var previous [][32]byte
		seenTool := map[string]bool{}
		m.ObservePlanTrial(func(b []byte) func(rhyax.PlanTrialReceipt) {
			mu.Lock()
			defer mu.Unlock()
			var body struct {
				Items   []json.RawMessage `json:"input"`
				Key     string            `json:"prompt_cache_key"`
				Options json.RawMessage   `json:"prompt_cache_options"`
			}
			if err := json.Unmarshal(b, &body); err != nil {
				t.Error(err)
			}
			p := &planCall{Node: node, StartMS: time.Since(start).Milliseconds(), Items: len(body.Items), Prior: len(previous), Key: body.Key != "", Explicit: len(body.Options) > 0}
			var hashes [][32]byte
			for i, raw := range body.Items {
				h := sha256.Sum256(raw)
				hashes = append(hashes, h)
				if i == p.Prefix && i < len(previous) && previous[i] == h {
					p.Prefix++
				}
				var item struct {
					Role, Type, Name, Output string
					CallID                   string `json:"call_id"`
					Content                  json.RawMessage
				}
				_ = json.Unmarshal(raw, &item)
				if item.CallID != "" && !seenTool[item.Type+":"+item.CallID] {
					seenTool[item.Type+":"+item.CallID] = true
					switch item.Type {
					case "function_call":
						p.NewTools = append(p.NewTools, item.Name)
					case "function_call_output":
						p.ReplyBytes += len(item.Output)
					}
				}
				p.PriorAnswer = p.PriorAnswer || item.Role == "assistant"
				p.HasChange = p.HasChange || strings.Contains(string(item.Content), change)
				p.HasOriginal = p.HasOriginal || strings.Contains(string(item.Content), goal)
			}
			previous = hashes
			calls = append(calls, p)
			return func(r rhyax.PlanTrialReceipt) {
				mu.Lock()
				defer mu.Unlock()
				p.ElapsedMS, p.HTTP, p.Status, p.Model = r.Elapsed, r.HTTP, r.Finish, r.Model
				p.Input, p.Output, p.Total = r.Usage.Input, r.Usage.Output, r.Usage.Total
				if p.Total == 0 {
					p.Total = p.Input + p.Output
				}
				p.Cached, p.Written = r.Usage.InputDetails.Cached, r.Usage.InputDetails.Written
				raw, _ := json.Marshal(p)
				t.Logf("receipt=%s", raw)
			}
		}, written)
		if project {
			return projectStation(t, node, m, filepath.Join(root, node))
		}
		return planNode(t, node, m)
	}
	leader := create("sinan")
	grant := func(n *station, tags ...string) {
		if project {
			grantProject(t, leader, n, tags...)
		} else {
			grantPlan(t, leader, n, tags...)
		}
	}
	for i, name := range []string{first, second, last} {
		grant(create(name), tags[i])
	}
	ids := []string{"lab/busy", "lab/" + second, "lab/" + first, "lab/" + last}
	var console *station
	if topology {
		grant(create("insurance"), "保价")
		ids = append(ids, "lab/insurance")
		console = planNode(t, "console", offline{})
		pairPlan(t, console, leader)
	}
	busy := planNode(t, "busy", modelFunc(hold))
	blockSlots(t, busy)
	grant(busy, tags...)
	body, _ := json.Marshal(planInput{Goal: goal, Project: project, Peers: ids})
	ctx, cancel := context.WithTimeout(t.Context(), deadline)
	defer cancel()
	start = time.Now()
	id, err := leader.action(ctx, request{Op: "plan", Payload: body})
	mustPlan(t, err)
	v := leader.plans.items[0]
	defer v.cancel()
	t.Logf("submitted_ms=%d", time.Since(start).Milliseconds())
	var watch bridge.Share
	if topology {
		value, err := leader.action(ctx, request{Op: "sharePlan", Task: id.(string), Peer: console.host.Node, Guide: true})
		mustPlan(t, err)
		watch = value.(bridge.Share)
	}
	guided := false
	select {
	case sent := <-firstSent:
		// Apply the identical change 300ms after the original request was written.
		time.Sleep(time.Until(sent.Add(300 * time.Millisecond)))
		snap := v.snapshot()
		if topology {
			graph, err := console.action(ctx, request{Op: "planGraph", Peer: leader.host.Node, Share: watch})
			mustPlan(t, err)
			snap = graph.(planProgress)
			raw, _ := json.Marshal(snap.Steps)
			t.Logf("remote_steps=%s", raw)
		}
		for _, step := range snap.Steps {
			if step.Node != "lab/"+first || snap.Targets[step.ID] == "" {
				continue
			}
			update, _ := json.Marshal(map[string]string{"attempt": snap.Targets[step.ID], "text": change})
			at := time.Now()
			if topology {
				update, _ = json.Marshal(bridge.PlanEdit{ID: rand.Text(), Step: step.ID, Revision: snap.Revision, Attempt: snap.Targets[step.ID], Kind: "guide", Text: change})
				_, err = console.action(ctx, request{Op: "editPlan", ID: snap.ID, Peer: leader.host.Node, Share: watch, Payload: update})
			} else {
				_, err = leader.action(ctx, request{Op: "guidePlan", ID: id.(string), Task: step.ID, Peer: step.Node, Payload: update})
			}
			guided = err == nil
			t.Logf("guide=%q step=%s at_ms=%d since_write_ms=%d ack_ms=%d err=%v", change, step.ID, at.Sub(start).Milliseconds(), at.Sub(sent).Milliseconds(), time.Since(at).Milliseconds(), err)
			break
		}
	case <-v.done:
	case <-ctx.Done():
		t.Fatal("timeout before amendment")
	}
	select {
	case <-v.done:
	case <-ctx.Done():
		t.Fatal("plan stalled")
	}
	wall := time.Since(start).Milliseconds()
	p := v.snapshot()
	raw, _ := json.Marshal(p)
	t.Logf("plan=%s", raw)
	mu.Lock()
	defer mu.Unlock()
	var input, output, total, reported, cacheInput, hit, write, writeReported int
	var firstResumed, leaderResumed, secondSeen, lastSeen bool
	for _, c := range calls {
		if c.Total > 0 {
			reported++
		}
		input += c.Input
		output += c.Output
		total += c.Total
		if c.Cached != nil {
			cacheInput += c.Input
			hit += *c.Cached
		}
		if c.Written != nil {
			write += *c.Written
			writeReported++
		}
		if c.Status != "completed" {
			continue
		}
		switch c.Node {
		case first:
			firstResumed = firstResumed || c.HasChange && c.Prior >= 2 && c.Prefix == c.Prior && c.Items > c.Prior
		case "sinan":
			leaderResumed = leaderResumed || c.HasOriginal && c.HasChange && c.Prior >= 2 && c.Prefix == c.Prior && c.PriorAnswer
		case second:
			secondSeen = secondSeen || !project || c.HasChange
		case last:
			lastSeen = lastSeen || !project || c.HasChange
		}
	}
	fmt.Printf("result model=%s wall_ms=%d calls=%d reported=%d input=%d output=%d total=%d cached=%d cache_input=%d write=%d write_reported=%d guided=%t first_resumed=%t leader_resumed=%t secondSeen=%t lastSeen=%t\n", model, wall, len(calls), reported, input, output, total, hit, cacheInput, write, writeReported, guided, firstResumed, leaderResumed, secondSeen, lastSeen)
	if topology {
		if p.Folder == "" || p.Phase != "completed" || len(p.Checks) == 0 || !guided || p.Revision != 2 || !v.aligned() || len(p.Changes) != 1 || p.Changes[0].Author != console.host.Node {
			t.Error("missing remote guide or integrated delivery")
		}
		if !firstResumed || !leaderResumed || !secondSeen || !lastSeen {
			t.Error("lost model prefix or downstream correction")
		}
		verifyTopology(t, p, calls)
		return
	}
	if project {
		if p.Folder == "" || p.Revision != 2 || len(p.Checks) == 0 || !v.aligned() {
			t.Error("missing integrated delivery")
		}
		for _, step := range p.Steps {
			if step.Node == "lab/busy" || p.Applied[step.ID] != 2 {
				t.Error("check routing and amendment propagation", step.ID)
			}
		}
	}
	if !guided || !firstResumed || !leaderResumed || !secondSeen || !lastSeen || p.Phase != "completed" {
		t.Error("inspect progression, submission and prefix continuity")
	}
}

// Only inspect the completed run. Neither the shape nor these assertions are
// included in the user request or the planner's context. Counts alone cannot
// distinguish an actual fork/join from a purely serial execution.
func verifyTopology(t *testing.T, p planProgress, calls []*planCall) {
	t.Helper()
	byRole := map[string]string{}
	for _, step := range p.Steps {
		role := strings.TrimPrefix(step.Node, "lab/")
		if role == "busy" {
			t.Error("busy device selected")
		}
		byRole[role] = step.ID
	}
	for _, role := range []string{"freight", "insurance", "settle", "qa"} {
		if byRole[role] == "" {
			t.Fatalf("missing %s branch", role)
		}
		want := uint64(2)
		if role == "insurance" {
			want = 1
		}
		if p.Applied[byRole[role]] != want {
			t.Errorf("wrong amendment scope for %s", role)
		}
	}
	deps := ancestors(p.Steps, byRole["settle"])
	if !deps[byRole["freight"]] || !deps[byRole["insurance"]] || !ancestors(p.Steps, byRole["qa"])[byRole["settle"]] ||
		ancestors(p.Steps, byRole["freight"])[byRole["insurance"]] || ancestors(p.Steps, byRole["insurance"])[byRole["freight"]] {
		t.Error("missing parallel branches, settlement join or integration dependency")
	}
	start, end := map[string]int64{}, map[string]int64{}
	for _, call := range calls {
		if call.Status != "completed" {
			continue
		}
		if _, exists := start[call.Node]; !exists || start[call.Node] > call.StartMS {
			start[call.Node] = call.StartMS
		}
		end[call.Node] = max(end[call.Node], call.StartMS+call.ElapsedMS)
		if call.Node == "insurance" && call.HasChange {
			t.Error("unrelated amendment sent to insurance")
		}
	}
	if end["qa"] == 0 || end["settle"] == 0 || max(start["insurance"], start["freight"]) >= min(end["insurance"], end["freight"]) ||
		start["settle"] < max(end["insurance"], end["freight"]) || start["qa"] < end["settle"] {
		t.Errorf("no observed overlap or premature handoff: %v %v", start, end)
	}
}
