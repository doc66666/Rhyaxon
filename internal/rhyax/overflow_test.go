package rhyax

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestReasoningOverflowRecovery(t *testing.T) {
	var n, writes atomic.Int32
	var usage Usage
	model := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Thinking struct{ Type string }
			Effort   string `json:"reasoning_effort"`
			Messages []wireMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Error(err)
			return
		}
		stage := n.Add(1)
		if stage == 1 || stage == 4 {
			if b.Thinking.Type != "enabled" || b.Effort != "max" {
				t.Errorf("did not restore effort in %d", stage)
			}
		} else if b.Thinking.Type != "disabled" || b.Effort != "" {
			t.Errorf("repeated overflowing generation in %d", stage)
		}
		switch stage {
		case 1:
			fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"reasoning_content":"not evidence"}}],"usage":{"prompt_tokens":1800,"total_tokens":18184,"completion_tokens_details":{"reasoning_tokens":16384}}}`)
		case 2:
			if !strings.Contains(b.Messages[len(b.Messages)-1].Content, "原始目标") || strings.Contains(b.Messages[len(b.Messages)-1].Content, "仅实现") {
				t.Error("scope lost")
			}
			patrolReply(w, patrolWrite())
		case 3:
			patrolReply(w, wireMessage{Role: "assistant", Calls: []toolCall{{ID: "summary", Type: "function", Function: functionCall{Name: "compress_context", Arguments: `{"text":"saved first"}`}}}})
		case 4:
			if len(b.Messages) != 2 || !strings.Contains(b.Messages[1].Content, "saved first") {
				t.Error("stale tail crossed mode boundary")
			}
			patrolReply(w, wireMessage{Role: "assistant", Content: "done"})
		default:
			t.Error("unexpected extra request")
			w.WriteHeader(400)
		}
	})
	model.deep = true
	model.effort = "max"
	result, err := model.Generate(t.Context(), Input{Role: "execute", Goal: "finish both, compact the context", Simple: true, Usage: &usage, Tool: func(context.Context, functionCall) (string, error) { writes.Add(1); return "saved", nil }, Compact: func(s string) (string, error) { return s, nil }})
	if err != nil || result != "done" || n.Load() != 4 || writes.Load() != 1 || usage.ThinkingRecoveries != 1 || model.effort != "max" {
		t.Fatal(result, err, n.Load(), writes.Load(), usage)
	}
}
func TestVisibleTruncationDoesNotChangeEffort(t *testing.T) {
	var n atomic.Int32
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		var data struct {
			Effort string `json:"reasoning_effort"`
		}
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data.Effort != "high" {
			t.Error("lost effort")
		}
		if n.Add(1) == 1 {
			fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{"content":"incomplete text"}}],"usage":{"prompt_tokens":20,"total_tokens":25,"completion_tokens_details":{"reasoning_tokens":3}}}`)
			return
		}
		patrolReply(w, wireMessage{Role: "assistant", Content: "done"})
	})
	m.deep = true
	var usage Usage
	_, err := m.Generate(t.Context(), Input{Role: "execute", Goal: "finish", Simple: true, Usage: &usage, Tool: func(context.Context, functionCall) (string, error) { t.Fatal("unexpected tool"); return "", nil }})
	if err != nil || usage.ThinkingRecoveries != 0 || n.Load() != 2 {
		t.Fatal(err, n.Load(), usage)
	}
}

func TestRepeatedReasoningOverflowStaysLocal(t *testing.T) {
	var count atomic.Int32
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Thinking struct{ Type string }
			Messages []wireMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Error(err)
			return
		}
		n := count.Add(1)
		want := "disabled"
		if n == 1 || n == 4 || n == 8 {
			want = "enabled"
		}
		if b.Thinking.Type != want {
			t.Errorf("request %d thinking=%q want %q", n, b.Thinking.Type, want)
		}
		switch n {
		case 1, 4:
			fmt.Fprint(w, `{"choices":[{"finish_reason":"length","message":{}}],"usage":{"prompt_tokens":100,"total_tokens":120,"completion_tokens_details":{"reasoning_tokens":20}}}`)
		case 2, 5:
			msg := patrolWrite()
			msg.Calls[0].ID = fmt.Sprint(n)
			patrolReply(w, msg)
		case 3, 6:
			patrolReply(w, wireMessage{Role: "assistant", Calls: []toolCall{{ID: fmt.Sprint(n), Type: "function", Function: functionCall{Name: "compress_context", Arguments: `{"text":"summary without paths"}`}}}})
		case 7, 8:
			if strings.Contains(b.Messages[1].Content, "once.txt") != (n == 7) {
				t.Error("receipt missing or leaked to a fresh job")
			}
			patrolReply(w, wireMessage{Role: "assistant", Content: "done"})
		default:
			t.Error("unexpected call")
			w.WriteHeader(400)
		}
	})
	m.deep = true
	var u Usage
	for range 2 {
		_, err := m.Generate(t.Context(), Input{Simple: true, Role: "execute", Goal: "work, compact the context twice", Usage: &u, Tool: func(context.Context, functionCall) (string, error) { return "saved", nil }, Compact: func(s string) (string, error) { return s, nil }})
		if err != nil {
			t.Fatal(err)
		}
	}
	if count.Load() != 8 || u.ThinkingRecoveries != 2 {
		t.Fatal(count.Load(), u)
	}
}

func TestPatrolRepeatedScansAcrossCheckpoints(t *testing.T) {
	var u Usage
	in := Input{Usage: &u}
	in.monitorOperations()
	p := in.patrol
	scan := func(rev int, write bool) {
		for i := 0; i < patrolInterval; i++ {
			if i == 0 && write {
				p.observe(functionCall{Name: "edit_file"}, "saved", nil)
				continue
			}
			p.observe(functionCall{Name: "read_file", Arguments: fmt.Sprint(i)}, fmt.Sprint(rev), nil)
		}
	}
	scan(1, false)
	scan(2, false)
	scan(2, true)
	if u.Interventions != 0 {
		t.Fatal("new evidence or edits must allow progress")
	}
	scan(2, false)
	if !p.guide || p.paused {
		t.Fatal("no warning on repeated scan")
	}
	scan(3, false)
	if p.warned || p.paused {
		t.Fatal("changed responses must reset warning")
	}
	scan(3, false)
	scan(3, false)
	if !p.paused || u.Interventions != 3 {
		t.Fatal("scan loop did not pause", u)
	}
}

func TestProgressReceiptIsBounded(t *testing.T) {
	var p progressIndex
	for i := 0; i < 22; i++ {
		p.record(functionCall{Name: "write_file", Arguments: fmt.Sprintf(`{"path":"file%d.go","text":"sensitive content"}`, i)}, "")
	}
	p.record(functionCall{Name: "run_command"}, "exit 1\nsensitive output")
	note := p.notice()
	if strings.Contains(note, "sensitive") || strings.Contains(note, "file0.go") || !strings.Contains(note, "file21.go") || !strings.Contains(note, "exit 1") {
		t.Fatal(note)
	}
	p.record(functionCall{Name: "edit_file", Arguments: `{"path":"file20.go"}`}, "")
	if strings.Contains(p.notice(), "exit 1") || strings.Count(p.notice(), "file20.go") != 1 {
		t.Fatal(p.notice())
	}
}
