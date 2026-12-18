package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/workspace"
)

type rankFunc func(context.Context, c.MemoryQuery) ([]string, error)

func (f rankFunc) Rank(ctx context.Context, q c.MemoryQuery) ([]string, error) { return f(ctx, q) }

func TestPriorityRetrievalFallbackAndScope(t *testing.T) {
	e, p := start(t, "")
	seed := func(q, answer string) string {
		send(t, e, "chat", q, "")
		p.next(t, "execute").output <- answer
		x := waitFor(t, e, func(x *Session) bool { return x.Messages[len(x.Messages)-1].Text == answer })
		return x.Messages[len(x.Messages)-1].Version
	}
	id := seed("后台处理 #rail 线路", "known")
	alt := seed("后台处理 #book 目录", "book")
	if id == "" || alt == "" {
		t.Fatal("missing revision")
	}
	q := "后台处理 线路"
	for _, tc := range []struct {
		got  []string
		err  error
		want string
	}{
		{[]string{alt}, nil, alt}, {[]string{"unknown"}, nil, id}, {nil, c.ErrOffline, id}, {nil, nil, ""},
	} {
		e.SetRetriever(rankFunc(func(ctx context.Context, r c.MemoryQuery) ([]string, error) {
			if r.Scope != "S01" || len(r.Allowed) != 2 || r.Limit != 1 {
				t.Errorf("bad query %+v", r)
			}
			return tc.got, tc.err
		}))
		ranked := e.rank(Command{Op: "chat", Text: q})
		e.mu.Lock()
		vs, err := e.selected(e.owner(), &Message{ranked: ranked}, q)
		e.mu.Unlock()
		if err != nil || tc.want == "" && len(vs) > 0 || tc.want != "" && (len(vs) != 1 || vs[0].ID != tc.want) {
			t.Fatal(tc, vs, err)
		}
	}
	e.SetRetriever(rankFunc(func(ctx context.Context, q c.MemoryQuery) ([]string, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}))
	startAt := time.Now()
	if e.rank(Command{Op: "chat", Text: q}) != nil || time.Since(startAt) > time.Second {
		t.Fatal("timeout was not bounded")
	}
	if e.rank(Command{Op: "chat", Text: "合并 #rail #book"}) != nil {
		t.Fatal("explicit selection should win")
	}
}

func TestSemanticBoundary(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			count := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var data struct {
					Messages []wireMessage
					Tools    []any
				}
				if json.NewDecoder(r.Body).Decode(&data) != nil {
					t.Error("request")
					return
				}
				count++
				switch count {
				case 1:
					fmt.Fprint(w, `{"choices":[{"message":{"reasoning_content":"PRIVATE_THOUGHT","tool_calls":[{"id":"x","type":"function","function":{"name":"read_file","arguments":"{}"}}]}}]}`)
				case 2:
					if len(data.Tools) > 0 || !strings.Contains(data.Messages[0].Content, "压缩") || strings.Contains(data.Messages[1].Content, "PRIVATE_THOUGHT") || !strings.Contains(data.Messages[1].Content, "last fact") {
						t.Error("incorrect summarizer input")
					}
					if fail {
						w.WriteHeader(503)
						return
					}
					fmt.Fprint(w, `{"usage":{"total_tokens":35,"prompt_cache_hit_tokens":21,"prompt_cache_miss_tokens":10},"choices":[{"message":{"content":"关键接口 X"}}]}`)
				case 3:
					if !strings.Contains(data.Messages[1].Content, "retained") {
						t.Error("summary not restored")
					}
					fmt.Fprint(w, `{"choices":[{"message":{"content":"done"}}]}`)
				default:
					t.Error("unexpected call")
				}
			}))
			defer srv.Close()
			m, _ := NewChatModel(srv.URL, "test", "")
			usage := &Usage{}
			result, err := m.Generate(t.Context(), Input{Role: "execute", Goal: "test", Usage: usage,
				Tool: func(context.Context, functionCall) (string, error) {
					return strings.Repeat("测", 8200) + "last fact", nil
				},
				Compact: func(summary string) (string, error) {
					if fail && summary != "" || !fail && summary != "关键接口 X" {
						t.Error("wrong summary", summary)
					}
					return "retained", nil
				}})
			if err != nil || result != "done" || usage.Calls != 3 || !fail && (usage.CacheHit != 21 || usage.CacheMiss != 10 || usage.Summaries != 1 || usage.SummaryTokens != 35 || usage.SummaryHit != 21 || usage.SummaryMiss != 10 || usage.Tokens != 35) || fail && (usage.Fallbacks != 1 || usage.SummaryTokens != 0) {
				t.Fatal(result, err, usage)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err = m.summarize(ctx, Input{}, nil); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		})
	}
}

