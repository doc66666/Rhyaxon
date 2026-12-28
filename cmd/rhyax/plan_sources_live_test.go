//go:build mesh && plantrial

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	mc "github.com/doc66666/Rhyaxon/internal/extensions/mcp"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Export the actual fixtures before starting the trial. Do not filter out
// cancelled visits, other organisations, columns or rows. The native arm
// mounts only the standard document provider, with no tool server.
func admissionSource(t *testing.T, cfg mc.Config) routeDevice {
	t.Helper()
	dir := cfg.Command.Dir
	run := func(code string) string {
		proc := exec.CommandContext(t.Context(), cfg.Command.Path, "-I", "-c", code)
		proc.Dir = dir
		out, err := proc.CombinedOutput()
		if err != nil {
			t.Fatalf("export %s: %v %s", cfg.ID, err, out)
		}
		return string(out)
	}
	var name, body string
	switch cfg.ID {
	case "ledger":
		name = "入场台账"
		body = run(`import sqlite3,sys,csv
sys.stdout.reconfigure(encoding="utf-8")
cur=sqlite3.connect("file:visits.db?mode=ro",uri=True).execute("select * from visits order by rowid")
w=csv.writer(sys.stdout,lineterminator="\n")
w.writerow([d[0] for d in cur.description])
w.writerows(cur)`)
	case "contacts":
		name = "机构通讯录"
		data, err := os.ReadFile(filepath.Join(dir, "graph.jsonl"))
		mustPlan(t, err)
		body = string(data)
	case "excel":
		name = "展馆价目表"
		body = run(`import sys,csv,openpyxl
sys.stdout.reconfigure(encoding="utf-8")
sheet=openpyxl.load_workbook("价目表.xlsx",read_only=True).active
print(sheet.title)
csv.writer(sys.stdout,lineterminator="\n").writerows(sheet.values)`)
	default:
		t.Fatal("unexpected source", cfg.ID)
	}
	// Native passage retrieval cites one matching line per section. Keep
	// each small table in a single record, including headers and distractors.
	table, err := json.Marshal(strings.Split(strings.ReplaceAll(strings.TrimSpace(body), "\r\n", "\n"), "\n"))
	mustPlan(t, err)
	return routeDevice{book: name, version: "v1", body: name + " " + string(table)}
}

// A pure document read has no active model to interrupt. Send the same
// amendment to the coordinator after the first P2P acceptance in both arms.
func runSourcePair(t *testing.T, owner *station, in planInput, change string) *voyage {
	t.Helper()
	start := time.Now()
	v := swarmStart(t, owner, in)
	defer v.cancel()
	defer func() {
		p := v.snapshot()
		fmt.Printf("elapsed=%s phase=%s events=%v answer=%s\n", time.Since(start), p.Phase, p.Events, p.Answer)
		for _, step := range p.Steps {
			fmt.Printf("source step=%q node=%s evidence=%t result_bytes=%d\n", step.ID, step.Node, evidenceStep(step), len(p.Partial[step.ID]))
		}
	}()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	var sent bool
	for {
		select {
		case <-v.done:
			p := v.snapshot()
			if !sent || len(p.Changes) != 1 || p.Changes[0].Text != change || p.Phase != "completed" || !v.aligned() {
				t.Fatalf("amended delivery incomplete: phase=%s sent=%v", p.Phase, sent)
			}
			return v
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		case <-tick.C:
			p := v.snapshot()
			if p.Phase != "running" || len(p.Targets) == 0 {
				continue
			}
			e := bridge.PlanEdit{Kind: "delivery", ID: rand.Text(), Revision: p.Revision, Text: change}
			b, _ := json.Marshal(e)
			at := time.Now()
			_, err := owner.action(t.Context(), request{Op: "editPlan", ID: p.ID, Payload: b})
			fmt.Printf("amend step=delivery node=issuer at_ms=%d ack_ms=%d err=%v\n", at.Sub(start).Milliseconds(), time.Since(at).Milliseconds(), err)
			mustPlan(t, err)
			sent = true
			tick.Stop()
		}
	}
}

func TestNativeAdmissionSources(t *testing.T) {
	groups := wideServices(t, "admission")
	checks := [][]string{{"AE-71", "AE-72", "已取消", "岭南组"}, {"宋苒", "QY-804", "LN-992"}, {"ZT-68", "46", "21"}}
	for i, g := range groups {
		n := planNode(t, fmt.Sprintf("book%d", i), offline{})
		var grant request
		book := admissionSource(t, g[1])
		prepareRouteDevice(t, n, book, &grant)
		if grant.Material == "" {
			t.Fatal("no material", book.book)
		}
		raw, err := n.readMaterial(t.Context(), bridge.TextWork{Instruction: "查阅青屿组的" + book.book, Requires: c.Needs{Material: grant.Material}})
		mustPlan(t, err)
		for _, want := range checks[i] {
			if !strings.Contains(raw, want) {
				t.Fatalf("missing %s in %s", want, raw)
			}
		}
	}
}

func TestPlanDeliveryNoteMesh(t *testing.T) {
	a := planNode(t, "issuer", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if in.Role == "navigator" {
			return `{"steps":[{"id":"read","node":"lab/archive","check":"核对青屿组入场台账","requires":{"material":"入场台账.v1"}}]}`, nil
		}
		if !strings.Contains(in.Goal, "AE-71") || strings.Count(in.Goal, "预付128") != 1 {
			return "", fmt.Errorf("incorrect snapshot %s", in.Goal)
		}
		return `{"answer":"已记录"}`, nil
	}))
	b := planNode(t, "archive", offline{})
	pairPlan(t, a, b)
	g := request{Op: "allowPlan", Peer: a.host.Node, Tags: []string{"查账"}, PeerReads: true}
	prepareRouteDevice(t, b, routeDevice{book: "入场台账", version: "v1", body: "青屿组入场台账 AE-71 成人17人。"}, &g)
	deskDo(t, b, g, nil)
	v := runSourcePair(t, a, planInput{Goal: "青屿组入场核算", Peers: []string{b.host.Node}}, "预付128")
	p := v.snapshot()
	if p.Required["read"] != 1 || p.Applied["read"] != 1 || p.Revision != 2 {
		t.Fatal("delivery note changed read", p)
	}
	if a.changePlan(t.Context(), p.ID, a.host.Node, bridge.PlanEdit{Kind: "delivery", Revision: 2, ID: "late", Text: "过期"}, func() bool { return true }) == nil {
		t.Fatal("accepted stale note")
	}
}
