package rhyax

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func parseTestResponse(body string, stream bool, emit func(string), u *Usage, r *responseReceipt) (wireMessage, error) {
	h := make(http.Header)
	if stream {
		h.Set("Content-Type", "text/event-stream; charset=utf-8")
	}
	res := &http.Response{Header: h, Body: io.NopCloser(strings.NewReader(body))}
	defer res.Body.Close()
	return (&ChatModel{}).parseResponse(res, emit, u, r)
}

func TestResponsesReplay(t *testing.T) {
	const fake = "sk-fakeexampleexample00001"
	raw := `{"status":"completed","output":[
 {"type":"reasoning","encrypted_content":"opaque-ID","summary":[]},
 {"type":"message","phase":"commentary","role":"assistant","content":[{"type":"output_text","text":"` + fake + `"}]},
 {"type":"function_call","name":"read_file","call_id":"c1","arguments":"{\"path\":\"` + fake + `\"}"}],
 "usage":{"input_tokens":200,"output_tokens":10,"input_tokens_details":{"cached_tokens":150,"cache_write_tokens":45},"output_tokens_details":{"reasoning_tokens":8}}}`
	var u Usage
	var r responseReceipt
	m, err := parseTestResponse(raw, false, nil, &u, &r)
	if err != nil || len(m.Calls) != 1 || !strings.Contains(m.Calls[0].Function.Arguments, fake) {
		t.Fatal("lost original call", err)
	}
	if u.CacheHit != 150 || u.CacheMiss != 50 || u.CacheWrite != 45 || u.Tokens != 210 || m.reasoningTokens != 8 || *r.Usage.InputDetails.Written != 45 {
		t.Fatal(u, r)
	}
	input := responseInput([]wireMessage{m, {Role: "tool", ToolID: "c1", Content: "ok"}})
	b, err := json.Marshal(input)
	if err != nil || len(input) != 4 || strings.Contains(string(b), fake) {
		t.Fatal("unsafe replay", err)
	}
	for _, v := range []string{"opaque-ID", "commentary", "function_call_output", `"call_id":"c1"`} {
		if !strings.Contains(string(b), v) {
			t.Fatal("missing", v)
		}
	}
	b, err = json.Marshal([]any{m, r})
	if err != nil || strings.Contains(string(b), "opaque-ID") || strings.Contains(string(b), fake) {
		t.Fatal("private output in history or metrics", err)
	}
}
func TestResponsesRejectBrokenFrame(t *testing.T) {
	const events = `data: {"type":"response.completed",

data: {"type":"response.completed","response":{"status":"completed","output":[]}}

`
	if _, err := readResponseEnvelope(strings.NewReader(events), true, nil); err == nil || transientNetwork(err) {
		t.Fatal("broken frames must not lead to tool execution or billed retries")
	}
}

func TestResponsesMultilineFrames(t *testing.T) {
	raw := `event: response.completed
data: {"type":"response.completed",
data: "response":{"status":"completed","output":[{"type":"message",
data: "content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":49,"output_tokens":2}}}

`
	var cost Usage
	msg, err := parseTestResponse(raw, true, nil, &cost, &responseReceipt{})
	if err != nil || msg.Content != "ok" || cost.Tokens != 51 {
		t.Fatal(msg.Content, cost, err)
	}
}

