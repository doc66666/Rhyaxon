package workspace

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

const CurrentProbeVersion = 3

// These are observations on a fixed snapshot, not a coverage percentage.
// A mutant counts only when it compiled and an actual test reported failure.
type Strength struct {
	ProbeVersion int               `json:"probeVersion,omitempty"`
	DetectedBy   map[string]string `json:"detectedBy,omitempty"`
	Killed       []string          `json:"killed,omitempty"`
	Survived     []string          `json:"survived,omitempty"`
	Inconclusive []string          `json:"inconclusive,omitempty"`
	Truncated    bool              `json:"truncated,omitempty"`
}
type mutation struct {
	name, label, replacement string
	start, end               int
}

// A comparison between an indexed record and the very key used to fetch it
// can be redundant. In that case negate the comparison to test rejection
// of valid retries. Never count an equivalent deletion as a detection.
func indexedComparisons(file *ast.File) map[*ast.BinaryExpr]bool {
	indexed := map[*ast.BinaryExpr]bool{}
	helpers := map[string]*ast.BlockStmt{}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && !fn.Name.IsExported() {
			helpers[fn.Name.Name] = fn.Body
		}
	}
	root := func(expr ast.Expr) string {
		for {
			switch x := expr.(type) {
			case *ast.SelectorExpr:
				expr = x.X
			case *ast.Ident:
				return x.Name
			default:
				return ""
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		branch, ok := n.(*ast.IfStmt)
		if !ok {
			return true
		}
		bind, ok := branch.Init.(*ast.AssignStmt)
		if !ok || len(bind.Rhs) != 1 || len(bind.Lhs) != 2 {
			return true
		}
		lookup, ok := bind.Rhs[0].(*ast.IndexExpr)
		if !ok {
			return true
		}
		key, ok := lookup.Index.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		record, request := root(bind.Lhs[0]), root(key.X)
		if record == "" || request == "" || record == "_" || record == request {
			return true
		}
		pair := func(a, b ast.Expr) bool {
			x, y := root(a), root(b)
			return x == record && y == request || x == request && y == record
		}
		matches := func(expr *ast.BinaryExpr) bool {
			sel, ok := expr.X.(*ast.SelectorExpr)
			return ok && sel.Sel.Name == key.Sel.Name
		}
		ast.Inspect(branch.Body, func(node ast.Node) bool {
			switch x := node.(type) {
			case *ast.BinaryExpr:
				if pair(x.X, x.Y) && matches(x) {
					indexed[x] = true
				}
			case *ast.CallExpr:
				id, ok := x.Fun.(*ast.Ident)
				if !ok || helpers[id.Name] == nil || len(x.Args) != 2 || !pair(x.Args[0], x.Args[1]) {
					return true
				}
				ast.Inspect(helpers[id.Name], func(sub ast.Node) bool {
					if cmp, ok := sub.(*ast.BinaryExpr); ok && matches(cmp) {
						indexed[cmp] = true
					}
					return true
				})
			}
			return true
		})
		return true
	})
	return indexed
}

func (s *GoSnapshot) mutations() []mutation {
	active, _ := s.mutationPlan()
	return active
}

// Recognise s[:len(k)] == k and its negation. Only expand a simple value
// and a non-empty constant. Re-evaluating arbitrary calls can introduce a
// second fault, and a runtime key may deliberately be empty.
func slicePrefixMutation(b *ast.BinaryExpr) string {
	if b.Op != token.EQL && b.Op != token.NEQ {
		return ""
	}
	part, key := ast.Unparen(b.X), ast.Unparen(b.Y)
	if _, ok := part.(*ast.SliceExpr); !ok {
		part, key = key, part
	}
	s, ok := part.(*ast.SliceExpr)
	if !ok || s.Low != nil || s.High == nil || s.Slice3 || identName(s.X) == "" {
		return ""
	}
	size, ok := ast.Unparen(s.High).(*ast.CallExpr)
	if !ok || len(size.Args) != 1 {
		return ""
	}
	fn, ok := ast.Unparen(size.Fun).(*ast.Ident)
	if !ok || fn.Name != "len" || fn.Obj != nil {
		return ""
	}
	arg := ast.Unparen(size.Args[0])
	var prefix string
	switch k := key.(type) {
	case *ast.BasicLit:
		literal, ok := arg.(*ast.BasicLit)
		if !ok || k.Kind != token.STRING || k.Value != literal.Value {
			return ""
		}
		prefix = k.Value
	case *ast.Ident:
		id, ok := arg.(*ast.Ident)
		if !ok || id.Obj == nil || id.Obj != k.Obj || id.Obj.Kind != ast.Con {
			return ""
		}
		spec, ok := id.Obj.Decl.(*ast.ValueSpec)
		if !ok || len(spec.Names) != 1 || len(spec.Values) != 1 {
			return ""
		}
		lit, ok := ast.Unparen(spec.Values[0]).(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return ""
		}
		prefix = k.Name
		key = lit
	default:
		return ""
	}
	raw, err := strconv.Unquote(key.(*ast.BasicLit).Value)
	if err != nil || raw == "" || len(raw) > 128 {
		return ""
	}
	neg := ""
	if b.Op == token.NEQ {
		neg = "!"
	}
	// No extra imports, including in modules that never used strings.
	return fmt.Sprintf("(%sfunc(v,k string) bool { for i:=0;i+len(k)<=len(v);i++ { if v[i:i+len(k)]==k{return true} };return false }(%s,%s))", neg, identName(s.X), prefix)
}

