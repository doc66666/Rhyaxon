package workspace

import (
	"runtime"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/sandbox"
)

func TestNativeProjectTools(t *testing.T) {
	for tool, files := range map[string]ProjectFiles{
		"python": {"helper.py": "def add(a,b): return a+b", "test_ok.py": "import unittest,helper,os\nclass TestAdd(unittest.TestCase):\n def test_add(self):\n  self.assertEqual(helper.add(1,2),3)\n  self.assertNotIn('RHYAX_API_KEY',os.environ)"},
		"go":     {"go.mod": "module sample\n\ngo 1.23\n", "calc_test.go": "package sample\nimport \"testing\"\nfunc TestRun(t *testing.T){}"},
	} {
		t.Run(tool, func(t *testing.T) {
			exe := tool
			if runtime.GOOS != "windows" && exe == "python" {
				exe = "python3"
			}
			if _, err := sandbox.FindTool(exe); err != nil {
				t.Skip(err)
			}
			cmd := ProjectTest(tool)
			out, code, err := files.Run(t.Context(), cmd)
			if err != nil || !AssessProject(cmd, out, code, err).Passed {
				t.Fatalf("%s exit=%d %v %s", tool, code, err, out)
			}
			t.Log(out)
		})
	}
}
func TestNativeRestrictions(t *testing.T) {
	f := ProjectFiles{"x.py": "pass", "x.go": "package main"}
	for _, cmd := range []string{"python -c pass", "python -m pip", "python ../x.py", "go test ./... && whoami", "go run ../x.go", "go env", "python x.py&dir"} {
		if _, _, err := f.Run(t.Context(), cmd); err == nil {
			t.Fatal(cmd)
		}
	}
	for _, tool := range []string{"python", "go"} {
		if AssessProject(ProjectTest(tool), "", 0, nil).Passed {
			t.Fatal("empty test", tool)
		}
	}
}
