//go:build mesh && plantrial

package main

import (
	"maps"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestKitchenDeliveredArchive(t *testing.T) {
	path := os.Getenv("RHYAX_KITCHEN_ARCHIVE")
	if path == "" {
		t.Skip("select the completed kitchen archive")
	}
	auditProjectArchive(t, path, "kitchen_oracle.cjs", 1000)
}

// The fault injector observes the planner's chosen graph. It never selects
// module boundaries, writes the contract or feeds expected answers to workers.
func coopBoundaryLive(t *testing.T, model func(string) rhyax.Model) {
	stations, desk := liveEngineeringDesks(t, model, "boundary")
	a := desk("kitchen", "应用集成、命令行交付、端到端验证")
	initial := []*station{
		desk("counter", "订单流水、退订对账、数据质量"),
		desk("menu", "配方换算、物料清单与生产需求"),
		desk("stock", "批次库存、保质期与出库核销"),
		desk("supply", "采购组合优化、供应报价"),
		desk("ledger", "追溯报表与财务核算"),
	}
	spare := []*station{desk("east", "通用软件开发、业务算法与数据处理"), desk("west", "通用软件开发、业务算法与数据处理")}
	q := coopCommand{Mode: "joint", Project: true, Goal: "请开发一套中央厨房当天备餐、领料和采购对账的离线 Node.js 工具。分模块实现，支持程序调用和命令行读入一份 JSON，结果既有 JSON 也有采购 CSV，给出可以直接运行的样例、简短说明和自动化测试。输入有备餐日、订单事件、菜品配方、原料库存批次和供应商的整包报价。订单事件有唯一流水号、菜品和有正负号的份数变动，完全重复的流水只计一次，同号内容不同或汇总后出现负份数要报错。每份菜可用多种原料，配方单位为整数克。先按实际份数汇总各原料，再按最早到期优先从库存领料，同日到期按批号排序，过期批次不能用，到期当天仍可用。缺料时为每种原料选择整包组合，每个报价有唯一编号、每包克数、每包价格（整数分）和最多可买包数，可以混用不同报价。能补齐时依次优先总价低、剩余克数少、总包数少；所有报价都买完也不够时要给出实际缺口。列出菜品净份数、逐原料需求、各批次实领和剩余、采购包数与费用、余料或缺口、采购总额。输入可能乱序，注意跨菜品共用原料和无采购情况。"}
	for _, n := range initial {
		pairPlan(t, a, n)
		q.Parties = append(q.Parties, coopParty{Peer: n.host.Node})
	}
	for _, n := range spare {
		pairPlan(t, a, n)
	}
	id := coopDo(t, a, "start", "", q).(string)
	acceptEngineering(t, stations, id, q)
	j := buildWait(t, a, id, func(j *coopJob) bool {
		n := 0
		for _, r := range j.Reports {
			if r.State == "running" {
				n++
			}
		}
		return n >= 2
	})
	t.Logf("planner %+v contract=%s", j.Spec.Parties, j.Spec.Contract)
	add := func(msg string) { coopDo(t, a, "add", id, coopCommand{Text: msg}); t.Log("amendment", msg) }
	time.Sleep(650 * time.Millisecond)
	add("备餐量需要多留 10% 的余量，按每种原料汇总后向上取整到克。")
	var slots []int
	before := buildWait(t, a, id, func(j *coopJob) bool {
		slots = nil
		for _, state := range []string{"running", "done"} {
			for i, r := range j.Reports {
				if i != j.Index && r.State == state && r.Code != nil && len(r.Code.Tree) > 0 {
					slots = append(slots, i)
				}
			}
		}
		return len(slots) >= 2
	})
	slots = slots[:2]
	t.Log("two withdrawals", slots, before.Reports[slots[0]].State, before.Reports[slots[1]].State)
	for _, k := range slots {
		coopDo(t, stations[before.Spec.Parties[k].Peer], "exit", id, coopCommand{})
	}
	vacancy := buildWait(t, a, id, func(j *coopJob) bool {
		return j.Phase == "running" && j.Reports[slots[0]].State == "left" && j.Reports[slots[1]].State == "left"
	})
	var online []func()
	for _, k := range slots {
		old := stations[vacancy.Spec.Parties[k].Peer]
		online = append(online, offlineWriter(t, old, a, id, vacancy.Reports[k].Code.Tree))
	}
	add("厨房改主意了，取消刚才的统一 10% 余量。改成用户可选填一个全局备料加成百分比，非负整数，省略按零算。仍在每种原料汇总后一次向上取整，明细同时列出原始需求和加成后需求。")
	for m, k := range slots {
		coopDo(t, a, "replace", id, coopCommand{Text: vacancy.Spec.Parties[k].Peer, Parties: []coopParty{{Peer: spare[m].host.Node}}})
	}
	for _, d := range spare {
		inv := coopPhase(t, d, id, "invited")
		if len(inv.Notes) != 2 || len(inv.Build.Transfers) > 0 || len(inv.Build.Starts) > 0 {
			t.Fatal("stale invitation or work before consent")
		}
		coopDo(t, d, "accept", id, coopCommand{})
	}
	buildWait(t, a, id, func(j *coopJob) bool { return j.Reports[slots[0]].Code != nil || j.Reports[slots[1]].Code != nil })
	for _, rejoin := range online {
		rejoin()
	}
	end := buildWait(t, a, id, func(j *coopJob) bool { return j.Phase == "done" })
	if len(end.Build.Moves) != 2 || len(end.Notes) != 2 || end.Spec.Round != 1 || len(end.Build.Checks) == 0 || !strings.Contains(end.Build.Checks[len(end.Build.Checks)-1], "exit 0") {
		t.Fatal("incomplete", end.Build)
	}
	for m, k := range slots {
		if !maps.Equal(end.Build.Seeds[k], vacancy.Reports[k].Code.Tree) {
			t.Fatal("lost seed")
		}
		remote := coopPhase(t, spare[m], id, "done")
		for path, hash := range end.Build.Seeds[k] {
			count := 0
			for _, tx := range remote.Build.Transfers {
				if tx.Path == path && tx.Digest == hash && tx.From == a.host.Node {
					count++
				}
			}
			if count != 1 {
				t.Error("incorrect seed receipt", path, count)
			}
			t.Logf("handoff slot=%d path=%s sha256=%s unchanged=%t", k, path, hash, end.Reports[k].Code.Tree[path] == hash)
		}
	}
	for i, p := range end.Spec.Parties {
		n := stations[p.Peer]
		n.coop.Lock()
		st := coopCopy(n.coop.state.Jobs[id])
		n.coop.Unlock()
		r := end.Reports[i]
		if r.Version != 2 || len(st.Build.Starts) != r.Code.Pass {
			t.Error("wrong version or start count", i)
		}
		for pass, start := range st.Build.Starts {
			if start.Pass != pass+1 || start.Slot != i {
				t.Error("duplicate", start)
			}
		}
		t.Logf("branch %s starts=%+v files=%v", p.Peer, st.Build.Starts, r.Code.Tree)
		for _, tx := range st.Build.Transfers {
			t.Logf("transfer %s -> %s path=%s bytes=%d", tx.From, p.Peer, tx.Path, tx.Bytes)
		}
	}
	t.Log("delivery", end.Build.Folder, verifyBundle(t, a, end).Names(), end.Build.Checks)
}