// Keep replaced deletions available to offline controls for older receipts.
// Only active faults enter the acceptance sample or count as detections.
func (s *GoSnapshot) mutationPlan() (out, replaced []mutation) {
	return s.versionedPlan(CurrentProbeVersion)
}

func (s *GoSnapshot) versionedPlan(version int) (out, replaced []mutation) {
	var extra []mutation
	sources := map[string]int{}
	for _, name := range s.names {
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			sources[path.Dir(name)]++
		}
	}
	for _, name := range s.names {
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		fs := token.NewFileSet()
		mode := parser.SkipObjectResolution
		if version >= 1 {
			mode = 0 // Resolve same-file constants and shadowed builtins.
		}
		file, err := parser.ParseFile(fs, name, s.src[name], mode)
		if err != nil {
			continue
		}
		indexed := indexedComparisons(file)
		// A sibling source can redefine even predeclared integer types.
		var ordered map[*ast.BinaryExpr]*ast.BinaryExpr
		if sources[path.Dir(name)] == 1 {
			ordered = orderedComparisons(file)
		}
		probed := map[*ast.BinaryExpr]bool{}
		var groups [][]string
		ast.Inspect(file, func(n ast.Node) bool {
			if st, ok := n.(*ast.StructType); ok {
				fields := []string{}
				for _, f := range st.Fields.List {
					for _, id := range f.Names {
						fields = append(fields, id.Name)
					}
				}
				groups = append(groups, fields)
			}
			return true
		})
		candidate := func(n ast.Node, replacement, label string) mutation {
			pos := fs.PositionFor(n.Pos(), false)
			return mutation{name, fmt.Sprintf("%s:%d:%d %s", name, pos.Line, pos.Column, label), replacement, pos.Offset, fs.PositionFor(n.End(), false).Offset}
		}
		change := func(n ast.Node, replacement, label string) {
			out = append(out, candidate(n, replacement, label))
		}
		invert := func(b *ast.BinaryExpr, label string) {
			pos := fs.PositionFor(b.OpPos, false)
			op := map[token.Token]string{token.LSS: ">", token.GTR: "<", token.EQL: "!=", token.NEQ: "=="}[b.Op]
			out = append(out, mutation{name, fmt.Sprintf("%s:%d:%d %s", name, pos.Line, pos.Column, label), op, pos.Offset, pos.Offset + len(b.Op.String())})
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BinaryExpr:
				if version >= 1 {
					if repl := slicePrefixMutation(x); repl != "" {
						extra = append(extra, candidate(x, repl, "切片前缀放宽为任意位置匹配"))
					}
				}
				// Ignore just one field of a compound identity check.
				if x.Op != token.LAND && x.Op != token.LOR {
					return true
				}
				for _, expr := range []ast.Expr{x.X, x.Y} {
					b, ok := ast.Unparen(expr).(*ast.BinaryExpr)
					if !ok || !(x.Op == token.LAND && b.Op == token.EQL || x.Op == token.LOR && b.Op == token.NEQ) {
						continue
					}
					l, ok := b.X.(*ast.SelectorExpr)
					if !ok {
						continue
					}
					r, ok := b.Y.(*ast.SelectorExpr)
					if !ok || l.Sel.Name != r.Sel.Name {
						continue
					}
					if order := ordered[b]; order != nil {
						replaced = append(replaced, candidate(b, "true", "忽略单项比较 "+l.Sel.Name))
						// The same ordering helper may guard multiple equalities.
						if order == b {
							invert(b, "反转双向比较的相等判断 "+l.Sel.Name)
						} else if !probed[order] {
							probed[order] = true
							invert(order, "反转排序比较 "+l.Sel.Name)
						}
					} else if indexed[b] {
						invert(b, "反转索引键比较 "+l.Sel.Name)
					} else {
						change(b, fmt.Sprint(x.Op == token.LAND), "忽略单项比较 "+l.Sel.Name)
					}
				}
			case *ast.CallExpr:
				sel, ok := x.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				if ok && pkg.Name == "strings" && (sel.Sel.Name == "HasPrefix" || sel.Sel.Name == "HasSuffix") {
					label := sel.Sel.Name + " 放宽为任意位置匹配"
					// A blind test author cannot disambiguate two predicates from
					// line numbers. Expose the input identifier, never literal values
					// or the surrounding implementation. Preserve old replay labels.
					if version >= 2 && len(x.Args) == 2 {
						arg := ast.Unparen(x.Args[0])
						if cast, ok := arg.(*ast.CallExpr); version >= 3 && ok && len(cast.Args) == 1 && identName(cast.Fun) == "string" {
							arg = ast.Unparen(cast.Args[0])
						}
						switch input := arg.(type) {
						case *ast.SelectorExpr:
							label += "，匹配字段 " + input.Sel.Name
						case *ast.Ident:
							label += "，匹配变量 " + input.Name
						}
					}
					change(sel.Sel, "Contains", label)
				}
			case *ast.AssignStmt:
				if len(x.Lhs) != 1 || len(x.Rhs) != 1 || x.Tok != token.ASSIGN {
					return true
				}
				l, ok := x.Lhs[0].(*ast.SelectorExpr)
				if !ok {
					return true
				}
				r, ok := x.Rhs[0].(*ast.SelectorExpr)
				if !ok {
					return true
				}
				a, ok := l.X.(*ast.Ident)
				if !ok {
					return true
				}
				b, ok := r.X.(*ast.Ident)
				if !ok || a.Name != b.Name {
					return true
				}
				// Fields of the same unit on one record are easy to confuse.
				idx := strings.LastIndexFunc(r.Sel.Name, func(c rune) bool { return c >= 'A' && c <= 'Z' })
				if idx <= 0 || len(r.Sel.Name)-idx < 3 {
					return true
				}
				unit := r.Sel.Name[idx:]
				if !strings.HasSuffix(l.Sel.Name, unit) {
					return true
				}
				for _, group := range groups {
					has := func(field string) bool {
						for _, f := range group {
							if f == field {
								return true
							}
						}
						return false
					}
					if !has(l.Sel.Name) || !has(r.Sel.Name) {
						continue
					}
					for _, f := range group {
						if f != l.Sel.Name && f != r.Sel.Name && strings.HasSuffix(f, unit) {
							change(r.Sel, f, l.Sel.Name+" 误取 "+f+" 代替 "+r.Sel.Name)
							return true
						}
					}
				}
			}
			return true
		})
	}
	return append(out, extra...), replaced
}

