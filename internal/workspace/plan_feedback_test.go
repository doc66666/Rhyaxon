package workspace

import (
	"strings"
	"testing"
)

func TestProjectFeedbackRepeatedAssertion(t *testing.T) {
	body := strings.Repeat("not ok 1 - example\n  expected: 'active'\n  actual: 'idle'\n  location: 'index.js:12'\n", 16) + "not ok 17 - late\n  error: 'other error'\n# tests 17\n# pass 0\n# fail 17\n"
	check := AssessProject("node --test", body, 1, nil)
	if !strings.Contains(check.Brief, "16 ×") || !strings.Contains(check.Brief, "other error") || len([]rune(check.Brief)) > 1200 {
		t.Fatal(check.Brief)
	}
}

func TestProjectFeedback(t *testing.T) {
	command := "node --test"
	counts := "\n# tests 100\n# pass 100\n# fail 0\n# cancelled 0\n# skipped 0\n"
	out := strings.Repeat("ok 1 - working\n  duration_ms: 0.222\n", 100) + counts
	c := AssessProject(command, out, 0, nil)
	if !c.Passed || !strings.Contains(c.Brief, "# pass 100") || len(c.Brief) > 55 {
		t.Fatal(c)
	}
	for _, body := range []string{"", "# pass 1", "# tests 0\n# pass 0\n# fail 0", counts + "# fail 1\n", counts + "# cancelled 1\n"} {
		if AssessProject(command, body, 0, nil).Passed {
			t.Fatal(body)
		}
	}
	for _, tc := range []struct{ log, kind, need string }{
		{"not ok 2 - linked\n  location: 'src/suite.test.cjs:1:2'\n  error: 'Use --allow-child-process to manage permissions.'\n  code: 'ERR_ACCESS_DENIED'", "child", "src/suite.test.cjs"},
		{"not ok 1 - prices\n code: 'ERR_ASSERTION'\n expected: 5\n actual: 6", "assertion", "actual: 6"},
		{"Error: Cannot find module 'xyz'\n code: 'MODULE_NOT_FOUND'", "import", "xyz"},
		{"file.mjs:1\nSyntaxError: invalid", "syntax", "invalid"},
	} {
		got := AssessProject(command, tc.log, 1, nil)
		if got.Passed || got.Kind != tc.kind || !strings.Contains(got.Brief, tc.need) {
			t.Fatal(got)
		}
	}
	if got := AssessProject(command, "", -1, ErrProjectTimeout); got.Kind != "timeout" || got.Passed {
		t.Fatal(got)
	}
}
