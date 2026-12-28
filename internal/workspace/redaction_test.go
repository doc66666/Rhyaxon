package workspace

import (
	"strings"
	"testing"
)

func TestRedactWorkspaceTools(t *testing.T) {
	w := local(t)
	sample := "ghp_" + strings.Repeat("x", 30)
	if err := w.root.WriteFile("report.txt", []byte("status ok "+sample+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for tool, args := range map[string]Args{"read_file": {Path: "report.txt"}, "search_text": {Path: ".", Query: "status"}} {
		a, err := w.Prepare(tool, args)
		if err != nil {
			t.Fatal(err)
		}
		got, err := w.Execute(t.Context(), a, false)
		if err != nil || strings.Contains(got, sample) || !strings.Contains(got, "status ok [已隐藏凭据]") {
			t.Fatal(tool, err)
		}
	}
	if _, err := w.Prepare("write_file", Args{Path: "copy.txt", Text: sample}); err == nil {
		t.Fatal("credential write accepted")
	}
}
