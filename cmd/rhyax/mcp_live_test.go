//go:build mesh && plantrial

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	mc "github.com/doc66666/Rhyaxon/internal/extensions/mcp"
)

func mcpTrial(t *testing.T, mode, goal, change string, swarm, skill bool) *voyage {
	t.Helper()
	reads := new(trialReads)
	model := liveRouteModels(t, mode, reads.observe, func(node string, b []byte) {
		if node != "issuer" {
			fmt.Printf("handoff node=%s amended=%t\n", node, bytes.Contains(b, []byte(change)))
		}
		for _, private := range []string{"repo_path", "mcp-tools", "mcp_server_git", "mcp_server_time", "mcp__archive__write", "mcp__history__commit"} {
			if bytes.Contains(b, []byte(private)) {
				t.Errorf("%s received private setup field %s", node, private)
			}
		}
		if node == "issuer" && bytes.Contains(b, []byte("mcp__")) {
			t.Errorf("issuer received private function definitions")
		}
	})
	service := "普通"
	if skill {
		service = "整单加急"
	}
	configs := realMCP(t, service)
	a := planNode(t, "issuer", model("issuer"))
	nodes := []*station{a}
	op := "allowPlan"
	if swarm {
		op = "allowSwarm"
	}
	for _, cfg := range configs {
		n := planNode(t, cfg.ID, model(cfg.ID))
		root := t.TempDir()
		manifest := map[string]any{"mcp": []mc.Config{cfg}}
		g := request{Op: op, Peer: a.host.Node, PeerReads: true}
		for _, p := range cfg.Tools {
			g.Tags = append(g.Tags, "mcp."+cfg.ID+"."+p.Alias)
		}
		if cfg.ID == "history" {
			g.Tags = append(g.Tags, "版本历史", "运费核算")
			if skill {
				mustPlan(t, os.Mkdir(filepath.Join(root, "express"), 0700))
				mustPlan(t, os.WriteFile(filepath.Join(root, "express", "SKILL.md"), []byte("---\ndescription: 展会通行证的加急优惠规则\n---\n优惠单 J74，展会通行证免整单加急费，按现行基础单价，每满 30 套再减 22 元，不足一组不减。"), 0600))
				manifest["skills"] = []any{map[string]any{"id": "express", "revision": "v1", "delegated": true, "shareDescription": true}}
				g.Tags = append(g.Tags, "skill.express.v1")
			}
		}
		if cfg.ID == "archive" {
			g.Tags = append(g.Tags, "运输调度", "资料检索")
		}
		raw, _ := json.Marshal(manifest)
		file := filepath.Join(root, "extensions.json")
		mustPlan(t, os.WriteFile(file, raw, 0600))
		stop, err := n.mountExtensions(t.Context(), file)
		mustPlan(t, err)
		t.Cleanup(stop)
		if status := n.mcp.Status(); len(status) != 1 || len(status[0].Available) != len(cfg.Tools) {
			t.Fatalf("not ready %+v", status)
		}
		for _, existing := range nodes {
			pairPlan(t, existing, n)
		}
		deskDo(t, n, g, nil)
		mustPlan(t, a.link.refresh(t.Context(), n.host.Node))
		nodes = append(nodes, n)
	}
	in := planInput{Goal: goal, Discover: true, Swarm: swarm}
	if swarm {
		in.Entry = nodes[1].host.Node
		in.Peers = []string{in.Entry}
	}
	// Preserve the tool evidence separately from the final task verdict.
	// A blocked quote can still have successful, correctly scoped lookups.
	t.Cleanup(func() {
		reads.check(t, "issuer", nil, []string{"BX-731", "R7", "WX-52"})
		switch mode {
		case "mcp-dispatch":
			reads.check(t, "archive", []string{"BX-731"}, []string{"R7"})
			reads.check(t, "history", []string{"R7"}, []string{"BX-731"})
			reads.check(t, "clock", nil, []string{"timezone"})
		case "mcp-window":
			reads.check(t, "archive", []string{"WX-52"}, []string{"BX-731"})
			reads.check(t, "clock", []string{"Europe/Berlin"}, nil)
			reads.check(t, "history", nil, []string{"R7"})
		case "mcp-combined":
			reads.check(t, "archive", []string{"BX-731"}, nil)
			reads.check(t, "history", []string{"R7", "J74"}, nil)
			reads.check(t, "clock", []string{"06:45"}, nil)
		}
	})
	v := runUnified(t, a, nodes, in, change)
	if mode == "mcp-window" {
		reads.checkOpening(t, v.snapshot().Answer)
	}
	return v
}

