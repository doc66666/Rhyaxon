package workspace

import (
	"go/ast"
	"go/token"
)

func identName(x ast.Expr) string {
	if id, ok := ast.Unparen(x).(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

func returnedBinary(block *ast.BlockStmt, op token.Token) *ast.BinaryExpr {
	if block == nil || len(block.List) != 1 {
		return nil
	}
	ret, ok := block.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return nil
	}
	return binaryOp(ret.Results[0], op)
}

func binaryOp(x ast.Expr, op token.Token) *ast.BinaryExpr {
	if b, ok := ast.Unparen(x).(*ast.BinaryExpr); ok && b.Op == op {
		return b
	}
	return nil
}

func negatedPair(x ast.Expr, a, b string) string {
	neg, ok := ast.Unparen(x).(*ast.UnaryExpr)
	if !ok || neg.Op != token.NOT {
		return ""
	}
	call, ok := ast.Unparen(neg.X).(*ast.CallExpr)
	if !ok || len(call.Args) != 2 || identName(call.Args[0]) != a || identName(call.Args[1]) != b {
		return ""
	}
	return identName(call.Fun)
}

// Match only value-parameter helpers with no setup or intervening calls.
// For a totally ordered field, a.K == b.K && !less(a,b) && !less(b,a)
// cannot observe deletion of the equality if less first orders unequal K.
// Challenge the actual ordering instead. Float fields (NaN), pointers and
// unknown types keep the original deletion probe.
func orderedComparisons(file *ast.File) map[*ast.BinaryExpr]*ast.BinaryExpr {
	for _, imp := range file.Imports {
		if imp.Name != nil && imp.Name.Name == "." {
			return nil
		}
	}
	type pair struct {
		a, b, typ string
		body      *ast.BlockStmt
	}
	pairs := map[string]pair{}
	structs := map[string]*ast.StructType{}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if ts, ok := spec.(*ast.TypeSpec); ok {
					structs[ts.Name.Name], _ = ts.Type.(*ast.StructType)
				}
			}
		case *ast.FuncDecl:
			if d.Recv != nil || d.Type.TypeParams != nil || d.Body == nil || len(d.Body.List) == 0 || len(d.Type.Params.List) != 1 {
				continue
			}
			p := d.Type.Params.List[0]
			if len(p.Names) == 2 && identName(p.Type) != "" {
				pairs[d.Name.Name] = pair{p.Names[0].Name, p.Names[1].Name, identName(p.Type), d.Body}
			}
		}
	}
	field := func(cmp *ast.BinaryExpr, p pair) string {
		if cmp != nil {
			l, lok := cmp.X.(*ast.SelectorExpr)
			r, rok := cmp.Y.(*ast.SelectorExpr)
			if lok && rok && identName(l.X) == p.a && identName(r.X) == p.b && l.Sel.Name == r.Sel.Name {
				return l.Sel.Name
			}
		}
		return ""
	}
	out := map[*ast.BinaryExpr]*ast.BinaryExpr{}
	guards := map[*ast.BinaryExpr]string{}
	uses := map[string]int{}
	for _, p := range pairs {
		and := returnedBinary(p.body, token.LAND)
		if and == nil || structs[p.typ] == nil {
			continue
		}
		left := binaryOp(and.X, token.LAND)
		if left == nil {
			continue
		}
		eq := binaryOp(left.X, token.EQL)
		key := field(eq, p)
		name := negatedPair(left.Y, p.a, p.b)
		q, ok := pairs[name]
		if key == "" || !ok || p.typ != q.typ || negatedPair(and.Y, p.b, p.a) != name {
			continue
		}
		guard, ok := q.body.List[0].(*ast.IfStmt)
		if !ok || guard.Init != nil || field(binaryOp(guard.Cond, token.NEQ), q) != key {
			continue
		}
		order := returnedBinary(guard.Body, token.LSS)
		if order == nil {
			order = returnedBinary(guard.Body, token.GTR)
		}
		if field(order, q) != key {
			continue
		}
		for _, f := range structs[p.typ].Fields.List {
			typ := identName(f.Type)
			if _, shadowed := structs[typ]; shadowed {
				continue
			}
			switch typ {
			case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr", "byte", "rune", "string":
				for _, id := range f.Names {
					if id.Name == key {
						out[eq] = order
						guards[eq] = name
						uses[name] -= 2
					}
				}
			}
		}
	}
	// Reversing a private comparator used exclusively in these symmetric
	// tests is itself unobservable. In that case test rejection of equal pairs.
	if len(guards) > 0 {
		ast.Inspect(file, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				uses[identName(c.Fun)]++
			}
			return true
		})
		for eq, name := range guards {
			if uses[name] == 0 && !ast.IsExported(name) {
				out[eq] = eq
			}
		}
	}
	return out
}