func TestTruncatedSummaryRetriesOnlyReadOnlyRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Tools    []any
			Messages []wireMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil || len(p.Tools) != 0 || len(p.Messages) < 2 {
			t.Error("unsafe summary recovery")
			return
		}
		if len(p.Messages) == 2 {
			fmt.Fprint(w, `{"usage":{"total_tokens":110,"prompt_cache_miss_tokens":100},"choices":[{"finish_reason":"length","message":{"content":"unfinished"}}]}`)
			return
		}
		fmt.Fprint(w, `{"usage":{"total_tokens":112,"prompt_cache_hit_tokens":98,"prompt_cache_miss_tokens":7},"choices":[{"message":{"content":"correct"}}]}`)
	}))
	defer srv.Close()
	model, err := NewChatModel(srv.URL, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	var u Usage
	out, err := model.summarize(t.Context(), Input{Goal: "task", Usage: &u}, nil)
	if err != nil || out != "correct" || u.Calls != 2 || u.Reported != 2 || u.Tokens != 222 || u.SummaryTokens != 222 || u.SummaryHit != 98 || u.SummaryMiss != 107 || u.Fallbacks != 0 || u.Summaries != 1 {
		t.Fatal(err, out, u)
	}
}

func TestProjectPreparationAndCheckpoint(t *testing.T) {
	w, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	j := job{ctx: t.Context(), initialProject: true, ownedModules: []string{"logic", "ledger"}, scope: &taskSpace{Home: "A1/T1", Source: map[string]string{"logic": "A1/T1", "ledger": "A1/T1", "peer": "A2/T1"}}}
	if err := j.prepareModules(w); err != nil {
		t.Fatal(err)
	}
	if !w.Exists("A1/T1/logic") || !w.Exists("A1/T1/ledger") || w.Exists("A2/T1") {
		t.Fatal("directories outside assignment or missing")
	}
	if hint := j.scope.describe(); !strings.Contains(hint, "go test -v ./ledger/... ./logic/...") || strings.Contains(hint, "./peer/...") {
		t.Fatal(hint)
	}
	j.outputs = map[string]string{"alias": "A1/T1/logic/main.go", "actual": "A1/T1/logic/main.go", "debug": "A1/T1/ledger/debug_test.go", "peer": "A2/T1/peer/main.go"}
	progress := j.projectChecklist()
	if strings.Count(progress, "logic/main.go") != 1 || !strings.Contains(progress, "未见源码写入的模块：[ledger]") || !strings.Contains(progress, "未见自测写入的模块：[logic]") || strings.Contains(progress, "peer") {
		t.Fatal(progress)
	}
	j.ownedModules = []string{"peer"}
	if err := j.prepareModules(w); err == nil || w.Exists("A1/T1/peer") {
		t.Fatal("created unassigned module")
	}
}

