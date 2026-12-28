//go:build mesh && plantrial

package main

import (
	"maps"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Only the goal, user amendment and ordinary user profiles enter the live
// model. Neither the fault schedule nor any test answers are model inputs.
func coopRelayLive(t *testing.T, model func(string) rhyax.Model) {
	stations, desk := liveEngineeringDesks(t, model, "relay")
	a := desk("park", "应用集成、命令行工具和端到端测试")
	metering := desk("meter", "时序数据质量与数据导入")
	tariff := desk("tariff", "时段规则、计价与结算")
	storage := desk("storage", "储能调度、组合优化和算法设计")
	audit := desk("audit", "账单核对、能耗统计和报表导出")
	reserve := desk("reserve", "通用软件开发、数学建模和数据处理")
	for _, p := range []*station{metering, tariff, storage, audit, reserve} {
		pairPlan(t, a, p)
	}
	q := coopCommand{Mode: "joint", Project: true, Parties: []coopParty{{Peer: metering.host.Node}, {Peer: tariff.host.Node}, {Peer: storage.host.Node}, {Peer: audit.host.Node}},
		Goal: "帮园区做一套离线的 Node.js 微电网调度和对账工具，分模块实现，能被其他程序调用，也能在命令行读入 JSON，输出调度结果和逐小时 CSV 明细。每天从零点开始，支持连续 1 到 24 小时的预测。每小时有用电负荷和光伏发电量，记录可能乱序，重复或缺小时、负数、分时电价区间重叠或漏覆盖都要指出来。电价区间左闭右开，单价是非负整数分。电池有容量、初始电量、期末最低电量和每小时最大充放电量，不计损耗，电量和动作都按整数度算。光伏多余可弃，禁止向电网倒卖、不允许电池放电超过当小时的净负荷，允许买电充电。全程满足负荷，让总电费最低，总电费包括每小时购电费和按全程最大单小时购电量收取的一次需量费，需量单价可配置。平价时优先选总充放电量更小的方案。明细列出每小时的充放电、余电、购电、弃光和费用，并汇总峰值、两项费用及合计。无可行解要明确说明。请给一份可以试用的示例、简短说明和自动化测试，确认模块接起来可以运行。"}
	id := coopDo(t, a, "start", "", q).(string)
	acceptEngineering(t, stations, id, q)
	note := "临时接到限电通知，部分小时可以单独指定电网购电上限，设为零代表停电。请在调度中满足这些限制，在逐小时明细里标出哪些小时触及了上限，没填限额时保持原来的行为。"
	victim, old, vacant := leaveDuringDevelopment(t, a, stations, id, note)
	resume := offlineWriter(t, stations[old], a, id, vacant.Reports[victim].Code.Tree)
	began := time.Now()
	progress := -1
	during := buildWait(t, a, id, func(j *coopJob) bool {
		for k, r := range vacant.Reports {
			if k == victim || r.State != "running" || j.upstream(k, victim) {
				continue
			}
			now := j.Reports[k]
			if now.Code != nil && now.Code.Request == r.Code.Request && (now.State == "done" || !maps.Equal(now.Code.Tree, r.Code.Tree)) {
				progress = k
				return true
			}
		}
		return time.Since(began) > 15*time.Second
	})
	t.Logf("vacancy duration=%v continued=%d", time.Since(began), progress)
	if progress >= 0 {
		t.Logf("same request %s %s files %d -> %d", during.Spec.Parties[progress].Peer, during.Reports[progress].Code.Request, len(vacant.Reports[progress].Code.Tree), len(during.Reports[progress].Code.Tree))
	}
	swapParty(t, a, id, old, reserve)
	buildWait(t, reserve, id, func(j *coopJob) bool { return len(j.Build.Starts) > 0 && len(j.Build.Transfers) > 0 })
	resume()
	end := buildWait(t, a, id, func(j *coopJob) bool { return j.Phase == "done" })
	if len(end.Build.Moves) != 1 || end.Spec.Round != 1 || !maps.Equal(vacant.Reports[victim].Code.Tree, end.Build.Seeds[victim]) || len(end.Notes) != 1 {
		t.Fatal("lost handoff")
	}
	for k, p := range end.Spec.Parties {
		n := stations[p.Peer]
		n.coop.Lock()
		job := coopCopy(n.coop.state.Jobs[id])
		n.coop.Unlock()
		t.Logf("starts %s %+v", p.Peer, job.Build.Starts)
		if len(job.Build.Starts) != end.Reports[k].Code.Pass {
			t.Error("dispatch count mismatch", p.Peer)
		}
		for l, event := range job.Build.Starts {
			if event.Slot != k || event.Pass != l+1 {
				t.Error("duplicate dispatch", event)
			}
		}
	}
	verifyEngineeringTakeover(t, a, reserve, stations, id, end, victim)
}
