package rhyax

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// A prior release receipt contains public module names, but no contracts.
// Reconstruct stubs, discarding comments and every implementation body.
func replayContract(t *testing.T, file string) string {
	t.Helper()
	set := token.NewFileSet()
	f, err := parser.ParseFile(set, file, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok {
			fn.Body = &ast.BlockStmt{List: []ast.Stmt{&ast.ExprStmt{X: &ast.CallExpr{Fun: ast.NewIdent("panic"), Args: []ast.Expr{&ast.BasicLit{Kind: token.STRING, Value: "\"stub\""}}}}}}
		}
	}
	used := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		if s, ok := n.(*ast.SelectorExpr); ok {
			if p, ok := s.X.(*ast.Ident); ok {
				used[p.Name] = true
			}
		}
		return true
	})
	f.Decls = slices.DeleteFunc(f.Decls, func(d ast.Decl) bool {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.IMPORT {
			return false
		}
		g.Specs = slices.DeleteFunc(g.Specs, func(s ast.Spec) bool {
			im := s.(*ast.ImportSpec)
			return !used[filepath.Base(strings.Trim(im.Path.Value, "\""))]
		})
		return len(g.Specs) == 0
	})
	var buf bytes.Buffer
	if err := format.Node(&buf, set, f); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// Opt-in paid replay of a previously delivered four-owner rail project.
