package pool

import (
	"strings"
	"testing"
)

func TestToolEvidenceAndSummaryFilteredBeforeCommit(t *testing.T) {
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(dir)
	must(err)
	turn, err := s.BeginManaged("local", "a", "test", nil, nil)
	must(err)
	sample := "ghp_" + strings.Repeat("z", 30)
	must(turn.RecordTool("seen "+sample, strings.Repeat("x", 750)+" "+sample))
	must(turn.Compact("summary " + sample))
	must(turn.Finish("end", "result "+sample))
	s, err = Open(dir)
	must(err)
	masked := false
	for id := range s.versions {
		data, err := s.git(nil, "cat-file", "blob", id+":context.json")
		must(err)
		if strings.Contains(string(data), sample) {
			t.Fatal("unfiltered Git blob")
		}
		masked = masked || strings.Contains(string(data), "已隐藏凭据")
	}
	if !masked {
		t.Fatal("missing redacted evidence")
	}
}
