package workspace

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/sandbox"
)

func TestProjectFiles(t *testing.T) {
	for _, bad := range []string{"../x.mjs", "a/../../b.mjs", "a\\x.js", "x.exe", ".env", "node_modules/p.js", "--foo.js", "foo.mjs/a.. /b.mjs"} {
		if (ProjectFiles{bad: ""}).Validate() == nil {
			t.Error(bad)
		}
	}
	f := ProjectFiles{"src/x.mjs": "export const x=42"}
	for _, path := range []string{"src/x.mjs", "src/X.mjs", "src/x.mjs/test.js"} {
		if (ProjectFiles{path: ""}).Merge(f) == nil {
			t.Error(path)
		}
	}
	for _, cmd := range []string{"node --eval", "node --test ../x.mjs", "node missing.js", "node --test && dir", "sh"} {
		if _, _, err := f.Run(t.Context(), cmd); err == nil {
			t.Error(cmd)
		}
	}
	if err := sandbox.Probe(t.Context()); err != nil {
		t.Skip(err)
	}
	f["suite.test.mjs"] = "import test from 'node:test';import assert from 'node:assert';import {x} from './src/x.mjs';test('linked',()=>assert.equal(x,42))"
	out, code, err := f.Run(t.Context(), "node --test")
	if err != nil || code != 0 || !strings.Contains(out, "# pass 1") {
		t.Fatalf("code %d %v %s", code, err, out)
	}
	t.Log(out)
	f["child.cjs"] = "require('node:child_process').execFileSync(process.execPath,['src/x.mjs'])"
	out, code, err = f.Run(t.Context(), "node child.cjs")
	if err != nil || code == 0 || !strings.Contains(out, "ERR_ACCESS_DENIED") {
		t.Fatalf("child call %d %v %s", code, err, out)
	}
	out, code, err = f.Run(t.Context(), "node --check src/x.mjs")
	if err != nil || code != 0 {
		t.Fatalf("check %d %v %s", code, err, out)
	}
}

func TestProjectArguments(t *testing.T) {
	if _, err := ProjectArgs(`node main.js "unterminated`); err == nil {
		t.Fatal("unmatched quote")
	}
	if err := sandbox.Probe(t.Context()); err != nil {
		t.Skip(err)
	}
	f := ProjectFiles{
		"entry.js": `console.log(JSON.stringify(process.argv.slice(2)))`,
		"entry.py": `import sys,json; print(json.dumps(sys.argv[1:],ensure_ascii=False))`,
		"go.mod":   "module example.com/argv\ngo 1.22\n",
		"main.go": `package main
import("os";"encoding/json")
func main(){json.NewEncoder(os.Stdout).Encode(os.Args[1:])}`,
	}
	want := []string{"3", "2", "two words", "", "A&B", "%TEMP%", "上海", "-1", "can't", `a"b`}
	for _, run := range []string{"node entry.js", "python entry.py", "go run ."} {
		t.Run(run, func(t *testing.T) {
			out, code, err := f.Run(t.Context(), run+` 3 2 "two words" "" 'A&B' "%TEMP%" 上海 -1 "can't" "a\"b"`)
			var got []string
			if err != nil || code != 0 || json.Unmarshal([]byte(out), &got) != nil || !slices.Equal(got, want) {
				t.Fatalf("args=%q code=%d err=%v output=%s", got, code, err, out)
			}
		})
	}
}
