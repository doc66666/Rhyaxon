//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// Scripted adapter for transport tests. Write and actually execute a new
// private module; a fixture saying "pass" without running it must fail.
func acceptanceFixture(w http.ResponseWriter, body, script string) bool {
	if !strings.Contains(body, "独立验收员") {
		return false
	}
	var req struct{ Messages []struct{ Role string } }
	_ = json.Unmarshal([]byte(body), &req)
	n := 0
	for _, m := range req.Messages {
		if m.Role == "tool" {
			n++
		}
	}
	switch n {
	case 0:
		replyProjectTool(w, 101, "write_file", map[string]string{"path": "review.mjs", "text": script})
	case 1:
		replyProjectTool(w, 102, "run_command", map[string]string{"command": "node review.mjs"})
	default:
		out := "pass"
		if strings.Contains(body, "ERR_ASSERTION") {
			out = "repair"
		}
		text, _ := json.Marshal(map[string]any{"status": out, "file": "price.mjs", "feedback": map[string]string{"repair": "按补充调整为 13"}[out], "evidence": "独立调用导出值"})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": string(text)}, "finish_reason": "stop"}}})
	}
	return true
}

// Older coordinator-only model stubs exercise scheduling, not API tool
// serialization. Give those stubs a separate read-only manifest check.
func fixtureWithManifestReview(m modelFunc) modelFunc {
	return func(ctx context.Context, in rhyax.Input) (string, error) {
		var body struct {
			Acceptance json.RawMessage
			Files      []string
		}
		if in.Role != "delegate" || in.Tool == nil || json.Unmarshal([]byte(in.Goal), &body) != nil || body.Acceptance == nil {
			return m(ctx, in)
		}
		files, _ := json.Marshal(body.Files)
		script := fmt.Sprintf(`import fs from 'node:fs';import assert from 'node:assert/strict';for(const f of %s)assert.ok(fs.statSync(f).isFile())`, files)
		for _, v := range []struct {
			op     string
			params map[string]string
		}{
			{"write_file", map[string]string{"path": "review.mjs", "text": script}},
			{"run_command", map[string]string{"command": "node review.mjs"}},
		} {
			data, _ := json.Marshal(v.params)
			if _, err := in.Tool(ctx, rhyax.FunctionCall{Name: v.op, Arguments: string(data)}); err != nil {
				return "", err
			}
		}
		return `{"status":"pass","evidence":"交付清单文件实测存在"}`, nil
	}
}
func TestAcceptanceReceipts(t *testing.T) {
	files := rhyax.ProjectFiles{"verify.js": "check()"}
	run := rhyax.ProjectTrial{Command: "node verify.js", Result: workspace.ProjectCheck{Passed: true}, Scratch: files}
	const ok = `{"status":"pass","evidence":"boundary sampled"}`
	if _, err := evaluateAcceptance(ok, &run, files); err != nil {
		t.Fatal(err)
	}
	if _, err := evaluateAcceptance(ok, &run, rhyax.ProjectFiles{}); err != nil {
		t.Fatal("cleanup invalidated successful run", err)
	}
	for _, cmd := range []string{"node --test", "node --check verify.js", "node main.js", "node --test delivered.test.js"} {
		fake := run
		fake.Command = cmd
		if _, err := evaluateAcceptance(ok, &fake, files); err == nil {
			t.Fatal(cmd)
		}
	}
	if _, err := evaluateAcceptance(ok, nil, files); err == nil {
		t.Fatal("no observed execution")
	}
	if _, err := evaluateAcceptance(ok, &run, rhyax.ProjectFiles{"verify.js": "changed"}); err == nil {
		t.Fatal("stale")
	}
	run.Exit = 1
	if _, err := evaluateAcceptance(ok, &run, files); err == nil {
		t.Fatal("failed command")
	}
}
func TestAcceptanceSelfTestFalsePositive(t *testing.T) {
	var starts atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(data), "原价 10") || !strings.Contains(string(data), "改为 13") {
			t.Error("lost requirements")
		}
		starts.Add(1)
		if !acceptanceFixture(w, string(data), `import price from './price.mjs';import assert from 'node:assert/strict';assert.equal(price(),13)`) {
			t.Error("not independent")
		}
	}))
	defer api.Close()
	m, err := rhyax.NewChatModel(api.URL, "local-fixture", "fixture")
	mustPlan(t, err)
	s := buildDesk(t, "origin", filepath.Join(t.TempDir(), "origin"), m)
	f := rhyax.ProjectFiles{"price.mjs": "export default ()=>10", "self.test.mjs": `import test from 'node:test';import assert from 'node:assert/strict';import price from './price.mjs';test("original",()=>assert.equal(price(),10))`}
	before := maps.Clone(f)
	out, exit, err := f.Run(t.Context(), "node --test")
	if !workspace.AssessProject("node --test", out, exit, err).Passed {
		t.Fatal(out, err)
	}
	a, err := s.acceptProject(t.Context(), "原价 10", []string{"改为 13"}, f)
	if err != nil || a.Status != "repair" || !maps.Equal(f, before) {
		t.Fatal(a, err)
	}
	t.Log("green self-test caught", a.Trace)
	const id = "C-abcdefghijklmnop"
	tree, err := s.storeCode(id, f)
	mustPlan(t, err)
	j := &coopJob{Spec: coopSpec{ID: id, Project: true, Goal: "原价 10", Origin: s.host.Node, Parties: []coopParty{{Peer: s.host.Node}}}, Notes: []string{"改为 13"}, Phase: "review", Bound: true, Build: newCoopBuild(1), Reports: []coopReport{{State: "done", Version: 1, Code: &coopCode{Tree: tree, Pass: 1}}}}
	s.coop.Lock()
	s.coop.state.Jobs[id] = j
	s.coop.Unlock()
	s.checkCode(t.Context(), coopCopy(j))
	if j.Phase != "running" || j.Build.Target != 0 || len(j.Files) != 0 || j.Build.Folder != "" || !strings.Contains(j.Build.Repair, "13") {
		t.Fatalf("wrong repair target %s %+v", j.Phase, j.Build)
	}
	t.Log("repair queued without publishing", j.Build.Repair)
	f["price.mjs"] = "export default ()=>13"
	f["self.test.mjs"] = strings.ReplaceAll(f["self.test.mjs"], "10", "13")
	a, err = s.acceptProject(t.Context(), "原价 10", []string{"改为 13"}, f)
	if err != nil || a.Status != "pass" || len(f) != 2 || starts.Load() < 6 {
		t.Fatal(a, err)
	}
	t.Log("rechecked", a.Trace)
}
func TestAcceptanceInterruptedByNote(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	job := &coopJob{Spec: coopSpec{ID: "job", Project: true, Origin: "origin"}, Phase: "review"}
	b := coopBook{runs: map[string]*coopRun{"job": {cancelReview: cancel}}}
	if _, err := b.appendNoteLocked(job, "origin", "1234567890abcdef", "apply new tariff"); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() == nil || job.Phase != "running" {
		t.Fatal("old review not superseded")
	}
	next, stop := context.WithCancel(t.Context())
	defer stop()
	job.Phase = "review"
	b.runs["job"].cancelReview = stop
	if _, err := b.appendNoteLocked(job, "origin", "1234567890abcdef", "apply new tariff"); err != nil {
		t.Fatal(err)
	}
	if next.Err() != nil || job.Phase != "review" || len(job.Notes) != 1 {
		t.Fatal("retry canceled current acceptance")
	}
}

func TestAcceptanceInvalidation(t *testing.T) {
	j := &coopJob{Phase: "review", Build: newCoopBuild(1), Reports: []coopReport{{State: "done", Code: &coopCode{Tree: codeTree{"a": "1"}}}}}
	snap := coopCopy(j)
	if !j.sameCandidate(snap) {
		t.Fatal("unchanged")
	}
	j.Reports[0].Code = nil
	if j.sameCandidate(snap) || !j.sameCandidate(coopCopy(j)) {
		t.Fatal("missing code must invalidate older files but permit repair of a missing branch")
	}
	j = coopCopy(snap)
	j.Notes = []string{"new"}
	if j.sameCandidate(snap) {
		t.Fatal("late change")
	}
	j.Notes = nil
	j.Reports[0].Code.Tree["a"] = "2"
	if j.sameCandidate(snap) {
		t.Fatal("file change")
	}
	j = coopCopy(snap)
	j.Build.Moves = append(j.Build.Moves, codeMove{})
	if j.sameCandidate(snap) {
		t.Fatal("new assignee")
	}
}
