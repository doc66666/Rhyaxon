//go:build mesh

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/doc66666/Rhyaxon/internal/rhyax"
)

// Two siblings consume different files from the same supplier. Replace that
// supplier after both siblings finish, while another chain is still running.
func TestCoopSelectiveInvalidation(t *testing.T) {
	dir := t.TempDir()
	hold := make(chan struct{})
	desk := func(name string) *station {
		var calls atomic.Int32
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			body := string(raw)
			if acceptanceFixture(w, body, `import a from "./out-left.mjs";import b from "./out-right.mjs";import c from "./out-extra.mjs";import assert from "node:assert/strict";assert.equal(a+b+c,42)`) {
				return
			}
			if strings.Contains(body, "将本子网可承接") {
				io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"{\"answer\":\"Node.js\"}"}}]}`)
				return
			}
			if strings.Contains(body, "为各子网分工") {
				io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"{\"contract\":\"default exports\",\"parts\":[{\"role\":\"join\",\"depends\":[3,4,5]},{\"role\":\"supplier\"},{\"role\":\"slow\"},{\"role\":\"left\",\"depends\":[1]},{\"role\":\"right\",\"depends\":[1]},{\"role\":\"extra\",\"depends\":[2]}]}"}}]}`)
				return
			}
			i := int(calls.Add(1))
			read := func(path string) { replyProjectTool(w, i, "read_file", map[string]string{"path": path}) }
			write := func(path, text string) {
				replyProjectTool(w, i, "write_file", map[string]string{"path": path, "text": text})
			}
			switch name {
			case "supplier":
				if i == 1 {
					write("left.mjs", "export default 1")
					return
				}
				if i == 2 {
					write("right.mjs", "export default 8")
					return
				}
			case "new":
				if i == 1 {
					write("left.mjs", "export default 11")
					return
				}
			case "slow":
				if i == 1 {
					select {
					case <-r.Context().Done():
						return
					case <-hold:
					}
					write("slow.mjs", "export default 23")
					return
				}
			case "left", "right", "extra":
				if i%3 == 1 {
					src := name
					if name == "extra" {
						src = "slow"
					}
					read(src + ".mjs")
					return
				}
				if i%3 == 2 {
					value := map[string]string{"left": "1", "right": "8", "extra": "23"}[name]
					if name == "left" && i == 5 {
						value = "11"
					}
					if !strings.Contains(body, "export default "+value) {
						t.Error("missing actual read", name, value)
					}
					write("out-"+name+".mjs", "export default "+value)
					return
				}
			case "join":
				if i == 1 {
					write("sum.test.mjs", `import test from "node:test";import assert from "node:assert/strict";import a from "./out-left.mjs";import b from "./out-right.mjs";import c from "./out-extra.mjs";test("sum",()=>assert.equal(a+b+c,42))`)
					return
				}
			}
			replyProjectTool(w, i, "", nil)
		}))
		t.Cleanup(api.Close)
		model, err := rhyax.NewChatModel(api.URL, "fixture", "fixture")
		mustPlan(t, err)
		return buildDesk(t, name, filepath.Join(dir, name), model)
	}
	a, old, slow, left, right, extra, next := desk("join"), desk("supplier"), desk("slow"), desk("left"), desk("right"), desk("extra"), desk("new")
	participants := []*station{old, slow, left, right, extra}
	q := coopCommand{Mode: "joint", Project: true, Goal: "Node.js 计算汇总"}
	for _, n := range participants {
		pairPlan(t, a, n)
		q.Parties = append(q.Parties, coopParty{Peer: n.host.Node})
	}
	pairPlan(t, a, next)
	id := coopDo(t, a, "start", "", q).(string)
	for _, n := range participants {
		coopPhase(t, n, id, "invited")
		coopDo(t, n, "accept", id, coopCommand{})
	}
	before := buildWait(t, a, id, func(j *coopJob) bool { return j.Reports[3].State == "done" && j.Reports[4].State == "done" })
	coopDo(t, old, "exit", id, coopCommand{})
	buildWait(t, a, id, func(j *coopJob) bool { return j.Reports[1].State == "left" })
	close(hold)
	buildWait(t, a, id, func(j *coopJob) bool { return j.Reports[5].State == "done" })
	swapParty(t, a, id, old.host.Node, next)
	end := buildWait(t, a, id, func(j *coopJob) bool { return j.Phase == "done" })
	if len(end.Build.Checks) != 1 || end.Reports[3].Code.Pass != 2 || end.Reports[4].Code.Pass != 1 || end.Reports[5].Code.Pass != 1 || before.Reports[4].Code.Request != end.Reports[4].Code.Request {
		t.Fatal("unexpected rebuild", end.Build)
	}
	for _, n := range []*station{left, right, extra} {
		remote := coopPhase(t, n, id, "done")
		if len(remote.Build.Transfers) != len(remote.Build.Starts) {
			t.Fatal("redundant reads", n.host.Node, remote.Build.Transfers)
		}
	}
	verifyBundle(t, a, end)
}