func TestResponsesStrictStages(t *testing.T) {
	for _, provider := range []string{"openai", "deepseek"} {
		m, err := comparisonModel(provider, "no-secret")
		coldCheck(t, err)
		role := ""
		m.client.Transport = countFixture(func(req *http.Request) (*http.Response, error) {
			var body struct {
				Max       int `json:"max_output_tokens"`
				Reasoning struct{ Effort string }
				Caching   struct{ Mode string } `json:"prompt_cache_options"`
				Text      struct{ Format struct{ Type string } }
			}
			coldCheck(t, json.NewDecoder(req.Body).Decode(&body))
			if body.Max < 16384 || body.Reasoning.Effort != "low" || (body.Caching.Mode == "explicit") != (provider == "openai" && role == "design") || (body.Text.Format.Type == "json_object") != (role != "testgen") {
				t.Fatalf("%s %s %+v", role, provider, body)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{}"}]}]}`))}, nil
		})
		for _, stage := range []string{"design", "cases", "testgen", "spec-audit", "review"} {
			role = stage
			_, err := m.Generate(t.Context(), Input{Role: role, Goal: "test"})
			coldCheck(t, err)
		}
	}
}

func TestResponsesSummaryRecountsOnlyBeforeSplit(t *testing.T) {
	for _, tc := range []struct {
		provider                      string
		n, wantCount, wantGenerations int
	}{{"openai", 300, 0, 1}, {"openai", 3600, 1, 1}, {"deepseek", 3600, 0, 2}} {
		m, err := comparisonModel(tc.provider, "fake-only")
		coldCheck(t, err)
		count, gen := 0, 0
		m.client.Transport = countFixture(func(req *http.Request) (*http.Response, error) {
			var p map[string]json.RawMessage
			coldCheck(t, json.NewDecoder(req.Body).Decode(&p))
			var reply string
			switch req.URL.Path {
			case "/v1/responses/input_tokens":
				count++
				if p["prompt_cache_options"] != nil || !strings.Contains(string(p["input"]), "sentinel") {
					t.Fatal("bad count request")
				}
				reply = `{"input_tokens":2500}`
			case "/v1/responses", "/responses":
				gen++
				if (p["prompt_cache_options"] != nil) != (tc.provider == "openai") {
					t.Fatal("wrong cache policy")
				}
				reply = `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"summary"}]}],"usage":{"input_tokens":2500,"output_tokens":20}}`
			default:
				t.Fatal(req.URL.Path)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
		})
		var u Usage
		got, err := m.summarize(t.Context(), Input{Goal: "task", contextOverride: 4096, Usage: &u}, []wireMessage{{Role: "assistant", Content: strings.Repeat("字", tc.n) + "sentinel"}})
		if err != nil || got != "summary" || count != tc.wantCount || gen != tc.wantGenerations || u.Summaries != 1 {
			t.Fatal(tc, err, count, gen, u)
		}
	}
}
func TestResponsesInputLimit(t *testing.T) {
	m, err := NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", "fake")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []modelCapacity{{}, {Window: 1050000}, {Window: 1050000, Input: 880000}} {
		m.profiles = map[string]modelCapacity{m.name: c}
		w := m.windowFor(m.name, 0, 16384)
		if w.InputBudget != tighter(922000, c.Input) || w.Capacity != 1050000 {
			t.Fatal(w)
		}
		if w := m.windowFor(m.name, 65536, 16384); w.InputBudget != 49152 {
			t.Fatal(w)
		}
	}
}

func TestResponsesInterrupted(t *testing.T) {
	const call = `{"type":"function_call","call_id":"c","name":"write_file","arguments":"{}"}`
	const part = "data: " + `{"type":"response.output_item.done","item":` + call + `}` + "\n\n"
	for _, tc := range []struct {
		name, body string
		stream     bool
		want       error
		tokens     int
	}{
		{"connection", part, true, errModelOffline, 0},
		{"incomplete", part + "data: " + `{"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"},"output":[` + call + `],"usage":{"input_tokens":5,"output_tokens":2}}}` + "\n", true, errTruncated, 7},
		{"thinking", `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":70,"output_tokens":16,"output_tokens_details":{"reasoning_tokens":16}}}`, false, errReasoningOverflow, 86},
		{"duplicate", `{"status":"completed","output":[` + call + "," + call + `]}`, false, nil, 0},
		{"window", `{"status":"failed","error":{"code":"context_length_exceeded"}}`, false, errContextLimit, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var u Usage
			msg, err := parseTestResponse(tc.body, tc.stream, nil, &u, &responseReceipt{})
			if err == nil || tc.want != nil && !errors.Is(err, tc.want) || len(msg.Calls) > 0 || u.Tokens != tc.tokens {
				t.Fatal(err, len(msg.Calls), u)
			}
		})
	}
}

