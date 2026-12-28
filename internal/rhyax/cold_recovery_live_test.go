package rhyax

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/workspace"
)

func TestLiveColdFaults(t *testing.T) {
	if os.Getenv("RHYAX_COLD_LIVE") != "1" {
		t.Skip("explicitly opt in to billable cold chain trials")
	}
	root := os.Getenv("RHYAX_COLD_ROOT")
	if !strings.HasPrefix(filepath.Base(root), "cold-") {
		t.Fatal("expected an isolated cold-chain experiment")
	}
	fork := filepath.Join(root, "first")
	raw, err := os.ReadFile(filepath.Join(fork, "state.json"))
	coldCheck(t, err)
	var s State
	coldCheck(t, json.Unmarshal(raw, &s))
	if len(s.Timers) != 1 || len(s.Sessions) != 1 || s.PendingCleanup != nil {
		t.Fatal("unexpected task state")
	}
	tm := s.Timers[0]
	r := tm.Relay
	if tm.Goal != coldBrief || r == nil || r.Team == nil || len(r.History) != 1 || r.Round != 1 || r.Paused || r.Fallback != "" || len(r.Members) < 2 || len(r.Inbox) == 0 || r.Acceptance == nil || !r.Acceptance.Auto {
		t.Fatal("missing natural-language team checkpoint")
	}
	a := r.Acceptance
	if a.Plan == nil || a.Draft != "" || a.Latest == nil || len(a.Plan.Supplements) == 0 || a.Dir != "project-"+r.Source {
		t.Fatal("expected frozen initial and additional suites")
	}
	x := s.Sessions[0]
	for _, m := range x.Messages {
		if m.Pending {
			t.Fatal("pending request")
		}
	}
	for _, worker := range x.Axons {
		if worker.active() {
			t.Fatal("not at a barrier")
		}
	}
	if m := x.messageByID(r.Inbox[0]); m == nil || m.Text != coldChange || m.Role != "user" {
		t.Fatal("missing business update")
	}
	prefix := "faults-"
	switch variant := os.Getenv("RHYAX_COLD_VARIANT"); variant {
	case "mixed", "blind":
		prefix = variant + "-"
	}
	dir, err := os.MkdirTemp(root, prefix)
	coldCheck(t, err)
	t.Log("isolated branch", dir)
	work := filepath.Join(dir, "work")
	for _, item := range []string{"work", "state.json.pool.git"} {
		coldCheck(t, os.CopyFS(filepath.Join(dir, item), os.DirFS(filepath.Join(fork, item))))
	}
	w, err := workspace.Open(work)
	coldCheck(t, err)
	defer w.Close()
	baseline, err := w.SnapshotProject(a.Dir, a.Plan.names())
	coldCheck(t, err)
	if baseline.Digest != a.Latest.Digest || !maps.Equal(baseline.Tests, a.Locked) {
		t.Fatal("unverified or divergent branch")
	}
	control, err := baseline.Run(t.Context())
	coldCheck(t, err)
	if !control.Passed() {
		t.Fatal("the control already fails before injection", control.Output)
	}
	t.Log("before simulated faults", control.Digest, control.Build, control.Test, len(control.Tests))
	faults := chooseColdFaults(t, t.Context(), work, tm, baseline, control)
	original := scopeFor(tm, r.Owner).Source
	// The reports were produced for the clean files. Do not award credit for
	// a prior local pass. Give the lead no indication which owners are affected.
	for i := range r.Commands {
		r.Commands[i].Stale = true
	}
	for i := range r.History[0].Commands {
		r.History[0].Commands[i].Stale = true
	}
	for _, f := range faults {
		rel := original[f.Module] + "/" + f.Path
		path := filepath.Join(work, rel)
		b, err := os.ReadFile(path)
		coldCheck(t, err)
		if r.Created[rel] != f.Before || a.Published[f.Path] != f.Before {
			t.Fatal("not a registered, owner-created file", rel)
		}
		coldCheck(t, save(path, f.apply(t, b)))
		// This is an alternate worker output in the test copy. Keep the same
		// original owner and content-addressed edit checks used in production.
		r.Created[rel] = f.Injected
	}
	untouched, err := w.SnapshotProject(a.Dir, a.Plan.names())
	coldCheck(t, err)
	if untouched.Digest != baseline.Digest {
		t.Fatal("modified reference or frozen acceptance")
	}
	coldSave(t, filepath.Join(dir, "faults.json"), faults)
	// Re-enter immediately *before* integrated verification. Keep the original
	// assignments, worker reports, real Git histories and all production guards.
	r.History[0].Check = nil
	r.History[0].Criteria = nil
	r.Phase = "verify"
	a.Latest = a.Baseline
	a.Probe = nil
	a.ChallengeFor = 0
	s.Root, s.Workspace, r.Root = w.Path(), w.Path(), w.Path()
	coldSave(t, filepath.Join(dir, "state.json"), s)
	model := coldModel(t)
	started := time.Now()
	e, err := NewAt(filepath.Join(dir, "state.json"), model, w, true)
	coldCheck(t, err)
	defer e.Close()
	// All control ends here. Observe immutable notifications only.
	var final State
	var history []RoundReceipt
	var reason, previous string
	var done bool
	var trail []string
	var maxRead time.Duration
	timeout := time.After(38 * time.Minute)
	for {
		begin := time.Now()
		data, _, notify := e.Snapshot()
		maxRead = max(maxRead, time.Since(begin))
		final = State{}
		coldCheck(t, json.Unmarshal(data, &final))
		owner := final.Sessions[0]
		if len(final.Timers) == 0 {
			for _, m := range owner.Messages {
				if m.ReplyTo == r.Source && len(m.Rounds) > 0 {
					history = m.Rounds
					done = strings.Contains(m.Text, "持续任务已完成")
					if !done {
						reason = m.Text
					}
				}
			}
			break
		}
		current := final.Timers[0].Relay
		last := current.Acceptance.Latest
		var active []string
		for _, worker := range owner.Axons {
			if worker.Status == "approval" {
				reason = "required approval"
			}
			if worker.Status == "running" || worker.Status == "queued" {
				active = append(active, worker.ID+"/"+worker.Request)
			}
		}
		label := fmt.Sprintf("round=%d %s %s %v", current.Round, current.Phase, current.Acceptance.Progress, active)
		if last != nil {
			label += fmt.Sprintf(" build=%s test=%s failed=%v", last.Build, last.Test, last.FailedTests)
		}
		if previous != label {
			line := fmt.Sprintf("%ds %s", int(time.Since(started).Seconds()), label)
			previous = label
			trail = append(trail, line)
			t.Log(line)
			coldSave(t, filepath.Join(dir, "progress.json"), trail)
		}
		if current.Paused || reason != "" {
			history = current.History
			if reason == "" {
				reason = current.Reason
			}
			break
		}
		select {
		case <-notify:
		case <-timeout:
			t.Fatal("observer timed out")
		}
	}
	snap, err := w.SnapshotProject(a.Dir, a.Plan.names())
	coldCheck(t, err)
	frozen := true
	for file, digest := range baseline.Tests {
		frozen = frozen && snap.Tests[file] == digest
	}
	recalled, changed := map[string][]string{}, map[string]bool{}
	// Member-only rounds carry the last lead request forward. The lead
	// remains responsible for the review, but did not run another write job.
	recordRecall := func(worker, request string) {
		if request != "" && !slices.Contains(recalled[worker], request) {
			recalled[worker] = append(recalled[worker], request)
		}
	}
	var plan *Blueprint
	buildFailure, logicFailure, sameLead := false, false, true
	for i, h := range history {
		if h.Plan != nil {
			plan = h.Plan
		}
		if h.Check != nil {
			buildFailure = buildFailure || i == 0 && h.Check.Build == "fail"
			logicFailure = logicFailure || i > 0 && h.Check.Build == "pass" && h.Check.Test == "fail" && len(h.Check.FailedTests) > 0
		}
		sameLead = sameLead && h.Worker == r.Owner
		if i == 0 {
			continue
		}
		for _, member := range h.Members {
			first := r.member(member.Worker)
			if first != nil && first.Module == member.Module && member.Request != first.Request && !member.Failed {
				recordRecall(member.Worker, member.Request)
			}
		}
		if h.Request != history[0].Request && h.Revision != "" && h.Revision != history[0].Revision && !h.Failed {
			recordRecall(h.Worker, h.Request)
		}
	}
	all := true
	for _, f := range faults {
		ownerHash := coldHash(t, filepath.Join(work, original[f.Module], f.Path))
		changed[f.Worker] = ownerHash != f.Injected && ownerHash == coldHash(t, filepath.Join(work, a.Dir, f.Path))
		all = all && changed[f.Worker] && len(recalled[f.Worker]) > 0
	}
	ok := false
	if len(history) > 0 {
		last := history[len(history)-1]
		ok = last.Check.Passed() && last.Check.Digest == snap.Digest && last.Check.Strength != nil && len(last.Check.Strength.Survived)+len(last.Check.Strength.Inconclusive) == 0 && len(last.Criteria) > 0
		if plan == nil {
			ok = false
		} else {
			for _, c := range plan.Cases {
				if last.Check == nil || !slices.Contains(last.Check.Tests, c.Name) {
					ok = false
				}
			}
			for filename, digest := range plan.Supplements {
				if snap.Tests[filename] != digest {
					ok = false
				}
			}
		}
	}
	summary := map[string]any{"brief": coldBrief, "update": coldChange, "effort": model.effort, "model": model.Name(), "binary": coldHash(t, os.Args[0]), "source": baseline.Digest, "dir": a.Dir, "plan": plan, "frozen": a.Plan.SuiteHash, "done": done, "reason": reason, "before": control, "faults": faults, "recalled": recalled, "changed": changed, "sameLead": sameLead, "rounds": history, "stages": trail, "firstBuildFailure": buildFailure, "laterLogicFailure": logicFailure, "frozenUnchanged": frozen, "reviewed": ok, "elapsedMs": time.Since(started).Milliseconds(), "maxSnapshotMs": maxRead.Milliseconds(), "modelCalls": final.Sessions[0].Usage.Calls - x.Usage.Calls}
	recovered := done && ok && sameLead && frozen && all && buildFailure
	summary["recovered"] = recovered
	summary["multiRoundRecovery"] = recovered && logicFailure && len(history) >= 3
	coldSave(t, filepath.Join(dir, "autonomy.json"), summary)
	t.Log("done", done, "rounds", len(history), "recalled", recalled, "changed", changed, "frozen", frozen, "reason", reason)
	if !recovered {
		t.Fatal("no verified recovery across all affected owners")
	}
	if !logicFailure || len(history) < 3 {
		t.Fatal("multi-round separation of compiler and logic failures not observed")
	}
}