func TestProjectCheckpointDefersPartialAndFailingDebug(t *testing.T) {
	j := &job{initialProject: true, scope: &taskSpace{Home: "A1/T1"}, ownedModules: []string{"api", "lib"}, outputs: map[string]string{"a": "A1/T1/api/main.go", "b": "A1/T1/api/debug_test.go", "c": "A1/T1/lib/main.go"}}
	m := ChatModel{deep: true}
	in := Input{MultiProject: true, debugInProgress: j.debugInProgress}
	test := functionCall{Name: "run_command", Arguments: `{"command":"go test ./..."}`}
	batch := []toolCall{{Function: test}}
	if m.checkpointDue(in, 55000, 48000, batch) {
		t.Fatal("lost history before all owned tests were written")
	}
	j.outputs["d"] = "A1/T1/lib/debug_test.go"
	if !m.checkpointDue(in, 55000, 48000, batch) {
		t.Fatal("missed complete boundary")
	}
	j.noteDebug(test, "exit 1\n--- FAIL: TestCase\n    debug_test.go:19: expected value\nnot a diagnostic")
	if m.checkpointDue(in, 55000, 48000, batch) || !m.checkpointDue(in, 97000, 48000, batch) || !strings.Contains(j.debugReceipt, "debug_test.go:19") || strings.Contains(j.debugReceipt, "not a diagnostic") {
		t.Fatal("unbounded or missing failure context")
	}
	j.noteDebug(functionCall{Name: "edit_file"}, "ok")
	if j.debugReceipt != "" || !j.debugInProgress() {
		t.Fatal("stale diagnostic")
	}
	j.noteDebug(test, "exit 0\nok  project.local/api\n")
	if !m.checkpointDue(in, 55000, 48000, batch) || !strings.Contains(j.debugReceipt, "project.local/api") {
		t.Fatal("passing receipt lost")
	}
}

func TestProjectCheckpointPreservesReadToWriteWindow(t *testing.T) {
	m := ChatModel{deep: true}
	in := Input{MultiProject: true, needsSummary: func() bool { return true }}
	command := func(name string) []toolCall { return []toolCall{{Function: functionCall{Name: name}}} }
	for _, name := range []string{"list_files", "read_file", "write_file", "edit_file"} {
		if m.checkpointDue(in, 55000, 48000, command(name)) || !m.checkpointDue(in, 96001, 48000, command(name)) {
			t.Fatalf("bad checkpoint boundary for %s", name)
		}
	}
	if !m.checkpointDue(in, 55000, 48000, command("run_command")) {
		t.Fatal("missed debugging boundary")
	}
	in.needsSummary = nil
	if m.checkpointDue(in, 500, 48000, command("run_command")) {
		t.Fatal("nothing to summarize")
	}
	m.deep = false
	if !m.checkpointDue(in, 55000, 48000, command("read_file")) {
		t.Fatal("changed other providers' context budgets")
	}
	r := Relay{Round: 2, Step: "implement missing module", Members: []Contribution{{Worker: "A2"}}, Acceptance: &Acceptance{Auto: true, Plan: &Blueprint{}}, History: []RoundReceipt{{Files: []string{"A1/T1/lib/api.go"}}}}
	step := r.instruction()
	if !strings.Contains(step, "implement missing module") || !strings.Contains(step, "A1/T1/lib/api.go") || strings.Contains(step, "先 read_file 核对当前内容") {
		t.Fatal(step)
	}
}

