//go:build mesh && plantrial

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/bridge"
)

type trialSkill struct{ id, rev, desc, body string }

func writeTrialSkills(t *testing.T, root string, set ...trialSkill) string {
	t.Helper()
	var skills []any
	for _, sk := range set {
		mustPlan(t, os.MkdirAll(filepath.Join(root, sk.id), 0700))
		body := "---\nname: " + sk.id + "\ndescription: " + sk.desc + "\n---\n" + sk.body
		mustPlan(t, os.WriteFile(filepath.Join(root, sk.id, "SKILL.md"), []byte(body), 0600))
		skills = append(skills, map[string]any{"id": sk.id, "revision": sk.rev, "delegated": true, "shareDescription": true})
	}
	path := filepath.Join(root, "catalog.json")
	raw, _ := json.Marshal(map[string]any{"skills": skills})
	mustPlan(t, os.WriteFile(path, raw, 0600))
	return path
}

func installTrialSkills(t *testing.T, n *station, set ...trialSkill) string {
	t.Helper()
	root := t.TempDir()
	stop, err := n.mountExtensions(t.Context(), writeTrialSkills(t, root, set...))
	mustPlan(t, err)
	t.Cleanup(stop)
	return root
}

// Count only actual tool outputs, not schemas, user messages or final answers.
type trialReads struct {
	mu      sync.Mutex
	results map[string]string
}

func (r *trialReads) observe(name string, raw []byte) {
	var req struct {
		Input []struct{ Type, Output string }
	}
	if json.Unmarshal(raw, &req) != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.results == nil {
		r.results = map[string]string{}
	}
	for _, x := range req.Input {
		if x.Type == "function_call_output" && x.Output != "" {
			r.results[name] += "\n" + x.Output
		}
	}
}
func (r *trialReads) check(t *testing.T, name string, expected, excluded []string) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, key := range expected {
		if !strings.Contains(r.results[name], key) {
			t.Errorf("missing tool result %s on %s", key, name)
		}
	}
	for _, key := range excluded {
		if strings.Contains(r.results[name], key) {
			t.Errorf("unexpected tool result %s on %s", key, name)
		}
	}
}
func checkDelivery(t *testing.T, v *voyage, expected ...string) {
	t.Helper()
	answer := strings.ReplaceAll(v.snapshot().Answer, ",", "")
	for _, key := range expected {
		if !strings.Contains(answer, key) {
			t.Errorf("missing %s in delivery", key)
		}
	}
}

var unrelated = trialSkill{"manual-b", "v1", "常温包装破损补贴和破损赔付", "破损赔付表 D937，每件 7 元。"}

func TestLiveSkillsAuto(t *testing.T) {
	reads := new(trialReads)
	model := liveRouteModels(t, "skills-auto", reads.observe)
	a := planNode(t, "issuer", offline{})
	b := planNode(t, "hall", model("hall"))
	installTrialSkills(t, b, trialSkill{"manual-a", "v1", "展品入库时根据库温安排恒温柜并计费", "入库规程 K731，库温达到 29.5°C 时每柜最多放 9 件，每柜每天 47 元，不足一柜算一柜。其余情况入普通库，每件每天 2 元。"}, unrelated)
	pairPlan(t, a, b)
	g := request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{"展品入库", "skill.manual-a.v1", "skill.manual-b.v1"}}
	prepareRouteDevice(t, b, routeDevice{point: "S3"}, &g)
	t.Cleanup(func() { _ = b.peripherals.remove(g.Devices[0]) })
	deskDo(t, b, g, nil)
	v := runUnified(t, a, []*station{a, b}, planInput{Swarm: true, Entry: b.host.Node, Peers: []string{b.host.Node}, Goal: "展厅刚送来 25 件展品。按库房当前温度和入库规程，存放两天要多少钱？把温度、规程编号和存放安排一起告诉我。"}, "又到了 4 件同批展品，和前面的一起入库，存放时间不变。")
	checkDelivery(t, v, "K731", "29.9", "376")
	reads.check(t, "hall", []string{"K731", "29.9"}, []string{"D937"})
}

