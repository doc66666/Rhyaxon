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
			if err != nil || result != "done" || usage.Calls != 3 || !fail && (usage.CacheHit != 21 || usage.CacheMiss != 10 || usage.Summaries != 1) || fail && usage.Fallbacks != 1 {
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
