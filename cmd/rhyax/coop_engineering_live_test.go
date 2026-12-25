//go:build mesh && plantrial

package main

import (
	"archive/zip"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Only the goal, user amendment and ordinary user profiles enter the live
// model. Neither the fault schedule nor any test answers are model inputs.
func coopEngineeringLive(t *testing.T, model func(string) rhyax.Model) {
	stations, desk := liveEngineeringDesks(t, model, "engineering")
	a := desk("expo", "应用集成、命令行工具和端到端测试")
	halls := desk("halls", "场馆地图、步行导航与图算法")
	events := desk("events", "场次数据清洗、时间标准化与校验")
	routes := desk("routes", "组合优化、预算分配和路线选择")
	reserve := desk("reserve", "通用软件开发、数据处理和算法实现")
	for _, p := range []*station{halls, events, routes, reserve} {
		pairPlan(t, a, p)
	}
	q := coopCommand{Mode: "joint", Project: true, Parties: []coopParty{{Peer: halls.host.Node}, {Peer: events.host.Node}, {Peer: routes.host.Node}},
		Goal: "请做一套能在展会现场离线使用的 Node.js 观展行程规划工具，分模块实现，可以在其他程序里调用，也能从命令行读入一份 JSON 并输出推荐行程。输入包含场地清单、场地间的双向步行时间、观众的起点和出发时间、门票总预算，以及当天活动的编号、场地、起止时间、票价和兴趣分。时间用 HH:mm，路程按分钟，钱用整数分。剔除时间无效、场地不存在及编号重复的场次，说明原因。步行可以经过其他场地，活动要全程参加，恰好赶到可以参加。请找出预算内兴趣分总和最高的行程，平分时先选花费低的，再选走路少的。输出活动顺序、每段路程、总分、花费和剩余预算，没有合适活动也要正常返回。请配一份能试用的示例、简短使用说明和自动化测试，确认各模块接起来能跑。"}
	id := coopDo(t, a, "start", "", q).(string)
	acceptEngineering(t, stations, id, q)
	note := "临时多了一个闭馆安排。观众可以指定离场地点和最迟离场时间，行程结束后还得来得及走到出口，最后这段也计入步行总时长。原本不指定离场安排的用法继续可用。"
	victim, old, _ := leaveDuringDevelopment(t, a, stations, id, note)
	coopDo(t, a, "exit", id, coopCommand{})
	paused := coopPhase(t, a, id, "hung")
	if len(paused.Notes) != 1 || len(paused.Reports[victim].Code.Tree) == 0 {
		t.Fatal("lost checkpoint")
	}
	q.Previous = id
	q.Inherit = true
	for k, p := range q.Parties {
		if p.Peer == old {
			q.Parties[k].Peer = reserve.host.Node
		}
	}
	id = coopDo(t, a, "start", "", q).(string)
	acceptEngineering(t, stations, id, q)
	end := buildWait(t, a, id, func(j *coopJob) bool { return j.Phase == "done" })
	if !end.Build.Frozen || !maps.Equal(paused.Reports[victim].Code.Tree, end.Build.Seeds[victim]) || len(end.Notes) != 1 {
		t.Fatal("lost inherited state")
	}
	verifyEngineeringTakeover(t, a, reserve, stations, id, end, victim)
}

func liveEngineeringDesks(t *testing.T, model func(string) rhyax.Model, scenario string) (map[string]*station, func(string, string) *station) {
	t.Helper()
	base, err := filepath.Abs("../../.local")
	mustPlan(t, err)
	mustPlan(t, os.MkdirAll(base, 0700))
	root, err := os.MkdirTemp(base, "live-coop-"+scenario+"-")
	mustPlan(t, err)
	t.Log("trial", root)
	stations := map[string]*station{}
	desk := func(owner, manual string) *station {
		n := buildDesk(t, owner, filepath.Join(root, owner), model(owner))
		coopDo(t, n, "settings", "", coopCommand{Manual: manual})
		stations[n.host.Node] = n
		return n
	}

	return stations, desk
}
func acceptEngineering(t *testing.T, stations map[string]*station, id string, q coopCommand) {
	t.Helper()
	for _, p := range q.Parties {
		n := stations[p.Peer]
		j := coopPhase(t, n, id, "invited")
		if !j.Spec.Project || j.Bound {
			t.Fatal("missing project consent")
		}
		coopDo(t, n, "accept", id, coopCommand{})
	}

}
func leaveDuringDevelopment(t *testing.T, a *station, stations map[string]*station, id, note string) (int, string, *coopJob) {
	t.Helper()
	active := func(j *coopJob) int {
		n := 0
		for _, r := range j.Reports {
			if r.State == "running" {
				n++
			}
		}
		return n
	}
	j := buildWait(t, a, id, func(j *coopJob) bool { return active(j) >= 2 })
	t.Logf("planner %+v contract=%s", j.Spec.Parties, j.Spec.Contract)
	time.Sleep(650 * time.Millisecond)
	coopDo(t, a, "add", id, coopCommand{Text: note})
	t.Log("added", note)
	victim := -1
	before := buildWait(t, a, id, func(j *coopJob) bool {
		if active(j) < 2 {
			return false
		}
		for i, r := range j.Reports {
			if i != j.Index && r.State == "running" && r.Code != nil && len(r.Code.Tree) > 0 {
				for name := range r.Code.Tree {
					if strings.HasSuffix(name, ".mjs") || strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".cjs") {
						victim = i
						return true
					}
				}
			}
		}
		return false
	})
	old := before.Spec.Parties[victim].Peer
	t.Logf("departing %s running=%d acknowledged=%v", old, active(before), before.Reports[victim].Code.Tree)
	coopDo(t, stations[old], "exit", id, coopCommand{})

	vacant := buildWait(t, a, id, func(j *coopJob) bool { return j.Phase == "running" && j.Reports[victim].State == "left" })
	if len(vacant.Notes) != 1 || len(vacant.Reports[victim].Code.Tree) == 0 {
		t.Fatal("lost checkpoint")
	}
	return victim, old, vacant
}
func verifyEngineeringTakeover(t *testing.T, a, reserve *station, stations map[string]*station, id string, end *coopJob, victim int) {
	t.Helper()
	held := coopPhase(t, reserve, id, "done")
	for name, hash := range end.Build.Seeds[victim] {
		found := false
		for _, recv := range held.Build.Transfers {
			if recv.Path == name && recv.Digest == hash && recv.From == a.host.Node {
				found = true
			}
		}
		if !found {
			t.Error("replacement did not receive", name, hash)
		}
		t.Logf("takeover path=%s sha256=%s unchanged=%t", name, hash, end.Reports[victim].Code.Tree[name] == hash)
	}
	if len(end.Build.Checks) == 0 || !strings.Contains(end.Build.Checks[len(end.Build.Checks)-1], "exit 0") {
		t.Fatal("no successful integration check")
	}
	f := verifyBundle(t, a, end)
	for i, r := range end.Reports {
		if r.Version != 1 {
			t.Error("old revision", i)
		}
		t.Logf("branch %d %s code=%+v inherited=%v", i, end.Spec.Parties[i].Peer, r.Code, r.Reused)
	}
	for _, n := range stations {
		n.coop.Lock()
		for _, job := range n.coop.state.Jobs {
			for _, recv := range job.Build.Transfers {
				fmt.Printf("transfer round=%d from=%s to=%s path=%s bytes=%d\n", job.Spec.Round, recv.From, n.host.Node, recv.Path, recv.Bytes)
			}
		}
		n.coop.Unlock()
	}
	t.Log("delivered", end.Build.Folder, f.Names(), end.Build.Checks)
}

