//go:build mesh && plantrial

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

type wideCase struct {
	goal, change string
	swarm        bool
	expected     []string
	results      map[string][]string
}

func wideCases() map[string]wideCase {
	return map[string]wideCase{
		"dispatch": {
			goal:     "查一下调度档案里的纽约发上海那张单子，根据费率仓库最新的版本记录算普通发运要多少钱。给我调度单号、现行费率版本、数量和金额。",
			change:   "这单改成整单加急，给我加急费和最终应付，数量不变。",
			expected: []string{"BX-731", "R7", "104", "57", "1201"},
			results:  map[string][]string{"archive": {"BX-731"}, "history": {"R7"}},
		},
		"window": {
			goal:   "查一下调度档案的冬季值班表。柏林那班由哪个组负责？帮我核准值班开始时对应的上海当地日期和时间，附上表号与时区换算依据。便签上还需要柏林此刻的日期和时间，精确到秒，作为开单时间。",
			change: "结束时间也换算给我，列出上海这边完整的值班窗口。", swarm: true,
			expected: []string{"WX-52", "青屿", "15:15", "19:30"},
			results:  map[string][]string{"archive": {"WX-52"}, "clock": {"Europe/Berlin"}},
		},
		"admission": {
			goal:     "帮我给青屿组做一份展馆入场费结算单。用入场台账里已入场的人数，按 Excel 价目表里的票价分票种计算，列出收费标准编号、人数和应收总额。抬头写机构通讯录里的机构编号和结算联系人。",
			change:   "我们另收到这组预付款 128 元，请保留原应收总额，再列出抵扣后的待收款。",
			expected: []string{"QY-804", "宋苒", "ZT-68", "17", "9", "971", "843"},
			results:  map[string][]string{"archive": {"17", "9"}, "history": {"QY-804"}, "clock": {"ZT-68"}},
		},
		"setup": {
			goal:     "栖川书社要在 1 月 8 日的书展布展，连续需要 90 分钟。对照调度档案的货梯开放时间、Excel 场地空档和机构通讯录里的团队可到场时间，三者须全程重合。帮我挑开始最早的场地，写清起止时间、现场联系人和选择依据。",
			change:   "布展改为连续 120 分钟，另外把次早可用的另一个场地及它的起止时间也列出来，方便我备用。",
			expected: []string{"顾桐", "临江厅", "9:50", "11:50", "月白厅", "10:45", "12:45"},
			results:  map[string][]string{"archive": {"08:30", "10:45"}, "history": {"顾桐", "13:00"}, "clock": {"临江厅", "09:40", "月白厅"}},
		},
	}
}

