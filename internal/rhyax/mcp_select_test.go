package rhyax

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func demoCatalog(counter *int) []ExternalTool {
	var out []ExternalTool
	for _, name := range []string{"currency", "address", "sensors", "flight", "warehouse", "forecast", "region", "rates"} {
		out = append(out, ExternalTool{Name: "mcp__api__" + name, Description: name + " service", Parameters: json.RawMessage(`{"type":"object","properties":{"` + name + `_input":{"type":"string"}}}`), Run: func(_ context.Context, _ json.RawMessage) (string, error) { *counter++; return "observed", nil }})
	}
	return out
}

func TestMCPProgressiveBatch(t *testing.T) {
	var sideEffects int
	in := Input{Role: "delegate", Goal: `{"instruction":"check forecast","requires":{"tags":["currency","address"]},"inputs":{"archive":"warehouse currency address region"}}`, external: demoCatalog(&sideEffects)}
	in.selection = in.selectMCP(nil)
	if !slices.Equal(in.selection.active, []string{"mcp__api__forecast"}) {
		t.Fatal(in.selection.active)
	}
	p := map[string]any{"tools": in.withExternal(nil)}
	raw, _ := json.Marshal(p)
	if strings.Contains(string(raw), "flight_input") || !strings.Contains(string(raw), "forecast_input") {
		t.Fatal(string(raw))
	}
	for _, args := range []string{`{"names":["api.flight","other.private"]}`, `{"names":[]}`, `{"names":"api.flight"}`} {
		if _, err := in.readCapability(t.Context(), loadMCP, json.RawMessage(args)); err == nil || len(in.selection.pending) != 0 {
			t.Fatal("non-atomic activation", args)
		}
	}
	if _, err := in.readCapability(t.Context(), loadMCP, json.RawMessage(`{"names":["api.flight","mcp__api__flight"]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := in.readCapability(t.Context(), "mcp__api__flight", nil); err == nil || sideEffects != 0 {
		t.Fatal("premature dispatch")
	}
	in.appendLoaded(p)
	if len(p["tools"].([]any)) != 3 {
		t.Fatal("duplicate activation")
	}
	if _, err := in.readCapability(t.Context(), "mcp__api__flight", nil); err != nil || sideEffects != 1 {
		t.Fatal(err)
	}
	in.Guidance = "also check currency"
	active := in.selectMCP(in.selection.active)
	if !slices.Equal(active.active, []string{"mcp__api__forecast", "mcp__api__flight", "mcp__api__currency"}) {
		t.Fatal(active.active)
	}
	in.external[3].Available = func() bool { return false }
	if _, err := in.readCapability(t.Context(), "mcp__api__flight", nil); err == nil || sideEffects != 1 {
		t.Fatal("withdrawal ignored")
	}
	in.external = slices.Delete(in.external, 3, 4)
	if slices.Contains(in.selectMCP(active.active).active, "mcp__api__flight") {
		t.Fatal("previous grant leaked")
	}
	if another := (Input{Goal: "address", external: in.external}).selectMCP(nil); slices.Contains(another.active, "mcp__api__forecast") {
		t.Fatal("cross-task leak")
	}
}

func TestMCPReceiptRetention(t *testing.T) {
	op := functionCall{Name: "mcp__repo__inspect", Arguments: `{"revision":"HEAD"}`}
	data := strings.Repeat("result", 128)
	var usage Usage
	first := wireMessage{Role: "tool", ToolID: "first", Content: data}
	first.reuseMCPResult(nil, op, &usage)
	original := []wireMessage{first}
	other := wireMessage{Role: "tool", ToolID: "second", Content: data}
	other.reuseMCPResult(original, functionCall{Name: op.Name, Arguments: "{}"}, &usage)
	if other.Content != data {
		t.Fatal("different arguments")
	}
	changed := wireMessage{Role: "tool", Content: data + "!"}
	changed.reuseMCPResult(original, op, &usage)
	if changed.Content == data || changed.observation.original != "" {
		t.Fatal("lost a change")
	}
	other.reuseMCPResult(original, op, &usage)
	if other.Content == data || usage.Reuse.ReadReferences != 1 {
		t.Fatal("duplicate not detected")
	}
	turn := wireMessage{Role: "assistant", Calls: []toolCall{{ID: "second", Function: op}}}
	_, tail, _ := splitRecent([]wireMessage{turn, other}, 5000)
	if len(tail) != 2 || tail[1].Content != data || tail[1].observation.original != "" {
		t.Fatal("orphaned reference")
	}
}

func TestMCPServiceBundle(t *testing.T) {
	var count int
	tools := demoCatalog(&count)
	for i := range tools {
		if i >= 5 {
			tools[i].Name = "mcp__lab__" + strings.TrimPrefix(tools[i].Name, "mcp__api__")
		}
	}
	in := Input{Goal: "API flight", external: tools}
	in.external[7].Description = "unrelated"
	s := in.selectMCP(nil)
	if s == nil || len(s.active) != 5 || slices.Contains(s.active, "mcp__lab__rates") {
		t.Fatal(s)
	}
	in.Goal = "API currency"
	if !slices.Equal(s.active, in.selectMCP(nil).active) {
		t.Fatal("unstable order")
	}
	if !slices.Equal(s.active, in.selectMCP(s.active).active) {
		t.Fatal("scope grew on resume")
	}
	in.external[4].Parameters = json.RawMessage(strings.Repeat(" ", 5000) + `{"type":"object"}`)
	if slices.Contains(in.selectMCP(nil).active, in.external[4].Name) {
		t.Fatal("loaded expensive sibling")
	}
}

func TestMCPProgressiveRoundTrip(t *testing.T) {
	for _, role := range []string{"chat", "delegate", "execute"} {
		t.Run(role, func(t *testing.T) {
			calls, round := 0, 0
			m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
				round++
				var req struct {
					Tools    json.RawMessage
					Messages []wireMessage
				}
				if json.NewDecoder(r.Body).Decode(&req) != nil {
					t.Error("parse request")
					w.WriteHeader(400)
					return
				}
				raw := string(req.Tools)
				if !strings.Contains(raw, loadMCP) || strings.Contains(raw, "address_input") || strings.Contains(raw, "flight_input") != (round >= 2) {
					t.Errorf("wrong schema on round %d", round)
				}
				var call functionCall
				switch round {
				case 1:
					call = functionCall{Name: loadMCP, Arguments: `{"names":["api.flight"]}`}
				case 2:
					call = functionCall{Name: "mcp__api__flight", Arguments: `{"flight_input":"ok"}`}
				default:
					if req.Messages[len(req.Messages)-1].Content != "observed" {
						t.Error("missing receipt")
					}
					patrolReply(w, wireMessage{Role: "assistant", Content: "done"})
					return
				}
				patrolReply(w, wireMessage{Role: "assistant", Calls: []toolCall{{ID: call.Name, Type: "function", Function: call}}})
			})
			in := Input{Role: role, Goal: "air travel", Simple: true, external: demoCatalog(&calls), Capabilities: func(context.Context, string, json.RawMessage) (string, error) {
				t.Error("ambient route")
				return "", nil
			}}
			if role == "delegate" {
				in.planPrompt = "test"
				in.delegatedTools = &DelegatedTools{External: in.external}
			}
			got, err := m.Generate(t.Context(), in)
			if err != nil || got != "done" || calls != 1 || round != 3 {
				t.Fatal(got, err, calls, round)
			}
		})
	}
}