// Challenge runs entirely in disposable WASI snapshots. Never publish a
// mutation, run unchecked host code or count compiler errors as detections.
func (s *GoSnapshot) Challenge(ctx context.Context, baseline *Verification) (*Strength, error) {
	return s.ReplayChallenge(ctx, baseline, CurrentProbeVersion)
}

// ReplayChallenge preserves the fault set for frozen receipts. Live
// acceptance always uses Challenge, independent of input metadata.
func (s *GoSnapshot) ReplayChallenge(ctx context.Context, baseline *Verification, version int) (*Strength, error) {
	if version < 0 || version > CurrentProbeVersion {
		return nil, errors.New("未知反例检查版本")
	}
	if !baseline.Passed() || baseline.Digest != s.Digest || len(s.modules) == 0 {
		return nil, errors.New("反例检查需要相同快照的通过记录")
	}
	candidates, _ := s.versionedPlan(version)
	const limit = 8
	result := &Strength{ProbeVersion: version, Truncated: len(candidates) > limit}
	candidates = candidates[:min(len(candidates), limit)]
	results := make([]*Verification, len(candidates))
	err := CheckBatch(ctx, len(candidates), func(ctx context.Context, i int) error {
		m := candidates[i]
		files := maps.Clone(s.src)
		orig := files[m.name]
		files[m.name] = []byte(string(orig[:m.start]) + m.replacement + string(orig[m.end:]))
		trial, err := projectSnapshot(s.modules, files)
		if err != nil {
			return err
		}
		if trial.Digest == s.Digest || !maps.Equal(trial.Tests, s.Tests) {
			return errors.New("反例快照校验失败")
		}
		results[i], err = trial.Run(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	for i, m := range candidates {
		v := results[i]
		switch {
		case v.Passed() && slices.Equal(v.Tests, baseline.Tests):
			result.Survived = append(result.Survived, m.label)
		case v.Build == "pass" && v.Test == "fail" && !v.crashed && len(v.FailedTests) > 0 && slices.Contains(baseline.Tests, v.FailedTests[0]):
			result.Killed = append(result.Killed, m.label)
			if result.DetectedBy == nil {
				result.DetectedBy = map[string]string{}
			}
			result.DetectedBy[m.label] = v.FailedTests[0]
		default:
			result.Inconclusive = append(result.Inconclusive, m.label)
		}
	}
	return result, nil
}
