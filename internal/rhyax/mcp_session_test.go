package rhyax

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMCPStableResponsesPrefix(t *testing.T) {
	m, err := NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	type frame struct {
		Tools json.RawMessage
		Input []json.RawMessage
	}
	var sent []frame
	m.client.Transport = countFixture(func(r *http.Request) (*http.Response, error) {
		var p frame
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			return nil, err
		}
		sent = append(sent, p)
		var name, args string
		switch len(sent) {
		case 1:
			name, args = loadMCP, `{"names":["api.flight"]}`
		case 2:
			name, args = "mcp__api__flight", `{"flight_input":"X"}`
		default:
			return syntheticPlanResponse("ok"), nil
		}
		data, _ := json.Marshal(countObject{"status": "completed", "output": []any{countObject{"type": "function_call", "call_id": name, "name": name, "arguments": args}}})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})
	var count int
	in := Input{Role: "delegate", planPrompt: "test", Goal: "forecast", Simple: true, external: demoCatalog(&count), Capabilities: func(context.Context, string, json.RawMessage) (string, error) { t.Error("ambient"); return "", nil }, continuation: &continuation{}, mcpSession: &mcpSession{}}
	in.delegatedTools = &DelegatedTools{External: in.external}
	if got, err := m.Generate(t.Context(), in); err != nil || got != "ok" || count != 1 || len(sent) != 3 {
		t.Fatal(got, err, count, len(sent))
	}
	in.Guidance = "include currency"
	if _, err = m.Generate(t.Context(), in); err != nil || len(sent) != 4 {
		t.Fatal(err)
	}
	if bytes.Contains(sent[0].Tools, []byte("flight_input")) || !bytes.Contains(sent[0].Tools, []byte("forecast_input")) {
		t.Fatal("bad initial snapshot")
	}
	for i := 1; i < len(sent); i++ {
		if !bytes.Equal(sent[0].Tools, sent[i].Tools) {
			t.Fatal("root changed", i)
		}
		for j, raw := range sent[i-1].Input {
			if !bytes.Equal(raw, sent[i].Input[j]) {
				t.Fatal("moved prior item", i, j)
			}
		}
		b, _ := json.Marshal(sent[i].Input)
		want := 1
		if i == 3 {
			want = 2
		}
		if bytes.Count(b, []byte(`"type":"additional_tools"`)) != want || !bytes.Contains(b, []byte("flight_input")) || !bytes.Contains(b, []byte(`"role":"developer"`)) {
			t.Fatal("incorrect append", i)
		}
	}
	if !slices.Contains(in.continuation.base.mcpNames, "mcp__api__currency") {
		t.Fatal("guidance lost")
	}
	// New catalog version with the same names must not replay prior schemas.
	in.external[3].Version[0]++
	if _, err = m.Generate(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(sent[4].Input)
	if bytes.Contains(b, []byte("additional_tools")) || bytes.Contains(b, []byte("observed")) {
		t.Fatal("old scope leaked")
	}
}

func TestMCPSessionIsolationExpiryAndCompaction(t *testing.T) {
	var count int
	catalog := demoCatalog(&count)
	scope := new(mcpSession)
	warm := func(session *mcpSession, goal string) Input {
		in := Input{Goal: goal, external: catalog, mcpSession: session}
		in.prepareMCP("test", true)
		in.beginMCP(&transcriptBase{}, []wireMessage{{Role: "user", Content: goal}}, true)
		return in
	}
	in := warm(scope, "flight")
	if _, err := in.readCapability(t.Context(), "mcp__api__flight", json.RawMessage("{}")); err != nil {
		t.Fatal(err)
	}
	warmIn := warm(scope, "forecast")
	if !slices.Contains(warmIn.selection.active, "mcp__api__flight") {
		t.Fatal("no session reuse")
	}
	if slices.Contains(warm(new(mcpSession), "forecast").selection.active, "mcp__api__flight") {
		t.Fatal("cross session")
	}
	scope.touched = time.Now().Add(-2 * roundIdle)
	if slices.Contains(warm(scope, "forecast").selection.active, "mcp__api__flight") {
		t.Fatal("stale names")
	}
	// Compaction restores the delta once and drops references in retained pairs.
	base := transcriptBase{mcpRoot: 1, mcpBound: true, mcpScope: in.mcpScope}
	in.selection.active = append(in.selection.active, "mcp__api__forecast")
	tail := []wireMessage{{Role: "tool", additionalTools: json.RawMessage("{}")}}
	msgs := []wireMessage{{Role: "user", Content: "summary"}}
	var next transcriptBase
	in.compactMCP(&base, &next, msgs, tail)
	if len(tail[0].additionalTools) != 0 || !strings.Contains(string(msgs[0].additionalTools), "forecast_input") || !slices.Equal(next.mcpNames, in.selection.active) {
		t.Fatal("bad compacted declarations")
	}
	if count != 1 {
		t.Fatal("never execute during load or replay")
	}
}

func TestMCPSteerDuringLoad(t *testing.T) {
	var calls int
	in := Input{Goal: "forecast", external: demoCatalog(&calls), continuation: &continuation{}}
	in.prepareMCP("test", true)
	first := []wireMessage{{Role: "user", Content: "forecast"}}
	base := newBase(in, len(first))
	base.mcpScope = in.mcpScope
	in.beginMCP(&base, first, true)
	ack, err := in.loadExternal(json.RawMessage(`{"names":["api.flight"]}`))
	if err != nil {
		t.Fatal(err)
	}
	msgs := append(first, wireMessage{Role: "assistant", Calls: []toolCall{
		{ID: "1", Function: functionCall{Name: loadMCP}},
		{ID: "2", Function: functionCall{Name: "mcp__api__forecast"}},
	}}, wireMessage{Role: "tool", ToolID: "1", Content: ack})
	in.saveContinuation(msgs, base)
	in.Guidance = "update total"
	next, saved := in.continuation.resume(in, first)
	in.beginMCP(&saved, next, true)
	if len(next) != 5 || next[3].ToolID != "2" || len(next[3].additionalTools) > 0 || !bytes.Contains(next[4].additionalTools, []byte("flight_input")) ||
		len(saved.mcpPending) != 0 || len(saved.mcpNames) != 2 || calls != 0 {
		t.Fatal("steering lost or ran pending tools")
	}
}

func TestMCPSteerSharedVerb(t *testing.T) {
	var calls int
	in := Input{Goal: "列出调度档案", external: demoCatalog(&calls)}
	in.external[0].Description = "列出调度档案中的文件"
	in.external[1].Description = "按容量列出目录项目"
	prior := []string{in.external[0].Name}
	if got := in.selectMCP(prior).active; !slices.Equal(got, prior) {
		t.Fatal("generic verb widened selection", got)
	}
	in.Guidance = "也按容量列出"
	if !slices.Contains(in.selectMCP(prior).active, in.external[1].Name) {
		t.Fatal("specific guidance lost")
	}
}
