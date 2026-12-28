package rhyax

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestNativeWebProtocols(t *testing.T) {
	for _, tc := range []struct {
		name, route       string
		responses, stream bool
	}{
		{"deepseek-flash", "/chat/completions", false, true},
		{"deepseek-flash", "/chat/completions", false, false},
		{"deepseek-flash", "/responses", true, false},
		{"gpt-5.4-mini", "/responses", false, true},
		{"gpt-5-search-api", "/chat/completions", true, false},
	} {
		t.Run(tc.name+tc.route, func(t *testing.T) {
			deep := strings.HasPrefix(tc.name, "deepseek")
			m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Tools    []struct{ Type string }
					Options  map[string]any `json:"web_search_options"`
					Internal any            `json:"native_web"`
				}
				if json.NewDecoder(r.Body).Decode(&body) != nil || r.URL.Path != tc.route || body.Internal != nil {
					t.Errorf("route %s; body %#v", r.URL.Path, body)
				}
				found := map[string]bool{}
				for _, f := range body.Tools {
					found[f.Type] = true
				}
				if deep && (!found["deepseek_web_search"] || !found["deepseek_read_url"] || found["web_search"]) ||
					!deep && tc.route == "/responses" && !found["web_search"] ||
					tc.name == "gpt-5-search-api" && (body.Options == nil || len(body.Tools) > 0) {
					t.Errorf("tools %#v", body)
				}
				if tc.route == "/responses" {
					data := `{"status":"completed","output":[{"type":"web_search_call","id":"ws_1","action":{"type":"search"},"status":"completed"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"大连。","annotations":[{"type":"url_citation","url":"https://example.org/one","end_index":2}]}]}]}`
					if tc.stream {
						w.Header().Set("Content-Type", "text/event-stream")
						fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":%s}\n\n", data)
					} else {
						fmt.Fprint(w, data)
					}
					return
				}
				item := `{"role":"assistant","content":"大连。","server_tool_calls":[{"index":0,"calls":[{"id":"s1","action":{"type":"search"},"status":"completed"}]}],"annotations":[{"type":"url_citation","url_citation":{"end_index":2,"url":"https://example.org/one"}}]}`
				if tc.stream {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":%s}]}\n\ndata: [DONE]\n\n", item)
				} else {
					fmt.Fprintf(w, `{"choices":[{"message":%s,"finish_reason":"stop"}]}`, item)
				}
			})
			m.name, m.worker, m.openAI, m.deep = tc.name, tc.name, !deep, deep
			m.UseResponses(tc.responses)
			in := Input{Role: "chat", Goal: "请核实大连今天的消息", Usage: &Usage{}}
			if tc.stream {
				in.Stream = func(string) {}
			}
			var out string
			var err error
			if deep {
				reply, e := m.request(context.Background(), map[string]any{"model": tc.name, "messages": []wireMessage{{Role: "user", Content: in.Goal}}, "stream": tc.stream, "native_web": deepWeb}, in.Stream, in.Usage)
				out, err = reply.Content, e
			} else {
				out, err = m.Generate(context.Background(), in)
			}
			if m.openAI && tc.route == "/responses" && in.Usage.WebSearches != 1 {
				t.Fatal("missing search receipt")
			}
			if err != nil || !strings.Contains(out, "大连 [来源 1](https://example.org/one)。") {
				t.Fatalf("citations %q %v", out, err)
			}
		})
	}
}
func TestNativeWebScope(t *testing.T) {
	m := ChatModel{deep: true}
	if m.nativeWeb("deepseek-flash", Input{Role: "execute"}) != deepWeb || m.nativeWeb("deepseek-flash", Input{Role: "review"}) != deepWeb || m.nativeWeb("another-model", Input{}) != deepWeb {
		t.Fatal("wrong tool scope")
	}
	if citeWeb("链接", []webAnnotation{{Type: "url_citation", citationRef: citationRef{URL: "javascript:alert(1)"}}}) != "链接" {
		t.Fatal("unsafe citation")
	}
}

func TestDeepSeekHostedStreamFinalChunkAndFailure(t *testing.T) {
	// Server operations never become local function calls, even if the final
	// chunk arrives separately from both plain text and the usage record.
	const stream = `data: {"choices":[{"server_tool_event":{"type":"call_started","step":0},"delta":{}}]}

data: {"choices":[{"delta":{"content":"天气"}}]}

data: {"choices":[{"delta":{"annotations":[{"type":"url_citation","url_citation":{"url":"https://example.org/forecast","start_index":0,"end_index":2}}],"server_tool_calls":[{"index":0,"calls":[{"status":"completed","signature":"fixture"}]}]},"finish_reason":"stop"}]}

data: {"choices":[],"usage":{"total_tokens":35,"server_tool_use":{"tool_search":2,"tool_fetch":1}}}

data: [DONE]

`
	var usage Usage
	out, err := readStream(strings.NewReader(stream), func(string) {}, &usage)
	if err != nil || len(out.Calls) > 0 || !strings.Contains(out.Content, "[来源 1]") || !strings.Contains(string(out.ServerCalls), "fixture") || usage.WebSearches != 2 || usage.WebReads != 1 {
		t.Fatalf("%+v %+v %v", out, usage, err)
	}
	const failed = `data: {"choices":[],"error":{"code":"server_error"},"usage":{"total_tokens":15,"server_tool_use":{"tool_search":1}}}

`
	if _, err := readStream(strings.NewReader(failed), func(string) {}, &usage); err != errServerWeb || usage.WebSearches != 3 || usage.Tokens != 50 {
		t.Fatalf("failure not accounted: %+v %v", usage, err)
	}
}