func TestResumedSummaryUsesSingleCopyOfToolEvidence(t *testing.T) {
	// Two sub-threshold tool exchanges separated by a steer exceed the
	// budget together. The pool preview of the first must not be sent twice.
	var n int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct{ Messages []wireMessage }
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		n++
		switch n {
		case 1, 3:
			fmt.Fprintf(w, `{"choices":[{"message":{"tool_calls":[{"id":"r%d","type":"function","function":{"name":"read_file","arguments":"{}"}}]}}]}`, n)
		case 4:
			content := body.Messages[1].Content
			for _, marker := range []string{"ORIGINAL", "FIRST", "SECOND", "CHANGE"} {
				if strings.Count(content, marker) != 1 {
					t.Errorf("expected one copy of %s", marker)
				}
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"saved"}}]}`)
		default:
			fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
		}
	}))
	defer server.Close()
	model, err := NewChatModel(server.URL, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	in := Input{Role: "execute", Goal: "work", Context: "ORIGINAL", continuation: &continuation{}, Usage: &Usage{},
		Compact: func(text string) (string, error) { return text, nil },
		Tool:    func(context.Context, functionCall) (string, error) { return "FIRST" + strings.Repeat("甲", 4400), nil }}
	if _, err := model.Generate(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	in.Context += "\nread_file a · FIRST preview"
	in.Guidance = "CHANGE"
	in.Tool = func(context.Context, functionCall) (string, error) {
		return "SECOND" + strings.Repeat("乙", 4400), nil
	}
	if _, err := model.Generate(t.Context(), in); err != nil || in.Usage.Summaries != 1 {
		t.Fatal("lost prior tool budget after a steer", err, in.Usage)
	}
}

func TestGraphScopeAndSteering(t *testing.T) {
	e, p := start(t, "")
	send(t, e, "chat", "后台处理 #red 整理", "")
	a := p.next(t, "execute")
	send(t, e, "chat", "后台处理 #green 处理", "")
	b := p.next(t, "execute")
	fs := e.Flows()
	if len(fs) != 2 {
		t.Fatal(fs)
	}
	var f c.Flow
	for _, g := range fs {
		if g.Workers["task"] == a.Output {
			f = g
		}
	}
	if len(f.Steps) == 0 {
		t.Fatal(fs)
	}
	store := e.TaskStore("lab/pc")
	who := c.Principal{Node: "lab/pc", Subject: "lab", TaskID: f.TaskID, Audience: "owner"}
	in := c.Intent{TaskID: f.TaskID, PlanVersion: f.PlanVersion, ExpectedRevision: f.Revision, StepID: "task", AttemptID: f.Steps[0].AttemptID, Kind: "mark", OperationID: "m", Data: json.RawMessage(`"检查"`)}
	ctx := t.Context()
	first, err := store.Commit(ctx, who, in)
	if err != nil {
		t.Fatal(err)
	}
	again, err := store.Commit(ctx, who, in)
	if err != nil || first.Revision != again.Revision || a.ctx.Err() != nil {
		t.Fatal(again, err)
	}
	in.OperationID = "stale"
	if _, err = store.Commit(ctx, who, in); !errors.Is(err, c.ErrConflict) {
		t.Fatal(err)
	}
	in.OperationID = "steer"
	in.Kind = "guide"
	in.ExpectedRevision = first.Revision
	if _, err = store.Commit(ctx, who, in); err != nil {
		t.Fatal(err)
	}
	revised := p.next(t, "execute")
	if a.ctx.Err() == nil || b.ctx.Err() != nil || revised.Output != a.Output || !strings.Contains(revised.Guidance, "检查") {
		t.Fatal("wrong task")
	}
	if events, err := store.After(ctx, who, f.TaskID, f.Seq); err != nil || len(events) < 2 || events[0].Seq != f.Seq+1 {
		t.Fatal(events, err)
	}
	if _, err = store.Snapshot(ctx, who, "wrong"); !errors.Is(err, c.ErrDenied) {
		t.Fatal(err)
	}
	revised.output <- "ok"
	b.output <- "done"
}
func TestSteerIndexesLatestConstraint(t *testing.T) {
	e, p := start(t, "")
	send(t, e, "chat", "后台处理 #project 线路", "")
	p.next(t, "execute")
	f := e.Flows()[0]
	if _, err := e.Send(Command{Op: "steer", Request: f.TaskID, Text: "救援专线规则"}); err != nil {
		t.Fatal(err)
	}
	p.next(t, "execute").output <- "规则已生效"
	waitFor(t, e, func(s *Session) bool { return s.Messages[len(s.Messages)-1].Text == "规则已生效" })
	vs, err := e.pool.Candidates("S01", "救援专线")
	if err != nil || len(vs) != 1 {
		t.Fatal(vs, err)
	}
}
func TestDoctorQuarantinesOrphanWithoutReplay(t *testing.T) {
	e, p := start(t, "")
	e.mu.Lock()
	e.owner().Axons = []*Axon{{Request: "M99", ID: "A88", Status: "running"}}
	e.mu.Unlock()
	send(t, e, "inspect", "", "")
	x := snapshot(t, e)
	if x.Axons[0].Status != "paused" || len(p) != 0 || !strings.Contains(x.Messages[len(x.Messages)-1].Text, "排障") {
		t.Fatal(x)
	}
}
