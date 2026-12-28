package rhyax

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// ModuleCheck belongs to the delivery, not to a particular model invocation.
// Debug tests never participate in the immutable independent test suite.
type ModuleCheck struct {
	CheckedRound int      `json:"checkedRound"`
	Module       string   `json:"module"`
	Owner        string   `json:"owner"`
	Digest       string   `json:"digest,omitempty"`
	Status       string   `json:"status"`
	Tests        []string `json:"tests,omitempty"`
	Failed       []string `json:"failed,omitempty"`
	Detail       string   `json:"detail,omitempty"`
	Reused       bool     `json:"reused,omitempty"`
}

func debugIncomplete(checks []ModuleCheck) bool {
	return slices.ContainsFunc(checks, func(check ModuleCheck) bool { return check.Status != "pass" })
}

// Independent and module digests cover different files. A repaired private
// test, a changed dependency, or a different failed assertion is progress.
func sameFailure(old, current RoundReceipt) bool {
	a, b := old.Check, current.Check
	if a == nil || b == nil || a.Digest == "" || a.Digest != b.Digest ||
		a.Build != b.Build || a.Test != b.Test || !slices.Equal(a.FailedTests, b.FailedTests) ||
		b.Passed() && !debugIncomplete(current.Debug) {
		return false
	}
	return slices.EqualFunc(old.Debug, current.Debug, func(x, y ModuleCheck) bool {
		return x.Module == y.Module && x.Owner == y.Owner && x.Status == y.Status &&
			x.Digest == y.Digest && slices.Equal(x.Failed, y.Failed)
	})
}

func (r *Relay) needsDebugRepair() bool {
	return r.Fallback == "" && r.Urgent && len(r.History) > 0 && debugIncomplete(r.History[len(r.History)-1].Debug)
}

// A second identical delivery where every failure disappears in isolation
// is evidence of order sensitivity, never a successful delivery.
func (r *Relay) unchangedOrderFailure() bool {
	n := len(r.History)
	if n < 2 || r.Acceptance == nil || r.Acceptance.Plan == nil {
		return false
	}
	v := r.Acceptance.Latest
	if v == nil || v.Digest == "" || len(v.FailedTests) == 0 || v.Test != "fail" {
		return false
	}
	for _, h := range r.History[n-2:] {
		c := h.Check
		if c == nil || c.Digest != v.Digest || c.Test != "fail" || !slices.Equal(c.FailedTests, v.FailedTests) || !slices.Equal(c.PassedAlone, c.FailedTests) {
			return false
		}
	}
	return true
}

// A repeated red assertion might be a bad expectation. Recheck only those
// examples against the user's clauses, without showing the reviewer the
// observed result. Never unlock the suite or grant a pass on disagreement.
func (r *Relay) repeatedFailedCases() []TestSpec {
	n := len(r.History)
	if n < 2 || r.Acceptance == nil || r.Acceptance.Plan == nil {
		return nil
	}
	prev, last := r.History[n-2].Check, r.History[n-1].Check
	if prev == nil || last == nil || prev.Build != "pass" || last.Build != "pass" || prev.Test != "fail" || last.Test != "fail" {
		return nil
	}
	var cases []TestSpec
	for _, c := range r.Acceptance.Plan.Cases {
		if slices.Contains(prev.FailedTests, c.Name) && slices.Contains(last.FailedTests, c.Name) {
			cases = append(cases, c)
		}
	}
	return cases
}

func (v *verificationJob) retest(ctx context.Context, w *workspace.Workspace, project *workspace.GoSnapshot) error {
	names := v.plan.names()
	checks := make([]ModuleCheck, len(names))
	err := workspace.CheckBatch(ctx, len(names), func(ctx context.Context, i int) error {
		name := names[i]
		root := v.owners[name]
		actor, _, _ := strings.Cut(root, "/")
		m := ModuleCheck{Module: name, Owner: actor, Status: "missing"}
		files, err := w.SnapshotGo(root + "/" + name)
		if err != nil {
			return err
		}
		p, err := project.DebugSnapshot(name, files)
		if err != nil {
			return err
		}
		if p != nil {
			m.Digest = p.Digest
			for _, old := range v.prior {
				if old.Owner == actor && old.Module == name && old.Status == "pass" && old.Digest == p.Digest && len(old.Tests) > 0 {
					m = old
					m.Reused = true
					break
				}
			}
			if !m.Reused {
				m.CheckedRound = v.round
				result, err := p.Run(ctx)
				if err != nil {
					return err
				}
				m.Status = result.Test
				m.Tests = result.Tests
				m.Failed = result.FailedTests
				if !result.Passed() {
					if result.Build != "pass" {
						m.Status = "build"
					}
					m.Detail = clip(result.Output, 650)
				}
			}
		} else {
			m.Detail = "缺少模块自测 debug_test.go"
		}
		checks[i] = m
		return nil
	})
	if err != nil {
		return err
	}
	v.modules = checks
	return nil
}

