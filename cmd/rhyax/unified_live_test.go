//go:build mesh && plantrial

package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Submit only a business request, then steer an already admitted remote turn.
// The executable oracle runs independently, after delivery, never in a prompt.
func runUnified(t *testing.T, owner *station, nodes []*station, in planInput, change string, onGuide ...func()) *voyage {
	t.Helper()
	start := time.Now()
	v := swarmStart(t, owner, in)
	defer v.cancel()
	defer func() {
		p := v.snapshot()
		if in.Swarm {
			v.mu.Lock()
			defer v.mu.Unlock()
			for _, st := range p.Steps {
				var d swarmDecision
				if json.Unmarshal([]byte(v.view.Partial[st.ID]), &d) == nil {
					fmt.Printf("decision %s %s needs=%v\n", st.ID, d.Action, d.Needs)
				}
			}
		}
		fmt.Printf("elapsed=%s phase=%s events=%v answer=%s\n", time.Since(start), p.Phase, p.Events, p.Answer)
		for _, n := range nodes {
			fmt.Printf("manager %s %+v\n", n.host.Node, n.engine.Delegations())
		}
	}()
	fmt.Printf("submitted_ms=%d\n", time.Since(start).Milliseconds())
	deadline := time.After(12 * time.Minute)
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	guided := false
	first := time.Time{}
	for {
		select {
		case <-v.done:
			p := v.snapshot()
			if !guided || p.Phase != "completed" || (!p.Swarm && !v.aligned()) {
				t.Fatalf("incomplete amended delivery: guided=%v phase=%s", guided, p.Phase)
			}
			return v
		case <-deadline:
			t.Fatal("stalled")
		case <-tick.C:
			if guided {
				continue
			}
			p := v.snapshot()
			for _, step := range p.Steps {
				if p.Targets[step.ID] == "" || step.Requires != nil && step.Requires.Evidence() {
					continue
				}
				if first.IsZero() {
					first = time.Now()
				}
				if time.Since(first) < 550*time.Millisecond {
					break
				}
				b, _ := json.Marshal(map[string]string{"attempt": p.Targets[step.ID], "text": change})
				at := time.Now()
				var err error
				if !p.Project && !p.Swarm && len(p.Targets) == 1 {
					desk := owner.taskDesk(change)
					list, e := desk(t.Context(), "list_network_tasks", json.RawMessage("{}"))
					mustPlan(t, e)
					var visible struct {
						Tasks []struct {
							Steps []struct{ Step, Select string }
						}
					}
					mustPlan(t, json.Unmarshal([]byte(list), &visible))
					var token string
					for _, task := range visible.Tasks {
						for _, st := range task.Steps {
							if st.Step == step.ID {
								token = st.Select
							}
						}
					}
					selection, _ := json.Marshal(map[string]string{"select": token})
					var receipt string
					receipt, err = desk(t.Context(), "guide_network_step", selection)
					if err == nil && receipt != guideDelivered {
						t.Fatalf("amendment not delivered: %s", receipt)
					}
				} else {
					// With multiple live targets the owner must click a step. Exercise
					// that path directly instead of interpreting a clarification as an ack.
					_, err = owner.action(t.Context(), request{Op: "guidePlan", ID: p.ID, Task: step.ID, Peer: step.Node, Payload: b})
				}
				fmt.Printf("amend step=%s node=%s at_ms=%d ack_ms=%d err=%v\n", step.ID, step.Node, at.Sub(start).Milliseconds(), time.Since(at).Milliseconds(), err)
				mustPlan(t, err)
				accepted := false
				for _, a := range v.snapshot().Changes {
					if a.Origin == step.ID && a.Text == change && a.Revision > p.Revision {
						accepted = true
					}
				}
				if !accepted {
					t.Fatal("missing amendment revision")
				}
				guided = true
				for _, f := range onGuide {
					f()
				}
				break
			}
		}
	}
}

