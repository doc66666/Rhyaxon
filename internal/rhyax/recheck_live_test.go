package rhyax

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

// An upgrade is never scored as a fresh hands-off run. Use one explicit
// resume on a copy of a stopped lab checkpoint, with no new instructions.
func TestLiveRecheckPaused(t *testing.T) {
	if os.Getenv("RHYAX_LIVE_REPLAY") != "1" {
		t.Skip("requires explicit billable recheck")
	}
	root, out := os.Getenv("RHYAX_REPLAY_DIR"), os.Getenv("RHYAX_REPLAY_OUT")
	mesh := strings.HasPrefix(filepath.Base(root), "mesh-")
	retry := strings.HasPrefix(filepath.Base(root), "resume-")
	if (!mesh && !retry && !strings.HasPrefix(filepath.Base(root), "raillate-")) || out == "" {
		t.Fatal("expected stopped rail or mesh trial")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) []byte { t.Helper(); b, err := os.ReadFile(path); check(err); return b }
	var s State
	check(json.Unmarshal(read(filepath.Join(root, "state.json")), &s))
	if len(s.Timers) != 1 || s.PendingCleanup != nil || len(s.Sessions) != 1 {
		t.Fatal("unexpected state")
	}
	tm := s.Timers[0]
	r := tm.Relay
	if retry {
		if tm.Goal != basketGoal || r == nil || r.Phase != "review" || r.Reason != "初始协作约定无效" || r.Team == nil || !r.Team.member(s.Sessions[0].axon(r.Owner)) {
			t.Fatal("expected a paused synthetic handoff")
		}
		mesh = true
	}
	basket := mesh && tm.Goal == basketGoal
	// A stalled repair pauses in review, with the same failed verification
	// on three consecutive receipts. Only allow this specific lab checkpoint.
	stalled := mesh && r != nil && r.Phase == "review" && r.Reason == "连续三轮验收失败且交付内容未变化，已保留失败证据"
	if stalled {
		h := r.History
		n := len(h)
		stalled = n >= 3 && sameFailure(h[n-3], h[n-2]) && sameFailure(h[n-2], h[n-1])
	}
	if r == nil || !r.Paused || (r.Phase != "verify" && !stalled && !retry) || r.Acceptance == nil || !r.Acceptance.Auto || r.Acceptance.Latest == nil || (!mesh && !r.Acceptance.Latest.Passed()) || r.Acceptance.Dir != "project-M02" || (mesh && tm.Goal != meshGoal && tm.Goal != basketGoal) {
		t.Fatal("only a paused verification of the synthetic project is supported")
	}
	if basket {
		if len(r.Inbox) < 2 || len(r.Inbox) > len(basketChanges) {
			t.Fatal("unexpected change count")
		}
		for i, id := range r.Inbox {
			m := s.Sessions[0].messageByID(id)
			if m == nil || m.Role != "user" || m.UpdateFor != tm.ID || m.Text != basketChanges[i] {
				t.Fatal("unexpected change")
			}
		}
	}
	for _, m := range s.Sessions[0].Messages {
		if m.Pending {
			t.Fatal("pending message")
		}
	}
	for _, a := range s.Sessions[0].Axons {
		if a.active() {
			t.Fatal("unexpected active worker")
		}
	}
	before := r.Acceptance.Latest.Digest
	for _, p := range []string{"work", "state.json.pool.git"} {
		check(os.CopyFS(filepath.Join(out, p), os.DirFS(filepath.Join(root, p))))
	}
	w, err := workspace.Open(filepath.Join(out, "work"))
	check(err)
	defer w.Close()
	snap, err := w.SnapshotProject(r.Acceptance.Dir, r.Acceptance.Plan.names())
	check(err)
	if before != snap.Digest {
		t.Fatal("source changed before recheck")
	}
	s.Root, s.Workspace, r.Root = w.Path(), w.Path(), w.Path()
	path := filepath.Join(out, "state.json")
	raw, err := json.Marshal(s)
	check(err)
	check(save(path, raw))
	model, err := NewChatModel("https://api.deepseek.com", "deepseek-flash", os.Getenv("DEEPSEEK_API_KEY"))
	check(err)
	e, err := NewAt(path, model, w, true)
	check(err)
	defer e.Close()
	_, err = e.Send(Command{Op: "resume", Target: tm.ID})
	check(err)
	duration := 14 * time.Minute
	if mesh {
		duration = 40 * time.Minute
	}
	deadline := time.After(duration)
	stage := ""
	for {
		data, _, changed := e.Snapshot()
		var current State
		check(json.Unmarshal(data, &current))
		if len(current.Timers) == 0 {
			for _, m := range current.Sessions[0].Messages {
				if m.ReplyTo != r.Source || len(m.Rounds) == 0 {
					continue
				}
				last := m.Rounds[len(m.Rounds)-1].Check
				if mesh {
					coldSave(t, filepath.Join(out, "receipts.json"), m.Rounds)
				}
				if !strings.Contains(m.Text, "持续任务已完成") || !last.Passed() || last.Strength == nil || len(last.Strength.Inconclusive)+len(last.Strength.Survived) > 0 {
					t.Fatal("not verified", clip(m.Text, 250))
				}
				if mesh {
					final := m.Rounds[len(m.Rounds)-1]
					if basket {
						checkClauseEvidence(t, final.Criteria, basketGoal, basketChanges)
					}
					if len(final.Debug) != len(r.Acceptance.Plan.Modules) || debugIncomplete(final.Debug) || len(final.Criteria) == 0 {
						t.Fatal("missing module or requirement evidence")
					}
					for _, item := range final.Criteria {
						if item.Status != "pass" || r.Acceptance.ByClause && len(item.VerifiedBy) == 0 {
							t.Fatal(item.ID, "missing evidence")
						}
					}
				}
				final, err := w.SnapshotProject(r.Acceptance.Dir, r.Acceptance.Plan.names())
				check(err)
				if final.Digest != last.Digest {
					t.Fatal("unverified files")
				}
				for name, digest := range snap.Tests {
					if final.Tests[name] != digest {
						t.Fatal("test changed", name)
					}
				}
				result := map[string]any{"upgradedFrom": filepath.Base(root), "binary": fmt.Sprintf("%x", sha256.Sum256(read(os.Args[0]))), "priorReason": r.Reason, "unchanged": before == final.Digest, "frozen": true, "rounds": m.Rounds, "done": true}
				raw, err := json.MarshalIndent(result, "", "  ")
				check(err)
				check(os.WriteFile(filepath.Join(out, "result.json"), raw, 0600))
				t.Log("release digest unchanged", before == last.Digest, "cases", len(last.Tests), "detected", len(last.Strength.Killed))
				return
			}
			t.Fatal("missing receipt")
		}
		active := current.Timers[0].Relay
		if basket && !active.Paused && active.Phase == "verify" && active.Round == 2 && len(active.History) == 2 && len(active.Inbox) == 2 && len(current.Sessions[0].helpers(current.Timers[0])) == 0 {
			_, err := e.Send(Command{Op: "steer", Request: tm.ID, Text: basketChanges[2]})
			check(err)
			t.Log("remaining natural update 3 after delivery 2")
		}
		if mesh {
			label := fmt.Sprintf("r%d %s %s", active.Round, active.Phase, active.Acceptance.Progress)
			if stage != label {
				stage = label
				t.Log(stage)
				coldSave(t, filepath.Join(out, "receipts.json"), active.History)
			}
		}
		if active.Paused {
			if mesh {
				coldSave(t, filepath.Join(out, "receipts.json"), active.History)
			}
			t.Fatal(active.Reason)
		}
		if !mesh && active.Round != r.Round {
			t.Fatal("unexpected implementation request")
		}
		select {
		case <-changed:
		case <-deadline:
			t.Fatal("deadline")
		}
	}
}
