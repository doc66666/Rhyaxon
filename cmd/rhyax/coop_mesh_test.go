//go:build mesh

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func coopNode(t *testing.T, id string, model rhyax.Model) *station {
	t.Helper()
	e, err := rhyax.New("", model)
	mustPlan(t, err)
	t.Cleanup(e.Close)
	n := localStation(e, id)
	mustPlan(t, n.connect(t.TempDir(), "127.0.0.1:0"))
	t.Cleanup(func() { n.link.Close() })
	return n
}
func coopDo(t *testing.T, n *station, op, id string, q coopCommand) any {
	t.Helper()
	data, _ := json.Marshal(q)
	out, err := n.action(t.Context(), request{Op: "coop." + op, ID: id, Payload: data})
	mustPlan(t, err)
	return out
}
func coopWait(t *testing.T, n *station, id string, cond func(*coopJob) bool) *coopJob {
	t.Helper()
	var last string
	for until := time.Now().Add(180 * time.Second); ; time.Sleep(35 * time.Millisecond) {
		n.coop.Lock()
		j := coopCopy(n.coop.state.Jobs[id])
		n.coop.Unlock()
		if j == nil {
			if time.Now().After(until) {
				t.Fatal("missing invitation")
			}
			continue
		}
		var states []string
		for _, r := range j.Reports {
			states = append(states, r.State)
		}
		state := j.Phase + " " + strings.Join(states, ",") + " " + j.Reason
		if state != last {
			fmt.Println("flow", n.host.Node, j.Spec.Round, state)
			last = state
		}
		if cond(j) {
			return j
		}
		if j.terminal() || time.Now().After(until) {
			t.Fatalf("unexpected %s child=%s", state, j.Child)
		}
	}
}
func coopPhase(t *testing.T, n *station, id string, p string) *coopJob {
	t.Helper()
	return coopWait(t, n, id, func(j *coopJob) bool { return j.Phase == p })
}
func coopFixture(owner string, profiles *atomic.Int32) rhyax.Model {
	return modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		switch in.Role {
		case "profile":
			profiles.Add(1)
			return "核算、复核", nil
		case "navigator":
			if strings.Contains(in.Goal, "members") {
				return `{"parts":[{"role":"核对出库","depends":[]},{"role":"汇总","depends":[0]}]}`, nil
			}
			return fmt.Sprintf(`{"steps":[{"id":"calc","node":"%s/work","check":"核算"}]}`, owner), nil
		case "reconcile":
			if strings.Contains(in.Goal, "replyFormat") {
				return `{"answer":"120"}`, nil
			}
			return "总价 120，含追加\n```csv\nqty,total\n3,120\n```", nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
		if strings.Contains(in.Goal, "swarm") {
			return `{"action":"complete","text":"120"}`, nil
		}
		return "120", nil
	})
}
func TestCoopSwarmProgress(t *testing.T) {
	var calls atomic.Int32
	model := coopFixture("west", &calls)
	origin := coopNode(t, "east/desk", model)
	receiver := coopNode(t, "west/desk", model)
	release := make(chan struct{})
	worker := coopNode(t, "west/private", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		select {
		case <-release:
			return `{"action":"complete","text":"120"}`, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}))
	pairPlan(t, receiver, worker)
	pairPlan(t, origin, receiver)
	_, err := worker.action(t.Context(), request{Op: "allowSwarm", Peer: receiver.host.Node})
	mustPlan(t, err)
	id := coopDo(t, origin, "start", "", coopCommand{Mode: "simple", Goal: "整理交班摘要", Parties: []coopParty{{Peer: receiver.host.Node}}}).(string)
	coopPhase(t, receiver, id, "invited")
	coopDo(t, receiver, "accept", id, coopCommand{})
	var report coopReport
	for until := time.Now().Add(12 * time.Second); time.Now().Before(until); time.Sleep(40 * time.Millisecond) {
		origin.coop.Lock()
		report = coopCopy(origin.coop.state.Jobs[id].Reports[0])
		origin.coop.Unlock()
		if report.Progress != nil || report.State == "failed" {
			break
		}
	}
	close(release)
	raw, _ := json.Marshal(report)
	if report.Progress == nil || *report.Progress != (coopProgress{Steps: 1, Active: 1}) || bytes.Contains(raw, []byte(worker.host.Node)) {
		t.Fatalf("expected aggregate-only running receipt, got %s", raw)
	}
	if coopPhase(t, origin, id, "done").Reports[0].Progress != nil {
		t.Fatal("running counters survived delivery")
	}
}

