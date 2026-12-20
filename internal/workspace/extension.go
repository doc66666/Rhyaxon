package workspace

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Only additive public declarations explicitly named in a lead ruling can
// extend the stub used to compile *new* tests. Never expose comments, bodies,
// constants, field tags, local tests or extra imports to the test author.
var symbolWord = regexp.MustCompile(`[a-zA-Z_][a-zA-Z_0-9]*`)

func (s *GoSnapshot) SupplementContract(module string, contracts map[string]string, rulings []string) (string, []string) {
	contract := contracts[module]
	base, err := parser.ParseFile(token.NewFileSet(), "contract.go", contract, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil || base.Name.Name != module || len(rulings) == 0 {
		return contract, nil
	}
	words := make([][]string, len(rulings))
	for i, r := range rulings {
		words[i] = symbolWord.FindAllString(r, -1)
	}
	named := func(group, name string) bool {
		for _, list := range words {
			if slices.Contains(list, name) && (group == "" || slices.Contains(list, group)) {
				return true
			}
		}
		return false
	}
	structs := map[string]*ast.StructType{}
	fields := map[string]bool{}
	// An additive result field may reuse a slice already present on the
	// public interface. Copy its type from the frozen contract, never from
	// the implementation. Extra imports and private element types stay out.
	sliceTypes := map[string]*ast.ArrayType{}
	ast.Inspect(base, func(node ast.Node) bool {
		if typ, ok := node.(*ast.ArrayType); ok {
			if key := publicSliceKey(typ); key != "" {
				sliceTypes[key] = typ
			}
		}
		return true
	})
	for spec := range publicStructs(base) {
		st := spec.Type.(*ast.StructType)
		structs[spec.Name.Name] = st
		for _, f := range st.Fields.List {
			for _, n := range f.Names {
				fields[spec.Name.Name+"."+n.Name] = true
			}
		}
	}
	namedScalars := frozenScalars(base, contracts)
	known := declaredArity([]byte(contract))
	var added []string
	for _, path := range s.names {
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, s.src[path], parser.SkipObjectResolution)
		if err != nil || file.Name.Name != module {
			continue
		}
		imports := projectImports(file)
		for spec := range publicStructs(file) {
			group := spec.Name.Name
			target := structs[group]
			if target == nil {
				continue
			}
			for _, f := range spec.Type.(*ast.StructType).Fields.List {
				var typ ast.Expr
				if id, ok := f.Type.(*ast.Ident); ok && scalar(id.Name) {
					typ = ast.NewIdent(id.Name)
				} else if named := namedScalars[scalarKey(f.Type, module, imports)]; named != nil {
					typ = named
				} else if known := sliceTypes[publicSliceKey(f.Type)]; known != nil {
					typ = known
				} else {
					continue
				}
				for _, n := range f.Names {
					key := group + "." + n.Name
					if !n.IsExported() || fields[key] || !named(group, n.Name) {
						continue
					}
					fields[key] = true
					target.Fields.List = append(target.Fields.List, &ast.Field{Names: []*ast.Ident{ast.NewIdent(n.Name)}, Type: typ})
					added = append(added, module+"."+key)
				}
			}
		}
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || !fn.Name.IsExported() || !named("", fn.Name.Name) || fn.Type.TypeParams != nil {
				continue
			}
			key := fn.Name.Name
			if fn.Recv != nil {
				if len(fn.Recv.List) != 1 {
					continue
				}
				recv := fn.Recv.List[0].Type
				if ptr, ok := recv.(*ast.StarExpr); ok {
					recv = ptr.X
				}
				id, ok := recv.(*ast.Ident)
				if !ok || structs[id.Name] == nil {
					continue
				}
				key = id.Name + "." + key
			}
			if _, exists := known[key]; exists || !simpleSignature(fn.Type) {
				continue
			}
			fn.Body = &ast.BlockStmt{List: []ast.Stmt{&ast.ExprStmt{X: &ast.CallExpr{Fun: ast.NewIdent("panic"), Args: []ast.Expr{ast.NewIdent("nil")}}}}}
			base.Decls = append(base.Decls, fn)
			known[key] = arity{}
			added = append(added, module+"."+key)
		}
	}
	if len(added) == 0 {
		return contract, nil
	}
	var b bytes.Buffer
	if err := format.Node(&b, token.NewFileSet(), base); err != nil {
		return contract, nil
	}
	return b.String(), added
}

