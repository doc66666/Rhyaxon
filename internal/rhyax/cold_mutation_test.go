package rhyax

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Faults are constructed from the newly generated program, never from an
// expected API. Only the isolated test driver can make these edits.
type coldFault struct {
	Kind, Worker, Module, Path string
	Line                       int
	From, To, Expression       string
	Before, Injected           string
	Witness                    *workspace.Verification `json:",omitempty"`
	offset, rank               int
}

func (c coldFault) apply(t *testing.T, data []byte) []byte {
	t.Helper()
	if fmt.Sprintf("%x", sha256.Sum256(data)) != c.Before || string(data[c.offset:c.offset+len(c.From)]) != c.From {
		t.Fatal("stale candidate", c.Path)
	}
	return []byte(string(data[:c.offset]) + c.To + string(data[c.offset+len(c.From):]))
}

func coldCandidates(t *testing.T, work string, tm *Timer) []coldFault {
	t.Helper()
	a := tm.Relay.Acceptance
	owners := scopeFor(tm, tm.Relay.Owner).Source
	type unit struct {
		module, worker, rel string
		data                []byte
		fs                  *token.FileSet
		tree                *ast.File
	}
	var units []unit
	uses := map[string][]string{}
	for _, mod := range a.Plan.names() {
		files, err := os.ReadDir(filepath.Join(work, a.Dir, mod))
		coldCheck(t, err)
		for _, file := range files {
			rel := mod + "/" + file.Name()
			if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(work, a.Dir, rel))
			coldCheck(t, err)
			fs := token.NewFileSet()
			tree, err := parser.ParseFile(fs, rel, data, parser.SkipObjectResolution)
			coldCheck(t, err)
			owner, _, _ := strings.Cut(owners[mod], "/")
			units = append(units, unit{mod, owner, rel, data, fs, tree})
			ast.Inspect(tree, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok {
					uses[sel.Sel.Name] = append(uses[sel.Sel.Name], owner)
				}
				return true
			})
		}
	}
	var out []coldFault
	for _, u := range units {
		pos := func(p token.Pos) int { return u.fs.PositionFor(p, false).Offset }
		add := func(kind string, p token.Pos, from, to, expr string, rank int) {
			offset := pos(p)
			if string(u.data[offset:offset+len(from)]) != from {
				return
			}
			if u.worker == tm.Relay.Owner {
				rank += 100
			}
			c := coldFault{Kind: kind, Worker: u.worker, Module: u.module, Path: u.rel, Line: u.fs.PositionFor(p, false).Line, From: from, To: to, Expression: clip(expr, 180), Before: fmt.Sprintf("%x", sha256.Sum256(u.data)), offset: offset, rank: rank}
			c.Injected = fmt.Sprintf("%x", sha256.Sum256(c.apply(t, u.data)))
			out = append(out, c)
		}
		for _, decl := range u.tree.Decls {
			f, ok := decl.(*ast.FuncDecl)
			if !ok || f.Body == nil {
				continue
			}
			// A supplier has silently changed the arity of a public API. Require
			// downstream compilation to fail in a *different* owner's module.
			if f.Name.IsExported() && slices.ContainsFunc(uses[f.Name.Name], func(w string) bool { return w != u.worker }) {
				newParam := "zone string"
				if f.Type.Params.NumFields() > 0 {
					if len(f.Type.Params.List[0].Names) == 0 {
						newParam = "string"
					}
					newParam += ", "
				}
				rank := 0
				if f.Type.Params.NumFields() == 0 {
					rank = 2
				}
				add("interface", f.Type.Params.Opening, "(", "("+newParam, f.Name.Name+" · 新增必填参数", rank)
			}
			// Alter one operand at a time. Avoid loop-control mutations.
			skip := map[*ast.BinaryExpr]bool{}
			ast.Inspect(f.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.CallExpr:
					if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "HasPrefix" {
						if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "strings" {
							add("blind", sel.Sel.Pos(), "HasPrefix", "Contains", "prefix relaxed to substring", 0)
						}
					}
				case *ast.ForStmt:
					if x.Cond != nil {
						ast.Inspect(x.Cond, func(z ast.Node) bool {
							if b, ok := z.(*ast.BinaryExpr); ok {
								skip[b] = true
							}
							return true
						})
					}
				case *ast.BinaryExpr:
					if skip[x] {
						return true
					}
					expr := string(u.data[pos(x.Pos()):pos(x.End())])
					lower := strings.ToLower(expr)
					if strings.Contains(lower, "nil") || strings.Contains(lower, "len(") {
						return true
					}
					switch x.Op {
					case token.LSS, token.GTR, token.LEQ, token.GEQ:
						edge := map[token.Token]string{token.LSS: "<=", token.GTR: ">=", token.GEQ: ">", token.LEQ: "<"}
						reverse := map[token.Token]string{token.LSS: ">", token.GTR: "<", token.GEQ: "<=", token.LEQ: ">="}
						rank := 15
						if anyText(lower, "expir", "arriv", "capacity", "deadline", "remain", "deliver", "limit", "stock", "fresh", "onhand", "shelf", "duration", "available") {
							rank = 4
						}
						if strings.Contains(expr, "0") {
							rank += 4
						}
						if strings.Contains(expr, "[") && strings.Contains(expr, "]") || strings.Contains(expr, ".") && strings.Count(expr, ".") >= 2 {
							add("priority", x.OpPos, x.Op.String(), reverse[x.Op], expr, rank-3)
						}
						add("boundary", x.OpPos, x.Op.String(), edge[x.Op], expr, rank)
					case token.ADD, token.SUB:
						if !anyText(lower, "time", "arriv", "qty", "quantity", "capacity", "count", "amount", "stock", "remain", "unit", "duration", "minute", "available", "need", "depart", "take") {
							return true
						}
						replacement := "-"
						if x.Op == token.SUB {
							replacement = "+"
						}
						add("arithmetic", x.OpPos, x.Op.String(), replacement, expr, 6)
					}
				case *ast.AssignStmt:
					if x.Tok == token.SUB_ASSIGN || x.Tok == token.ADD_ASSIGN {
						expr := string(u.data[pos(x.Pos()):pos(x.End())])
						if anyText(strings.ToLower(expr), "qty", "quantity", "count", "used", "stock", "amount", "remain", "available", "alloc", "reserved", "units") {
							to := "+="
							if x.Tok == token.ADD_ASSIGN {
								to = "-="
							}
							add("stock", x.TokPos, x.Tok.String(), to, expr, 4)
						}
					}
				}
				return true
			})
		}
	}
	slices.SortStableFunc(out, func(a, b coldFault) int { return cmp.Compare(a.rank, b.rank) })
	return out
}

