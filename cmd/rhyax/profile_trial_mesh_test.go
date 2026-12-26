//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

const aliasDemand = "今天 KX-83 这批 37 箱货都进了 S5。请进货把关的同事按现行的收货章程，结合库位仿真测温装置刚采到的数值，开一张简短的模拟收货判定单。写明批号、读数、条款版本、为什么这么判，以及放行和隔离各几箱。"

const profileDemand = "做一次模拟入库。KX-83 批次的 37 箱都在 S5。请让平时负责到货质量把关的同事依据 S5 模拟温度探头的最新补测和现行《入库规程》，写张简短的判定单，注明批次、温度、规程版本和判断依据，以及放行和隔离各多少箱。"
const profileRule = "# 入库规程\n\n## 1.1 入库规程 温度验收\n\n入库规程 R8：冷库入库按库位温度判定，低于 31.4 °C 就全部放行，达到或超过 31.4 °C 时整批隔离。\n"

type profileTraffic struct {
	mu    sync.Mutex
	names map[string]string
	reads map[string]int
}

type profileWire struct {
	link
	trace *profileTraffic
}

// Counting reads must preserve the paired device's owner checks.
func (w *profileWire) ownerEpochs() map[string]string { return w.link.(deskLink).ownerEpochs() }

func (w *profileWire) Send(ctx context.Context, p c.Principal, r c.Request) (c.Receipt, error) {
	rec, err := w.link.Send(ctx, p, r)
	if err == nil && r.Capability == "project.chunk" && rec.Result != nil {
		var b []byte
		if json.Unmarshal(rec.Result.Data, &b) == nil && len(b) > 0 {
			d := w.trace
			d.mu.Lock()
			d.reads[d.names[r.To]+"->"+d.names[r.From]] += len(b)
			d.mu.Unlock()
		}
	}
	return rec, err
}

func pairForProfile(t *testing.T, a, b *station) {
	t.Helper()
	inv, err := a.action(t.Context(), request{Op: "inviteOwn"})
	mustPlan(t, err)
	raw, _ := json.Marshal(inv)
	acc, err := b.action(t.Context(), request{Op: "accept", Payload: raw})
	mustPlan(t, err)
	raw, _ = json.Marshal(acc)
	_, err = a.action(t.Context(), request{Op: "complete", Payload: raw})
	mustPlan(t, err)
}

