package rhyax

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestCapabilityPortLocalLanes(t *testing.T) {
	p := make(probe, 8)
	e, _ := patrolEngine(t, p)
	e.SetCapabilities(func(context.Context, string, json.RawMessage) (string, error) { return "visible", nil })
	issue(t, e, Command{Op: "chat", Text: modeGoal, Work: &WorkOptions{}})
	worker := p.next(t, "execute")
	send(t, e, "chat", "你好", "")
	front := p.next(t, "chat")
	for _, c := range []call{front, worker} {
		if c.Capabilities == nil {
			t.Fatal("missing", c.Role)
		}
		if v, err := c.Capabilities(c.ctx, "list_capabilities", json.RawMessage("{}")); err != nil || v != "visible" {
			t.Fatal(v, err)
		}
		c.output <- "已处理"
	}
}

func TestMCPLocalAndDelegatedSurface(t *testing.T) {
	for _, role := range []string{"chat", "execute", "delegate"} {
		t.Run(role, func(t *testing.T) {
			var calls int
			m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Messages []wireMessage
					Tools    json.RawMessage
				}
				if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) == 0 || !strings.Contains(string(req.Tools), "mcp__lab__lookup") || role == "delegate" && strings.Contains(string(req.Tools), "invoke_capability") {
					t.Error("wrong surface")
					w.WriteHeader(400)
					return
				}
				last := req.Messages[len(req.Messages)-1]
				if last.Role == "tool" {
					if last.Content != "value" || last.ToolID != "abc" {
						t.Error(last)
					}
					patrolReply(w, wireMessage{Role: "assistant", Content: "done"})
					return
				}
				patrolReply(w, wireMessage{Role: "assistant", Calls: []toolCall{{ID: "abc", Type: "function", Function: functionCall{Name: "mcp__lab__lookup", Arguments: `{"item":"x"}`}}}})
			})
			in := Input{Role: role, Simple: true, Goal: "lookup", Capabilities: func(context.Context, string, json.RawMessage) (string, error) {
				t.Error("ambient capability instead of MCP")
				return "", nil
			}}
			in.external = []ExternalTool{{Name: "mcp__lab__lookup", Description: "lookup", Parameters: json.RawMessage(`{"type":"object","properties":{"item":{"type":"string"}}}`), Run: func(ctx context.Context, q json.RawMessage) (string, error) {
				if string(q) != `{"item":"x"}` {
					t.Error("arguments", string(q))
				}
				calls++
				return "value", nil
			}}}
			if role == "delegate" {
				in.planPrompt = "test"
				in.delegatedTools = &DelegatedTools{External: in.external}
			}
			result, err := m.Generate(t.Context(), in)
			if err != nil || result != "done" || calls != 1 {
				t.Fatal(result, err, calls)
			}
		})
	}
}
func TestCapabilityToolRoundTrip(t *testing.T) {
	for _, role := range []string{"chat", "execute"} {
		t.Run(role, func(t *testing.T) {
			m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Messages []wireMessage
					Tools    json.RawMessage
				}
				if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) == 0 || !strings.Contains(string(req.Tools), "invoke_capability") {
					t.Error("missing tools")
					w.WriteHeader(400)
					return
				}
				last := req.Messages[len(req.Messages)-1]
				if last.Role == "tool" {
					if last.ToolID != "probe" || last.Content != "29.9" {
						t.Error("wrong reply", last)
					}
					patrolReply(w, wireMessage{Role: "assistant", Content: "已读取"})
					return
				}
				patrolReply(w, wireMessage{Role: "assistant", Calls: []toolCall{{ID: "catalog", Type: "function", Function: functionCall{Name: "list_capabilities", Arguments: "{}"}}, {ID: "probe", Type: "function", Function: functionCall{Name: "invoke_capability", Arguments: `{"ref":"sensor"}`}}}})
			})
			calls := 0
			result, err := m.Generate(t.Context(), Input{Role: role, Goal: "查看模拟温度", Simple: true, Capabilities: func(ctx context.Context, op string, args json.RawMessage) (string, error) {
				calls++
				if op == "list_capabilities" && calls == 1 {
					return "sensor", nil
				}
				if op != "invoke_capability" || string(args) != `{"ref":"sensor"}` {
					t.Fatal(op, string(args))
				}
				return "29.9", nil
			}})
			if result != "已读取" || err != nil || calls != 2 {
				t.Fatal(result, err, calls)
			}
		})
	}
}