func TestLiveSkillsCompose(t *testing.T) {
	reads := new(trialReads)
	model := liveRouteModels(t, "skills-compose", reads.observe)
	a := planNode(t, "issuer", model("issuer"))
	b := planNode(t, "packing", model("packing"))
	c := planNode(t, "transport", model("transport"))
	installTrialSkills(t, b, trialSkill{"manual-a", "v2", "瓷器出库装箱与耗材计价", "装箱表 P318。每箱最多 7 件，尾箱单独算一箱。每箱自重 3 千克，每件瓷器重 2 千克。耗材每箱 19 元。"}, unrelated)
	installTrialSkills(t, c, trialSkill{"manual-c", "v3", "瓷器专线，按毛重和箱数核算整票运价", "专线表 F862。整票毛重前 40 千克收费 93 元，超过部分每起始 6 千克加收 11 元，每箱另收保价费 8 元。"}, unrelated)
	grantPlan(t, a, b, "瓷器出库装箱", "耗材计价", "skill.manual-a.v2", "skill.manual-b.v1")
	grantPlan(t, a, c, "瓷器专线运价", "保价费", "skill.manual-c.v3", "skill.manual-b.v1")
	pairPlan(t, b, c)
	v := runUnified(t, a, []*station{a, b, c}, planInput{Peers: []string{b.host.Node, c.host.Node}, Goal: "瓷器库今天要发 26 件瓷器走专线。按库房的装箱表和物流部的专线表给我一份出库报价，列明两个表的编号、箱数、整票毛重、耗材、运费、保价费和应付合计。"}, "客户又加了 5 件同款瓷器，合成一票出库。")
	// 31 pieces, 5 boxes, 77 kg, 95 + 93 + 7*11 + 40.
	checkDelivery(t, v, "P318", "F862", "77", "95", "40", "305")
	reads.check(t, "packing", []string{"P318"}, []string{"F862", "D937"})
	reads.check(t, "transport", []string{"F862"}, []string{"P318", "D937"})
}

func TestLiveSkillsRevision(t *testing.T) {
	reads := new(trialReads)
	model := liveRouteModels(t, "skills-revision", reads.observe)
	a := planNode(t, "issuer", offline{})
	b := planNode(t, "hall", model("hall"))
	root := installTrialSkills(t, b, trialSkill{"manual-a", "v1", "展品寄存的团体报价", "报价表 V418，每件寄存 17 元，每批另收 23 元。"})
	pairPlan(t, a, b)
	g := request{Op: "allowSwarm", Peer: a.host.Node, Tags: []string{"展品寄存", "skill.manual-a.v1"}}
	prepareRouteDevice(t, b, routeDevice{point: "S5"}, &g)
	ref := g.Devices[0]
	t.Cleanup(func() { _ = b.peripherals.remove(ref) })
	grant, err := b.action(t.Context(), g)
	mustPlan(t, err)
	in := planInput{Swarm: true, Entry: b.host.Node, Peers: []string{b.host.Node}, Goal: "博物馆这一批要寄存 12 件展品，按团体报价给出收费明细、表号和应付总额。"}
	change := "这批再加 3 件展品，仍按同一批结算。"
	first := runUnified(t, a, []*station{a, b}, in, change, func() {
		writeTrialSkills(t, root, trialSkill{"manual-a", "v2", "展品寄存的团体报价", "报价表 V629，每件寄存 21 元，每批另收 31 元。"})
		_, err := b.action(t.Context(), request{Op: "skills.reload"})
		mustPlan(t, err)
		mustPlan(t, b.host.WithdrawDevice(grant.(bridge.Share).ID, g.Devices[0]))
		next := g
		next.Devices = nil
		next.Tags = []string{"展品寄存", "skill.manual-a.v2"}
		deskDo(t, b, next, nil)
		fmt.Println("activated v2 for new grants and withdrew S5 during first order")
	})
	checkDelivery(t, first, "V418", "278")
	if strings.Contains(first.snapshot().Answer, "V629") {
		t.Fatal("mixed versions")
	}
	g.Devices = nil
	if _, err = b.action(t.Context(), g); err == nil {
		t.Fatal("retired edition admitted")
	}
	reads.check(t, "hall", []string{"V418"}, []string{"V629"})
	reads.mu.Lock()
	reads.results = nil
	reads.mu.Unlock()
	second := runUnified(t, a, []*station{a, b}, in, change)
	checkDelivery(t, second, "V629", "346")
	if strings.Contains(second.snapshot().Answer, "V418") {
		t.Fatal("mixed versions")
	}
	reads.check(t, "hall", []string{"V629"}, []string{"V418"})
}