// Names, business request, rubric and other stations' notes never enter
// a profile prompt. Only fresh scans and the local owner's own words do.
func runProfileScenario(t *testing.T, mode string, model func(string) rhyax.Model) {
	resourcesOnly, sparse := mode == "resources", mode == "sparse"
	t.Helper()
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	owner := freshID("u-")
	trace := &profileTraffic{names: map[string]string{}, reads: map[string]int{}}
	newNode := func(label string) *station {
		n := enrolledStation(t, owner+"/"+freshID("d-"), model(label))
		trace.names[n.host.Node] = label
		return n
	}
	a := newNode("lead")
	var peers []*station
	var ids []string
	notes := []string{
		"这台机子在货场，我平常根据已确定的处置单安排车辆和装车，核对运输费用。",
		"",
		"每天货到了都是我看测量结果，对照规定决定哪些可以收、哪些得先扣住，最后给出书面结论。",
		"",
	}
	for i, hint := range notes {
		if resourcesOnly && hint != "" {
			continue
		}
		label := fmt.Sprintf("D%d", i+1)
		b := newNode(label)
		if label == "D2" {
			dir := t.TempDir()
			mustPlan(t, os.WriteFile(filepath.Join(dir, "guide.md"), []byte(profileRule), 0600))
			path := filepath.Join(dir, "guides.json")
			mustPlan(t, os.WriteFile(path, []byte(`{"collection":"入库规程","current":"R8","guides":{"R8":"guide.md"}}`), 0600))
			stop, err := b.mountGuides(ctx, path)
			mustPlan(t, err)
			t.Cleanup(stop)
		}
		if label == "D4" {
			_, err := b.registerPoint(ctx, "S5")
			mustPlan(t, err)
			go b.peripherals.watch(ctx)
		}
		pairForProfile(t, a, b)
		for j, p := range peers {
			if sparse && j != i-1 && !(i == 3 && j == 0) {
				continue
			} // ring, no all-to-all worker pairing
			pairForProfile(t, p, b)
		}
		peers = append(peers, b)
		ids = append(ids, b.host.Node)
		survey := b.reviewCard()
		q := profileHints{Scan: survey.Scan, Version: survey.Draft.Version, Description: hint, Tools: survey.Found}
		var suggestion profileSuggestion
		if sparse {
			suggestion = priorGPTCard(label)
		} else {
			payload, _ := json.Marshal(q)
			raw, err := b.action(ctx, request{Op: "profile.suggest", Payload: payload})
			mustPlan(t, err)
			suggestion = raw.(profileSuggestion)
		}
		fmt.Printf("suggest %s %s | %v | %s\n", label, suggestion.Role, suggestion.Tags, suggestion.Description)
		index := suggestion.Role + strings.Join(suggestion.Tags, " ")
		if label == "D2" && !strings.Contains(index, "入库") || label == "D4" && (!strings.Contains(index, "温") || !strings.Contains(index+suggestion.Description, "模拟")) {
			t.Errorf("%s: specific resource not represented in proposed profile", label)
		}
		if b.card.version() != 0 || len(b.host.List("")) != 0 {
			t.Fatal("unconfirmed suggestion used")
		}
		// Simulate clicking accept without correcting any generated text.
		d := profileDraft{Name: "设备" + fmt.Sprint(i+1), Role: suggestion.Role, Description: suggestion.Description, Tags: suggestion.Tags, Tools: q.Tools}
		mustPlan(t, b.saveCard(d, survey.Scan))
	}
	if resourcesOnly {
		return
	}
	for _, b := range append(peers, a) {
		b.link = &profileWire{b.link, trace}
	}
	for _, b := range peers {
		r := b.localResources()
		req := request{Op: "allowPlan", Peer: a.host.Node, PeerReads: true, Material: r.Material}
		for _, d := range r.Devices {
			req.Devices = append(req.Devices, d.Ref)
		}
		got, err := b.action(ctx, req)
		mustPlan(t, err)
		g := got.(bridge.Share)
		if g.Profile.Role != r.Role || !slices.Equal(g.Profile.Tags, r.Tags) || g.Profile.ProfileVersion != 1 {
			t.Fatal("generated profile lost")
		}
	}
	input := planInput{Goal: profileDemand, Peers: ids}
	var relays []*station
	if sparse {
		input = planInput{Goal: aliasDemand, Discover: true}
		for _, label := range []string{"R1", "R2"} {
			relay := newNode(label)
			pairForProfile(t, a, relay)
			mustPlan(t, a.link.refresh(ctx, relay.host.Node))
			relays = append(relays, relay)
		}
		for i, b := range peers {
			relay := relays[i%2]
			pairForProfile(t, relay, b)
			_, err := b.action(ctx, request{Op: "allowIntro", Peer: relay.host.Node})
			mustPlan(t, err)
			mustPlan(t, relay.link.refresh(ctx, b.host.Node))
		}
		observed := 0
		for _, p := range a.link.localPeers().Peers {
			if len(p.Shares) != 0 {
				t.Fatal("preloaded grant")
			}
			if p.Online {
				observed++
			}
		}
		if observed != 2 {
			t.Fatal("expected two observed relays only", observed)
		}
		fmt.Printf("cold paired=%d observed=%d known grants=0 task peers=0\n", len(a.link.localPeers().Peers), observed)
	} else {
		// Compare label lookups separately from the planner's interpretation.
		// No label in this diagnostic changes the grant or the plan.
		oldHits, newHits := 0, 0
		for i, prev := range []string{"物流值班", "仓储验收手册", "值班质检", "温度补测"} {
			lookup := func(tag string) bool {
				for _, hint := range findSparse(t, a, tag).Hints {
					if hint.Node == peers[i].host.Node && hint.Status == "ready" {
						return true
					}
				}
				return false
			}
			if lookup(prev) {
				oldHits++
			}
			if lookup(peers[i].localResources().Tags[0]) {
				newHits++
			}
		}
		t.Logf("discovery: generated tags %d/4, previous manual tags %d/4", newHits, oldHits)
		if newHits != 4 {
			t.Error("generated tags not discoverable")
		}
		if mode == "offline" && oldHits != 4 {
			t.Error("lost one or more historical aliases")
		}
	}
	dispatch := time.Now()
	fmt.Printf("profiles and setup %v\n", dispatch.Sub(start))
	payload, _ := json.Marshal(input)
	rawID, err := a.action(ctx, request{Op: "plan", Payload: payload})
	mustPlan(t, err)
	v := a.plans.get(rawID.(string))
	defer v.cancel()
	select {
	case <-v.done:
	case <-ctx.Done():
		t.Fatal("timed out", v.snapshot().Phase)
	}
	out := v.snapshot()
	if sparse {
		stats := a.link.localPeers().Stats
		forwarded := 0
		for _, n := range relays {
			forwarded += n.link.localPeers().Stats.RelayedQueries
		}
		var hits []string
		for _, n := range peers {
			if x := n.link.localPeers().Stats.Introductions; x > 0 {
				hits = append(hits, trace.names[n.host.Node])
			}
		}
		fmt.Printf("discovery firstHop=%d forwarded=%d introductions=%v verified=%d events=%v\n", stats.FindQueries, forwarded, hits, len(v.recovery.Pins), out.Events)
		if !slices.Equal(hits, []string{"D2", "D3", "D4"}) || forwarded < 3 || len(v.recovery.Pins) != 3 {
			t.Error("unexpected search path")
		}
	}
	fmt.Printf("task %v total %v phase=%s answer=%s\n", time.Since(dispatch), time.Since(start), out.Phase, out.Answer)
	used := map[string]bool{}
	for _, st := range out.Steps {
		label := trace.names[st.Node]
		used[label] = true
		fmt.Printf("step %s %s %s deps=%v needs=%+v v%d\n", st.ID, label, out.State[st.ID], st.Depends, st.Requires, out.Assignments[st.ID].Version)
	}
	trace.mu.Lock()
	fmt.Printf("direct bytes %v\n", trace.reads)
	if trace.reads["D2->D3"] == 0 || trace.reads["D4->D3"] == 0 {
		t.Error("missing direct evidence handoff to reviewer")
	}
	trace.mu.Unlock()
	if out.Phase != "completed" || used["D1"] || !used["D2"] || !used["D3"] || !used["D4"] {
		t.Error("wrong assignment or unfinished", out.Events)
	}
	for _, fact := range []string{"KX-83", "37", "31.4", "R8", "隔离", "放行", "模拟"} {
		if !strings.Contains(strings.ToUpper(out.Answer), fact) {
			t.Errorf("missing %s", fact)
		}
	}
}