// An approved field can use a named scalar from a frozen module. Only use
// imports already in the contract. Resolve implementation aliases separately
// and rebuild the type from public declarations, never implementation text.
func projectImports(file *ast.File) map[string]string {
	imports := map[string]string{}
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		module, ok := strings.CutPrefix(path, "project.local/")
		if err != nil || !ok || !token.IsIdentifier(module) {
			continue
		}
		name := module
		if imp.Name != nil {
			name = imp.Name.Name
		}
		if token.IsIdentifier(name) && name != "_" {
			imports[name] = module
		}
	}
	return imports
}

func frozenScalars(base *ast.File, contracts map[string]string) map[string]ast.Expr {
	types := map[string]ast.Expr{}
	add := func(file *ast.File, alias string) {
		for _, decl := range file.Decls {
			group, ok := decl.(*ast.GenDecl)
			if !ok || group.Tok != token.TYPE {
				continue
			}
			for _, spec := range group.Specs {
				def := spec.(*ast.TypeSpec)
				underlying, ok := def.Type.(*ast.Ident)
				if !ok || !scalar(underlying.Name) || !def.Name.IsExported() || def.TypeParams != nil {
					continue
				}
				var typ ast.Expr = ast.NewIdent(def.Name.Name)
				if alias != "" {
					typ = &ast.SelectorExpr{X: ast.NewIdent(alias), Sel: ast.NewIdent(def.Name.Name)}
				}
				types[file.Name.Name+"."+def.Name.Name] = typ
			}
		}
	}
	add(base, "")
	for alias, module := range projectImports(base) {
		dep, err := parser.ParseFile(token.NewFileSet(), "dependency.go", contracts[module], parser.SkipObjectResolution)
		if err == nil && dep.Name.Name == module {
			add(dep, alias)
		}
	}
	return types
}

func scalarKey(expr ast.Expr, module string, imports map[string]string) string {
	switch x := expr.(type) {
	case *ast.Ident:
		return module + "." + x.Name
	case *ast.SelectorExpr:
		if pkg, ok := x.X.(*ast.Ident); ok && imports[pkg.Name] != "" {
			return imports[pkg.Name] + "." + x.Sel.Name
		}
	}
	return ""
}

func publicSliceKey(expr ast.Expr) string {
	s, ok := expr.(*ast.ArrayType)
	if !ok || s.Len != nil {
		return ""
	}
	switch item := s.Elt.(type) {
	case *ast.Ident:
		if scalar(item.Name) || item.IsExported() {
			return item.Name
		}
	case *ast.SelectorExpr:
		if pkg, ok := item.X.(*ast.Ident); ok && item.Sel.IsExported() {
			return pkg.Name + "." + item.Sel.Name
		}
	}
	return ""
}

func publicStructs(f *ast.File) func(func(*ast.TypeSpec) bool) {
	return func(yield func(*ast.TypeSpec) bool) {
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.TYPE {
				continue
			}
			for _, item := range g.Specs {
				spec := item.(*ast.TypeSpec)
				if _, ok := spec.Type.(*ast.StructType); ok && spec.Name.IsExported() && !spec.Assign.IsValid() && yield(spec) == false {
					return
				}
			}
		}
	}
}

func scalar(name string) bool {
	switch name {
	case "bool", "string", "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "float32", "float64", "byte", "rune":
		return true
	}
	return false
}

func simpleSignature(f *ast.FuncType) bool {
	var simple func(ast.Expr) bool
	simple = func(t ast.Expr) bool {
		switch v := t.(type) {
		case *ast.Ident:
			return scalar(v.Name) || v.Name == "error" || v.IsExported()
		case *ast.StarExpr:
			return simple(v.X)
		case *ast.ArrayType:
			return v.Len == nil && simple(v.Elt)
		case *ast.SelectorExpr:
			_, ok := v.X.(*ast.Ident)
			return ok && v.Sel.IsExported()
		}
		return false
	}
	for _, list := range []*ast.FieldList{f.Params, f.Results} {
		if list == nil {
			continue
		}
		for _, field := range list.List {
			if !simple(field.Type) {
				return false
			}
		}
	}
	return true
}
