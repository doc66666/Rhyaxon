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
	got, names := s.SupplementContract("plan", base, []string{"Result.Added Result.Unknown Result.Private Result.Fixed"})
	if len(names) != 1 || names[0] != "plan.Result.Added" || !strings.Contains(got, "Added []items.Line") {
		t.Fatal(got, names)
	}
	for _, bad := range []string{"Unknown", "Private", "Fixed", "Other", "confidential", "99"} {
		if strings.Contains(got, bad) {
			t.Fatal("noncontract data leaked", got)
		}
	}
}
