package rhyax

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestProjectStagesReachableFilesOnly(t *testing.T) {
	source := ProjectFiles{"src/a.cjs": "const b=require('./b')", "src/b.js": "import './a.cjs'", "src/spare.js": "unused", "other.md": "do not transmit", "folder/other.test.js": "import '../src/spare.js'"}
	got := map[string]int{}
	p := &ProjectTurn{Own: ProjectFiles{"main.mjs": "import x from './src/a.cjs'"}, upstream: ProjectFiles{}, Fetch: func(_ context.Context, name string) (string, error) { got[name]++; return source[name], nil }}
	for name := range source {
		p.upstream[name] = ""
	}
	stage := func(args ...string) []string {
		all, err := p.tree()
		if err != nil {
			t.Fatal(err)
		}
		if err = p.stage(t.Context(), all, args); err != nil {
			t.Fatal(err)
		}
		return all.Names()
	}
	if names := stage("node", "--check", "main.mjs"); len(got) != 0 || len(names) != 1 {
		t.Fatal(names, got)
	}
	for range 2 {
		if names := stage("node", "main.mjs"); !slices.Equal(names, []string{"main.mjs", "src/a.cjs", "src/b.js"}) {
			t.Fatal(names)
		}
	}
	if len(got) != 2 || got["src/a.cjs"] != 1 || got["src/b.js"] != 1 {
		t.Fatal(got)
	}
	if _, err := p.invoke(t.Context(), functionCall{Name: "write_file", Arguments: `{"path":"other.md","text":"overwrite"}`}); err == nil {
		t.Fatal("unloaded upstream was writable")
	}
	stage("node", "--test")
	if len(got) != 4 || got["other.md"] != 0 {
		t.Fatal(got)
	}
}

func TestProjectReadFailureDoesNotPopulateCache(t *testing.T) {
	n := 0
	p := &ProjectTurn{Own: ProjectFiles{}, upstream: ProjectFiles{"x.js": ""}, Fetch: func(context.Context, string) (string, error) {
		n++
		if n == 1 {
			return "partial", errors.New("offline")
		}
		return "ok", nil
	}}
	read := functionCall{Name: "read_file", Arguments: `{"path":"x.js"}`}
	if _, err := p.invoke(t.Context(), read); err == nil {
		t.Fatal("missing error")
	}
	for range 2 {
		if out, err := p.invoke(t.Context(), read); err != nil || out != "ok" {
			t.Fatal(out, err)
		}
	}
	if n != 2 {
		t.Fatal(n)
	}
}