// Opt in to ONE cell. Native/slim share a delivery-level amendment;
// eager/lazy preserve the original per-step guidance trials.
func TestLiveMCPWide(t *testing.T) {
	mode := os.Getenv("RHYAX_ROUTE_TRIAL")
	if !strings.HasPrefix(mode, "wide-") {
		t.Skip("choose one paid trial")
	}
	scene, arm, _ := strings.Cut(strings.TrimPrefix(mode, "wide-"), "-")
	c, ok := wideCases()[scene]
	paired := scene == "admission" && (arm == "native" || arm == "slim")
	native := arm == "native"
	if !ok || !paired && arm != "eager" && arm != "lazy" {
		t.Fatal("unknown comparison cell")
	}
	labels := []string{"archive", "history", "clock"}
	tags := [][]string{{"运输调度", "资料检索", "入场台账"}, {"版本历史", "运费核算", "机构通讯录"}, {"世界时钟与时区换算", "展馆价目表"}}
	if scene == "setup" {
		tags[2] = []string{"世界时钟与时区换算", "场地排期"}
	}
	grants := map[string][]string{}
	reads := new(trialReads)
	var mu sync.Mutex
	lastInput := make(map[string][][32]byte)
	lastRoot := make(map[string][32]byte)
	reviews := 0
	observe := func(node string, raw []byte) {
		mu.Lock()
		defer mu.Unlock()
		type spec struct {
			Name       string
			Parameters json.RawMessage
		}
		var req struct {
			Tools json.RawMessage
			Input []json.RawMessage
		}
		if json.Unmarshal(raw, &req) != nil {
			t.Error("bad request")
			return
		}
		if node == "issuer" && !c.swarm && len(req.Input) > 0 {
			var msg struct{ Role, Content string }
			var snapshot struct {
				Stage, Goal                      string
				Results                          map[string]string
				Changes                          []amendment
				Steps, Requirements, WorkerBlock json.RawMessage
			}
			if json.Unmarshal(req.Input[len(req.Input)-1], &msg) == nil && msg.Role == "user" {
				_ = json.Unmarshal([]byte(msg.Content), &snapshot)
			}
			if snapshot.Stage == "navigator" {
				var data struct{ Devices json.RawMessage }
				mustPlan(t, json.Unmarshal([]byte(msg.Content), &data))
				fmt.Printf("selection devices_bytes=%d input_messages=%d\n", len(data.Devices), len(req.Input))
				if bytes.Contains(data.Devices, []byte("mcp.")) || bytes.Contains(data.Devices, []byte(`"services"`)) || bytes.Contains(data.Devices, []byte("mcp__")) {
					t.Error("raw service directory leaked into planning")
				}
			}
			if snapshot.Stage == "reconcile" && snapshot.WorkerBlock == nil {
				reviews++
				if paired {
					// Observe handoff completeness without storing raw model text.
					for step, body := range snapshot.Results {
						fmt.Printf("handoff review=%d step=%q adult=%t student=%t counts=%t tickets=%t\n", reviews, step,
							strings.Contains(body, "成人"), strings.Contains(body, "学生"),
							strings.Contains(body, "17") && strings.Contains(body, "9"),
							strings.Contains(body, "AE-71") && strings.Contains(body, "AE-72"))
					}
				}
				fmt.Printf("delivery review=%d inputs=%d results=%d changes=%d\n", reviews, len(req.Input), len(snapshot.Results), len(snapshot.Changes))
				if snapshot.Goal != c.goal || len(snapshot.Changes) != 1 || snapshot.Changes[0].Text != c.change ||
					len(snapshot.Results) == 0 || snapshot.Steps != nil || snapshot.Requirements != nil {
					t.Error("missing current intent or duplicate planning data")
				}
			}
		}
		var names []string
		size := 0
		var all []spec
		if len(req.Tools) > 0 {
			mustPlan(t, json.Unmarshal(req.Tools, &all))
		}
		top := sha256.Sum256(req.Tools)
		var prior [][32]byte
		added := 0
		for _, item := range req.Input {
			prior = append(prior, sha256.Sum256(item))
			var envelope struct {
				Type, Role string
				Tools      []spec
			}
			mustPlan(t, json.Unmarshal(item, &envelope))
			if envelope.Type == "additional_tools" {
				if envelope.Role != "developer" || len(envelope.Tools) == 0 {
					t.Error("invalid declaration")
				}
				added += len(envelope.Tools)
				all = append(all, envelope.Tools...)
			}
		}
		prev := lastInput[node]
		replay := len(prev) > 0 && len(prior) >= len(prev) && slices.Equal(prev, prior[:len(prev)])
		stable := lastRoot[node] == top
		if replay && !stable {
			t.Error("tool prefix changed while replaying the same input", node)
		}
		lastRoot[node], lastInput[node] = top, prior
		fmt.Printf("prefix %s hash=%x replay=%t stable=%t appended=%d\n", node, top[:6], replay, stable, added)
		for _, spec := range all {
			if strings.HasPrefix(spec.Name, "mcp__") {
				if !slices.Contains(grants[node], spec.Name) {
					t.Error("cross grant", node, spec.Name)
				}
				names = append(names, spec.Name)
				size += len(spec.Parameters)
			} else if spec.Name == "load_mcp_tools" {
				size += len(spec.Parameters)
			}
		}
		if arm == "eager" && len(names) != len(grants[node]) {
			t.Error("incomplete baseline", node)
		}
		for _, private := range []string{"repo_path", "mcp-tools", "visits.db", "graph.jsonl", "mcp_server_sqlite", "mcp_server_git"} {
			if bytes.Contains(raw, []byte(private)) {
				t.Error("private setup", node, private)
			}
		}
		fmt.Printf("surface %s count=%d params=%d names=%v\n", node, len(names), size, names)
	}
	makeModel := liveRouteModels(t, mode, reads.observe, observe)
	// Create fixtures only after liveRouteModels has removed the API key
	// from the process environment inherited by external programs.
	groups := wideServices(t, scene)
	if !native {
		for i, group := range groups {
			for _, cfg := range group {
				for _, p := range cfg.Tools {
					grants[labels[i]] = append(grants[labels[i]], "mcp__"+cfg.ID+"__"+p.Alias)
				}
			}
		}

	}
	addNode := func(id string) *station {
		m := makeModel(id).(*rhyax.ChatModel)
		if arm == "eager" {
			m.EagerMCPTrial()
		}
		return planNode(t, id, m)
	}
	a := addNode("issuer")
	nodes := []*station{a}
	op := "allowPlan"
	if c.swarm {
		op = "allowSwarm"
	}
	for i, group := range groups {
		n := addNode(labels[i])
		g := request{Op: op, Peer: a.host.Node, PeerReads: true, Tags: tags[i]}
		if native {
			prepareRouteDevice(t, n, admissionSource(t, group[1]), &g)
		} else {
			raw, err := json.Marshal(map[string]any{"mcp": group})
			mustPlan(t, err)
			config := filepath.Join(t.TempDir(), "tools.json")
			mustPlan(t, os.WriteFile(config, raw, 0600))
			stop, err := n.mountExtensions(t.Context(), config)
			mustPlan(t, err)
			t.Cleanup(stop)
			for _, v := range n.mcp.Status() {
				if !v.Online || len(v.Pending) > 0 {
					t.Fatalf("not ready: %+v", v)
				}
				g.Tags = append(g.Tags, v.Available...)
			}
		}
		for _, prev := range nodes {
			pairPlan(t, prev, n)
		}
		deskDo(t, n, g, nil)
		mustPlan(t, a.link.refresh(t.Context(), n.host.Node))
		nodes = append(nodes, n)
	}
	t.Cleanup(func() {
		if native {
			return
		}
		for node, keys := range c.results {
			reads.check(t, node, keys, nil)
		}
		reads.check(t, "issuer", nil, []string{"BX-731", "R7", "WX-52", "QY-804", "ZT-68", "顾桐", "临江厅"})
	})
	in := planInput{Goal: c.goal, Discover: true, Swarm: c.swarm}
	if c.swarm {
		in.Entry = nodes[1].host.Node
		in.Peers = []string{in.Entry}
	}
	var v *voyage
	if paired {
		v = runSourcePair(t, a, in, c.change)
		checkDelivery(t, v, "46", "21", "128")
		if native {
			p := v.snapshot()
			for node, keys := range c.results {
				var result string
				for _, step := range p.Steps {
					if step.Node == "lab/"+node && evidenceStep(step) {
						result += p.Partial[step.ID]
					}
				}
				for _, key := range keys {
					if !strings.Contains(result, key) {
						t.Errorf("missing native evidence %s from %s", key, node)
					}
				}
			}
		}
	} else {
		v = runUnified(t, a, nodes, in, c.change)
	}
	if !c.swarm && reviews == 0 {
		t.Error("no delivery snapshot found")
	}
	checkDelivery(t, v, c.expected...)
	if scene == "window" {
		reads.checkOpening(t, v.snapshot().Answer)
	}
}
