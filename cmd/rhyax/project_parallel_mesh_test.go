//go:build mesh

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"github.com/doc66666/Rhyaxon/internal/sandbox"
)

func TestProjectParallelConflictAndGuide(t *testing.T) {
	if err := sandbox.Probe(t.Context()); err != nil {
		t.Skip(err)
	}
	root := t.TempDir()
	var reviews atomic.Int32
	a := projectStation(t, "lead", modelFunc(func(ctx context.Context, in rhyax.Input) (string, error) {
		if in.Role == "navigator" {
			return `{"steps":[{"id":"left","node":"lab/left","check":"first module"},{"id":"right","node":"lab/right","check":"second module"},{"id":"join","node":"lab/qa","check":"integrate","depends":["left","right"]}]}`, nil
		}
		if reviews.Add(1) == 1 {
			if !strings.Contains(in.Goal, `"owners":["left","right"]`) || !strings.Contains(in.Goal, "shared.mjs") || !strings.Contains(in.Goal, "use 22") {
				return "", errors.New("missing conflict or amendment")
			}
			return `{"redo":"right","feedback":"move your module to right.mjs"}`, nil
		}
		if !strings.Contains(in.Goal, "# pass 1") {
			return "", errors.New("missing test result")
		}
		return `{"answer":"verified"}`, nil
	}), root)
	started := make(chan string, 2)
	release := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	var left, right, qa atomic.Int32
	var corrected atomic.Bool
	const testCode = "import test from 'node:test';import assert from 'node:assert/strict';import a from './shared.mjs';import b from './right.mjs';test('parallel',()=>assert.equal(a+b,42))"
	for _, name := range []string{"left", "right", "qa"} {
		h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Messages []struct{ Content any } }
			_ = json.NewDecoder(r.Body).Decode(&body)
			raw, _ := json.Marshal(body)
			write := func(i int, path, text string) {
				replyProjectTool(w, i, "write_file", map[string]string{"path": path, "text": text})
			}
			switch name {
			case "left":
				switch left.Add(1) {
				case 3:
					if !strings.Contains(string(raw), "change to 21") {
						t.Error("rollback amendment lost")
					}
					write(3, "shared.mjs", "export default 21")
					return
				case 1:
					started <- name
					select {
					case <-release:
					case <-ctx.Done():
						return
					}
					write(1, "shared.mjs", "export default 20")
					return
				}
			case "right":
				switch right.Add(1) {
				case 1:
					started <- name
					select {
					case <-r.Context().Done():
					case <-ctx.Done():
					}
					return
				case 2:
					corrected.Store(strings.Contains(string(raw), "use 22"))
					write(2, "shared.mjs", "export default 22")
					return
				case 4:
					if !strings.Contains(string(raw), "move your module") {
						t.Error("owner did not get repair instruction")
					}
					replyProjectTool(w, 4, "remove_file", map[string]string{"path": "shared.mjs"})
					return
				case 5:
					write(5, "right.mjs", "export default 22")
					return
				}
			case "qa":
				switch qa.Add(1) {
				case 3:
					if !strings.Contains(string(raw), "change to 21") || !strings.Contains(string(raw), "use 22") {
						t.Error("missing changes from either branch")
					}
					write(3, "linked.test.mjs", strings.Replace(testCode, "42", "43", 1))
					return
				case 1:
					for _, want := range []string{"use 22", "shared.mjs", "right.mjs"} {
						if !strings.Contains(string(raw), want) {
							t.Error("join missed", want)
						}
					}
					write(1, "linked.test.mjs", testCode)
					return
				}
			}
			replyProjectTool(w, 0, "", nil)
		}))
		t.Cleanup(h.Close)
		m, err := rhyax.NewChatModel(h.URL, "local-test", "fixture")
		mustPlan(t, err)
		grantProject(t, a, planNode(t, name, m), name)
	}
	id, err := a.startPlan(planInput{Project: true, Goal: "combine modules", Peers: []string{"lab/left", "lab/right", "lab/qa"}})
	mustPlan(t, err)
	v := a.plans.items[0]
	defer v.cancel()
	for range 2 {
		select {
		case <-started:
		case <-v.done:
			t.Fatal(v.snapshot())
		case <-ctx.Done():
			t.Fatal("independent workers never overlapped", v.snapshot())
		}
	}
	attempt := v.snapshot().Targets["right"]
	for attempt == "" {
		select {
		case <-ctx.Done():
			t.Fatal("no guide route")
		case <-time.After(10 * time.Millisecond):
			attempt = v.snapshot().Targets["right"]
		}
	}
	mustPlan(t, a.guidePlan(ctx, id, "right", "lab/right", attempt, "use 22"))
	close(release)
	select {
	case <-v.done:
	case <-ctx.Done():
		t.Fatal("stalled", v.snapshot())
	}
	p := v.snapshot()
	if p.Phase != "completed" || p.Folder == "" || p.Round != 2 || reviews.Load() != 2 || left.Load() != 2 || right.Load() != 6 || qa.Load() != 2 || !corrected.Load() || p.Applied["left"] != 1 || p.Applied["right"] != 2 || p.Applied["join"] != 2 {
		t.Fatal(p, left.Load(), right.Load(), qa.Load(), corrected.Load())
	}
	for name, value := range map[string]string{"shared.mjs": "export default 20", "right.mjs": "export default 22", "linked.test.mjs": testCode} {
		b, err := os.ReadFile(filepath.Join(root, p.Folder, name))
		mustPlan(t, err)
		if string(b) != value {
			t.Fatal("overwritten", name)
		}
	}

	// Change only the first branch after publishing. The original delivery
	// must remain intact and the unrelated second branch must not run again.
	console := planNode(t, "viewer", offline{})
	pairPlan(t, a, console)
	watch, err := a.action(ctx, request{Op: "sharePlan", Task: id, Peer: console.host.Node, Guide: true})
	mustPlan(t, err)
	payload, _ := json.Marshal(bridge.PlanEdit{ID: "revise-left", Revision: p.Revision, Step: "left", Kind: "redo", Text: "change to 21"})
	_, err = console.action(ctx, request{Op: "editPlan", ID: id, Peer: a.host.Node, Share: watch.(bridge.Share), Payload: payload})
	mustPlan(t, err)
	v.mu.Lock()
	done := v.done
	v.mu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal(v.snapshot())
	}
	q := v.snapshot()
	if q.Phase != "completed" || q.Folder == "" || q.Folder == p.Folder || q.Revision != 3 || q.Applied["left"] != 3 || q.Applied["right"] != 2 || q.Applied["join"] != 3 || reviews.Load() != 3 || left.Load() != 4 || right.Load() != 6 || qa.Load() != 4 {
		t.Fatal(q, left.Load(), right.Load(), qa.Load(), reviews.Load())
	}
	for dir, want := range map[string]string{p.Folder: "export default 20", q.Folder: "export default 21"} {
		got, err := os.ReadFile(filepath.Join(root, dir, "shared.mjs"))
		mustPlan(t, err)
		if string(got) != want {
			t.Fatalf("delivery %q content %q", dir, got)
		}
	}
}

func TestProjectRetrySameFile(t *testing.T) {
	a, b := planNode(t, "source", offline{}), planNode(t, "target", offline{})
	pairPlan(t, a, b)
	files := rhyax.ProjectFiles{"README.md": strings.Repeat("x", bridge.ChunkSize+32)}
	share, err := a.shareSource(t.Context(), b.host.Node, files)
	mustPlan(t, err)
	broken := &dropChunk{link: b.link}
	b.link = broken
	got, err := b.receiveSource(t.Context(), a.host.Node, &share)
	mustPlan(t, err)
	if got["README.md"] != files["README.md"] || !slices.Equal(broken.offsets, []int64{0, bridge.ChunkSize, bridge.ChunkSize}) {
		t.Fatal(broken.offsets)
	}
	another, err := a.shareSource(t.Context(), b.host.Node, files)
	mustPlan(t, err)
	a.host.Revoke(another.ID)
	if _, err = b.receiveSource(t.Context(), a.host.Node, &another); !errors.Is(err, c.ErrDenied) || len(broken.offsets) != 3 {
		t.Fatal("revoked source retried", err, broken.offsets)
	}
}