// This opt-in audit runs separately, strictly after the live trial. It only
// opens an already delivered archive; no model client or credentials required.
func TestExpoDeliveredArchive(t *testing.T) {
	path := os.Getenv("RHYAX_EXPO_ARCHIVE")
	if path == "" {
		t.Skip("select the completed expo archive")
	}
	auditProjectArchive(t, path, "expo_oracle.cjs", 500)
}

func TestMicrogridDeliveredArchive(t *testing.T) {
	path := os.Getenv("RHYAX_MICROGRID_ARCHIVE")
	if path == "" {
		t.Skip("select the completed microgrid archive")
	}
	auditProjectArchive(t, path, "microgrid_oracle.cjs", 1000)
}

func auditProjectArchive(t *testing.T, path, oracle string, count int) {
	t.Helper()
	z, err := zip.OpenReader(path)
	mustPlan(t, err)
	defer z.Close()
	f := rhyax.ProjectFiles{}
	for _, item := range z.File {
		r, e := item.Open()
		mustPlan(t, e)
		raw, e := io.ReadAll(io.LimitReader(r, 256<<10+1))
		r.Close()
		mustPlan(t, e)
		mustPlan(t, f.Merge(rhyax.ProjectFiles{item.Name: string(raw)}))
	}
	check, err := os.ReadFile(filepath.Join("testdata", oracle))
	mustPlan(t, err)
	mustPlan(t, f.Merge(rhyax.ProjectFiles{"independent.cjs": string(check)}))
	out, code, err := f.Run(t.Context(), "node independent.cjs")
	if err != nil || code != 0 || !strings.Contains(out, fmt.Sprintf(`"checked":%d`, count)) {
		t.Fatalf("oracle exit=%d %v %s", code, err, out)
	}
	t.Log(out)
}
