package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

type countFixture func(*http.Request) (*http.Response, error)

func (f countFixture) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestProviderCountersOnlyAtRiskAndSameOrigin(t *testing.T) {
	for _, tc := range []struct{ base, name, metadata, path, marker, auth string }{
		{"https://api.openai.com/v1", "gpt-4o", `{"data":[{"id":"gpt-4o"}]}`, "/v1/responses/input_tokens", "function_call_output", "Authorization"},
		{"https://api.anthropic.com/v1", "claude-demo", `{"max_input_tokens":90000,"max_tokens":4000}`, "/v1/messages/count_tokens", "tool_result", "x-api-key"},
		{"https://generativelanguage.googleapis.com/v1beta/openai", "gemini-demo", `{"inputTokenLimit":90000,"outputTokenLimit":4000}`, "/v1beta/models/gemini-demo:countTokens", "functionResponse", "x-goog-api-key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := NewChatModel(tc.base, tc.name, "fake")
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			m.client.Transport = countFixture(func(req *http.Request) (*http.Response, error) {
				calls++
				if !strings.HasPrefix(tc.base, "https://"+req.URL.Host+"/") || !strings.Contains(req.Header.Get(tc.auth), "fake") {
					t.Fatal(req.URL)
				}
				reply := tc.metadata
				if req.Method == "POST" {
					data, _ := io.ReadAll(req.Body)
					if req.URL.Path != tc.path || !json.Valid(data) {
						t.Fatal(req.URL)
					}
					for _, want := range []string{"history", tc.marker, "user request", "tool response", "write_file", "png", "tool description"} {
						if !strings.Contains(string(data), want) {
							t.Errorf("counter missed %s", want)
						}
					}
					reply = `{"input_tokens":111,"totalTokens":111}`
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
			})
			m.DiscoverContext(t.Context())
			w := m.windowFor(tc.name, 0, 8192)
			if tc.name == "gpt-4o" {
				if w.InputBudget != 128000-8192 {
					t.Fatal(w)
				}
			} else if w.InputBudget != 90000 || w.output != 4000 || m.windowFor(tc.name, 20000, 8192).InputBudget != 16000 {
				t.Fatal(w)
			}
			msgs := []wireMessage{{Role: "system", Content: "history"}, {Role: "user", Content: "user request", Images: []string{"data:image/png;base64,AAAA"}}, patrolWrite(), {Role: "tool", ToolID: "one", Content: "tool response"}}
			tools := []any{map[string]any{"function": map[string]any{"name": "write_file", "description": "tool description", "parameters": map[string]any{"type": "object"}}}}
			if _, over := m.checkInput(t.Context(), w, msgs, tools, inputEstimate{tokens: 1000, margin: 50}); over || calls != 1 {
				t.Fatal("extra count")
			}
			n, over := m.checkInput(t.Context(), w, msgs, tools, inputEstimate{tokens: w.InputBudget + 1, margin: 50})
			if n != 111 || over || calls != 2 {
				t.Fatal(n, over, calls)
			}
		})
	}
	m, _ := NewChatModel("https://proxy.example/v1", "gpt-4o", "")
	m.client.Transport = countFixture(func(*http.Request) (*http.Response, error) { t.Fatal("foreign counter"); return nil, nil })
	w := m.windowFor(m.name, 0, 2048)
	if w.InputBudget != 0 {
		t.Fatal(w)
	}
	if _, over := m.checkInput(t.Context(), w, nil, nil, inputEstimate{tokens: 200000}); over {
		t.Fatal("guessed capacity")
	}
}

