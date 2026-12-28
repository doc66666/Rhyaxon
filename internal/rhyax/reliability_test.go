package rhyax

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

func auditOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestTimerIntentMidnightAndDST(t *testing.T) {
	e, _ := start(t, "")
	for _, q := range []string{"后台处理，整理每天的错误日志", "后台处理，给含有“提醒我”的文本做词频统计"} {
		issue(t, e, Command{Op: "chat", Text: q})
		x := snapshot(t, e)
		card := "none"
		if c := x.Messages[len(x.Messages)-1].Card; c != nil {
			card = c.Kind
		}
		if card != "none" || len(x.Axons) == 0 {
			t.Fatalf("误识别 %s: %s", q, card)
		}
	}
	now := time.Date(2026, 12, 17, 17, 0, 0, 0, time.Local)
	for _, q := range []string{"每晚12点提醒我休息", "晚上12点提醒我休息", "凌晨12点提醒我休息", "中午12点提醒我休息", "下午12点提醒我休息"} {
		task, err := (timerAxon{}).plan(q, now)
		auditOK(t, err)
		want := 0
		if strings.HasPrefix(q, "中午") || strings.HasPrefix(q, "下午") {
			want = 12
		}
		if at := time.UnixMilli(task.Next).In(now.Location()); at.Hour() != want || at.Day() != 18 {
			t.Fatalf("%s: %v", q, at)
		}
	}
	ny, err := time.LoadLocation("America/New_York")
	auditOK(t, err)
	for _, test := range []struct {
		q     string
		start time.Time
	}{{"每天02:30 汇总", time.Date(2026, 3, 7, 0, 0, 0, 0, ny)}, {"每周日02:30 汇总", time.Date(2026, 3, 1, 0, 0, 0, 0, ny)}, {"每天01:30 汇总", time.Date(2026, 10, 31, 0, 0, 0, 0, ny)}} {
		timer, err := (timerAxon{}).plan(test.q, test.start)
		auditOK(t, err)
		var days []string
		for range 4 {
			at := time.UnixMilli(timer.Next).In(ny)
			days = append(days, at.Format("01-02 15:04 MST"))
			timer.advance(at)
		}
		expected := map[string]string{
			"每天02:30 汇总":  "03-07 02:30 EST,03-08 03:00 EDT,03-09 02:30 EDT,03-10 02:30 EDT",
			"每周日02:30 汇总": "03-01 02:30 EST,03-08 03:00 EDT,03-15 02:30 EDT,03-22 02:30 EDT",
			"每天01:30 汇总":  "10-31 01:30 EDT,11-01 01:30 EDT,11-02 01:30 EST,11-03 01:30 EST",
		}
		if strings.Join(days, ",") != expected[test.q] {
			t.Fatal(test.q, days)
		}
	}
}

func TestPausedTimerCannotBlockAnotherPlan(t *testing.T) {
	file := filepath.Join(t.TempDir(), "runtime.json")
	s, err := load(file)
	auditOK(t, err)
	x := s.Sessions[0]
	x.Axons = []*Axon{{ID: "timer", Timer: "T01", Request: "F01", Goal: "原任务", Status: "running"}}
	now := time.Now()
	s.Timers = []*Timer{{ID: "T02", Next: now.UnixMilli() - 2000, Goal: "汇总资料"}}
	raw, err := json.Marshal(s)
	auditOK(t, err)
	auditOK(t, save(file, raw))
	s, err = load(file)
	auditOK(t, err)
	e := &Engine{state: s}
	if e.owner().axon("timer").Status != "paused" || !(timerAxon{}).trigger(e, now) || len(e.owner().Axons) != 2 || e.owner().Axons[1].Timer != "T02" {
		t.Fatal("paused timer blocked another plan")
	}
	e.state.Timers = append(e.state.Timers, &Timer{ID: "T03", Next: now.UnixMilli() - 1000, Goal: "提醒我休息"})
	if !(timerAxon{}).trigger(e, now) || len(e.state.Timers) != 0 {
		t.Fatal("reminder blocked")
	}
}