// Independently qualify a fault against exactly the model's frozen suite.
// No assertion, diagnosis or mutation label is sent to any model.
func chooseColdFaults(t *testing.T, ctx context.Context, work string, tm *Timer, base *workspace.GoSnapshot, control *workspace.Verification) []coldFault {
	t.Helper()
	a := tm.Relay.Acceptance
	candidates := coldCandidates(t, work, tm)
	target := 3
	blind := os.Getenv("RHYAX_COLD_VARIANT") == "blind"
	if os.Getenv("RHYAX_COLD_VARIANT") == "mixed" || blind {
		// Choose a different supplier and prioritize state updates and tie
		// breakers. In blind mode one fault must survive the frozen tests.
		target = 4
		slices.Reverse(candidates)
		priority := func(c coldFault) int {
			switch c.Kind {
			case "interface":
				return c.rank
			case "stock":
				return 0
			case "priority":
				return 1
			case "arithmetic":
				return 2
			}
			return 3
		}
		slices.SortStableFunc(candidates, func(a, b coldFault) int {
			return cmp.Compare(priority(a), priority(b))
		})
	}
	probe := func(c coldFault) *workspace.Verification {
		p := filepath.Join(work, a.Dir, c.Path)
		original, err := os.ReadFile(p)
		coldCheck(t, err)
		coldCheck(t, save(p, c.apply(t, original)))
		defer func() { coldCheck(t, save(p, original)) }()
		w, err := workspace.Open(work)
		coldCheck(t, err)
		defer w.Close()
		snap, err := w.SnapshotProject(a.Dir, a.Plan.names())
		coldCheck(t, err)
		if !maps.Equal(snap.Tests, base.Tests) || snap.Digest == base.Digest {
			t.Fatal("fault altered tests or left source unchanged")
		}
		v, err := snap.Run(ctx)
		coldCheck(t, err)
		return v
	}
	var selected []coldFault
	owners := map[string]bool{}
	kinds := map[string]bool{}
	witness := map[string]bool{}
	for _, c := range candidates {
		if c.Kind != "interface" || c.Worker == tm.Relay.Owner {
			continue
		}
		v := probe(c)
		if v.Build != "fail" || !strings.Contains(v.Output, "not enough arguments") {
			continue
		}
		downstream := false
		for mod, home := range scopeFor(tm, tm.Relay.Owner).Source {
			log := strings.ReplaceAll(v.Output, "\\", "/")
			if !strings.HasPrefix(home, c.Worker+"/") && strings.Contains(log, mod+"/") && strings.Contains(log, ".go:") {
				downstream = true
			}
		}
		if !downstream {
			continue
		}
		c.Witness = v
		selected = append(selected, c)
		owners[c.Worker] = true
		kinds[c.Kind] = true
		t.Log("qualified", c.Worker, c.Kind, c.Path, c.Line, c.Expression)
		break
	}
	if len(selected) == 0 {
		t.Fatal("no reproducible cross-owner arity conflict")
	}
	if blind {
		for _, c := range candidates {
			if c.Kind != "blind" || owners[c.Worker] {
				continue
			}
			v := probe(c)
			if !control.Passed() || !v.Passed() || !slices.Equal(control.Tests, v.Tests) {
				continue
			}
			c.Witness = v
			selected = append(selected, c)
			owners[c.Worker] = true
			t.Log("escaped baseline", c.Worker, c.Path, c.Line, c.Expression)
			break
		}
		if len(selected) != 2 {
			t.Fatal("no blind spot confirmed on this delivery")
		}
	}
	probed := map[int]bool{}
	for pass := 0; pass < 3 && len(selected) < target; pass++ {
		for i, c := range candidates {
			if len(selected) >= target {
				break
			}
			if owners[c.Worker] || c.Kind == "interface" || c.Kind == "blind" || pass == 0 && kinds[c.Kind] || pass < 2 && c.Worker == tm.Relay.Owner || probed[i] {
				continue
			}
			probed[i] = true
			v := probe(c)
			if v.Build != "pass" || v.Test != "fail" || len(v.FailedTests) == 0 || strings.Contains(v.Output, "panic:") {
				continue
			}
			// Only count a previously passing assertion as evidence of a new bug.
			hit := ""
			for _, name := range v.FailedTests {
				if slices.Contains(control.Tests, name) && !witness[name] {
					hit = name
					break
				}
			}
			if hit == "" {
				continue
			}
			c.Witness = v
			selected = append(selected, c)
			owners[c.Worker] = true
			kinds[c.Kind] = true
			witness[hit] = true
			t.Log("qualified", c.Worker, c.Kind, c.Path, c.Line, c.Expression, hit)
		}
	}
	if len(selected) < target {
		t.Fatalf("could not independently demonstrate faults for %d distinct owners", target)
	}
	return selected
}