func TestNativeWebAndLocalTurn(t *testing.T) {
	for _, responses := range []bool{false, true} {
		count := 0
		m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
			b, err := io.ReadAll(r.Body)
			body := string(b)
			if err != nil || !strings.Contains(body, "read_file") || strings.Contains(body, "deepseek_web_search") || !strings.Contains(body, lookupName) {
				t.Error("missing tools")
			}
			if strings.Contains(body, "resource-marker") {
				if !strings.Contains(body, "fixture-signature") {
					t.Error("lost provider item")
				}
				if responses {
					fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"已核对"}]}]}`)
				} else {
					fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"已核对"},"finish_reason":"stop"}]}`)
				}
				return
			}
			if responses {
				fmt.Fprint(w, `{"status":"completed","output":[{"type":"web_search_call","id":"s1","status":"completed","kind":"read_link","signature":"fixture-signature"},{"type":"function_call","name":"read_file","call_id":"f1","arguments":"{\"path\":\"example.md\"}"}]}`)
			} else {
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"","server_tool_calls":[{"calls":[{"id":"s1","status":"completed","signature":"fixture-signature"}]}],"tool_calls":[{"id":"f1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"example.md\"}"}}]},"finish_reason":"tool_calls"}]}`)
			}
		})
		m.deep = true
		m.name = "deepseek-flash"
		m.worker = m.name
		m.UseResponses(responses)
		got, err := m.Generate(t.Context(), Input{Role: "execute", Goal: "整理项目资料和公开来源", Simple: true, Usage: &Usage{}, Tool: func(ctx context.Context, f functionCall) (string, error) {
			if f.Name != "read_file" {
				t.Fatal("hosted tool leaked into local dispatcher")
			}
			count++
			return "resource-marker", nil
		}})
		if err != nil || count != 1 || got != "已核对" {
			t.Fatal(responses, got, count, err)
		}
	}
}

func TestFlashOptionalWebRecovery(t *testing.T) {
	for _, kind := range []string{"plain", "reject", "empty", "success", "dispatch"} {
		t.Run(kind, func(t *testing.T) {
			n := 0
			m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				s := string(b)
				n++
				if n == 1 {
					if !strings.Contains(s, "本机时间") || !strings.Contains(s, lookupName) || strings.Contains(s, "deepseek_web_search") {
						t.Error("ordinary turn routed to hosted endpoint")
					}
					if kind != "plain" {
						fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"q1","type":"function","function":{"name":"lookup_public_web","arguments":"{\"query\":\"public-query\"}"}}]},"finish_reason":"tool_calls"}]}`)
						return
					}
				} else if n == 2 {
					if strings.Contains(s, "private-marker") || strings.Contains(s, "dispatch") || !strings.Contains(s, "public-query") || !strings.Contains(s, "deepseek_web_search") {
						t.Error("web isolation")
					}
					switch kind {
					case "reject", "dispatch":
						http.Error(w, "web_search not supported", 400)
					case "empty":
						fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"无出处"},"finish_reason":"stop"}]}`)
					default:
						fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"见 https://example.org/"},"finish_reason":"stop"}]}`)
					}
					return
				} else if !strings.Contains(s, "dispatch") || !strings.Contains(s, "q1") || (kind == "success") != strings.Contains(s, "https://example.org/") || (kind != "success") != strings.Contains(s, noEvidence) {
					t.Error("recovery lost history, evidence or actions")
				}
				if kind == "dispatch" {
					fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"d","type":"function","function":{"name":"dispatch","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`)
					return
				}
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`)
			})
			m.deep = true
			m.name = "deepseek-flash"
			m.worker = m.name
			out, err := m.Generate(t.Context(), Input{Role: "chat", Goal: "private-marker", Usage: &Usage{}})
			if kind == "dispatch" && n == 3 && err == errDispatch {
				return
			}
			if err != nil || out != "done" || kind == "plain" && n != 1 || kind != "plain" && n != 3 {
				t.Fatal(n, out, err)
			}
		})
	}
}
func TestOpenAIWebRejectionKeepsFunctions(t *testing.T) {
	n := 0
	m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s := string(b)
		n++
		if !strings.Contains(s, "dispatch") || r.URL.Path != "/responses" {
			t.Error("lost original route or functions")
		}
		if n == 1 {
			http.Error(w, "web_search unsupported", 422)
			return
		}
		if strings.Contains(s, "web_search") || !strings.Contains(s, noEvidence) {
			t.Error("failed to degrade")
		}
		fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"done"}]}]}`)
	})
	m.openAI = true
	m.deep = false
	m.name = "gpt-5.4-mini"
	m.worker = m.name
	out, err := m.Generate(t.Context(), Input{Role: "chat", Goal: "你好", Usage: &Usage{}})
	if err != nil || out != "done" || n != 2 {
		t.Fatal(n, out, err)
	}
}
