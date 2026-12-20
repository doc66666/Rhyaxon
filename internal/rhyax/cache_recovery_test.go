package rhyax

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPatrolReadOnlyBatches(t *testing.T) {
	var n, ops atomic.Int32
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		next := n.Add(1)
		msg := wireMessage{Role: "assistant", Content: "已查完"}
		if next <= 25 {
			msg.Content = ""
			for i := 0; i < 4; i++ {
				id := fmt.Sprintf("id-%d-%d", next, i)
				msg.Calls = append(msg.Calls, toolCall{ID: id, Type: "function", Function: functionCall{Name: "read_file", Arguments: fmt.Sprintf(`{"path":"%s"}`, id)}})
			}
		}
		patrolReply(w, msg)
	})
	var u Usage
	result, err := m.Generate(t.Context(), Input{Role: "execute", Simple: true, Usage: &u, Goal: "只读核对所有记录", Tool: func(ctx context.Context, c functionCall) (string, error) {
		ops.Add(1)
		return "different " + c.Arguments, nil
	}})
	if err != nil || result != "已查完" || ops.Load() != 100 || n.Load() != 26 || u.Patrols != 2 || u.Interventions != 0 {
		t.Fatal(err, result, ops.Load(), n.Load(), u)
	}
}

func TestCacheReadAliasAndCurrentFile(t *testing.T) {
	var n atomic.Int32
	content := strings.Repeat("sample line\n", 110)
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		var payload struct{ Messages []wireMessage }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
			return
		}
		step := n.Add(1)
		last := payload.Messages[len(payload.Messages)-1]
		var name, args string
		switch step {
		case 1:
			name = "write_file"
			args = fmt.Sprintf(`{"path":"local.txt","text":%q}`, content)
		case 2:
			name = "read_file"
			args = `{"path":"local.txt"}`
		case 3:
			if !strings.Contains(last.Content, "sample line") {
				t.Error("missing initial evidence")
			}
			name = "read_file"
			args = `{"path":"A03/M02/local.txt"}`
		case 4:
			if !strings.Contains(last.Content, "完全一致") || strings.Contains(last.Content, "sample line") {
				t.Error("alias was resent")
			}
			patrolReply(w, wireMessage{Role: "assistant", Content: "已核对"})
			return
		default:
			t.Error("unexpected call")
			return
		}
		patrolReply(w, wireMessage{Role: "assistant", Calls: []toolCall{{ID: fmt.Sprint(step), Type: "function", Function: functionCall{Name: name, Arguments: args}}}})
	})
	e, _ := patrolEngine(t, m)
	issue(t, e, Command{Op: "chat", Text: modeGoal, Work: &WorkOptions{}})
	x := waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() || x.Axons[0].Status == "paused" })
	if x.Usage.Reuse.ReadReferences != 1 || x.Usage.Reuse.TrimmedBytes < 800 || x.Axons[0].Actions != 3 {
		t.Fatal(x.Usage, x.Axons[0])
	}
	// Never substitute a stale reference after the content changed.
	orig := wireMessage{ToolID: "first", Content: content, observation: toolObservation{id: "a", path: "same", start: 1}}
	orig.reuseRead(nil, nil)
	current := wireMessage{Content: strings.Replace(content, "sample line", "new value", 1), observation: toolObservation{id: "b", path: "same", start: 1}}
	current.reuseRead([]wireMessage{orig}, nil)
	if !strings.Contains(current.Content, "new value") || strings.Contains(current.Content, "完全一致") {
		t.Fatal(current.Content)
	}
}

func TestInputMeterIgnoresCacheRatio(t *testing.T) {
	for _, hit := range []int{0, 18000, 24000} {
		var meter inputMeter
		msgs := []wireMessage{{Role: "user", Content: "work"}}
		est := meter.predict("x", msgs, nil)
		u := providerUsage{Total: 48000, Prompt: 24000, Hit: hit, Miss: 24000 - hit}
		meter.observe(len(msgs), u.inputTokens(), est)
		msgs = append(msgs, wireMessage{Role: "assistant", Content: "done"})
		if got := meter.predict("x", msgs, nil); got.tokens != 24007 || !got.anchored {
			t.Fatal(got)
		}
	}
}

func TestCacheWarmPrefixAndEffort(t *testing.T) {
	var base string
	for _, effort := range []string{"low", "high", "max"} {
		var n atomic.Int32
		var prior []wireMessage
		m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
			var data struct {
				Effort   string `json:"reasoning_effort"`
				Messages []wireMessage
				Tools    json.RawMessage
			}
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
				t.Error(err)
				return
			}
			step := n.Add(1)
			if data.Effort != effort || len(data.Tools) == 0 {
				t.Error("effort incorrect or premature compaction")
			}
			if step == 1 {
				prior = data.Messages
				head, _, ok := strings.Cut(prior[1].Content, "changing summary")
				if !ok || !strings.Contains(head, "updated request") || !strings.Contains(head, "resolution") {
					t.Error("unstable goal prefix")
				}
				if base == "" {
					base = head
				} else if base != head {
					t.Error("effort changed stable prefix")
				}
				msg := patrolWrite()
				msg.Reasoning = strings.Repeat("r", 56000)
				patrolReply(w, msg)
				return
			}
			if step != 2 || len(data.Messages) != len(prior)+2 || data.Messages[0].Content != prior[0].Content || data.Messages[1].Content != prior[1].Content {
				t.Error("prefix rebuilt")
			}
			patrolReply(w, wireMessage{Role: "assistant", Content: "done"})
		})
		m.deep = true
		if err := m.Configure("", effort, false); err != nil {
			t.Fatal(err)
		}
		var u Usage
		out, err := m.Generate(t.Context(), Input{Role: "execute", Simple: true, Goal: "report", Guidance: "updated request", Coordination: "resolution", Context: "changing summary " + effort, Usage: &u,
			Tool:    func(context.Context, functionCall) (string, error) { return "ok", nil },
			Compact: func(string) (string, error) { t.Fatal("warm prefix discarded"); return "", nil }})
		if err != nil || out != "done" || u.Reuse.BudgetCompactions != 0 || u.Summaries != 0 || n.Load() != 2 {
			t.Fatal(err, u, n.Load())
		}
	}
}

func TestModelStreamReconnectAndPermanentFailure(t *testing.T) {
	var n atomic.Int32
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if n.Add(1) == 1 {
			io.WriteString(w, "data: "+`{"choices":[{"delta":{"tool_calls":[{"function":{"name":"dispatch","arguments":"{}"}}]}}]}`+"\n")
			return
		}
		io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"完整回复"}}]}`+"\ndata: [DONE]\n")
	})
	var u Usage
	answer, err := m.Generate(t.Context(), Input{Role: "chat", Goal: "你好", Usage: &u, Stream: func(string) {}})
	if err != nil || answer != "完整回复" || u.Retries != 1 || n.Load() != 2 {
		t.Fatal(answer, err, u)
	}
	for _, code := range []int{400, 401, 403, 429} {
		m := patrolModel(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) })
		var usage Usage
		if _, err := m.Generate(t.Context(), Input{Role: "chat", Goal: "hello", Usage: &usage}); err == nil || usage.Calls != 1 || usage.Retries != 0 {
			t.Fatal(code, err, usage)
		}
	}
}