func unifiedProject(t *testing.T, mode, goal, change, command string, want map[string]int) {
	t.Helper()
	model := liveRouteModels(t, mode)
	root, err := filepath.Abs(filepath.Join(".local", mode+"-"+rand.Text()[:8]))
	mustPlan(t, err)
	fmt.Println("artifacts", root)
	leader := projectStation(t, "sinan", model("sinan"), filepath.Join(root, "sinan"))
	nodes := []*station{leader}
	for i, tags := range [][]string{{"数据清洗", "业务开发"}, {"计费核算", "业务开发"}, {"命令行", "自动化测试"}} {
		name := fmt.Sprintf("dev%d", i)
		n := projectStation(t, name, model(name), filepath.Join(root, name))
		grantProject(t, leader, n, tags...)
		mustPlan(t, leader.link.refresh(t.Context(), n.host.Node))
		for _, other := range nodes[1:] {
			pairPlan(t, other, n)
		}
		nodes = append(nodes, n)
	}
	v := runUnified(t, leader, nodes, planInput{Goal: goal, Project: true, Discover: true}, change)
	files, err := v.collect("")
	mustPlan(t, err)
	out, code, err := files.Run(t.Context(), command)
	mustPlan(t, err)
	fmt.Printf("oracle %s code=%d files=%v output=%s\n", command, code, files.Names(), out)
	if code != 0 {
		t.Fatal("CLI failed")
	}
	results := map[string]int{}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	mustPlan(t, json.Unmarshal([]byte(lines[len(lines)-1]), &results))
	for k, v := range want {
		if x, ok := results[k]; !ok || x != v {
			t.Fatalf("want %s=%d, got %v", k, v, results)
		}
	}
	raw, _ := json.Marshal(files)
	mustPlan(t, os.WriteFile(filepath.Join(root, "delivery.json"), raw, 0600))
}
func TestLiveUnifiedSkill(t *testing.T) {
	model := liveRouteModels(t, "unified-skill")
	a := planNode(t, "issuer", model("issuer"))
	d := planNode(t, "desk", offline{})
	b := planNode(t, "billing", model("billing"))
	root := t.TempDir()
	mustPlan(t, os.Mkdir(filepath.Join(root, "group-settlement"), 0700))
	mustPlan(t, os.WriteFile(filepath.Join(root, "group-settlement", "SKILL.md"), []byte("# 团体结算 G17\n团体票按成人每人 48 元，学生每人 25 元。全团每满 10 名成人减免 32 元，按成人总数计算。每场最多接待 18 名参观者，每场另收服务费 65 元，人数不足也算一场。"), 0600))
	path := filepath.Join(root, "catalog.json")
	mustPlan(t, os.WriteFile(path, []byte(`{"skills":[{"id":"group-settlement","revision":"v3","delegated":true}]}`), 0600))
	stop, err := b.mountExtensions(t.Context(), path)
	mustPlan(t, err)
	t.Cleanup(stop)
	pairPlan(t, a, b)
	pairPlan(t, a, d)
	pairPlan(t, b, d)
	deskDo(t, b, request{Op: "allowPlan", Peer: a.host.Node, PeerReads: true, Tags: []string{"团体结算", "skill.group-settlement.v3"}}, nil)
	g := request{Op: "allowPlan", Peer: a.host.Node, PeerReads: true, Tags: []string{"票务日报", "资料检索"}}
	prepareRouteDevice(t, d, routeDevice{book: "票务日报", version: "Q6", body: "票务日报 Q6（今日，" + time.Now().Format("2006-01-02") + "）：海棠团登记成人 23 名，学生 6 名。"}, &g)
	deskDo(t, d, g, nil)
	v := runUnified(t, a, []*station{a, b, d}, planInput{Peers: []string{b.host.Node, d.host.Node}, Goal: "请查票务日报里的海棠团，按本地团体结算技能出一份今天的报价。注明日报和计价规则版本，列出成人和学生人数、各项费用、场次和应付总额。"}, "补充一下，海棠团刚核实有 4 名成人其实是学生，改按学生票结算，总人数不变。")
	answer := strings.ReplaceAll(v.snapshot().Answer, ",", "")
	for _, key := range []string{"Q6", "G17", "19", "10", "1260"} {
		if !strings.Contains(answer, key) {
			t.Errorf("missing %s", key)
		}
	}
	if d.engine.Delegations().Completed == 0 || b.engine.Delegations().Completed == 0 {
		t.Fatal("missing worker or source")
	}
}
func TestLiveUnifiedPython(t *testing.T) {
	unifiedProject(t, "unified-python", "用 Python 做个快递日结小工具，分别处理运单更正、运费核算和日结报表。运单按录入顺序为 A 800克、B 2100克、C 1200克、A 更正为 1100克、C 取消。按单号只认最后一次，取消的单不收费。每单首公斤 800 分，超出的每起始 500 克加 150 分。直接运行 main.py 时对这批内置数据输出一行 JSON，列出有效单数 orders、总重量 grams 和应收分数 cents。", "再补一笔，B 也改成 1500 克了。今天每张有效运单另减 50 分，报表加上总优惠 discount，cents 给实收。", "python main.py", map[string]int{"orders": 2, "grams": 2600, "discount": 100, "cents": 1800})
}
func TestLiveUnifiedGo(t *testing.T) {
	unifiedProject(t, "unified-go", "用 Go 做一个停车场对账小工具，处理进出场记录、计费和每日汇总。今天甲车 08:00 到 09:01，乙车 10:00 到 10:15，丙车 11:00 到 13:30，丁车 14:00 进场未出。每车前 15 分钟免费，超过部分每开始半小时 300 分，单车最多 1200 分。未出场的暂不结算。直接运行时使用上述内置数据，输出一行 JSON，给出已出场车辆数 closed、未出场 open、应收 cents。", "补录丁车 14:46 离场。丙是会员，封顶后打七五折，汇总里增加会员合计减免分数 saved，cents 给折后金额。", "go run .", map[string]int{"closed": 4, "open": 0, "saved": 300, "cents": 2100})
}
func TestLiveUnifiedSwarm(t *testing.T) {
	model := liveRouteModels(t, "unified-swarm")
	a, b := planNode(t, "issuer", offline{}), planNode(t, "reader", model("reader"))
	pairPlan(t, a, b)
	deskDo(t, b, request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{"值班记录"}}, nil)
	nodes := []*station{a, b}
	for _, spec := range []routeDevice{{name: "north", role: "温度测量", point: "S3"}, {name: "rules", role: "保管规程", book: "保管规程", version: "W5", body: "保管规程 W5：室温达到 29 摄氏度就必须转入恒温柜，每柜最多存 12 件，不足一柜按一柜计费，每柜每天 38 元。"}} {
		n := planNode(t, spec.name, offline{})
		pairPlan(t, a, n)
		pairPlan(t, b, n)
		g := request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{spec.role}}
		if spec.point != "" {
			path := filepath.Join(t.TempDir(), "extensions.json")
			exe, err := os.Executable()
			mustPlan(t, err)
			conf, _ := json.Marshal(map[string]any{"probes": []any{map[string]any{"point": spec.point, "command": map[string]any{"path": exe, "dir": filepath.Dir(exe), "args": []string{"--rhyaxon-lab07-simulator", spec.point}}}}})
			mustPlan(t, os.WriteFile(path, conf, 0600))
			stop, err := n.mountExtensions(t.Context(), path)
			mustPlan(t, err)
			t.Cleanup(stop)
			g.Devices = []string{n.peripherals.snapshot()[0].Ref}
			go n.peripherals.watch(t.Context())
		} else {
			g.Tags = append(g.Tags, "资料检索")
			prepareRouteDevice(t, n, spec, &g)
		}
		deskDo(t, n, g, nil)
		mustPlan(t, a.link.refresh(t.Context(), n.host.Node))
		nodes = append(nodes, n)
	}
	v := runUnified(t, a, nodes, planInput{Swarm: true, Discover: true, Entry: b.host.Node, Peers: []string{b.host.Node}, Goal: "麻烦查一下 S3 模拟温度探头现在的读数，再按现行保管规程判断这批 23 件展品今天该不该转入恒温柜，写清读数、规程版本、需要几个柜和费用。"}, "刚收到另外 4 件，一起存两天，请按新的总件数重算柜数和总费用。")
	answer := v.snapshot().Answer
	for _, s := range []string{"29.9", "W5", "27", "228"} {
		if !strings.Contains(answer, s) {
			t.Errorf("missing %s", s)
		}
	}
}
