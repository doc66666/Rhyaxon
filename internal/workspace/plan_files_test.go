package workspace

import (
	"github.com/doc66666/Rhyaxon/internal/sandbox"
	"strings"
	"testing"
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
