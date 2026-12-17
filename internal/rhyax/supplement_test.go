package rhyax

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestIncrementRequiresIndependentCoverage(t *testing.T) {
	p := &Blueprint{Cases: []TestSpec{{Name: "TestOld", Covers: []string{"U1"}}}}
	missing := uncoveredUpdates(p, []Criterion{{ID: "R1"}, {ID: "U1"}, {ID: "U2"}, {ID: "U3"}})
	if len(missing) != 2 || missing[0].ID != "U2" {
		t.Fatal(missing)
	}
	v := &verificationJob{plan: p, added: missing}
	const spec = `{"cases":[{"name":"TestNew","kind":"integration","covers":["U2","U3"],"expect":"assert updated total"}]}`
	for _, broken := range []string{strings.ReplaceAll(spec, "TestNew", "TestOld"), strings.ReplaceAll(spec, "U3", "U1"), strings.ReplaceAll(spec, "U3", "U2"), strings.ReplaceAll(spec, "integration", "normal")} {
		if _, err := v.extraCases(broken); err == nil {
			t.Fatal("invalid coverage accepted", broken)
		}
	}
	cases, err := v.extraCases(spec)
	if err != nil {
		t.Fatal(err)
	}
	p.Cases = append(p.Cases, cases...)
	if len(uncoveredUpdates(p, missing)) != 0 {
		t.Fatal("duplicate amendment")
	}
}

func TestModuleNudgedOnceIfItReportsWithoutRunningPrivateCases(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var in struct{ Messages []wireMessage }
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil {
			t.Error(err)
		}
		switch calls.Add(1) {
		case 1:
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"已完成"}}]}`)
		case 2:
			last := in.Messages[len(in.Messages)-1]
			if !strings.Contains(last.Content, "core/debug_test.go") || !strings.Contains(last.Content, "go test -v ./core/...") {
				t.Error("missing actionable check")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"test","type":"function","function":{"name":"run_command","arguments":"{\"command\":\"go test -v ./core/...\"}"}}]}}]}`)
		case 3:
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"已通过"}}]}`)
		default:
			t.Error("unbounded reminder")
		}
	}))
	defer server.Close()
	model, err := NewChatModel(server.URL, "fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := model.Generate(t.Context(), Input{Role: "member", MultiProject: true, Home: "A1/T2", DebugModule: "core", Goal: "测试", Tool: func(context.Context, functionCall) (string, error) { return "exit 0\n--- PASS: TestCase", nil }})
	if got != "已通过" || err != nil || calls.Load() != 3 {
		t.Fatal(got, err, calls.Load())
	}
}

func TestImporterWaitsWithoutOccupyingWorker(t *testing.T) {
	up := &Axon{ID: "A1", Relay: "T1", Request: "F1", Status: "queued"}
	down := &Axon{ID: "A2", Relay: "T1", Request: "F2", Status: "queued"}
	x := &Session{Axons: []*Axon{down, up}}
	g := &TaskGraph{Task: "T1", Lead: down.ID}
	g.bind("module/base", up.ID, up.Request, "contract")
	g.bind("module/app", down.ID, down.Request, "contract", "module/base")
	task := &Timer{ID: "T1", Relay: &Relay{Team: g, Members: []Contribution{{Worker: up.ID}}}}
	e := &Engine{}
	e.state.Timers = append(e.state.Timers, task)
	for _, status := range []string{"queued", "running", "paused"} {
		up.Status = status
		if e.waitingForImports(x, up) || !e.waitingForImports(x, down) {
			t.Fatal("invalid import order", status)
		}
	}
	up.Status = "completed"
	if e.waitingForImports(x, down) {
		t.Fatal("importer never resumed")
	}
	g.Pending = &Dispute{}
	if !e.waitingForImports(x, down) {
		t.Fatal("stale contract during arbitration")
	}
}