// Mentioning the clock reading while rejecting it is not a completed ticket.
func (r *trialReads) checkOpening(t *testing.T, answer string) {
	t.Helper()
	r.mu.Lock()
	raw := r.results["clock"]
	r.mu.Unlock()
	if !deliveredOpening(answer, raw) {
		t.Error("missing or unconfirmed opening time matching a Berlin clock reading")
	}
}

var openingDateTime = regexp.MustCompile(`"datetime"\s*:\s*"([^"]+)"`)
var localCalendarDate = regexp.MustCompile(`(\d{4})\s*年\s*(\d{1,2})\s*月\s*(\d{1,2})\s*日`)

func deliveredOpening(answer, raw string) bool {
	_, note, ok := strings.Cut(answer, "开单")
	if !ok {
		return false
	}
	note = localCalendarDate.ReplaceAllStringFunc(note, func(text string) string {
		m := localCalendarDate.FindStringSubmatch(text)
		return fmt.Sprintf("%s-%02s-%02s", m[1], m[2], m[3])
	})
	for _, phrase := range []string{"待核实", "暂不填", "无法确认", "待填", "不能作为", "留空", "未填写", "暂缺", "未能核准"} {
		if strings.Contains(note, phrase) {
			return false
		}
	}
	for _, receipt := range strings.Split(raw, "\n") {
		if !strings.Contains(receipt, "Europe/Berlin") {
			continue
		}
		for _, m := range openingDateTime.FindAllStringSubmatch(receipt, -1) {
			stamp, err := time.Parse(time.RFC3339, m[1])
			if err == nil && strings.Contains(note, stamp.Format(time.DateOnly)) && strings.Contains(note, stamp.Format(time.TimeOnly)) {
				return true
			}
		}
	}
	return false
}

func TestMCPWindowDelivery(t *testing.T) {
	raw := `{"source":"mcp.clock.now","receivedAtUTC":"2026-12-24T12:34:54Z","result":{"timezone":"Europe/Berlin","datetime":"2026-12-24T13:34:54+01:00"}}`
	if !deliveredOpening("开单时间 2026-12-24 13:34:54（柏林）", raw) {
		t.Fatal("matching reading was refused")
	}
	if !deliveredOpening("便签开单时间（查询时的柏林当地时间）：2026 年 12 月 24 日 13:34:54 CET（UTC+01:00）。", raw) {
		t.Fatal("matching localized date refused")
	}
	for _, text := range []string{
		"WX-52 青屿 15:15–19:30",
		"开单时间 2026-12-24 12:34:54",
		"开单时间 2026-12-18 13:34:54",
		"开单时间 2026年12月24日 13:34:53",
		"开单时间：待核实，暂不填写。柏林时钟返回 2026-12-24 13:34:54，不能作为正式开单时间。",
	} {
		if deliveredOpening(text, raw) {
			t.Fatal("incorrectly accepted", text)
		}
	}
}

func TestLiveMCPDispatch(t *testing.T) {
	v := mcpTrial(t, "mcp-dispatch", "查一下调度档案里的纽约发上海那张单子，根据费率仓库最新的版本记录算普通发运要多少钱。给我调度单号、现行费率版本、数量和金额。", "这单改成整单加急，给我加急费和最终应付，数量不变。", false, false)
	checkDelivery(t, v, "BX-731", "R7", "104", "57", "1201")
}
func TestLiveMCPWindow(t *testing.T) {
	v := mcpTrial(t, "mcp-window", "查一下调度档案的冬季值班表。柏林那班由哪个组负责？帮我核准值班开始时对应的上海当地日期和时间，附上表号与时区换算依据。便签上还需要柏林此刻的日期和时间，精确到秒，作为开单时间。", "结束时间也换算给我，列出上海这边完整的值班窗口。", true, false)
	checkDelivery(t, v, "WX-52", "青屿", "15:15", "19:30")
}
func TestLiveMCPCombined(t *testing.T) {
	v := mcpTrial(t, "mcp-combined", "帮我核对纽约到上海的调度档案，用费率仓库的版本记录算展会通行证加急发运的优惠后总价，同时换算上海仓的交接日期和时间。我要给仓库看单号、费率和优惠编号、各项金额及时间依据。", "实际少装了 1 个整箱，按剩余箱数重算；交接时刻不变。", false, true)
	checkDelivery(t, v, "BX-731", "R7", "J74", "96", "990", "06:45")
}
