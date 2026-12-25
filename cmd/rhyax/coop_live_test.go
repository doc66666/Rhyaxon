//go:build mesh && plantrial

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

func TestLiveCoop(t *testing.T) {
	scenario := os.Getenv("RHYAX_COOP_TRIAL")
	switch scenario {
	case "":
		t.Skip("explicit paid test only")
	case "simple", "joint", "replace", "simple-replace", "sources", "engineering", "relay", "boundary":
	default:
		t.Fatal("unknown trial")
	}
	key := os.Getenv("RHYAX_API_KEY")
	os.Unsetenv("RHYAX_API_KEY")
	if key == "" {
		t.Fatal("missing credential")
	}
	var mu sync.Mutex
	var calls, input, cached, output int
	began := time.Now()
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		fmt.Printf("total scenario=%s wall=%v calls=%d input=%d cached=%d output=%d\n", scenario, time.Since(began).Round(time.Millisecond), calls, input, cached, output)
	}()
	model := func(owner string) rhyax.Model {
		m, err := rhyax.NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", key)
		mustPlan(t, err)
		m.UseResponses(true)
		mustPlan(t, m.Configure("", "low", false))
		m.ObservePlanTrial(func(raw []byte) func(rhyax.PlanTrialReceipt) {
			return func(r rhyax.PlanTrialReceipt) {
				mu.Lock()
				defer mu.Unlock()
				calls++
				input += r.Usage.Input
				output += r.Usage.Output
				if r.Usage.InputDetails.Cached != nil {
					cached += *r.Usage.InputDetails.Cached
				}
				fmt.Printf("model %s http=%d ms=%d\n", owner, r.HTTP, r.Elapsed)
			}
		}, nil)
		return m
	}
	if scenario == "boundary" {
		coopBoundaryLive(t, model)
		return
	}
	if scenario == "relay" {
		coopRelayLive(t, model)
		return
	}
	if scenario == "engineering" {
		coopEngineeringLive(t, model)
		return
	}
	if scenario == "sources" {
		coopSources(t, model)
		return
	}
	coopScenario(t, scenario, model, true)
}

// Two material grants hold the only source numbers. No answer or test case
// is put in the task, the planning prompts or the partners' public cards.
func coopSources(t *testing.T, model func(string) rhyax.Model) {
	makeGroup := func(name, document string) *station {
		lead := coopNode(t, name+"/desk", model(name))
		worker := coopNode(t, name+"/work", model(name))
		pairPlan(t, lead, worker)
		var material string
		if document != "" {
			dir := t.TempDir()
			mustPlan(t, os.WriteFile(filepath.Join(dir, "list.md"), []byte(document), 0600))
			manifest := filepath.Join(dir, "catalog.json")
			mustPlan(t, os.WriteFile(manifest, []byte(fmt.Sprintf(`{"collection":"%s","current":"r1","guides":{"r1":"list.md"}}`, name)), 0600))
			stop, err := worker.mountGuides(t.Context(), manifest)
			mustPlan(t, err)
			t.Cleanup(stop)
			material = worker.localResources().Material
		}
		_, err := worker.action(t.Context(), request{Op: "allowPlan", Peer: lead.host.Node, Material: material})
		mustPlan(t, err)
		return lead
	}
	a := makeGroup("east", "东仓到货记录。东仓青柠到货：实收 317 箱，破损 13 箱，破损品报废。")
	b := makeGroup("west", "西仓到货记录。西仓青柠到货：实收 229 箱，破损 18 箱，破损品报废。")
	c := makeGroup("finance", "")
	d := makeGroup("backup", "")
	for _, peer := range []*station{b, c, d} {
		pairPlan(t, a, peer)
	}
	q := coopCommand{Mode: "joint", Goal: "请做青柠采购结算。东仓 east 和西仓 west 各自查自己的到货记录，只报各仓实收、破损和可结算箱数。财务拿到两仓的数字后，按每箱 37 元算货款，破损不结算。请给出合计和一份可下载的 CSV 对账明细。", Parties: []coopParty{{Peer: b.host.Node}, {Peer: c.host.Node}}}
	coopDo(t, b, "settings", "", coopCommand{Manual: "西仓，保管西仓到货记录"})
	for _, p := range []*station{c, d} {
		coopDo(t, p, "settings", "", coopCommand{Manual: "负责财务核算及对账明细"})
	}
	id := coopDo(t, a, "start", "", q).(string)
	approve := func(n *station) {
		inv := coopPhase(t, n, id, "invited")
		if strings.Contains(inv.Spec.Goal, "317") || strings.Contains(inv.Spec.Goal, "229") {
			t.Fatal("source leaked")
		}
		coopDo(t, n, "accept", id, coopCommand{})
	}
	approve(b)
	pending := coopPhase(t, c, id, "invited")
	if pending.Child != "" || len(b.plans.list()) != 0 || len(a.plans.list()) != 0 {
		t.Fatal("planner ran before final consent")
	}
	t.Logf("assignments %+v", pending.Spec.Parties)
	approve(c)
	coopWait(t, a, id, func(j *coopJob) bool {
		return j.Phase == "running" && (j.Reports[0].State == "running" || j.Reports[1].State == "running")
	})
	coopDo(t, a, "add", id, coopCommand{Text: "结算时再扣掉上次预付的 643 元，列出本次还需付多少。"})
	pending = coopWait(t, a, id, func(j *coopJob) bool {
		return j.Reports[0].State == "done" && j.Reports[1].State == "done" && j.Reports[0].Version == 1 && j.Reports[1].Version == 1
	})
	t.Log("sources", pending.Reports[0].Text, pending.Reports[1].Text)
	coopWait(t, c, id, func(j *coopJob) bool { return j.Reports[2].State == "running" })
	coopDo(t, c, "exit", id, coopCommand{})
	coopPhase(t, a, id, "hung")
	q.Previous = id
	q.Inherit = true
	q.Parties[1].Peer = d.host.Node
	id = coopDo(t, a, "start", "", q).(string)
	approve(b)
	approve(d)
	end := coopPhase(t, a, id, "done")
	t.Logf("final=%s", end.Answer)
	if !end.Reports[0].Reused || !end.Reports[1].Reused || end.Child != "" {
		t.Error("branches recomputed")
	}
	replaced := coopPhase(t, d, id, "done")
	if len(replaced.Inputs) != 2 || !strings.Contains(strings.ReplaceAll(replaced.Answer, ",", ""), "18412") || !strings.Contains(strings.ReplaceAll(end.Answer, ",", ""), "18412") {
		t.Errorf("verify receiver inputs %v and result %s", replaced.Inputs, replaced.Answer)
	}
	found := false
	for _, file := range end.Files {
		if strings.HasSuffix(file.Name, ".csv") {
			body, err := os.ReadFile(filepath.Join(a.coop.dir, "deliveries", id, file.Name))
			mustPlan(t, err)
			raw := strings.ReplaceAll(string(body), ",", "")
			if strings.Contains(raw, "18412") && strings.Contains(raw, "304") && strings.Contains(raw, "211") {
				found = true
			}
		}
	}
	if !found {
		t.Error("missing or incomplete CSV")
	}
}