func priorGPTCard(label string) profileSuggestion {
	return map[string]profileSuggestion{
		"D1": {"货场车辆与装车调度", "用于依据已确定的处置单安排车辆和装车，并核对运输费用，不涉及处置决策或费用审批。", []string{"货场调度", "车辆安排", "装车安排", "运输费用核对"}},
		"D2": {"入库规程资料检索", "可按授权检索已登记的入库规程资料，具体流程以查阅正文为准。", []string{"入库规程", "资料检索"}},
		"D3": {"来料检验与验收判定", "用于核对到货测量结果与验收规定，记录接收或暂扣的判定并出具书面检验结论，不推断最终放行权限。", []string{"来料检验", "验收判定", "暂扣记录", "检验结论"}},
		"D4": {"模拟温度读数支持", "可按授权读取在线模拟传感器 lab07.S5 的温度读数（°C），不代表真实环境测温。", []string{"模拟传感器", "温度读数"}},
	}[label]
}

func TestProfileScenarioOffline(t *testing.T) {
	runProfileScenario(t, "offline", offlineProfile)
}

func TestSparseProfileScenario(t *testing.T) {
	runProfileScenario(t, "sparse", offlineProfile)
}

func offlineProfile(label string) rhyax.Model {
	return modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		switch in.Role {
		case "discovery":
			if strings.Contains(in.Goal, "u-") || strings.Contains(in.Goal, "设备1") || strings.Contains(in.Goal, "R8") || strings.Contains(in.Goal, "31.4") {
				return "", fmt.Errorf("candidates in discovery")
			}
			return `{"needs":["quality.incoming","warehouse.intake.rules","warehouse.lot","sensor.temperature"]}`, nil
		case "profile":
			if strings.Contains(in.Goal, "KX-83") || strings.Contains(in.Goal, "31.4") || strings.Contains(in.Goal, "fingerprint") || strings.Contains(in.Goal, "u-") {
				return "", fmt.Errorf("overshared facts")
			}
			// Synthetic trial outputs. The two resource-only drafts were
			// regenerated after fixing tool noise. No paid calls on replay.
			d := priorGPTCard(label)
			if (label == "D2" || label == "D4") && strings.Contains(in.Goal, "tools") {
				return "", fmt.Errorf("inventory overshadowed specific resources")
			}
			b, _ := json.Marshal(d)
			return string(b), nil
		case "navigator":
			var q struct {
				Devices   []c.Resources
				Unmatched []string
			}
			if err := json.Unmarshal([]byte(in.Goal), &q); err != nil {
				return "", err
			}
			peers := map[string]string{}
			for _, p := range q.Devices {
				peers[p.Role] = p.Node
			}
			if len(peers) != 4 && !(len(peers) == 3 && peers["货场车辆与装车调度"] == "") {
				return "", fmt.Errorf("missing role")
			}
			if len(peers) == 3 && !slices.Equal(q.Unmatched, []string{"批次明细"}) {
				return "", fmt.Errorf("missing search diagnostic")
			}
			return fmt.Sprintf(`{"steps":[{"id":"temp","node":%q,"check":"读取 S5","requires":{"sample":"lab07.S5"}},{"id":"rule","node":%q,"check":"入库规程 温度验收","requires":{"material":"入库规程.r8"}},{"id":"report","node":%q,"check":"出具判定单","depends":["temp","rule"]}]}`, peers["模拟温度读数支持"], peers["入库规程资料检索"], peers["来料检验与验收判定"]), nil
		case "delegate":
			if label != "D3" || !strings.Contains(in.Goal, "31.4") || !strings.Contains(in.Goal, "整批隔离") {
				return "", fmt.Errorf("missing evidence")
			}
			return "模拟 KX-83 31.4°C R8 隔离37箱，放行0箱", nil
		case "reconcile":
			return `{"answer":"模拟 KX-83 31.4°C R8 隔离37箱，放行0箱"}`, nil
		}
		return "", fmt.Errorf("unexpected role %s", in.Role)
	})
}
