package rhyax

import (
	"encoding/json"
	"github.com/doc66666/Rhyaxon/internal/workspace"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGroupedOwnerDependencyWait(t *testing.T) {
	a, b, c := &Axon{ID: "A", Relay: "T", Status: "queued", Request: "a"}, &Axon{ID: "B", Relay: "T", Status: "running", Request: "b"}, &Axon{ID: "C", Relay: "T", Status: "queued", Request: "c"}
	x := &Session{Axons: []*Axon{a, b, c}}
	g := &TaskGraph{Task: "T", Lead: "A"}
	g.bind("module/base", "B", "b")
	g.bind("module/extra", "C", "c")
	g.bind("module/shared", "A", "a")
	g.bind("module/view", "A", "a", "module/shared", "module/base", "module/extra")
	e := &Engine{}
	e.state.Timers = []*Timer{{ID: "T", Relay: &Relay{Team: g, Members: []Contribution{{Worker: "B"}, {Worker: "C"}}}}}
	if !e.waitingForImports(x, a) || e.waitingForImports(x, b) || e.waitingForImports(x, c) {
		t.Fatal("grouping disabled or inverted the whole dependency graph")
	}
	// Merging the two A nodes turns a module DAG into an owner cycle A-B-A.
	// Neither should wait on the cycle. The independent edge to C still holds.
	g.bind("module/base", "B", "b", "module/shared")
	if e.waitingForImports(x, b) || !e.waitingForImports(x, a) {
		t.Fatal("cycle consumed an unrelated dependency")
	}
	c.Status = "completed"
	if e.waitingForImports(x, a) || e.waitingForImports(x, b) {
		t.Fatal("owner cycle deadlock")
	}
}

func TestLongRequirementsKeepTheirExecutionEvidence(t *testing.T) {
	e := &Engine{}
	x := e.state.newSession()
	r := &Relay{}
	if err := r.configureAcceptance("Go 自主验收[project]"); err != nil {
		t.Fatal(err)
	}
	task := &Timer{ID: "T", Goal: strings.Repeat("不同的业务要求。", 14), Relay: r}
	update := e.state.message(x, "user", "补充规则一。补充规则二。")
	update.UpdateFor = task.ID
	r.Inbox = []string{update.ID}
	rows := e.requirements(task)
	if len(rows) != 16 || rows[13].ID != "R14" || rows[14].ID != "U15" {
		t.Fatal(rows)
	}
	a := r.Acceptance
	a.Plan = &Blueprint{Cases: []TestSpec{{Name: "TestFirst", Covers: []string{"R14", "U15"}}, {Name: "TestOther", Covers: []string{"U16"}}}}
	a.Latest = &workspace.Verification{Build: "pass", Test: "pass", Digest: "digest", Tests: []string{"TestFirst"}}
	for i := 13; i < len(rows); i++ {
		rows[i].Status = "pass"
	}
	gaps := a.linkEvidence(rows, nil)
	if len(gaps) != 1 || rows[15].Status != "missing" || !slices.Equal(rows[13].VerifiedBy, []string{"TestFirst"}) || len(rows[14].VerifiedBy) != 1 {
		t.Fatal(rows, gaps)
	}
	a.ByClause = false
	if old := e.requirements(task); len(old) != 3 || old[1].ID != "U2" {
		t.Fatal("changed frozen historical IDs", old)
	}
}

func TestRecoveryEvidenceNeverValidatesATruncatedName(t *testing.T) {
	v := &workspace.Verification{Digest: "sample", Build: "pass", Test: "pass", Tests: []string{"TestFullIdentifier"}}
	claim := []Criterion{{ID: "R1", Status: "pass", Evidence: strings.Repeat("测", 350) + " TestFullIdentifier"}}
	check := func() ([]Criterion, []string) {
		return checkCriteria([]Criterion{{ID: "R1", Text: "说明"}}, claim, v)
	}
	if rows, gaps := check(); len(gaps) != 0 || strings.Contains(rows[0].Evidence, "Test") {
		t.Fatal(rows, gaps)
	}
	claim[0].Evidence += " TestFiction"
	rows, gaps := check()
	if len(gaps) == 0 || !reportOnly(rows, claim, v) || !strings.Contains(rows[0].Evidence, "TestFiction") {
		t.Fatal("fabricated evidence after the clipping boundary", rows)
	}
	rows[0].Text = "运行 TestFiction"
	if reportOnly(rows, claim, v) {
		t.Fatal("a required test was treated as a report typo")
	}
}

func TestRecoverySupplementSeesOnlyApprovedDeclarations(t *testing.T) {
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	const original = `package api
// Original behavior remains part of the contract.
type Query struct{ Value int }
type Reader struct{}
func (r *Reader) Read(q Query) int { panic("TODO") }`
	const impl = `package api
type Query struct{ Value int; Segment string; Secret string }
type Reader struct{}
// Hidden comment.
func (r *Reader) Read(q Query, changed bool) int {return 199}
func (r *Reader) ReadFor(segment string, q Query) (int,error) {panic("private")}
func Leaked() int {return 199}`
	for file, src := range map[string]string{"api.go": impl, "debug_test.go": "package api\nfunc Extra() int {return 199}"} {
		p, err := w.Prepare("write_file", workspace.Args{Path: "A1/T1/api/" + file, Text: src})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Execute(t.Context(), p, true); err != nil {
			t.Fatal(err)
		}
	}
	job := verificationJob{plan: &Blueprint{Modules: []Module{{Name: "api", Contract: original}, {Name: "other", Contract: "package other"}, {Name: "third", Contract: "package third"}}}, owners: map[string]string{"api": "A1/T1"}}
	if same, names, err := job.supplementView(w); err != nil || same != job.plan || len(names) > 0 {
		t.Fatal(names, err)
	}
	job.rulings = []string{"api.Query 增加 Segment，新增 Reader.ReadFor，原 Read 继续兼容。Extra"}
	view, names, err := job.supplementView(w)
	if err != nil {
		t.Fatal(err)
	}
	contract := view.Modules[0].Contract
	if len(names) != 2 || !strings.Contains(contract, "Original behavior") || job.plan.Modules[0].Contract != original || anyText(contract, "Extra", "Hidden", "private", "Secret", "Leaked", "199", "changed") {
		t.Fatal(names, contract)
	}
	p, err := view.probe(`package acceptance
import ("testing"; "project.local/api")
func TestNew(t *testing.T) {r:=&api.Reader{}; q:=api.Query{Segment:"A"}; _,_=r.ReadFor(q.Segment,q); _=r.Read(q)}`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.Run(t.Context())
	if err != nil || got.Build != "pass" || got.Test != "fail" || !strings.Contains(got.Output, "panic:") {
		t.Fatal(contract, got, err)
	}
}

func TestRecoveryFindingsSurviveRestartAndFailedBuild(t *testing.T) {
	var history []RoundReceipt
	owners := map[string]string{"client": "A10/T01"}
	push := func(v *workspace.Verification) []Finding {
		history = append(history, RoundReceipt{Check: v})
		f := roundFindings(history, owners)
		history[len(history)-1].Findings = f
		buf, err := json.Marshal(history)
		if err != nil {
			t.Fatal(err)
		}
		history = nil
		if err := json.Unmarshal(buf, &history); err != nil {
			t.Fatal(err)
		}
		return f
	}
	bad := &workspace.Verification{Build: "pass", Test: "fail", FailedTests: []string{"TestA"}, Output: "=== RUN   TestA\n source: expected 2\n--- FAIL: TestA"}
	if f := push(bad); len(f) != 1 || f[0].State != "new" || !strings.Contains(f[0].Detail, "expected") {
		t.Fatal(f)
	}
	broken := &workspace.Verification{Build: "fail", Output: "client\\use.go:7:3: not enough arguments in call to base.Sum"}
	if f := push(broken); len(f) != 2 || f[0].Owner != "A10" || f[0].Kind != "interface" || f[1].State != "unverified" {
		t.Fatal(f)
	}
	if f := push(bad); len(f) != 2 || f[0].Hits != 2 || f[0].State != "persisting" || f[1].State != "resolved" {
		t.Fatal(f)
	}
	green := &workspace.Verification{Build: "pass", Test: "pass", Digest: "new", Tests: []string{"TestA"}}
	if f := push(green); f[0].State != "resolved" {
		t.Fatal(f)
	}
	if f := push(bad); f[0].First != 1 || f[0].State != "regressed" || f[0].Hits != 3 {
		t.Fatal(f)
	}
}

func TestRecoveryProbesRequirePositiveDetection(t *testing.T) {
	owners := map[string]string{"service": "A1/T1"}
	const left = "service/order.go:17:6 prefix"
	const right = "service/order.go:18:6 prefix"
	var history []RoundReceipt
	record := func(s *workspace.Strength) []Finding {
		v := &workspace.Verification{Build: "pass", Test: "pass", Digest: "same", Tests: []string{"TestBasic"}, Strength: s}
		history = append(history, RoundReceipt{Check: v})
		findings := roundFindings(history, owners)
		history[len(history)-1].Findings = findings
		return findings
	}
	if first := record(&workspace.Strength{Survived: []string{left}, Inconclusive: []string{right}}); len(first) != 2 || first[0].Owner != "A1" || first[0].Kind != "coverage" {
		t.Fatal(first)
	}
	if later := record(&workspace.Strength{Killed: []string{right}, Truncated: true}); later[0].State != "unverified" || later[1].State != "resolved" {
		t.Fatal(later)
	}
	if final := record(&workspace.Strength{Killed: []string{left}, Survived: []string{right}}); final[0].State != "regressed" || final[0].Hits != 2 || final[1].State != "resolved" {
		t.Fatal(final)
	}
}

func TestRecoveryProgressIncludesPrivateTests(t *testing.T) {
	v := &workspace.Verification{Digest: "same", Build: "pass", Test: "pass", Tests: []string{"TestLive"}}
	round := func(n int, digest, status string) RoundReceipt {
		return RoundReceipt{Check: v, Debug: []ModuleCheck{{Module: "source", Owner: "A", Status: status, Digest: digest, CheckedRound: n}}}
	}
	if !sameFailure(round(1, "a", "fail"), round(2, "a", "fail")) ||
		sameFailure(round(1, "a", "fail"), round(2, "b", "fail")) ||
		sameFailure(round(1, "a", "pass"), round(2, "a", "pass")) {
		t.Fatal("incorrect progress check for a private-only repair")
	}
}

func TestRecoveryRepairsOnlyOriginalOwners(t *testing.T) {
	v := &workspace.Verification{Build: "pass", Test: "pass", Digest: "new", Tests: []string{"TestA"}}
	r := &Relay{Owner: "A1", Urgent: true, Round: 1, Members: []Contribution{{Worker: "A2"}, {Worker: "A3"}}, History: []RoundReceipt{{Check: v, Debug: []ModuleCheck{{Owner: "A2", Module: "core", Status: "fail"}, {Owner: "A3", Module: "other", Status: "pass"}}}}}
	action, step, ds := r.repairModules("done", "", nil)
	if action != "dispatch" || step != "" || len(ds) != 1 || ds[0].Worker != "A2" || !strings.Contains(ds[0].Step, "core") || r.validateDelegation(ds) != nil {
		t.Fatal(action, step, ds)
	}
	r.History[0].Debug = append(r.History[0].Debug, ModuleCheck{Owner: "A1", Module: "app", Status: "missing"})
	_, step, ds = r.repairModules("dispatch", "", ds)
	if !strings.Contains(step, "app") || len(ds) != 1 {
		t.Fatal(step, ds)
	}
}

// Separate from the natural-language benchmark. Exercise the actual Go/WASI
// evidence path, including a regression on a previously repaired branch.
func TestRecoveryConcurrentAssertionsAcrossDeliveries(t *testing.T) {
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	names := []string{"rate", "fee", "bill"}
	owners := map[string]string{"rate": "A2/T1", "fee": "A3/T1", "bill": "A1/T1"}
	plan := &Blueprint{}
	for _, name := range names {
		plan.Modules = append(plan.Modules, Module{Name: name})
		root := filepath.Join(w.Path(), owners[name], name)
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		expect := map[string]string{"rate": "20", "fee": "3", "bill": "23"}[name]
		// The lead's private test only checks the basic non-negative invariant.
		predicate := "Value()!=" + expect
		if name == "bill" {
			predicate = "Value()<0"
		}
		src := "package " + name + "\nimport \"testing\"\nfunc TestValue(t *testing.T){if " + predicate + "{ t.Fatal(Value()) }}"
		if err := os.WriteFile(filepath.Join(root, "debug_test.go"), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const frozen = `package acceptance
	import ("testing"; "project.local/bill")
	func TestInvoice(t *testing.T) {if bill.Value()!=23 { t.Fatal(bill.Value()) }}`
	r := &Relay{Owner: "A1", Urgent: true, Members: []Contribution{{Worker: "A2", Module: "rate"}, {Worker: "A3", Module: "fee"}}}
	var prior []ModuleCheck
	for i, tc := range []struct{ price, fee, workers, state string }{
		{"21", "4", "A2 A3", "new"},
		{"20", "4", "A3", "persisting"},
		{"21", "3", "A2", "regressed"},
		{"20", "3", "", "resolved"},
	} {
		snap, err := workspace.Probe(names, map[string]string{
			"rate": "package rate\nfunc Value()int{return " + tc.price + "}",
			"fee":  "package fee\nfunc Value()int{return " + tc.fee + "}",
			"bill": `package bill
			import ("project.local/rate";"project.local/fee")
			func Value()int{return rate.Value()+fee.Value()}`,
		}, frozen)
		if err != nil {
			t.Fatal(err)
		}
		v, err := snap.Run(t.Context())
		if err != nil || v.Build != "pass" || v.Passed() != (tc.workers == "") {
			t.Fatal(i, err, v)
		}
		r.Round = i + 1
		job := &verificationJob{round: r.Round, owners: owners, plan: plan, prior: prior}
		if err := job.retest(t.Context(), w, snap); err != nil {
			t.Fatal(err)
		}
		prior = job.modules
		r.History = append(r.History, RoundReceipt{Check: v, Debug: prior})
		h := &r.History[i]
		h.Findings = roundFindings(r.History, owners)
		key := "module/rate"
		if i == 1 {
			key = "module/fee"
		}
		if !slices.ContainsFunc(h.Findings, func(f Finding) bool { return f.Key == key && f.State == tc.state }) {
			t.Fatal(i, h.Findings)
		}
		action, step, ds := r.repairModules("done", "", nil)
		var got []string
		for _, d := range ds {
			got = append(got, d.Worker)
		}
		if strings.Join(got, " ") != tc.workers || step != "" || (action == "done") != v.Passed() || r.validateDelegation(ds) != nil {
			t.Fatalf("delivery %d: got %s %v, expected %q, evidence %v", i+1, action, got, tc.workers, h.Findings)
		}
		if i == 3 && (!prior[1].Reused || prior[2].Reused) {
			t.Fatal("unchanged fee expected, bill requires a fresh check", prior)
		}
		if testing.Verbose() {
			t.Logf("delivery %d integration=%s routed=%q %s=%s", r.Round, v.Test, tc.workers, key, tc.state)
		}
	}
}

func TestRecoveryMissingPackageAttribution(t *testing.T) {
	v := &workspace.Verification{Build: "fail", Output: "no Go files in .\\orders\nno Go files in ./audit\nno Go files in ./external\n"}
	r := &Relay{Owner: "A1", Urgent: true, Round: 1, Members: []Contribution{{Worker: "A2", Module: "orders"}}, History: []RoundReceipt{{Check: v}}}
	r.History[0].Findings = roundFindings(r.History, map[string]string{"orders": "A2/T1", "audit": "A1/T1"})
	action, step, ds := r.repairModules("done", "", nil)
	if len(r.History[0].Findings) != 2 || action != "dispatch" || len(ds) != 1 || ds[0].Worker != "A2" || !strings.Contains(ds[0].Step, "orders") || !strings.Contains(step, "audit") {
		t.Fatal(r.History[0].Findings, action, step, ds)
	}
}

func TestRecoverySupplierDriftAndLeadRetry(t *testing.T) {
	const contract = "package base\ntype Table struct{}\nfunc (t *Table) Fetch(key string) int {panic(0)}"
	project, err := workspace.Probe([]string{"base", "query", "view"}, map[string]string{
		"base":  strings.Replace(contract, "key string", "key, scope string", 1),
		"query": "package query\nimport \"project.local/base\"\nfunc Read(t *base.Table) int {return t.Fetch(\"key\")}",
		"view":  "package view\n",
	}, "package acceptance\n")
	if err != nil {
		t.Fatal(err)
	}
	verdict, err := project.Run(t.Context())
	if err != nil || verdict.Build != "fail" {
		t.Fatal(err, verdict)
	}
	changes := project.SignatureChanges("base", contract, verdict.Output)
	if len(changes) != 1 || changes[0].Name != "Table.Fetch" || len(project.SignatureChanges("base", contract, "FetchMore")) != 0 {
		t.Fatal(changes, verdict)
	}
	r := &Relay{Urgent: true, Round: 1, Owner: "A1", Members: []Contribution{{Worker: "A2", Module: "base"}}, History: []RoundReceipt{{Check: verdict}}}
	issue := Finding{Key: "build/base/contract/Table.Fetch", Kind: "contract", Owner: "A2", Detail: changes[0].Detail}
	owners := map[string]string{"base": "A2/T1", "query": "A1/T1"}
	r.History[0].Findings = roundFindings(r.History, owners, issue)
	action, step, assign := r.repairModules("done", "", nil)
	if action != "dispatch" || step != "" || len(assign) != 1 || assign[0].Worker != "A2" {
		t.Fatal(action, step, assign)
	}
	r.History = append(r.History, RoundReceipt{Check: verdict})
	r.History[1].Findings = roundFindings(r.History, owners, issue)
	_, step, assign = r.repairModules("dispatch", "check caller", nil)
	if step != "check caller" || len(assign) != 1 || assign[0].Worker != "A2" || r.History[1].Findings[0].State != "persisting" {
		t.Fatal(step, assign, r.History)
	}
}

func TestRecoveryTransitiveRetestAndIsolation(t *testing.T) {
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	names := []string{"base", "middle", "client", "extra"}
	plan := &Blueprint{}
	owners := map[string]string{}
	for _, m := range names {
		plan.Modules = append(plan.Modules, Module{Name: m})
		owners[m] = "A1/T1"
	}
	if err := w.InstallProject("release", names, "package acceptance\n// must not reach module self-tests\n"); err != nil {
		t.Fatal(err)
	}
	put := func(name, src string) {
		p := filepath.Join(w.Path(), name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const view = "package client\nimport \"project.local/middle\"\nfunc Get()int{return middle.Get()}"
	put("release/client/view.go", view)
	put("A1/T1/client/view.go", view)
	put("release/middle/get.go", "package middle\nimport \"project.local/base\"\nfunc Get()int{return base.Value}")
	put("release/extra/x.go", "package extra\nfunc Broken(")
	const test = "package client\nimport \"testing\"\nfunc TestView(t *testing.T){if Get()!=7{t.Fatal(Get())}}"
	put("A1/T1/client/debug_test.go", test)
	var prev []ModuleCheck
	run := func(n int) ModuleCheck {
		project, err := w.SnapshotProject("release", names)
		if err != nil {
			t.Fatal(err)
		}
		job := &verificationJob{round: n, owners: owners, plan: plan, prior: prev}
		if err = job.retest(t.Context(), w, project); err != nil {
			t.Fatal(err)
		}
		prev = job.modules
		if len(prev) != 4 || prev[3].Status != "missing" {
			t.Fatal(prev)
		}
		return prev[2]
	}
	if got := run(1); got.Status != "build" || got.Reused {
		t.Fatal(got)
	}
	put("release/base/value.go", "package base\nconst Value=7")
	if got := run(2); got.Status != "pass" || !slices.Equal(got.Tests, []string{"TestView"}) || got.Reused {
		t.Fatal(got)
	}
	put("release/extra/x.go", "package extra\n")
	if got := run(3); got.Status != "pass" || !got.Reused || got.CheckedRound != 2 {
		t.Fatal(got)
	}
	put("release/base/value.go", "package base\nconst Value=8")
	if got := run(4); got.Status != "fail" || got.Reused || !slices.Equal(got.Failed, []string{"TestView"}) {
		t.Fatal(got)
	}
	put("A1/T1/client/debug_test.go", strings.Replace(test, "!=7", "!=8", 1))
	if got := run(5); got.Status != "pass" || got.Reused || got.CheckedRound != 5 {
		t.Fatal(got)
	}
	release, err := w.SnapshotProject("release", names)
	if err != nil {
		t.Fatal(err)
	}
	match := func() bool {
		local, err := w.SnapshotGo("A1/T1/client")
		if err != nil {
			t.Fatal(err)
		}
		return release.MatchesDelivery("client", local, prev[2].Digest)
	}
	if !match() {
		t.Fatal("false stale verdict")
	}
	put("A1/T1/client/view.go", view+"\n// edited")
	if match() {
		t.Fatal("owner changed after publishing")
	}
	put("A1/T1/client/view.go", view)
	put("A1/T1/client/debug_test.go", test)
	if match() {
		t.Fatal("self-test changed during review")
	}
}

func TestOrderSensitiveEvidenceStopsOnlyUnchangedFailures(t *testing.T) {
	first := &workspace.Verification{Digest: "v1", Build: "pass", Test: "fail", FailedTests: []string{"TestRepeated"}, PassedAlone: []string{"TestRepeated"}}
	last := *first
	r := &Relay{Acceptance: &Acceptance{Plan: &Blueprint{}, Latest: &last}, History: []RoundReceipt{{Check: first}, {Check: &last}}}
	if !r.unchangedOrderFailure() || last.Passed() {
		t.Fatal("lost isolation evidence")
	}
	last.Digest = "v2"
	if r.unchangedOrderFailure() {
		t.Fatal("changed code")
	}
	last.Digest = first.Digest
	last.FailedTests = []string{"TestOther"}
	last.PassedAlone = last.FailedTests
	if r.unchangedOrderFailure() {
		t.Fatal("different failure")
	}
	last.FailedTests = first.FailedTests
	last.PassedAlone = nil
	if r.unchangedOrderFailure() {
		t.Fatal("persistent business error")
	}
	last.PassedAlone = first.PassedAlone
	first.PassedAlone = nil
	if r.unchangedOrderFailure() {
		t.Fatal("missing historical evidence")
	}
}

func TestOrderSensitiveReviewAllowsRepairButNotFalseRelease(t *testing.T) {
	for _, action := range []string{"done", "blocked", "dispatch"} {
		t.Run(action, func(t *testing.T) {
			e := &Engine{}
			e.state.newSession()
			v := &workspace.Verification{Digest: "same", Build: "pass", Test: "fail", FailedTests: []string{"TestRepeated"}, PassedAlone: []string{"TestRepeated"}}
			r := &Relay{Phase: "review", Round: 2, Limit: 5, Acceptance: &Acceptance{Auto: true, Plan: &Blueprint{}, Latest: v}, History: []RoundReceipt{{Check: v}, {Check: v}}}
			tm := &Timer{ID: "T1", Goal: "拒绝重复登记", Relay: r}
			e.state.Timers = []*Timer{tm}
			j := e.reviewJob(tm)
			if !j.input.dispatchOnly || !strings.Contains(j.input.Context, "passedAlone") {
				t.Fatal("missing failure diagnostics")
			}
			raw, _ := json.Marshal(progressReport{Action: action, Step: "核对实例隔离", Summary: "当前结论"})
			e.reviewed(j, string(raw), nil)
			if action == "dispatch" {
				if r.Paused || r.Phase != "waiting" || r.Step != "核对实例隔离" {
					t.Fatal("repair blocked", r)
				}
			} else if !r.Paused || !strings.Contains(r.Reason, "数据隔离") {
				t.Fatal("expected a diagnosed pause", r)
			}
		})
	}
}
