package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// Round-trip through the real request builder and SSE decoder, including the
// tool result the provider sees on the second request. No model credentials.
func TestFrontReadToolsWire(t *testing.T) {
	for _, spec := range readTools {
		t.Run(spec.name, func(t *testing.T) {
			runs := 0
			m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Messages []wireMessage
					Stream   bool
					Tools    []struct{ Function struct{ Name string } }
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				last := req.Messages[len(req.Messages)-1]
				if last.Role == "tool" {
					if last.ToolID != "c_9" || last.Content != "measured" || req.Messages[len(req.Messages)-2].Calls[0].Type != "function" {
						t.Error("incorrect replay")
					}
					patrolReply(w, wireMessage{Role: "assistant", Content: "ok"})
					return
				}
				offered := false
				for _, item := range req.Tools {
					if item.Function.Name == spec.name {
						offered = true
					}
				}
				if !req.Stream || !offered {
					t.Error("missing advertised tool or stream")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c_9\",\"type\":\"function\",\"function\":{\"name\":%q,\"arguments\":\"{\"}}]}}]}\n\n", spec.name)
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n")
			})
			in := Input{Role: "chat", Goal: "check", Stream: func(string) {}, Usage: &Usage{}, Capabilities: func(_ context.Context, name string, args json.RawMessage) (string, error) {
				runs++
				if name != spec.name || string(args) != "{}" {
					t.Error(name, string(args))
				}
				return "measured", nil
			}}
			out, err := m.Generate(t.Context(), in)
			if err != nil || out != "ok" || runs != 1 || in.Usage.Calls != 2 {
				t.Fatalf("result %q err %v runs %d calls %d", out, err, runs, in.Usage.Calls)
			}
		})
	}
}

func TestStreamParallelCallsAndDamagedBatches(t *testing.T) {
	first := "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"id\":\"a\",\"index\":0,\"type\":\"function\",\"function\":{\"name\":\"list_\",\"arguments\":\"{\"}},{\"id\":\"b\",\"index\":1,\"type\":\"function\",\"function\":{\"name\":\"inspect_\",\"arguments\":\"{\\\"id\\\":\"}}]}}]}\n\n"
	next := "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":1,\"function\":{\"name\":\"device\",\"arguments\":\"7}\"}},{\"index\":0,\"function\":{\"name\":\"peers\",\"arguments\":\"}\"}}]}}]}\n\n"
	read := func(s string) (wireMessage, error) {
		return readStream(strings.NewReader(s+"data: [DONE]\n\n"), func(string) {}, nil)
	}
	got, err := read(first + next)
	if err != nil || len(got.Calls) != 2 {
		t.Fatal(got, err)
	}
	a, b := got.Calls[0], got.Calls[1]
	if a.ID != "a" || a.Function.Name != "list_peers" || a.Function.Arguments != "{}" || b.ID != "b" || b.Function.Name != "inspect_device" || b.Function.Arguments != "{\"id\":7}" {
		t.Fatal(got.Calls)
	}
	for _, field := range []string{"\"index\":-1", "\"index\":64", "\"index\":1,\"id\":\"changed\"", "\"index\":1,\"type\":\"wrong\"", "\"function\":{\"arguments\":\"}\"}"} {
		if _, err := read(first + "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{" + field + "}]}}]}\n\n"); !errors.Is(err, errBrokenCalls) {
			t.Error(field, err)
		}
	}
	if _, err := read(first + "data: {\"choices\":[{\"finish_reason\":\"length\"}]}\n\n"); !errors.Is(err, errTruncated) {
		t.Error(err)
	}
}

func TestFrontMissingOrBadToolsStopAtOneTextResponse(t *testing.T) {
	call := func(id, name string) toolCall {
		return toolCall{ID: id, Type: "function", Function: functionCall{Name: name, Arguments: "{}"}}
	}
	a := call("1", "list_peers")
	broken := call("2", "list_peers")
	broken.Function.Arguments = "{"
	for _, tc := range []struct {
		name     string
		batch    []toolCall
		executed int
		refuse   bool
	}{
		{"unknown", []toolCall{call("b", "unregistered")}, 0, false},
		{"duplicate", []toolCall{a, a}, 0, false},
		{"sameRequestNewID", []toolCall{a, call("second", "list_peers")}, 0, false},
		{"brokenSecond", []toolCall{a, broken}, 0, false},
		{"mixed", []toolCall{a, call("2", "dispatch")}, 0, false},
		{"missingID", []toolCall{call("", "list_network_tasks")}, 0, false},
		{"readFailed", []toolCall{a}, 1, false},
		{"ignoresFeedback", []toolCall{call("x", "unknown")}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 0
			m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Tools    json.RawMessage
					Messages []wireMessage
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				if len(req.Tools) > 0 {
					patrolReply(w, wireMessage{Role: "assistant", Calls: tc.batch})
					return
				}
				if !strings.Contains(req.Messages[len(req.Messages)-1].Content, "不再调用工具") {
					t.Error("missing feedback")
				}
				if tc.refuse {
					patrolReply(w, wireMessage{Role: "assistant", Calls: []toolCall{a}})
					return
				}
				patrolReply(w, wireMessage{Role: "assistant", Content: "need more information"})
			})
			f := func(context.Context, string, json.RawMessage) (string, error) { n++; return "", errors.New("offline") }
			in := Input{Role: "chat", Goal: "query", Usage: &Usage{}, Capabilities: f, desk: f, receipt: &turnReceipt{}}
			out, err := m.Generate(t.Context(), in)
			expectedCalls := 2
			if tc.executed > 0 || tc.name == "unknown" || tc.name == "ignoresFeedback" {
				expectedCalls++
			} // one opportunity to use a different tool, never repeat the failed call
			if (err != nil) != tc.refuse || !tc.refuse && out != "need more information" || int(in.Usage.Calls) != expectedCalls || in.Usage.Retries != 0 || n != tc.executed || in.receipt.Issue == "" {
				t.Fatalf("out %q err %v runs %d calls %d", out, err, n, in.Usage.Calls)
			}
		})
	}
}

func TestFrontDirectAndInspect(t *testing.T) {
	for _, inspect := range []bool{false, true} {
		m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Messages []wireMessage }
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
				return
			}
			last := req.Messages[len(req.Messages)-1]
			if inspect && last.Role != "tool" {
				patrolReply(w, wireMessage{Role: "assistant", Calls: []toolCall{{ID: "status", Type: "function", Function: functionCall{Name: "inspect_runtime", Arguments: "{}"}}}})
				return
			}
			if inspect && (last.ToolID != "status" || !strings.Contains(last.Content, "example issue")) {
				t.Error("missing issue")
			}
			patrolReply(w, wireMessage{Role: "assistant", Content: "answer"})
		})
		in := Input{Role: "chat", Goal: "query", Usage: &Usage{}, recentIssues: "example issue"}
		out, err := m.Generate(t.Context(), in)
		calls := 1
		if inspect {
			calls++
		}
		if err != nil || out != "answer" || in.Usage.Calls != calls {
			t.Fatal(out, err, in.Usage.Calls)
		}
	}
}