func TestNamedUsageAndOutputProtocol(t *testing.T) {
	var u Usage
	receipt := providerUsage{Input: 500, Generated: 20, CacheRead: 600, CacheCreate: 100}
	u.record(receipt)
	if receipt.inputTokens() != 1200 || u.CacheHit != 600 || u.CacheMiss != 600 || u.Tokens != 1220 {
		t.Fatal(receipt, u)
	}
	for _, openAI := range []bool{false, true} {
		m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			field, other := "max_tokens", "max_completion_tokens"
			if openAI {
				field, other = other, field
			}
			if body[field] != float64(1800) || body[other] != nil {
				t.Error("wrong generation allowance", body[field], body[other])
			}
			patrolReply(w, wireMessage{Content: "ok"})
		})
		m.openAI = openAI
		m.profiles = map[string]modelCapacity{"local": {Window: 65536, Output: 1800}}
		if _, err := m.Generate(t.Context(), Input{Role: "execute", Goal: "work"}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUnknownWindowSplitsRejectedSummaryOnlyOnce(t *testing.T) {
	var n atomic.Int32
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []wireMessage }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		i := n.Add(1)
		if i == 1 {
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":{"code":"context_length_exceeded"}}`)
			return
		}
		if messageEstimate(body.Messages) > 7000 {
			t.Error("retry not reduced")
		}
		patrolReply(w, wireMessage{Content: "saved"})
	})
	result, err := m.summarize(t.Context(), Input{Goal: "work", Context: strings.Repeat("甲", 10000)}, nil)
	if err != nil || result != "saved" || n.Load() < 3 || n.Load() > 4 {
		t.Fatal(result, err, n.Load())
	}
}

func TestEvidencePressurePreservesNewestBatchAndReferences(t *testing.T) {
	first := patrolWrite()
	first.Calls = append(first.Calls, toolCall{ID: "two", Type: "function", Function: functionCall{Name: "read_file"}})
	second := patrolWrite()
	second.Calls[0].ID = "three"
	reply := func(id string) wireMessage {
		return wireMessage{Role: "tool", ToolID: id, Content: strings.Repeat("details", 1000), observation: toolObservation{path: id, id: id}}
	}
	msgs := []wireMessage{first, reply("one"), reply("two"), second, reply("three"), {Role: "user", Content: "keep this"}}
	var u Usage
	reduced, ok := offloadEvidence(msgs, 5000, &u)
	if !ok || !strings.Contains(reduced[1].Content, "id=one") || !strings.Contains(reduced[2].Content, "id=two") || reduced[4].Content != msgs[4].Content || reduced[5].Content != "keep this" || u.Reuse.TrimmedBytes == 0 || strings.Contains(msgs[1].Content, "read_evidence") {
		t.Fatal("broken tool boundary")
	}
	msgs[4].observation = toolObservation{path: "one", original: "full range"}
	reduced, ok = offloadEvidence(msgs, 5000, nil)
	if !ok || reduced[1].Content != msgs[1].Content {
		t.Fatal("detached the base of a later reference")
	}
}

func TestHistoryArchivalDoesNotRequestASummary(t *testing.T) {
	var requests atomic.Int32
	content := strings.Repeat("sample line\n", 110)
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		var b struct{ Tools json.RawMessage }
		if json.NewDecoder(r.Body).Decode(&b) != nil || b.Tools == nil || strings.Contains(string(b.Tools), "compress_context") {
			t.Error("unexpected summary or manual tool available")
			w.WriteHeader(400)
			return
		}
		if n == 19 {
			patrolReply(w, wireMessage{Content: "finished"})
			return
		}
		f := functionCall{Name: "read_file", Arguments: `{"path":"archive.txt"}`}
		if n == 1 {
			f = functionCall{Name: "write_file", Arguments: fmt.Sprintf(`{"path":"archive.txt","text":%q}`, content)}
		}
		patrolReply(w, wireMessage{Role: "assistant", Calls: []toolCall{{ID: fmt.Sprint(n), Type: "function", Function: f}}})
	})
	e, _ := patrolEngine(t, m)
	issue(t, e, Command{Op: "chat", Text: modeGoal, Work: &WorkOptions{}})
	x := waitFor(t, e, func(x *Session) bool { return !x.Axons[0].active() || x.Axons[0].Status == "paused" })
	if requests.Load() != 19 || x.Usage.Summaries != 0 || x.Usage.Reuse.ReadReferences != 17-1 {
		t.Fatal(requests.Load(), x.Usage)
	}
}

