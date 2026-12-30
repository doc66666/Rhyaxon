package rhyax

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFrontChatBatches(t *testing.T) {
	for _, tc := range []struct {
		label    string
		names    []string
		wantDesk int
		dispatch bool
	}{
		{"singleList", []string{"list_network_tasks"}, 1, false},
		{"twoReads", []string{"list_network_tasks", "inspect_runtime"}, 1, false},
		{"readThenDispatch", []string{"list_network_tasks", "dispatch"}, 1, true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			rounds, desk := 0, 0
			var panel, blocked, tools bool
			m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
				var v struct {
					Messages []wireMessage
					Tools    []any
				}
				if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
					t.Error(err)
					return
				}
				rounds++
				if rounds == 1 {
					b, _ := json.Marshal(v.Messages)
					panel = strings.Contains(string(b), "在协作面板选定接收端和范围")
					advertised, _ := json.Marshal(v.Tools)
					var calls []toolCall
					for i, n := range tc.names {
						if !strings.Contains(string(advertised), n) {
							t.Errorf("missing tool %s", n)
						}
						calls = append(calls, toolCall{ID: string(rune('a' + i)), Type: "function", Function: functionCall{Name: n, Arguments: "{}"}})
					}
					patrolReply(w, wireMessage{Role: "assistant", Calls: calls})
					return
				}
				last := v.Messages[len(v.Messages)-1]
				blocked = strings.Contains(last.Content, "多项操作需要分开确认，该批未执行")
				tools = len(v.Tools) > 0
				patrolReply(w, wireMessage{Role: "assistant", Content: "fixture"})
			})
			port := func(context.Context, string, json.RawMessage) (string, error) { desk++; return "fixture", nil }
			_, err := m.Generate(t.Context(), Input{Role: "chat", Goal: "检查执行状态", desk: port, Usage: &Usage{}})
			t.Logf("HTTP(loopback)=%d panelPrompt=%v blocked=%v deskCalls=%d toolsInSecondRequest=%v", rounds, panel, blocked, desk, tools)
			if panel || blocked || desk != tc.wantDesk || (tc.dispatch && (err != errDispatch || rounds != 1)) || (!tc.dispatch && (err != nil || rounds != 2 || !tools)) {
				t.Errorf("unexpected outcome: %v", err)
			}
		})
	}
}

func TestPlanTurnRecoveryAndForeground(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.json")
	open := func() *Engine {
		e, err := New(path, contextModelFunc(func(_ context.Context, in Input) (string, error) {
			t.Error("second dispatch")
			return "unexpected", nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	e := open()
	upsert := func(p PlanTurn) {
		if err := e.SyncPlanTurn(p); err != nil {
			t.Fatal(err)
		}
	}
	p := PlanTurn{ID: "S-one", Goal: "shipment-A172", Mode: "司南计划", Phase: "running", Updated: time.Now().UnixMilli()}
	upsert(p)
	old := p
	p.Updated++
	p.Phase = "blocked"
	p.Answer = "waiting-B"
	upsert(p)
	e.Close()
	e = open()
	defer e.Close()
	p.Updated++
	p.Phase = "running"
	p.Answer = ""
	upsert(p)
	p.Updated++
	p.Phase = "completed"
	p.Answer = "receipt-B730"
	upsert(p)
	upsert(p)
	upsert(old)
	ctx := e.PlanContext("沿用前面结果")
	if !strings.Contains(ctx, p.Goal) || !strings.Contains(ctx, p.Answer) || strings.Contains(ctx, "waiting-B") {
		t.Fatalf("lost history: %s", ctx)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var got []*Message
	for _, m := range e.owner().Messages {
		if m.PlanID == p.ID {
			got = append(got, m)
		}
	}
	if len(got) != 2 || got[0].Pending || got[1].Notice || got[1].ReplyTo != got[0].ID || got[1].Failed || got[0].PlanPhase != "completed" {
		t.Fatalf("turn %+v", got)
	}
}
