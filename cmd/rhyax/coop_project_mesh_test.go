//go:build mesh

package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func buildDesk(t *testing.T, owner, root string, model rhyax.Model) *station {
	t.Helper()
	mustPlan(t, os.MkdirAll(root, 0700))
	wk, err := workspace.Open(root)
	mustPlan(t, err)
	t.Cleanup(func() { wk.Close() })
	e, err := rhyax.NewWithWorkspace("", model, wk)
	mustPlan(t, err)
	t.Cleanup(e.Close)
	s := localStation(e, owner+"/desk")
	mustPlan(t, s.connect(filepath.Join(root, ".transport"), "127.0.0.1:0"))
	t.Cleanup(func() {
		if s.link != nil {
			s.link.Close()
		}
	})
	return s
}

func fixtureBuild(t *testing.T, owner string, hold ...<-chan struct{}) rhyax.Model {
	var n atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		data := string(body)
		if acceptanceFixture(w, data, `import a from "./a.mjs";import b from "./b.mjs";import assert from "node:assert/strict";assert.equal(a+b,42)`) {
			return
		}
		answer := func(s string) {
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": s, "role": "assistant"}, "finish_reason": "stop"}}})
		}
		switch {
		case strings.Contains(data, "将本子网可承接"):
			answer(`{"answer":"Node.js"}`)
			return
		case strings.Contains(data, "为各子网分工"):
			answer(`{"contract":"a.mjs, b.mjs default exports","parts":[{"role":"集成","depends":[1,2]},{"role":"左","depends":[]},{"role":"右","depends":[]}]}`)
			return
		case strings.Contains(data, "据集成结果"):
			answer(`{"index":2,"feedback":"b.mjs 应返回 22"}`)
			return
		}
		i := int(n.Add(1))
		write := func(name, body string) {
			replyProjectTool(w, i, "write_file", map[string]string{"path": name, "text": body})
		}
		switch owner {
		case "one":
			if i == 1 {
				write("a.mjs", "export default 20")
				return
			}
			if i == 2 {
				if len(hold) > 0 {
					select {
					case <-r.Context().Done():
						return
					case <-hold[0]:
					}
				}
				write("unused.txt", "not an imported dependency")
				return
			}
		case "stable":
			if i == 1 {
				write("b.mjs", "export default 22")
				return
			}
		case "two":
			if i == 1 {
				write("b.mjs", "export default 21")
				return
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(25 * time.Second):
			}
		case "reserve":
			if i == 1 {
				if len(hold) > 0 {
					select {
					case <-r.Context().Done():
						return
					case <-hold[0]:
					}
				}
				replyProjectTool(w, i, "read_file", map[string]string{"path": "b.mjs"})
				return
			}
			if i == 2 && !strings.Contains(data, "export default 21") {
				t.Error("no prior source in tool response")
			}
			if i == 3 {
				write("b.mjs", "export default 22")
				return
			}
		case "home":
			if i == 1 {
				write("integration.test.mjs", `import test from 'node:test';import assert from 'node:assert/strict';import a from './a.mjs';import b from './b.mjs';test('sum',()=>assert.equal(a+b,42))`)
				return
			}
			if i == 2 {
				replyProjectTool(w, i, "run_command", map[string]string{"command": "node --test"})
				return
			}
		}
		replyProjectTool(w, i, "", nil)
	}))
	t.Cleanup(h.Close)
	m, err := rhyax.NewChatModel(h.URL, "local-fixture", "fixture")
	mustPlan(t, err)
	return m
}