func TestCoopLifecycle(t *testing.T) {
	for _, scenario := range []string{"simple", "joint", "replace", "simple-replace"} {
		t.Run(scenario, func(t *testing.T) {
			var profiles atomic.Int32
			coopScenario(t, scenario, func(owner string) rhyax.Model { return coopFixture(owner, &profiles) }, false)
		})
	}
}
func TestCoopPolicies(t *testing.T) {
	var calls atomic.Int32
	model := coopFixture("a", &calls)
	a, b, c := coopNode(t, "a/main", model), coopNode(t, "b/main", model), coopNode(t, "c/main", model)
	pairPlan(t, a, b)
	pairPlan(t, b, c)
	if _, err := a.startCoop(coopCommand{Mode: "simple", Goal: "x", Parties: []coopParty{{Peer: b.host.Node}, {Peer: c.host.Node}}}); err == nil {
		t.Fatal("accepted multiple simple targets")
	}
	coopDo(t, b, "settings", "", coopCommand{Name: "保留", Manual: "手动职责", Auto: []coopRule{{Peer: a.host.Node, Simple: true}}})
	b.coopCard(t.Context())
	profile := b.coopCard(t.Context())
	if profile.Name != "保留" || profile.Manual != "手动职责" || calls.Load() != 1 {
		t.Fatal(profile, calls.Load())
	}
	id, err := c.startCoop(coopCommand{Goal: "x", Mode: "simple", Parties: []coopParty{{Peer: b.host.Node}}})
	mustPlan(t, err)
	coopPhase(t, b, id, "invited")
	if _, err = b.startCoop(coopCommand{Previous: id, Goal: "x", Mode: "simple", Parties: []coopParty{{Peer: a.host.Node}}}); err == nil {
		t.Fatal("recursive delegation")
	}
	if err = a.coopCall(t.Context(), b.host.Node, a.coopEpoch(b.host.Node), "control", coopWire{ID: id, Action: "run"}, nil); err == nil {
		t.Fatal("foreign control")
	}
	coopDo(t, b, "exit", id, coopCommand{})
	coopPhase(t, c, id, "hung")
	if coopDAG(2, func(i int) []int { return []int{1 - i} }) {
		t.Fatal("cycle")
	}
}