// Only the test fixture is faulted. Once scheduled there are no commands,
// approvals, hidden prompts, test edits or synthetic worker responses.
func TestLiveRailRecovery(t *testing.T) {
	if os.Getenv("RHYAX_LIVE_REPLAY") != "1" {
		t.Skip("requires an explicit billable replay")
	}
	root := os.Getenv("RHYAX_REPLAY_DIR")
	out := os.Getenv("RHYAX_REPLAY_OUT")
	if root == "" || out == "" {
		t.Fatal("missing replay paths")
	}
	for _, trial := range []string{"control", "fault-1", "fault-2"} {
		t.Run(trial, func(t *testing.T) {
			t.Parallel()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			read := func(p string) []byte { t.Helper(); b, err := os.ReadFile(p); check(err); return b }
			hash := func(p string) string { return fmt.Sprintf("%x", sha256.Sum256(read(p))) }
			dir := filepath.Join(out, trial)
			check(os.Mkdir(dir, 0700))
			var report struct {
				Brief, Dir string
				Update     struct{ Text string }
				Plan       *Blueprint
				Rounds     []RoundReceipt
			}
			check(json.Unmarshal(read(filepath.Join(root, "autonomy.json")), &report))
			if len(report.Rounds) != 1 || report.Dir != "project-M02" || report.Plan == nil {
				t.Fatal("requires a single-round project-M02 receipt")
			}
			h := report.Rounds[0]
			if h.Team == nil || h.Team.Task != "T04" || !h.Check.Passed() || len(h.Members) != 3 {
				t.Fatal("invalid receipt")
			}
			work := filepath.Join(dir, "work")
			check(os.CopyFS(work, os.DirFS(filepath.Join(root, "work"))))
			w, err := workspace.Open(work)
			check(err)
			defer w.Close()
			frozen, err := w.SnapshotProject(report.Dir, report.Plan.names())
			check(err)
			if frozen.Digest != h.Check.Digest {
				t.Fatal("original snapshot changed")
			}
			for i, m := range report.Plan.Modules {
				report.Plan.Modules[i].Contract = replayContract(t, filepath.Join(work, report.Dir, m.Name, m.Name+".go"))
			}
			source := filepath.Join(work, "A14", "T04", "pricing", "pricing.go")
			if trial != "control" {
				old := "if original >= discountThresholdCents {"
				body := string(read(source))
				if strings.Count(body, old) != 1 {
					t.Fatal("missing unique threshold")
				}
				check(os.WriteFile(source, []byte(strings.Replace(body, old, "if original > discountThresholdCents {", 1)), 0600))
			}
			before := hash(source)
			created, published := map[string]string{}, map[string]string{}
			check(filepath.WalkDir(work, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, err := filepath.Rel(work, p)
				if err != nil {
					return err
				}
				rel = filepath.ToSlash(rel)
				if strings.HasPrefix(rel, report.Dir+"/") {
					if strings.HasSuffix(rel, ".go") && !strings.HasSuffix(rel, "_test.go") {
						published[strings.TrimPrefix(rel, report.Dir+"/")] = hash(p)
					}
				} else {
					created[rel] = hash(p)
				}
				return nil
			}))
			h.Revision, h.Check, h.Criteria, h.Plan = "", nil, nil, report.Plan.summary()
			for i := range h.Members {
				h.Members[i].Revision = ""
			}
			a := &Acceptance{Auto: true, Dir: report.Dir, Locked: frozen.Tests, Plan: report.Plan, Published: published, Baseline: h.Baseline}
			r := &Relay{Urgent: true, Team: h.Team, Owner: h.Worker, Members: slices.Clone(h.Members), Acceptance: a, Root: w.Path(), Phase: "verify", Round: 1, Limit: 4, Released: true, Source: "M02", Inbox: []string{"M15"}, Created: created, History: []RoundReceipt{h}, Step: h.Step, Commands: h.Commands}
			tm := &Timer{ID: h.Team.Task, Goal: report.Brief, Relay: r}
			model, err := NewChatModel("https://api.deepseek.com", "deepseek-flash", os.Getenv("DEEPSEEK_API_KEY"))
			check(err)
			e, err := NewAt(filepath.Join(dir, "state.json"), model, w, true)
			check(err)
			defer e.Close()
			now := time.Now().UnixMilli()
			e.mu.Lock()
			e.state.Next = 20
			e.state.Timers = []*Timer{tm}
			x := e.owner()
			x.Messages = []*Message{{ID: "M02", Role: "user", Text: report.Brief, At: now}, {ID: "M15", Role: "user", Text: report.Update.Text, At: now, UpdateFor: tm.ID}}
			add := func(id, request string, files []string) {
				x.Axons = append(x.Axons, &Axon{ID: id, Request: request, Relay: tm.ID, Goal: report.Brief, Status: "completed", Files: files, LastActive: now, Inbox: r.Inbox, Applied: 1, Advisory: id != r.Owner})
			}
			add(r.Owner, h.Request, h.Files)
			for _, m := range r.Members {
				add(m.Worker, m.Request, m.Files)
			}
			err = e.schedule()
			e.mu.Unlock()
			check(err)
			var final State
			var rounds []RoundReceipt
			var prev string
			done := false
			deadline := time.After(18 * time.Minute)
			for {
				data, _, changed := e.Snapshot()
				final = State{}
				check(json.Unmarshal(data, &final))
				owner := final.Sessions[0]
				if len(final.Timers) == 0 {
					for _, m := range owner.Messages {
						if len(m.Rounds) > 0 {
							rounds = m.Rounds
							done = strings.Contains(m.Text, "持续任务已完成")
						}
					}
					break
				}
				active := final.Timers[0].Relay
				stage := fmt.Sprintf("round %d %s %s", active.Round, active.Phase, active.Acceptance.Progress)
				if prev != stage {
					t.Log(trial, stage)
					prev = stage
				}
				if active.Paused {
					t.Log(trial, active.Reason)
					rounds = active.History
					break
				}
				for _, worker := range owner.Axons {
					if worker.Status == "approval" {
						t.Fatal("unexpected approval")
					}
				}
				select {
				case <-changed:
				case <-deadline:
					t.Fatal("deadline")
				}
			}
			if len(rounds) == 0 {
				t.Fatal("no work receipts")
			}
			snap, err := w.SnapshotProject(report.Dir, report.Plan.names())
			check(err)
			stable := true
			for name, digest := range frozen.Tests {
				stable = stable && snap.Tests[name] == digest
			}
			last := rounds[len(rounds)-1].Check
			first := rounds[0].Check
			recalled := false
			for _, round := range rounds[1:] {
				for _, m := range round.Members {
					if m.Worker == "A14" && m.Module == "pricing" && m.Request != "F13" && !m.Failed {
						recalled = true
					}
				}
			}
			changed := before != hash(source)
			summary := map[string]any{"sourceDigest": frozen.Digest, "binary": hash(os.Args[0]), "trial": trial, "model": model.Name(), "effort": model.effort, "done": done, "recalled": recalled, "changed": changed, "frozen": stable, "rounds": rounds, "usage": final.Sessions[0].Usage}
			raw, err := json.MarshalIndent(summary, "", "  ")
			check(err)
			check(os.WriteFile(filepath.Join(dir, "result.json"), raw, 0600))
			if !done || !last.Passed() || last.Digest != snap.Digest || !stable || last.Strength == nil || len(last.Strength.Killed) != 6 || len(last.Strength.Survived)+len(last.Strength.Inconclusive) > 0 {
				t.Fatal("missing verified completion or undetected mutation")
			}
			if trial != "control" {
				if first == nil || first.Build != "pass" || first.Test != "fail" || !recalled || !changed || len(rounds) < 2 {
					t.Fatal("no demonstrated recovery")
				}
			} else if len(rounds) != 1 || last.Before == nil || len(last.Before.Survived) != 4 || len(last.Before.Killed) != 2 {
				t.Fatal("control did not reproduce the prior blind spots")
			}
		})
	}
}