// Offline calibration uses an archived generated project and its own tests.
// Never apply changes to the user's original files or contact a model.
func TestColdFaultSelectorDry(t *testing.T) {
	root := os.Getenv("RHYAX_MUTATION_DIR")
	if root == "" {
		t.Skip("optional offline calibration")
	}
	var report struct {
		Dir    string
		Plan   *Blueprint
		Rounds []RoundReceipt
	}
	raw, err := os.ReadFile(filepath.Join(root, "autonomy.json"))
	coldCheck(t, err)
	coldCheck(t, json.Unmarshal(raw, &report))
	if report.Plan == nil || len(report.Rounds) == 0 || report.Dir != "project-M02" {
		t.Fatal("missing delivery")
	}
	h := report.Rounds[0]
	tmp := t.TempDir()
	coldCheck(t, os.CopyFS(filepath.Join(tmp, report.Dir), os.DirFS(filepath.Join(root, "work", report.Dir))))
	w, err := workspace.Open(tmp)
	coldCheck(t, err)
	defer w.Close()
	before, err := w.SnapshotProject(report.Dir, report.Plan.names())
	coldCheck(t, err)
	control, err := before.Run(t.Context())
	coldCheck(t, err)
	if !control.Passed() || control.Digest != report.Rounds[len(report.Rounds)-1].Check.Digest {
		t.Fatal("invalid control")
	}
	tm := &Timer{ID: h.Team.Task, Relay: &Relay{Owner: h.Worker, Members: h.Members, Acceptance: &Acceptance{Auto: true, Dir: report.Dir, Plan: report.Plan}}}
	faults := chooseColdFaults(t, t.Context(), tmp, tm, before, control)
	after, err := w.SnapshotProject(report.Dir, report.Plan.names())
	coldCheck(t, err)
	if after.Digest != before.Digest || len(faults) < 3 {
		t.Fatal("calibration did not restore all original files")
	}
}