func TestDailyFailureIsolatesArchivesFromTimers(t *testing.T) {
	for _, mode := range []string{"missing", "corrupt", "unwritable"} {
		t.Run(mode, func(t *testing.T) {
			e, _ := start(t, filepath.Join(t.TempDir(), "state.json"))
			e.mu.Lock()
			defer e.mu.Unlock()
			now := time.Now()
			old := now.AddDate(0, 0, -6)
			day := old.Format(dayLayout)
			e.state.Day = now.AddDate(0, 0, -1).Format(dayLayout)
			e.state.message(e.owner(), "user", "delayed").At = old.UnixMilli()
			e.state.Timers = []*Timer{{ID: "T02", Next: now.UnixMilli() - 500, Goal: "提醒我测试"}}
			auditOK(t, os.MkdirAll(e.days, 0700))
			if mode == "unwritable" {
				auditOK(t, os.Mkdir(e.archivePath(day), 0700))
			} else {
				e.state.Archives[day] = Archive{At: old.UnixMilli(), Bytes: 12, Count: 1}
				if mode == "corrupt" {
					auditOK(t, os.WriteFile(e.archivePath(day), []byte("broken archive"), 0600))
				}
			}
			for i := 1; i <= 2; i++ {
				err := e.maintenance(now, false)
				auditOK(t, err)
				if e.state.Day != now.Format(dayLayout) || len(e.state.Timers) != 0 || e.state.ArchiveRetry[day] == 0 || e.owner().Messages[0].Text != "delayed" {
					t.Fatal("rotation blocked or delayed message lost", mode, i)
				}
			}
		})
	}
}

func TestPurgePreflightLeavesEverythingOnDisk(t *testing.T) {
	e, _ := start(t, simulatedHistory(t, 12, 13))
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now().AddDate(0, 0, 7)
	first := time.Now().AddDate(0, 0, -12).Format(dayLayout)
	second := time.Now().AddDate(0, 0, -13).Format(dayLayout)
	v, err := e.pool.Begin(e.owner().ID, "A01", "temporary test", nil, nil)
	auditOK(t, err)
	auditOK(t, v.Finish("end", "fixture"))
	run := e.pool.Invocation(v.Head())
	e.state.Access["run:"+run] = Access{Hits: 1, Last: time.Now().UnixMilli()}
	auditOK(t, e.commit())
	// Non-empty directory in place of a second test archive simulates an OS deletion error.
	target := e.archivePath(second)
	auditOK(t, os.Rename(target, target+".safe"))
	auditOK(t, os.Mkdir(target, 0700))
	auditOK(t, os.WriteFile(filepath.Join(target, "sentinel"), []byte("hold"), 0600))
	_, err = e.purge([]Choice{{Key: "run:" + run}, {Key: "day:" + first}, {Key: "day:" + second}}, now)
	if err == nil {
		t.Fatal("expected simulated failure")
	}
	e.rollback()
	_, indexed := e.state.Archives[first]
	_, stat := os.Stat(e.archivePath(first))
	_, access := e.state.Access["run:"+run]
	if !indexed || stat != nil || !access || e.pool.Invocation(v.Head()) == "" {
		t.Fatal("partial cleanup despite preflight error")
	}
}

func TestReadEvidenceAfterCompactionAndRestart(t *testing.T) {
	dir := t.TempDir()
	auditOK(t, os.WriteFile(filepath.Join(dir, "table.txt"), []byte(strings.Repeat("X", 1200)+"TAIL_946"), 0600))
	file := filepath.Join(t.TempDir(), "audit.json")
	e, p := start(t, file)
	issue(t, e, Command{Op: "workspace", Text: dir})
	send(t, e, "chat", "后台处理，读取 table.txt 并汇总", "")
	w := p.next(t, "execute")
	long, err := w.Tool(w.ctx, functionCall{Name: "read_file", Arguments: `{"path":"table.txt"}`})
	auditOK(t, err)
	_, missing := w.Tool(w.ctx, functionCall{Name: "read_file", Arguments: `{"path":"does-not-exist-658.txt"}`})
	if missing == nil {
		t.Fatal("expected missing file error")
	}
	e.mu.Lock()
	hist := e.running[w.Output].turn.History()
	e.mu.Unlock()
	if !strings.Contains(long, "TAIL_946") || strings.Contains(hist, "TAIL_946") || !strings.Contains(hist, "does-not-exist-658") {
		t.Fatal("preview missing or unexpectedly unbounded")
	}
	_, err = w.Compact("仅记关键结论")
	auditOK(t, err)
	w.output <- strings.Repeat("A", 17000) + "FINAL_TAIL_104"
	x := waitFor(t, e, func(x *Session) bool { return !x.axon(w.Output).active() })
	result := x.Messages[len(x.Messages)-1].Text
	if !strings.HasSuffix(result, "FINAL_TAIL_104") {
		t.Fatal("final response truncated")
	}
	head := x.axon(w.Output).Revision
	if head == "" {
		t.Fatal("missing revision")
	}
	e.Close()
	reopened, _ := start(t, file)
	v, err := reopened.pool.Begin(x.ID, "A98", "resume after restart", nil, []string{head})
	auditOK(t, err)
	index, err := v.Evidence("", 0)
	auditOK(t, err)
	for _, expected := range []string{"TAIL_946", "does-not-exist-658", "FINAL_TAIL_104"} {
		found := false
		for _, line := range strings.Split(strings.TrimSpace(index), "\n")[1:] {
			id := strings.Fields(line)[0]
			start := 0
			if expected == "FINAL_TAIL_104" {
				if !strings.Contains(line, "结果") {
					continue
				}
				start = 16000
			}
			page, err := v.Evidence(id, start)
			auditOK(t, err)
			if strings.Contains(line+" "+page, expected) {
				found = true
				break
			}
		}
		if !found {
			t.Fatal("unreachable after compact/restart", expected, index)
		}
	}
	if _, err := v.Evidence(head, 0); err == nil {
		t.Fatal("accepted unlisted Git object")
	}
}

