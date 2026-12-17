package workspace

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strings"
)

// These are observations on a fixed snapshot, not a coverage percentage.
// A mutant counts only when it compiled and an actual test reported failure.
type Strength struct {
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
	var out []mutation
	for _, name := range s.names {
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, name, s.src[name], parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		indexed := indexedComparisons(file)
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
		change := func(n ast.Node, replacement, label string) {
			pos := fs.PositionFor(n.Pos(), false)
			out = append(out, mutation{name, fmt.Sprintf("%s:%d:%d %s", name, pos.Line, pos.Column, label), replacement, pos.Offset, fs.PositionFor(n.End(), false).Offset})
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BinaryExpr:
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
					if indexed[b] {
						pos := fs.PositionFor(b.OpPos, false)
						op := "!="
						if b.Op == token.NEQ {
							op = "=="
						}
						out = append(out, mutation{name, fmt.Sprintf("%s:%d:%d 反转索引键比较 %s", name, pos.Line, pos.Column, l.Sel.Name), op, pos.Offset, pos.Offset + 2})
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
					change(sel.Sel, "Contains", sel.Sel.Name+" 放宽为任意位置匹配")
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
	return out
}

// Challenge runs entirely in disposable WASI snapshots. Never publish a
// mutation, run unchecked host code or count compiler errors as detections.
func (s *GoSnapshot) Challenge(ctx context.Context, baseline *Verification) (*Strength, error) {
	if !baseline.Passed() || baseline.Digest != s.Digest || len(s.modules) == 0 {
		return nil, errors.New("反例检查需要相同快照的通过记录")
	}
	candidates := s.mutations()
	const limit = 8
	result := &Strength{Truncated: len(candidates) > limit}
	for _, m := range candidates[:min(len(candidates), limit)] {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		files := maps.Clone(s.src)
		orig := files[m.name]
		files[m.name] = []byte(string(orig[:m.start]) + m.replacement + string(orig[m.end:]))
		trial, err := projectSnapshot(s.modules, files)
		if err != nil {
			return nil, err
		}
		if trial.Digest == s.Digest || !maps.Equal(trial.Tests, s.Tests) {
			return nil, errors.New("反例快照校验失败")
		}
		v, err := trial.Run(ctx)
		if err != nil {
			return nil, err
		}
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