func TestUnsolicitedManualCallDoesNotCompact(t *testing.T) {
	var count atomic.Int32
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		if count.Add(1) == 1 {
			patrolReply(w, wireMessage{Role: "assistant", Calls: []toolCall{{ID: "a", Type: "function", Function: functionCall{Name: "compress_context", Arguments: `{"text":"wrong"}`}}}})
			return
		}
		patrolReply(w, wireMessage{Content: "finished"})
	})
	out, err := m.Generate(t.Context(), Input{Role: "execute", Goal: "分析压缩文件", Guidance: "不要压缩上下文", Context: "压缩一次上下文", Tool: func(context.Context, functionCall) (string, error) { t.Fatal("unexpected tool"); return "", nil }, Compact: func(string) (string, error) { t.Fatal("model opted itself in"); return "", nil }})
	if err != nil || out != "finished" || count.Load() != 2 {
		t.Fatal(out, err)
	}
}

func TestSteerChecksBeforeSendingAndPreservesRequirements(t *testing.T) {
	var n atomic.Int32
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []wireMessage }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		switch n.Add(1) {
		case 1:
			fmt.Fprint(w, `{"choices":[{"message":{"content":"old"}}],"usage":{"prompt_tokens":11900,"total_tokens":12000}}`)
		case 2:
			if !strings.Contains(body.Messages[0].Content, "你负责上下文压缩") || !strings.Contains(body.Messages[1].Content, "new request") {
				t.Error("missed steer")
			}
			patrolReply(w, wireMessage{Content: "ok"})
		case 3:
			if !strings.Contains(body.Messages[1].Content, "new request") || !strings.Contains(body.Messages[1].Content, "original") {
				t.Error("lost user material")
			}
			patrolReply(w, wireMessage{Content: "done"})
		default:
			t.Error("extra request")
			w.WriteHeader(400)
		}
	})
	in := Input{Goal: "original", Context: strings.Repeat("earlier work", 40), Role: "execute", Simple: true, contextOverride: 16384, continuation: &continuation{}, Compact: func(s string) (string, error) { return s, nil }}
	if _, err := m.Generate(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	in.Guidance = "new request" + strings.Repeat("甲", 700)
	out, err := m.Generate(t.Context(), in)
	if err != nil || out != "done" || n.Load() != 3 {
		t.Fatal(err, out, n.Load())
	}
}

func TestReceiptCalibrationAndInvalidation(t *testing.T) {
	var p inputMeter
	msgs := []wireMessage{{Role: "user", Content: "hello"}}
	tools := []string{"a"}
	p.observe(1, 1200, p.predict("demo", msgs, tools))
	msgs = append(msgs, wireMessage{Role: "user", Content: strings.Repeat("c", 400)})
	est := p.predict("demo", msgs, tools)
	if est.tokens != 1306 {
		t.Fatal(est)
	}
	p.observe(2, 1360, est)
	msgs = append(msgs, msgs[1])
	next := p.predict("demo", msgs, tools)
	if next.margin < 54 || next.tokens <= 1466 {
		t.Fatal(next)
	}
	if p.predict("demo", msgs, []string{"b"}).anchored {
		t.Fatal("old tools counted")
	}
	p.observe(3, 24000, p.predict("demo", msgs, nil))
	if p.predict("new-model", msgs, nil).anchored {
		t.Fatal("model changed")
	}
	if messageEstimate([]wireMessage{{Role: "user", Images: []string{"data:image/png;base64,AAAA"}}}) < 100 {
		t.Fatal("image omitted")
	}
	if (providerUsage{Total: 1011, Output: 11}).inputTokens() != 1000 || (providerUsage{Total: 5000}).inputTokens() != 0 {
		t.Fatal("ambiguous receipt")
	}
}