func verifyBundle(t *testing.T, s *station, j *coopJob) rhyax.ProjectFiles {
	t.Helper()
	files, err := s.assembleCode(j)
	mustPlan(t, err)
	for path, text := range files {
		raw, e := os.ReadFile(filepath.Join(j.Build.Root, j.Build.Folder, path))
		mustPlan(t, e)
		if string(raw) != text {
			t.Fatal("delivery differs from checked tree", path)
		}
	}
	z, err := zip.OpenReader(filepath.Join(s.coop.dir, "deliveries", j.Spec.ID, "project.zip"))
	mustPlan(t, err)
	defer z.Close()
	if len(z.File) != len(files) {
		t.Fatal("incomplete zip")
	}
	for _, f := range z.File {
		r, e := f.Open()
		mustPlan(t, e)
		raw, e := io.ReadAll(r)
		r.Close()
		mustPlan(t, e)
		if string(raw) != files[f.Name] {
			t.Fatal("zip mismatch", f.Name)
		}
	}
	return files
}
func buildWait(t *testing.T, s *station, id string, cond func(*coopJob) bool) *coopJob {
	t.Helper()
	var last string
	for until := time.Now().Add(8 * time.Minute); time.Now().Before(until); time.Sleep(35 * time.Millisecond) {
		s.coop.Lock()
		j := coopCopy(s.coop.state.Jobs[id])
		s.coop.Unlock()
		if j == nil {
			continue
		}
		desc := fmt.Sprintf("%s R%d %s changes=%d", s.host.Node, j.Spec.Round, j.Phase, len(j.Notes))
		for i, r := range j.Reports {
			desc += " " + j.Spec.Parties[i].Peer + "=" + r.State
			if r.Code != nil {
				desc += fmt.Sprintf("(%d,v%d,%d files)", r.Code.Pass, r.Version, len(r.Code.Tree))
			}
		}
		if desc != last {
			t.Log(desc)
			last = desc
		}
		if cond(j) {
			return j
		}
		if j.terminal() {
			t.Fatalf("unexpected %s %s checks=%v", desc, j.Reason, j.Build.Checks)
		}
	}
	t.Fatal("timeout", last)
	return nil
}
func TestCoopEngineering(t *testing.T) {
	root := t.TempDir()
	newDesk := func(id string) *station { return buildDesk(t, id, filepath.Join(root, id), fixtureBuild(t, id)) }
	a, b, c, d := newDesk("home"), newDesk("one"), newDesk("two"), newDesk("reserve")
	for _, n := range []*station{b, c, d} {
		pairPlan(t, a, n)
	}
	coopDo(t, b, "settings", "", coopCommand{Auto: []coopRule{{Peer: a.host.Node, Joint: true}}})
	q := coopCommand{Mode: "joint", Goal: "Node.js 两个模块求和", Project: true, Parties: []coopParty{{Peer: b.host.Node}, {Peer: c.host.Node}}}
	id := coopDo(t, a, "start", "", q).(string)
	accept := func(n *station) {
		j := coopPhase(t, n, id, "invited")
		if !j.Spec.Project || j.Bound {
			t.Fatal("engineering consent missing")
		}
		coopDo(t, n, "accept", id, coopCommand{})
	}
	accept(b)
	accept(c)
	old := buildWait(t, a, id, func(j *coopJob) bool {
		return j.Reports[1].State == "done" && j.Reports[2].State == "running" && len(j.Reports[2].Code.Tree) > 0
	})
	// A sibling with no dependency cannot ask the controller for another file.
	var raw any
	err := c.coopCall(t.Context(), a.host.Node, c.coopEpoch(a.host.Node), "bundle", coopWire{ID: id, Want: old.Reports[1].Code.Tree}, &raw)
	if err == nil {
		t.Fatal("sibling read")
	}
	coopDo(t, c, "exit", id, coopCommand{})
	buildWait(t, a, id, func(j *coopJob) bool { return j.Phase == "running" && j.Reports[2].State == "left" })
	// Explicit whole-round restart remains available to the initiating user.
	coopDo(t, a, "exit", id, coopCommand{})
	coopPhase(t, a, id, "hung")
	q.Previous = id
	q.Inherit = true
	q.Parties = []coopParty{{Peer: d.host.Node}, {Peer: b.host.Node}}
	id = coopDo(t, a, "start", "", q).(string)
	accept(d)
	accept(b)
	end := buildWait(t, a, id, func(j *coopJob) bool { return j.Phase == "done" })
	if !end.Reports[1].Reused || !maps.Equal(old.Reports[1].Code.Tree, end.Reports[1].Code.Tree) || len(end.Build.Checks) != 2 || end.Reports[2].Code.Pass != 2 {
		t.Fatal(end.Build, end.Reports)
	}
	if end.Build.Checks[0] == end.Build.Checks[1] || !strings.Contains(end.Build.Checks[1], "exit 0") {
		t.Fatal(end.Build.Checks)
	}
	remote := coopPhase(t, d, id, "done")
	if len(remote.Build.Transfers) != 1 || remote.Build.Transfers[0].Digest != projectDigest("export default 21") {
		t.Fatal(remote.Build.Transfers)
	}
	verifyBundle(t, a, end)
	t.Log("recovery", end.Build.Checks)
}