func coopScenario(t *testing.T, scenario string, model func(string) rhyax.Model, live bool) {
	simple, replace := strings.HasPrefix(scenario, "simple"), strings.Contains(scenario, "replace")
	makeSubnet := func(owner string) (*station, *station) {
		lead := coopNode(t, owner+"/desk", model(owner))
		worker := coopNode(t, owner+"/work", model(owner))
		pairPlan(t, lead, worker)
		op := "allowPlan"
		if simple {
			op = "allowSwarm"
		}
		_, err := worker.action(t.Context(), request{Op: op, Peer: lead.host.Node})
		mustPlan(t, err)
		return lead, worker
	}
	a, own := makeSubnet("east")
	b, _ := makeSubnet("west")
	pairPlan(t, a, b)
	var replacement *station
	if replace {
		replacement, _ = makeSubnet("north")
		pairPlan(t, a, replacement)
	}
	q := coopCommand{Mode: "joint", Goal: "为书展写一份可直接发给财务的结算单。本地清点售出的普通票共 38 张，每张 45 元，其中 3 张全额退款。合作方清点套票 16 张，每张 80 元，全部有效。最后给出两类净票款、合计和扣掉 120 元场租后的结余。", Parties: []coopParty{{Peer: b.host.Node}}}
	note := "再扣 55 元现场清洁费，补一份 CSV 明细。"
	expect := "2680"
	if simple {
		q.Mode = "simple"
		q.Goal = "请帮我做一份露营配货单。27 人，每人带 3 瓶水，每箱 12 瓶，只能买整箱，每箱 24 元。列出买几箱、剩几瓶和水费。"
		note = "另加一笔 19 元送货费，给出含运费总支出。"
		expect = "187"
		if !replace {
			coopDo(t, b, "settings", "", coopCommand{Auto: []coopRule{{Peer: a.host.Node, Simple: true}}})
		}
	}
	if replace && !simple {
		q.Goal = "给印刷厂做一份报价单。我们这边先核算 320 本手册每本 6 元、另收 80 元制版费的印刷小计。合作方根据印刷小计按九折结算，再加 75 元运费。给出小计、折扣金额与应付总额。"
		note = "客户另外要 28 元防水包装，包装费不打折。报价单加上这一项和最终应付总额。"
		expect = "1903"
	}
	if replace && simple {
		q.Goal = "请核一下咖啡店今天的豆耗。开店有 6 袋豆，每袋 500 克，卖了 93 杯，每杯 18 克，问还剩几克。"
		note = "另外试喝用掉 76 克，更新剩余克数。"
		expect = "1250"
	}
	id := coopDo(t, a, "start", "", q).(string)
	accept := func(n *station) {
		j := coopPhase(t, n, id, "invited")
		if j.Child != "" || j.Bound {
			t.Fatal("started before acceptance")
		}
		coopDo(t, n, "accept", id, coopCommand{})
	}
	if !simple || replace {
		accept(b)
	}
	j := coopPhase(t, a, id, "running")
	if !j.Bound {
		t.Fatal("missing topology barrier")
	}
	if live {
		// Wait for actual dispatch rather than just the global running flag.
		coopWait(t, a, id, func(current *coopJob) bool {
			for _, r := range current.Reports {
				if r.State == "running" {
					return true
				}
			}
			return false
		})
		time.Sleep(320 * time.Millisecond)
		fmt.Println("user amendment", note)
	}
	coopDo(t, a, "add", id, coopCommand{Text: note})
	if replace {
		if !simple {
			coopWait(t, a, id, func(j *coopJob) bool { return j.Reports[0].State == "done" && j.Reports[0].Version == 1 })
		} else {
			coopWait(t, b, id, func(j *coopJob) bool { return j.Child != "" })
		}
		coopDo(t, b, "exit", id, coopCommand{})
		prior := coopPhase(t, a, id, "hung")
		if !simple {
			t.Log("retained", prior.Reports[0].Text)
		}
		q.Previous = id
		q.Inherit = true
		q.Parties = []coopParty{{Peer: replacement.host.Node}}
		id = coopDo(t, a, "start", "", q).(string)
		accept(replacement)
	}
	if !live {
		coopPhase(t, a, id, "running")
		coopDo(t, a, "pause", id, coopCommand{})
		time.Sleep(420 * time.Millisecond)
		coopDo(t, a, "resume", id, coopCommand{})
	}
	end := coopPhase(t, a, id, "done")
	if len(end.Notes) != 1 || len(end.Files) == 0 {
		t.Fatal("missing edit/delivery")
	}
	if !simple && replace && !end.Reports[0].Reused {
		t.Fatal("unnecessary recompute")
	}
	if simple && (end.Child != "" || len(own.plans.list()) != 0 || end.Index != -1) {
		t.Fatal("origin delegated internally")
	}
	target := b
	if replace {
		target = replacement
	}
	remote := coopPhase(t, target, id, "done")
	if remote.Child == "" || target.plans.get(remote.Child).snapshot().Swarm != simple || target.plans.get(remote.Child).snapshot().Parent != id {
		t.Fatal("wrong local execution mode")
	}
	if !live && simple {
		payload := bytes.Repeat([]byte{1, 2, 3, 4, 5}, 60000)
		share, err := target.shareCoop(t.Context(), id, "artifact.bin", payload)
		mustPlan(t, err)
		name, err := a.fetchCoop(t.Context(), id, share.ID)
		mustPlan(t, err)
		rec := httptest.NewRecorder()
		a.coopDownload(rec, httptest.NewRequest("GET", "/api/delivery?id="+id+"&name="+name, nil))
		if !bytes.Equal(rec.Body.Bytes(), payload) {
			t.Fatal("attachment differs")
		}
		if _, _, err = a.coopPath(id, "../owner-desk.json"); err == nil {
			t.Fatal("unapproved file")
		}
	}
	fmt.Printf("final scenario=%s reuse=%v artifacts=%d text=%s\n", scenario, end.Reports[0].Reused, len(end.Files), end.Answer)
	if live && !strings.Contains(strings.ReplaceAll(end.Answer, ",", ""), expect) {
		t.Errorf("expected %s", expect)
	}
}

func TestCoopInlineCSV(t *testing.T) {
	s := &station{}
	s.coop.dir = t.TempDir()
	j := &coopJob{Spec: coopSpec{ID: "C-test"}, Answer: "[CSV](data:text/csv;charset=utf-8,%EF%BB%BF项目,金额%0D%0A应付,18412%0D%0A) [不可取回](file:///C:/never)"}
	s.coopDeliverLocked(j)
	if len(j.Files) != 2 || !strings.HasSuffix(j.Files[1].Name, ".csv") {
		t.Fatal("expected inline CSV only")
	}
	rec := httptest.NewRecorder()
	s.coop.state.Jobs = map[string]*coopJob{j.Spec.ID: j}
	s.coopDownload(rec, httptest.NewRequest("GET", "/api/delivery?id=C-test&name="+j.Files[1].Name, nil))
	if !strings.Contains(rec.Body.String(), "应付,18412") {
		t.Fatal("invalid CSV")
	}
}