// Stable keys ignore line numbers and observed values. An assertion hidden
// behind a broken build is unverified, never considered fixed.
type Finding struct {
	Key    string `json:"key"`
	Kind   string `json:"kind"`
	Owner  string `json:"owner,omitempty"`
	Detail string `json:"detail,omitempty"`
	State  string `json:"state"`
	First  int    `json:"first"`
	Hits   int    `json:"hits"`
}

var sourceDiagnostic = regexp.MustCompile(`(?m)^([a-z][a-z0-9]+)/[^\n:]+\.go:\d+(?::\d+)?:\s*([^\n]*)`)
var absentPackage = regexp.MustCompile(`(?m)^no Go files in \./([a-z][a-z0-9]*)\s*$`)
var testFailure = regexp.MustCompile(`(?m)^=== RUN\s+(\w+)\s*$`)

func narrowerRisks(last, now []string) bool {
	if len(now) == 0 {
		return false
	}
	if len(last) == 0 {
		return true
	}
	if len(now) >= len(last) {
		return false
	}
	for _, risk := range now {
		if !slices.Contains(last, risk) {
			return false
		}
	}
	return true
}

func roundFindings(history []RoundReceipt, owners map[string]string, signatures ...Finding) []Finding {
	n := len(history)
	if n == 0 || history[n-1].Check == nil {
		return nil
	}
	h := history[n-1]
	v := h.Check
	previous := map[string]Finding{}
	if n > 1 {
		for _, f := range history[n-2].Findings {
			previous[f.Key] = f
		}
	}
	var out []Finding
	seen := map[string]bool{}
	add := func(f Finding) {
		if seen[f.Key] {
			return
		}
		seen[f.Key] = true
		f.State, f.First, f.Hits = "new", n, 1
		if old, ok := previous[f.Key]; ok {
			f.First, f.Hits, f.State = old.First, old.Hits+1, "persisting"
			if old.State == "resolved" {
				f.State = "regressed"
			}
		}
		f.Detail = clip(workspace.Redact(f.Detail), 360)
		out = append(out, f)
	}
	if v.Build != "pass" || v.Test == "compile-fail" {
		for _, change := range signatures {
			add(change)
		}
		output := strings.ReplaceAll(v.Output, "\\", "/")
		for _, match := range absentPackage.FindAllStringSubmatch(output, -1) {
			if root, ok := owners[match[1]]; ok {
				actor, _, _ := strings.Cut(root, "/")
				add(Finding{Key: "build/" + match[1] + "/absent", Kind: "absent", Owner: actor, Detail: match[1] + " 缺少业务源码，按公开契约补齐实现及模块自测。"})
			}
		}
		matches := sourceDiagnostic.FindAllStringSubmatch(output, 12)
		for _, m := range matches {
			actor, _, _ := strings.Cut(owners[m[1]], "/")
			kind := "compile"
			if anyText(m[2], "arguments in call", "undefined:", "cannot use", "has no field or method", "does not implement") {
				kind = "interface"
			}
			if anyText(m[2], "no required module", "cannot find package", "import cycle") {
				kind = "dependency"
			}
			add(Finding{Key: "build/" + m[1] + "/" + kind, Kind: kind, Owner: actor, Detail: m[2]})
		}
		if len(out) == 0 {
			add(Finding{Key: "build/project", Kind: "compile", Detail: v.Output})
		}
	}
	if v.Build == "pass" && v.Test != "compile-fail" && !v.Passed() {
		// Use only failed names reported by the isolated verifier. Runtime output
		// is diagnostic text, never a source of task/actor identifiers.
		details := map[string]string{}
		positions := testFailure.FindAllStringSubmatchIndex(v.Output, -1)
		for i, p := range positions {
			end := len(v.Output)
			if i+1 < len(positions) {
				end = positions[i+1][0]
			}
			details[v.Output[p[2]:p[3]]] = strings.TrimSpace(v.Output[p[1]:end])
		}
		for _, name := range v.FailedTests {
			add(Finding{Key: "test/" + name, Kind: "assertion", Detail: details[name]})
		}
		if len(v.FailedTests) == 0 {
			add(Finding{Key: "suite", Kind: "execution", Detail: v.Output})
		}
	}
	for _, m := range h.Debug {
		if m.Status != "pass" {
			add(Finding{Key: "module/" + m.Module, Kind: "module-" + m.Status, Owner: m.Owner, Detail: m.Detail})
		}
	}
	// A surviving mutation is an evidence gap, not a defect attributed to
	// the worker. Keep the exact probe identity: the same operator can occur
	// twice in a comparator. Moving a probe is not proof it was detected.
	if strength := v.Strength; strength != nil {
		probe := func(label, detail string) {
			module, _, _ := strings.Cut(label, "/")
			owner, _, _ := strings.Cut(owners[module], "/")
			add(Finding{Key: "probe/" + label, Kind: "coverage", Owner: owner, Detail: detail})
		}
		for _, label := range strength.Survived {
			probe(label, "独立测试未区分这项变更。核对是否存在能观察到差异的合法输入，保留原断言。")
		}
		for _, label := range strength.Inconclusive {
			probe(label, "反例执行结果不明。先核对编译和执行状态。")
		}
	}
	if n > 1 {
		for _, old := range history[n-2].Findings {
			if seen[old.Key] {
				continue
			}
			resolved := false
			switch {
			case strings.HasPrefix(old.Key, "probe/"):
				resolved = v.Strength != nil && slices.Contains(v.Strength.Killed, strings.TrimPrefix(old.Key, "probe/"))
			case strings.HasPrefix(old.Key, "build/"):
				resolved = v.Build == "pass" && v.Test != "compile-fail"
			case strings.HasPrefix(old.Key, "test/"):
				resolved = slices.Contains(v.Tests, strings.TrimPrefix(old.Key, "test/"))
			case old.Key == "suite":
				resolved = v.Passed()
			case strings.HasPrefix(old.Key, "module/"):
				resolved = slices.ContainsFunc(h.Debug, func(m ModuleCheck) bool { return "module/"+m.Module == old.Key && m.Status == "pass" })
			}
			if old.State != "resolved" {
				old.State = "unverified"
			}
			if resolved {
				old.State = "resolved"
			}
			old.Detail = ""
			out = append(out, old)
		}
	}
	return out
}