// Replay each recorded incident separately on a temporary copy of the first
// implementation, using only the final agent-authored suite. This also checks
// whether the independent review actually closed a previously verified gap.
func TestColdRecheckIncidents(t *testing.T) {
	dir := os.Getenv("RHYAX_COLD_EVIDENCE")
	if dir == "" {
		t.Skip("optional offline recheck of a completed cold chain trial")
	}
	read := func(path string, dst any) {
		t.Helper()
		data, err := os.ReadFile(path)
		coldCheck(t, err)
		coldCheck(t, json.Unmarshal(data, dst))
	}
	var report struct {
		Dir    string
		Done   bool
		Plan   *Blueprint
		Rounds []RoundReceipt
	}
	read(filepath.Join(dir, "autonomy.json"), &report)
	if !report.Done || report.Plan == nil || report.Dir != "project-M02" || len(report.Rounds) == 0 {
		t.Fatal("expected a completed delivery")
	}
	root := filepath.Dir(dir)
	var h RoundReceipt
	read(filepath.Join(root, "first", "receipt.json"), &h)
	temp := t.TempDir()
	project := filepath.Join(temp, report.Dir)
	coldCheck(t, os.CopyFS(project, os.DirFS(filepath.Join(root, "first", "work", report.Dir))))
	w, err := workspace.Open(temp)
	coldCheck(t, err)
	defer w.Close()
	snapshot := func() *workspace.GoSnapshot {
		t.Helper()
		s, err := w.SnapshotProject(report.Dir, report.Plan.names())
		coldCheck(t, err)
		return s
	}
	if h.Check == nil || snapshot().Digest != h.Check.Digest {
		t.Fatal("source snapshot changed")
	}
	for name, hash := range report.Plan.Supplements {
		if !filepath.IsLocal(name) || !strings.HasPrefix(name, "acceptance/") || strings.ContainsAny(name[len("acceptance/"):], "/\\") {
			t.Fatal("invalid supplement")
		}
		path := filepath.Join(dir, "work", report.Dir, name)
		if coldHash(t, path) != hash {
			t.Fatal("suite drift", name)
		}
		data, err := os.ReadFile(path)
		coldCheck(t, err)
		coldCheck(t, save(filepath.Join(project, name), data))
	}
	base := snapshot()
	ctrl, err := base.Run(t.Context())
	coldCheck(t, err)
	if !ctrl.Passed() || !slices.Equal(ctrl.Tests, report.Rounds[len(report.Rounds)-1].Check.Tests) {
		t.Fatal("original control must pass the full final suite", ctrl.Output)
	}
	tm := &Timer{ID: h.Team.Task, Relay: &Relay{Owner: h.Worker, Members: h.Members, Acceptance: &Acceptance{Auto: true, Dir: report.Dir, Plan: report.Plan}}}
	edits := map[string]coldFault{}
	for _, c := range coldCandidates(t, temp, tm) {
		edits[c.Injected] = c
	}
	files, err := filepath.Glob(filepath.Join(root, "*", "faults.json"))
	coldCheck(t, err)
	seen := map[string]bool{}
	for _, file := range files {
		var faults []coldFault
		read(file, &faults)
		for _, f := range faults {
			if seen[f.Injected] {
				continue
			}
			c, ok := edits[f.Injected]
			if !ok || c.Kind != f.Kind || c.Path != f.Path || f.Before != c.Before {
				t.Fatal("unreproducible edit", f.Path)
			}
			seen[c.Injected] = true
			p := filepath.Join(project, c.Path)
			original, err := os.ReadFile(p)
			coldCheck(t, err)
			coldCheck(t, save(p, c.apply(t, original)))
			s := snapshot()
			coldCheck(t, save(p, original))
			if !maps.Equal(base.Tests, s.Tests) || s.Digest == base.Digest {
				t.Fatal("invalid probe")
			}
			result, err := s.Run(t.Context())
			coldCheck(t, err)
			if c.Kind == "interface" {
				if result.Build != "fail" || !strings.Contains(result.Output, "not enough arguments") {
					t.Error("interface conflict missed", c.Path)
				}
			} else if result.Build != "pass" || result.Test != "fail" || len(result.FailedTests) == 0 || strings.Contains(result.Output, "panic:") {
				t.Error("no failing assertion for", c.Path, c.Expression)
			}
			t.Log(c.Path, c.Line, c.Kind, result.Build, result.FailedTests)
		}
	}
	if len(seen) == 0 || snapshot().Digest != base.Digest {
		t.Fatal("empty or unclean replay")
	}
	t.Log("unique incidents", len(seen), "tests", len(ctrl.Tests))
}