func TestBudgetBeforeFirstMergedRequestAndUnknown(t *testing.T) {
	for _, capacity := range []int{0, 16384} {
		var calls, commits atomic.Int32
		m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			var body struct{ Messages []wireMessage }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			user := body.Messages[1].Content
			if !strings.Contains(user, "KEEP_USER") || !strings.Contains(user, "KEEP_CHANGE") || !strings.Contains(user, "KEEP_DECISION") {
				t.Error("lost fixed data")
			}
			if strings.Contains(body.Messages[0].Content, "你负责上下文压缩") {
				if capacity == 0 {
					t.Error("unknown window made a paid summary")
				}
				patrolReply(w, wireMessage{Content: "retained history"})
				return
			}
			if strings.Contains(user, "MIDDLE") != (capacity == 0) {
				t.Error("wrong initial request")
			}
			patrolReply(w, wireMessage{Content: "done"})
		})
		result, err := m.Generate(t.Context(), Input{Goal: "KEEP_USER", Role: "execute", Simple: true, Guidance: "KEEP_CHANGE", Coordination: "KEEP_DECISION",
			Context: strings.Repeat("甲", 9000) + "MIDDLE" + strings.Repeat("乙", 9000), contextOverride: capacity, Compact: func(s string) (string, error) { commits.Add(1); return s, nil }})
		if err != nil || result != "done" || capacity == 0 && (calls.Load() != 1 || commits.Load() != 0) || capacity > 0 && (calls.Load() != 3 || commits.Load() != 1) {
			t.Fatal(err, calls.Load(), commits.Load())
		}
	}
}

func TestSummaryLargeMiddleAndAtomicFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		var seen strings.Builder
		var calls, commits atomic.Int32
		m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Messages []wireMessage }
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
				return
			}
			if !strings.Contains(req.Messages[0].Content, "你负责上下文压缩") {
				patrolReply(w, wireMessage{Content: "done"})
				return
			}
			n := calls.Add(1)
			if fail && n == 2 {
				w.WriteHeader(503)
				return
			}
			input := req.Messages[1].Content
			if n > 1 && !strings.Contains(input, fmt.Sprintf("part%d", n-1)) {
				t.Error("missing running summary")
			}
			if messageEstimate(req.Messages) > 14336 {
				t.Error("segment overflow")
			}
			seen.WriteString(input)
			patrolReply(w, wireMessage{Content: fmt.Sprintf("part%d", n)})
		})
		data := "FIRST" + strings.Repeat("甲", 28000) + "MIDDLE" + strings.Repeat("乙", 28000) + "LAST"
		_, err := m.Generate(t.Context(), Input{Role: "execute", Goal: "work", Context: data, contextOverride: 16384, Compact: func(s string) (string, error) { commits.Add(1); return s, nil }})
		if fail {
			if !errors.Is(err, errSummary) || commits.Load() != 0 || calls.Load() != 2 {
				t.Fatal("committed partial summary", err, commits.Load(), calls.Load())
			}
			continue
		}
		if err != nil || commits.Load() != 1 || calls.Load() < 4 {
			t.Fatal(err, commits.Load(), calls.Load())
		}
		for _, marker := range []string{"FIRST", "MIDDLE", "LAST"} {
			if strings.Count(seen.String(), marker) != 1 {
				t.Fatal("dropped or repeated", marker)
			}
		}
	}
}

func TestRequestBodyIsNotContextOverflow(t *testing.T) {
	var requests, writes atomic.Int32
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			patrolReply(w, patrolWrite())
			return
		}
		w.WriteHeader(413)
	})
	_, err := m.Generate(t.Context(), Input{Role: "execute", Goal: "work", Tool: func(context.Context, functionCall) (string, error) { writes.Add(1); return "ok", nil }, Compact: func(string) (string, error) { t.Fatal("unexpected summary"); return "", nil }})
	if !errors.Is(err, errBodySize) || requests.Load() != 2 || writes.Load() != 1 {
		t.Fatal(err, requests.Load(), writes.Load())
	}
}

func TestServiceLearnedLimitFromExplicitError(t *testing.T) {
	m := &ChatModel{worker: "test"}
	for _, test := range []struct {
		body   string
		budget int
	}{
		{`{"error":{"code":"context_length_exceeded","message":"request has 80000 tokens"}}`, 0},
		{`{"error":{"message":"This model's maximum context length is 32,768 tokens. You requested 40000 tokens."}}`, 28672},
	} {
		if !m.contextLimitResponse(strings.NewReader(test.body), "test") || m.windowFor("test", 0, 4096).InputBudget != test.budget || m.windowFor("other", 0, 4096).InputBudget != 0 {
			t.Fatal(test)
		}
	}
}