func (r *Relay) repairModules(action, step string, ds []Directive) (string, string, []Directive) {
	if len(r.History) == 0 || r.Fallback != "" || !r.Urgent {
		return action, step, ds
	}
	h := r.History[len(r.History)-1]
	if h.Check == nil || (action != "dispatch" && action != "done" && action != "blocked") {
		return action, step, ds
	}
	proposed := action
	queue := func(owner, note string) {
		if owner == "" || owner != r.Owner && r.member(owner) == nil {
			return
		}
		if action != "dispatch" {
			step = ""
		}
		action = "dispatch"
		if owner == r.Owner {
			step = clip(note+"\n"+step, 1180)
			return
		}
		if i := slices.IndexFunc(ds, func(d Directive) bool { return d.Worker == owner }); i >= 0 {
			ds[i].Step = clip(note+"\n"+ds[i].Step, 980)
		} else {
			ds = append(ds, Directive{Worker: owner, Step: note})
		}
	}
	// A compiler location identifies the consumer, not necessarily the
	// owner who changed a contract. Only route on corroborated API drift.
	green := h.Check.Passed()
	if !green {
		for _, f := range h.Findings {
			if f.State == "resolved" || f.State == "unverified" {
				continue
			}
			if f.Kind == "absent" {
				queue(f.Owner, f.Detail)
			} else if f.Kind == "contract" && (proposed != "dispatch" || f.Hits > 1) {
				queue(f.Owner, "实测接口偏差："+f.Detail+"。比对调用方与最新裁决，修复兼容性并自测。")
			}
		}
	}
	for _, m := range h.Debug {
		// An independent, executed assertion is actionable even while
		// integration is red. A dependency build error or missing test is
		// not proof that the downstream consumer needs a separate rewrite.
		if m.Status == "pass" || !green && (m.Status != "fail" || len(m.Failed) == 0 || m.Reused) {
			continue
		}
		queue(m.Owner, fmt.Sprintf("复核 %s 的模块自测（%s）。按原需求和最新裁决修复实现或错误的自测，保留冻结验收。若根因在其他模块则请求主负责人协调，勿改写其他成员成果。%s", m.Module, m.Status, clip(m.Detail, 180)))
	}
	return action, strings.TrimSpace(step), ds
}