func TestResponsesFrontAndModelSelection(t *testing.T) {
	m, err := NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", "fake")
	if err != nil || !m.usesResponses(m.name) || m.usesResponses("gpt-4.1") {
		t.Fatal("wrong API", err)
	}
	body, err := m.responseBody(countObject{"model": m.name, "reasoning_effort": "none", "max_tokens": 2048, "messages": []wireMessage{{Role: "user", Content: "describe", Images: []string{"data:image/png;base64,AAAA"}}}})
	if err != nil || body["store"] != false || body["reasoning"].(countObject)["effort"] != "low" || body["max_output_tokens"] != 2048 {
		t.Fatal(body, err)
	}
	b, _ := json.Marshal(body)
	if !strings.Contains(string(b), "input_image") || strings.Contains(string(b), "previous_response_id") {
		t.Fatal("invalid image or state")
	}
	var got strings.Builder
	events := `data: {"type":"response.output_text.delta","delta":"hello"}
data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"hello"}]}]}}
`
	msg, err := parseTestResponse(events, true, func(s string) { got.WriteString(s) }, nil, &responseReceipt{})
	if err != nil || msg.Content != "hello" || got.String() != "hello" {
		t.Fatal(msg.Content, got.String(), err)
	}
}

func TestResponsesProviderCaching(t *testing.T) {
	for _, provider := range []string{"openai", "deepseek"} {
		m, err := comparisonModel(provider, "fake-only")
		coldCheck(t, err)
		payload := countObject{"model": m.name, "messages": []wireMessage{{Role: "user", Content: "hello"}}, "single_use": true, "prompt_cache_key": "static"}
		body, err := m.responseBody(payload)
		coldCheck(t, err)
		if body["single_use"] != nil || body["prompt_cache_key"] != nil || (body["prompt_cache_options"] != nil) != (provider == "openai") {
			t.Fatal(body)
		}
		delete(payload, "single_use")
		body, err = m.responseBody(payload)
		coldCheck(t, err)
		if body["prompt_cache_options"] != nil || (body["prompt_cache_key"] != nil) != (provider == "openai") {
			t.Fatal(body)
		}
	}
}

func TestResponsesDraftCacheBoundary(t *testing.T) {
	const raw = `{"feedback":"fix one","requirements":[{"id":"R1"}],"design":{"cases":["zero"],"modules":[{"name":"price","contract":"type T struct{}"}],"attempts":1},"tests":"code"}`
	for _, sample := range []string{raw, `{"modules":[{"name":"units"}],"compiler":"failed","functions":[1,2],"imports":"testing"}`} {
		p, tail := draftPrefix(sample)
		var got, want any
		coldCheck(t, json.Unmarshal([]byte(sample), &want))
		coldCheck(t, json.Unmarshal([]byte(p+tail), &got))
		if p == "" || !reflect.DeepEqual(got, want) || strings.Contains(p, "feedback") || strings.Contains(p, "compiler") {
			t.Fatal("draft changed", p, tail)
		}
	}
	a, _ := draftPrefix(raw)
	b, _ := draftPrefix(strings.NewReplacer("zero", "one", "fix one", "fix another", "code", "v2").Replace(raw))
	if a != b {
		t.Fatal("unstable prefix")
	}
	for _, tc := range []struct {
		base      string
		sol, deep bool
	}{
		{"https://api.openai.com/v1", true, false}, {"https://api.deepseek.com", false, true}, {"https://example.org/v1", false, false},
	} {
		m, err := NewChatModel(tc.base, "gpt-6.2-sol", "fake-only")
		coldCheck(t, err)
		m.UseResponses(true)
		args := countObject{"model": m.name, "draft_prefix": true, "messages": []wireMessage{{Role: "user", Content: raw}}}
		body, err := m.responseBody(args)
		coldCheck(t, err)
		user := body["input"].([]any)[0].(countObject)
		if body["draft_prefix"] != nil || user["role"] != "user" || (body["prompt_cache_options"] != nil) != tc.sol {
			t.Fatal(body)
		}
		if tc.sol {
			parts := user["content"].([]countObject)
			if len(parts) != 2 || parts[0]["prompt_cache_breakpoint"] == nil || parts[0]["text"] != a || parts[1]["prompt_cache_breakpoint"] != nil {
				t.Fatal(parts)
			}
		} else if tc.deep {
			if !strings.HasPrefix(user["content"].(string), a) {
				t.Fatal(user)
			}
		} else if user["content"] != raw {
			t.Fatal("unknown gateway changed")
		}
	}
}
