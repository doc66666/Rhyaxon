package workspace

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"unicode"
)

type SignatureChange struct {
	Name   string
	Detail string
}

type arity struct{ in, out int }

// Compare only signatures we can identify unambiguously. Unchanged signatures
// and symbols mentioned merely in logs are not evidence against the supplier.
func declaredArity(src []byte) map[string]arity {
	file, err := parser.ParseFile(token.NewFileSet(), "source.go", src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	result := map[string]arity{}
	for _, d := range file.Decls {
		f, ok := d.(*ast.FuncDecl)
		if !ok || !f.Name.IsExported() {
			continue
		}
		key := f.Name.Name
		if f.Recv != nil {
			if len(f.Recv.List) != 1 {
				continue
			}
			recv := f.Recv.List[0].Type
			if pointer, ok := recv.(*ast.StarExpr); ok {
				recv = pointer.X
			}
			id, ok := recv.(*ast.Ident)
			if !ok {
				continue
			}
			key = id.Name + "." + key
		}
		result[key] = arity{f.Type.Params.NumFields(), f.Type.Results.NumFields()}
	}
	return result
}

func (s *GoSnapshot) SignatureChanges(module, contract, compilerOutput string) []SignatureChange {
	if contract == "" || !slices.Contains(s.modules, module) {
		return nil
	}
	expected := declaredArity([]byte(contract))
	symbols := strings.FieldsFunc(compilerOutput, func(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	var changes []SignatureChange
	for _, path := range s.names {
		if !strings.HasPrefix(path, module+"/") || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			continue
		}
		for key, actual := range declaredArity(s.src[path]) {
			want, ok := expected[key]
			symbol := key[strings.LastIndex(key, ".")+1:]
			if !ok || want == actual || !slices.Contains(symbols, symbol) {
				continue
			}
			changes = append(changes, SignatureChange{Name: key, Detail: fmt.Sprintf("%s.%s 约定入参/返回值数量 %d/%d，实际 %d/%d", module, key, want.in, want.out, actual.in, actual.out)})
		}
	}
	slices.SortFunc(changes, func(a, b SignatureChange) int { return strings.Compare(a.Name, b.Name) })
	return changes
}
