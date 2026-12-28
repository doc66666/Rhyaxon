package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type contextModelFunc func(context.Context, Input) (string, error)

func (contextModelFunc) Name() string                                             { return "context-fixture" }
func (f contextModelFunc) Generate(ctx context.Context, in Input) (string, error) { return f(ctx, in) }

func TestAuditDraftFallback(t *testing.T) {
	transport := errors.New("connection failed")
	for _, tc := range []struct {
		name          string
		reply         string
		err           error
		split, reject bool
	}{
		{name: "timeout", split: true},
		{name: "malformed", reply: "not JSON", split: true, reject: true},
		{name: "truncated", err: errTruncated, split: true},
		{name: "rejected", reply: `{"ok":false,"problem":"wrong"}`, reject: true},
		{name: "transport", err: transport},
		{name: "cancel"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			data := map[string]any{
				"tests":        "package acceptance\nfunc TestA(){}\nfunc TestB(){}\n",
				"design":       &Blueprint{Cases: []TestSpec{{Name: "TestB"}, {Name: "TestA"}}},
				"requirements": "both",
			}
			var parts atomic.Uint32
			model := contextModelFunc(func(call context.Context, in Input) (string, error) {
				in.Usage.Calls++
				var q struct {
					Design                     Blueprint
					Tests, Batch, Requirements string
					OtherCases                 []TestSpec
					TestFunctions              []string
				}
				if err := json.Unmarshal([]byte(in.Goal), &q); err != nil || in.Role != "spec-audit" || q.Requirements != "both" {
					t.Error("lost review input", err)
				}
				if q.Batch == "" {
					switch tc.name {
					case "timeout":
						<-call.Done()
						return "", call.Err()
					case "cancel":
						cancel()
						return "", errTruncated
					}
					return tc.reply, tc.err
				}
				if len(q.Design.Cases) != 1 || len(q.OtherCases) != 1 || len(q.TestFunctions) != 1 ||
					q.Design.Cases[0].Name != q.TestFunctions[0] || !strings.Contains(q.Tests, q.TestFunctions[0]) ||
					strings.Contains(q.Tests, q.OtherCases[0].Name) {
					return "", errors.New("invalid case partition")
				}
				if q.TestFunctions[0] == "TestA" {
					parts.Or(1)
					if tc.reject {
						return `{"ok":false,"problem":"wrong"}`, nil
					}
				} else if q.TestFunctions[0] == "TestB" {
					parts.Or(2)
				}
				return `{"ok":true}`, nil
			})
			var usage Usage
			var stages []string
			auditor := draftAuditor{window: 10 * time.Millisecond}
			v, err := auditor.audit(ctx, model, Input{}, data, &usage, func(stage string) error {
				stages = append(stages, stage)
				return nil
			})
			if tc.split {
				if parts.Load() != 3 || usage.Calls != 3 || len(stages) != 2 || !strings.Contains(stages[1], "分组复核") {
					t.Fatal(parts.Load(), usage, stages)
				}
			} else if usage.Calls != 1 || len(stages) != 1 {
				t.Fatal("unexpected retry", usage, stages)
			}
			switch tc.name {
			case "transport":
				if !errors.Is(err, transport) || v.OK {
					t.Fatal(err, v)
				}
			case "cancel":
				if !errors.Is(err, context.Canceled) || v.OK {
					t.Fatal(err, v)
				}
			default:
				if err != nil || v.OK == tc.reject || (tc.reject && v.Problem != "wrong") {
					t.Fatal(err, v)
				}
			}
		})
	}
}

func TestTruncatedTestWriterRetriesWithReasoning(t *testing.T) {
	var calls, retries int
	e := &Engine{model: draftModel(func(in Input) (string, error) {
		calls++
		if in.fastWriter != (calls == 1) {
			t.Fatal("unexpected writer mode", calls)
		}
		if calls == 1 {
			return "", errTruncated
		}
		return "complete", nil
	})}
	got, err := e.generateArtifact(&job{ctx: t.Context()}, Input{Role: "testgen", fastWriter: true}, func() error { retries++; return nil })
	if err != nil || got != "complete" || retries != 1 || calls != 2 {
		t.Fatal(got, err, retries, calls)
	}
}

func TestAuditRevisionRetainsPartitionButNoVerdicts(t *testing.T) {
	plan := &Blueprint{Cases: []TestSpec{{Name: "TestA"}, {Name: "TestB"}}}
	data := map[string]any{"design": plan, "tests": "package acceptance\nfunc TestA(){}\nfunc TestB(){}\n"}
	var full, left, right atomic.Int32
	model := draftModel(func(in Input) (string, error) {
		var q struct {
			TestFunctions []string
			Tests         string
		}
		if err := json.Unmarshal([]byte(in.Goal), &q); err != nil {
			return "", err
		}
		if len(q.TestFunctions) == 0 {
			if full.Add(1) == 1 {
				return "", errTruncated
			}
			return `{"ok":true}`, nil
		}
		if q.TestFunctions[0] == "TestB" {
			if right.Add(1) == 2 {
				return `{"ok":false,"problem":"new finding"}`, nil
			}
		} else if left.Add(1) == 1 {
			return `{"ok":false,"problem":"old finding"}`, nil
		} else if !strings.Contains(q.Tests, "fixed()") {
			return "", errors.New("stale source")
		}
		return `{"ok":true}`, nil
	})
	a := draftAuditor{window: fullAuditWindow}
	check := func(want string) {
		t.Helper()
		v, err := a.audit(t.Context(), model, Input{}, data, nil, func(string) error { return nil })
		if err != nil || v.Problem != want || v.OK != (want == "") {
			t.Fatal(err, v)
		}
	}
	check("old finding")
	plan.Cases[0].Expect = "corrected"
	data["tests"] = "package acceptance\nfunc TestA(){fixed()}\nfunc TestB(){}\n"
	check("new finding")
	if full.Load() != 1 || left.Load() != 2 || right.Load() != 2 {
		t.Fatal("missed fresh checks or repeated full request")
	}
	plan.Cases[0].Name = "TestNew"
	data["tests"] = "package acceptance\nfunc TestNew(){}\nfunc TestB(){}\n"
	check("")
	if full.Load() != 2 {
		t.Fatal("a different matrix inherited grouping")
	}
}