func TestKeepConflictingSources(t *testing.T) {
	e, _ := start(t, "")
	var parents []string
	for _, value := range []string{"cost=23", "cost=47"} {
		v, err := e.pool.Begin("S01", "A01", "cost", nil, nil)
		auditOK(t, err)
		auditOK(t, v.Finish("end", value))
		parents = append(parents, v.Head())
	}
	for _, auto := range []bool{false, true} {
		v, err := e.pool.Begin("S01", "A02", "merge", nil, parents)
		auditOK(t, err)
		count := func() int { return strings.Count(v.History(), "【所选版本 ") }
		before := count()
		if auto {
			for range 11 {
				auditOK(t, v.Record(strings.Repeat("Y", 950)))
			}
		} else {
			auditOK(t, v.Compact("combined estimate"))
		}
		if before != 2 || count() != 2 || !strings.Contains(v.History(), "cost=23") || !strings.Contains(v.History(), "cost=47") {
			t.Fatal("lost source", auto)
		}
		auditOK(t, v.Finish("end", "merged"))
		next, err := e.pool.Begin("S01", "A03", "which version?", nil, []string{v.Head()})
		auditOK(t, err)
		for i, price := range []string{"cost=23", "cost=47"} {
			if !strings.Contains(next.History(), "【历史合并来源 "+parents[i]+"】\n结果 · "+price) {
				t.Fatal("lost branch association on resume", i)
			}
		}
	}
}

func TestPurgeBeforeFailedCommitPreservesArchive(t *testing.T) {
	file := simulatedHistory(t, 9)
	e, _ := start(t, file)
	issue(t, e, Command{Op: "review"})
	issue(t, e, Command{Op: "answer", Target: cardID(t, e, "cleanup"), Text: "是"})
	choose := cardID(t, e, "choose")
	day := time.Now().AddDate(0, 0, -9).Format(dayLayout)
	e.mu.Lock()
	e.path = filepath.Join(file, "invalid-child")
	e.mu.Unlock()
	_, err := e.Send(Command{Op: "answer", Target: choose, Text: "1"})
	e.mu.Lock()
	defer e.mu.Unlock()
	e.path = file
	if err == nil {
		t.Fatal("expected commit error")
	}
	s, readErr := load(file)
	auditOK(t, readErr)
	_, onDisk := s.Archives[day]
	_, inMemory := e.state.Archives[day]
	_, stat := os.Stat(e.archivePath(day))
	if !onDisk || !inMemory || stat != nil {
		t.Fatal("removed original before durable state commit")
	}
}

func TestGitCleanupRetryAfterRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	e, _ := start(t, file)
	v, err := e.pool.Begin("S01", "A01", "temporary fixture", nil, nil)
	auditOK(t, err)
	auditOK(t, v.Finish("end", "temporary result"))
	run := e.pool.Invocation(v.Head())
	lock := filepath.Join(file+".pool.git", "gc.pid.lock")
	auditOK(t, os.WriteFile(lock, []byte("held"), 0600))
	func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.state.Access["run:"+run] = Access{Hits: 2, Last: time.Now().UnixMilli()}
		auditOK(t, e.commit())
		_, err = e.purge([]Choice{{Key: "run:" + run}}, time.Now().AddDate(0, 0, 9))
		auditOK(t, err)
		auditOK(t, e.commit())
	}()
	wait := func(e *Engine, retried bool) {
		t.Helper()
		deadline := time.After(15 * time.Second)
		for {
			data, _, changed := e.Snapshot()
			var s State
			auditOK(t, json.Unmarshal(data, &s))
			_, indexed := s.Access["run:"+run]
			if indexed || e.pool.Invocation(v.Head()) != "" {
				t.Fatal("deleted ref still selectable")
			}
			if retried && s.PendingCleanup == nil || !retried && s.PendingCleanup != nil && s.PendingCleanup.Warned {
				return
			}
			select {
			case <-changed:
			case <-deadline:
				t.Fatal("no expected cleanup checkpoint")
			}
		}
	}
	wait(e, false)
	e.Close()
	auditOK(t, os.Remove(lock))
	reopened, _ := start(t, file)
	wait(reopened, true)
	s, err := load(file)
	auditOK(t, err)
	if s.PendingCleanup != nil {
		t.Fatal("reclaimed but retry still pending")
	}
}
