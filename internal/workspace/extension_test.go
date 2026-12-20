package workspace

import (
	"strings"
	"testing"
)

func TestSupplementContractOnlyReusesNamedPublicSlices(t *testing.T) {
	const base = `package plan
	import "project.local/items"
	type Result struct{Count int}
	func Build(lines []items.Line) Result { panic(nil) }`
	const src = `package plan
	import "project.local/items"
	type Result struct {
		Count int
		Added []items.Line // confidential comment
		Other []items.Line
		Unknown []items.Secret
		Private []secret
		Fixed [8]items.Line
	}
	func Build(lines []items.Line) Result { return Result{Count:99} }`
	s := GoSnapshot{names: []string{"plan/lib.go"}, src: map[string][]byte{"plan/lib.go": []byte(src)}}
	got, names := s.SupplementContract("plan", map[string]string{"plan": base}, []string{"Result.Added Result.Unknown Result.Private Result.Fixed"})
	if len(names) != 1 || names[0] != "plan.Result.Added" || !strings.Contains(got, "Added []items.Line") {
		t.Fatal(got, names)
	}
	for _, bad := range []string{"Unknown", "Private", "Fixed", "Other", "confidential", "99"} {
		if strings.Contains(got, bad) {
			t.Fatal("noncontract data leaked", got)
		}
	}
}

func TestSupplementContractResolvesOnlyFrozenScalarTypes(t *testing.T) {
	contracts := map[string]string{
		"quote": `package quote
		import "project.local/catalog"
		type Kind string
		type Request struct { Key catalog.Key }`,
		"catalog": `package catalog
		type Key int
		type OrderID string
		type private int
		type State struct { Hidden int }
		type OtherID string`,
		"hidden": `package hidden
		type OrderID string`,
	}
	const src = `package quote
	import (
		c "project.local/catalog"
		"project.local/hidden"
		catalog "somewhere.invalid/catalog"
	)
	type Request struct {
		Key c.Key
		OrderID c.OrderID // private comment
		Type Kind
		Unknown c.Unknown
		NotApproved c.OtherID
		Internal c.private
		Complex c.State
		NewImport hidden.OrderID
		WrongPath catalog.OrderID
	}
	`
	s := GoSnapshot{names: []string{"quote.go"}, src: map[string][]byte{"quote.go": []byte(src)}}
	got, names := s.SupplementContract("quote", contracts, []string{"quote.Request OrderID Type Unknown Internal Complex NewImport WrongPath"})
	if strings.Join(names, ",") != "quote.Request.OrderID,quote.Request.Type" || !strings.Contains(strings.Join(strings.Fields(got), " "), "OrderID catalog.OrderID Type Kind") {
		t.Fatal(got, names)
	}
	for _, bad := range []string{"Unknown", "NotApproved", "Internal", "Complex", "NewImport", "WrongPath", "private comment", "somewhere.invalid"} {
		if strings.Contains(got, bad) {
			t.Fatal("noncontract data leaked", bad, got)
		}
	}
}