func TestCoopProjectSeedValidation(t *testing.T) {
	s := &station{}
	s.coop.dir = t.TempDir()
	id := "C-12345678901234567890"
	tree, err := s.storeCode(id, rhyax.ProjectFiles{"a.mjs": "export default 1"})
	mustPlan(t, err)
	if _, err = s.codeObjects(id, codeTree{"../x.go": tree["a.mjs"]}); err == nil {
		t.Fatal("unsafe path")
	}
	mustPlan(t, os.WriteFile(filepath.Join(s.codeDir(id), tree["a.mjs"]), []byte("bad"), 0600))
	if _, err = s.codeObjects(id, tree); err == nil {
		t.Fatal("unverified source")
	}
	j := &coopJob{Spec: coopSpec{Project: true, Origin: "x", Parties: []coopParty{{}}}, Reports: []coopReport{{State: "bound"}}, Build: newCoopBuild(1)}
	if s.startCodeLocked(j, nil, &codeWork{Pass: 1}) == nil {
		t.Fatal("skipped consent")
	}
}

func TestCoopHandoffProjectAssignment(t *testing.T) {
	s := &station{}
	s.coop.dir = t.TempDir()
	old := &coopJob{Spec: coopSpec{ID: "C-abcdefghijklmnop", Project: true, Mode: "joint", Goal: "报价", Parties: []coopParty{{Peer: "east/desk", Role: "桌面"}, {Peer: "west/desk", Role: "核算"}}}, Bound: true, Pins: []string{"e", "w"}, Build: newCoopBuild(2)}
	for _, files := range []rhyax.ProjectFiles{{"README.md": "shop 71325", "main.js": "run()"}, {"quote.js": "return 18*n"}} {
		tree, err := s.storeCode(old.Spec.ID, files)
		mustPlan(t, err)
		old.Reports = append(old.Reports, coopReport{State: "done", Code: &coopCode{Tree: tree}})
	}
	next := &coopJob{Spec: coopSpec{ID: "C-ponmlkjihgfedcba", Project: true, Mode: "joint", Goal: "五册优惠", Parties: []coopParty{{Peer: "east/desk"}, {Peer: "north/desk"}, {Peer: "south/desk"}}}, Pins: []string{"e", "n", "s"}, Reports: make([]coopReport, 3), Build: newCoopBuild(3)}
	bad := coopCopy(next)
	bad.Pins[0] = "replaced"
	if s.inheritCode(bad, old) == nil {
		t.Fatal("unverified contact")
	}
	mustPlan(t, s.inheritCode(next, old))
	if next.Build.Frozen || len(next.HandoffNames) != 3 || len(next.Build.Seeds[0]) != 3 {
		t.Fatal("old decisions reused or original files lost")
	}
	next.Spec.Parties[1].Outputs = []string{"quote.js"}
	next.Spec.Parties[2].Outputs = []string{"main.js", "test.js"}
	next.assignSeeds()
	for i, name := range []string{"README.md", "quote.js", "main.js"} {
		f, err := s.codeObjects(next.Spec.ID, next.Build.Seeds[i])
		mustPlan(t, err)
		if next.Reports[i].Reused || len(f) != 1 || f[name] == "" {
			t.Fatal("incorrect seed", i, f)
		}
	}
	if next.Build.Seeds[1]["quote.js"] != old.Reports[1].Code.Tree["quote.js"] {
		t.Fatal("regenerated source")
	}
}
