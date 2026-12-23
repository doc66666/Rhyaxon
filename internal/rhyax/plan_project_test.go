package rhyax

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/sandbox"
)

func TestProjectSelfCheckReuse(t *testing.T) {
	if err := sandbox.Probe(t.Context()); err != nil {
		t.Skip(err)
	}
	p := ProjectTurn{Own: ProjectFiles{"suite.test.cjs": "require('node:test')('ok',()=>{})"}}
	invoke := func(op, cmd, body string) string {
		args, _ := json.Marshal(map[string]string{"command": cmd, "path": "suite.test.cjs", "text": body})
		out, err := p.invoke(t.Context(), functionCall{Name: op, Arguments: string(args)})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	run := func() string { return invoke("run_command", "node --test ./suite.test.cjs", "") }
	first := run()
	if !strings.Contains(first, "# pass 1") || strings.Contains(first, "duration_ms") || !strings.Contains(p.record, "duration_ms") {
		t.Fatal(first, p.record)
	}
	invoke("write_file", "", p.Own["suite.test.cjs"])
	if !strings.Contains(invoke("run_command", "node   --test suite.test.cjs", ""), "复用") || len(p.Commands) != 1 {
		t.Fatal(p.Commands)
	}
	invoke("write_file", "", "require('node:test')('bad',()=>require('node:child_process').execFileSync(process.execPath,['-v']))")
	if !strings.Contains(run(), "ERR_ACCESS_DENIED") || len(p.Commands) != 2 {
		t.Fatal(p.Commands)
	}
	if !strings.Contains(run(), "未重跑") || len(p.Commands) != 2 || p.Reused != 2 {
		t.Fatal(p.Commands)
	}
	if p.repair() == "" || p.repair() != "" {
		t.Fatal("missing or unbounded repair")
	}
	invoke("write_file", "", "require('node:test')('fixed',()=>{})")
	if !strings.Contains(run(), "# pass 1") || len(p.Commands) != 3 {
		t.Fatal(p.Commands)
	}
	invoke("remove_file", "", "")
	if len(p.checks) != 0 {
		t.Fatal("removed file kept a cached result")
	}
}
func TestProjectLocalEdit(t *testing.T) {
	p := &ProjectTurn{Own: ProjectFiles{"own.js": "aaa ready"}, upstream: ProjectFiles{"up.js": "upstream"}, checks: map[string]cachedProjectCheck{"x": {}}}
	edit := func(args string) error {
		_, err := p.invoke(t.Context(), functionCall{Name: "edit_file", Arguments: args})
		return err
	}
	for _, bad := range []string{
		`{"path":"own.js","old":"aa","text":"b"}`,
		`{"path":"own.js","old":"ready"}`,
		`{"path":"own.js","old":"wrong","text":"b"}`,
		`{"path":"up.js","old":"upstream","text":"b"}`,
	} {
		if edit(bad) == nil || len(p.checks) != 1 || p.Own["own.js"] != "aaa ready" {
			t.Fatal(bad)
		}
	}
	if err := edit(`{"path":"own.js","old":"ready","text":"done"}`); err != nil || p.Own["own.js"] != "aaa done" || len(p.checks) > 0 {
		t.Fatal(err, p.Own)
	}
}
