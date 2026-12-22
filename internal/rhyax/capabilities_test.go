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