func TestCoopReuseProvenance(t *testing.T) {
	s := &station{}
	b := &s.coop
	b.ctx = t.Context()
	b.runs = map[string]*coopRun{}
	prior := &coopJob{Spec: coopSpec{ID: "C-prior", Origin: "origin/pc", Mode: "joint", Goal: "count", Round: 1,
		Parties: []coopParty{{Peer: "source/pc", Role: "report"}}}, OriginPin: "paired", Index: 0, Phase: "stopped", Notes: []string{"v2"},
		Reports: []coopReport{{State: "done", Text: "actual", Version: 1, Graph: []coopStep{{Name: "count"}}}}}
	next := coopCopy(prior)
	next.Spec.ID = "C-current"
	next.Spec.Round++
	next.Spec.Until = time.Now().Add(time.Hour).UnixMilli()
	next.Phase = "accepted"
	next.Reports[0] = coopReport{State: "accepted"}
	b.state.Jobs = map[string]*coopJob{prior.Spec.ID: prior, next.Spec.ID: next}
	defer b.wg.Wait()
	defer b.run(next).cancel()
	cmd := coopWire{ID: next.Spec.ID, Previous: prior.Spec.ID, Action: "reuse", Notes: next.Notes, Inputs: []string{"forged"}}
	for _, mutate := range []func(*coopJob){
		func(j *coopJob) { j.OriginPin = "other" },
		func(j *coopJob) { j.Spec.Goal = "other" },
		func(j *coopJob) { j.Notes = []string{"v1"} },
		func(j *coopJob) { j.Spec.Parties[0].Role = "other" },
		func(j *coopJob) { j.Reports[0].Version = 0 },
		func(j *coopJob) { j.Spec.Parties[0].Depends = []int{1} },
	} {
		bad := coopCopy(prior)
		mutate(bad)
		b.state.Jobs[prior.Spec.ID] = bad
		if _, err := s.coopControlLocked(next, cmd); err == nil {
			t.Fatal("accepted mismatched source")
		}
	}
	b.state.Jobs[prior.Spec.ID] = prior
	result, err := s.coopControlLocked(next, cmd)
	if err != nil || result.Text != "actual" || !result.Reused {
		t.Fatalf("untrusted prior output: %+v, %v", result, err)
	}
}

func TestCoopRevisionBarrier(t *testing.T) {
	j := &coopJob{Spec: coopSpec{Parties: []coopParty{{}, {}, {Depends: []int{0}}}},
		Reports: []coopReport{{State: "done", Text: "old"}, {State: "running"}, {State: "running"}}, Notes: []string{"update"}}
	if _, ok := j.depends(2); ok {
		t.Fatal("outdated upstream accepted")
	}
	j.Reports[0] = coopReport{State: "done", Text: "new", Version: 1}
	got, ok := j.depends(2)
	if !ok || len(got) != 1 || got[0] != "new" {
		t.Fatal("unrelated branch blocked or leaked", got)
	}
}

func TestCoopRestartRequiresConsent(t *testing.T) {
	dir := t.TempDir()
	s := &station{fingerprint: "local-key", host: &bridge.Host{Node: "east/main"}}
	until := time.Now().Add(time.Hour)
	job := &coopJob{Spec: coopSpec{ID: "C-active", Origin: s.host.Node, Until: until.UnixMilli()}, Phase: "running", Paused: true, Child: "S-active", Reports: []coopReport{{State: "done", Text: "saved result"}}}
	state := coopState{Local: s.fingerprint, Jobs: map[string]*coopJob{job.Spec.ID: job}}
	raw, err := json.Marshal(state)
	mustPlan(t, err)
	mustPlan(t, os.WriteFile(filepath.Join(dir, "collaboration.json"), raw, 0600))
	mustPlan(t, s.openCoop(dir))
	defer s.closeCoop()
	got := s.coop.state.Jobs[job.Spec.ID]
	if got.Phase != "hung" || got.Paused || got.Reports[0].Text != "saved result" || len(s.coop.runs) != 0 {
		t.Fatal("unexpected restart", got)
	}
	record := planRecord{Version: 1, Resume: continuation{Local: s.fingerprint, Until: until}, View: planProgress{ID: job.Child, Parent: job.Spec.ID, Phase: "running"}}
	raw, err = json.Marshal(record)
	mustPlan(t, err)
	path := filepath.Join(dir, job.Child+".json")
	mustPlan(t, os.WriteFile(path, raw, 0600))
	mustPlan(t, s.restorePlans(dir))
	if _, err = os.Stat(path); !os.IsNotExist(err) || len(s.plans.items) > 0 {
		t.Fatal("detached child survived restart", err)
	}
}