// Re-execute the owners' actual debug suites with every dependency in place.
// Use a read-only sandbox. No worker reports or host shell commands are trusted.
func TestColdDebugReplay(t *testing.T) {
	dir := os.Getenv("RHYAX_COLD_DEBUG")
	if dir == "" {
		t.Skip("optional sandbox replay of an archived delivery")
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(dir), "first", "receipt.json"))
	coldCheck(t, err)
	var h RoundReceipt
	coldCheck(t, json.Unmarshal(data, &h))
	if h.Team == nil || h.Plan == nil || len(h.Plan.Modules) == 0 {
		t.Fatal("missing team")
	}
	tm := &Timer{ID: h.Team.Task, Relay: &Relay{Owner: h.Worker, Members: h.Members, Acceptance: &Acceptance{Auto: true, Dir: "project-M02", Plan: h.Plan}}}
	scope := scopeFor(tm, h.Worker)
	w, err := workspace.Open(filepath.Join(dir, "work"))
	coldCheck(t, err)
	defer w.Close()
	for _, module := range h.Plan.names() {
		home := scope.Source[module]
		mounts := workspace.TaskMounts{Home: home, Cwd: home, Roots: scope.Roots, Project: scope.Project, Modules: scope.Source, Review: true}
		res, err := w.RunTask(t.Context(), mounts, "go test -v ./"+module+"/...")
		coldCheck(t, err)
		n := strings.Count(res.Output, "--- PASS: Test")
		t.Log(home, module, "exit", res.Code, "passed", n)
		if res.Code != 0 || n == 0 || len(res.Edits) != 0 {
			t.Error("module debug replay", module, clip(workspace.Redact(res.Output), 640))
		}
	}
}
