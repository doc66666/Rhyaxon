package rhyax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestContextDiscoveryAndOverrides(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer fake-key" {
			t.Error("incorrect discovery request")
		}
		fmt.Fprint(w, `{"data":[{"id":"broken","context_window":"invalid"},{"id":"chat","context_window":8192},{"id":"worker","context_window":1048576,"max_output_tokens":393216}]}`)
	}))
	defer srv.Close()
	m, err := NewChatModel(srv.URL+"/v1/", "chat", "fake-key")
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Configure("worker", "high", false); err != nil {
		t.Fatal(err)
	}
	m.DiscoverContext(t.Context())
	if m.profiles["worker"].Window != 1048576 || m.profiles["chat"].Window != 8192 {
		t.Fatal(m.profiles)
	}
	path := filepath.Join(t.TempDir(), "runtime.json")
	open := func() *Engine {
		e, err := NewAt(path, m, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	view := func(e *Engine) contextWindow {
		var response struct {
			Window contextWindow `json:"contextWindow"`
		}
		data := e.Console()
		if err := json.Unmarshal(data, &response); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "fake-key") || strings.Contains(string(data), srv.URL) {
			t.Fatal("leaked provider configuration")
		}
		return response.Window
	}
	e := open()
	if w := view(e); w.Model != "worker" || w.Source != "api" || w.Capacity != 1048576 || w.Override != 0 {
		t.Fatal(w)
	}
	set := func(n int) error { _, err := e.Send(Command{Op: "contextWindow", ContextTokens: &n}); return err }
	if set(65536) != nil || set(-1) == nil || set(1048577) == nil || view(e).Override != 65536 {
		t.Fatal("validation or rollback failed")
	}
	if _, err := e.Send(Command{Op: "contextWindow"}); err == nil {
		t.Error("implicit reset")
	}
	e.Close()
	e = open()
	if w := view(e); w.Override != 65536 || w.InputBudget != 57344 {
		t.Fatal(w)
	}
	e.Close()
	m.worker = "chat"
	e = open()
	if view(e).Override != 0 || view(e).Capacity != 8192 {
		t.Fatal("other model inherited override")
	}
	e.Close()
	m.worker = "worker"
	e = open()
	defer e.Close()
	if view(e).Override != 65536 || set(0) != nil || view(e).Override != 0 || calls.Load() != 1 {
		t.Fatal("reset or discovery count")
	}
}

func TestContextDiscoveryFallbacks(t *testing.T) {
	m, err := NewChatModel("https://api.deepseek.com", "deepseek-flash", "fake")
	if err != nil {
		t.Fatal(err)
	}
	w := m.windowFor(m.worker, 0, 16384)
	if w.Source != "reference" || w.InputBudget != 1032192 || w.output != 16384 {
		t.Fatal(w)
	}
	if w = m.windowFor(m.worker, 65536, 16384); w.InputBudget != 49152 {
		t.Fatal(w)
	}
	for _, body := range []string{`{"data":[{"id":"local","context_length":32768,"max_output_tokens":2048}]}`, `{"data":[{"id":"other","context_window":65536}]}`, "garbage"} {
		x := patrolModel(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
		x.DiscoverContext(t.Context())
		found := x.windowFor("local", 0, 8192)
		if strings.Contains(body, "context_length") {
			if found.Capacity != 32768 || found.output != 2048 || found.InputBudget != 30720 {
				t.Fatal(found)
			}
		} else if found.InputBudget != 0 || found.Source != "unknown" || x.windowFor("local", 16384, 8192).InputBudget != 12288 {
			t.Fatal(found)
		}
	}
}

func TestContextLimitRecoveryDoesNotRepeatOperations(t *testing.T) {
	for _, again := range []bool{false, true} {
		var calls, writes, compactions atomic.Int32
		m := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Messages []wireMessage
				Tools    json.RawMessage
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			switch calls.Add(1) {
			case 1:
				patrolReply(w, patrolWrite())
				return
			case 3:
				if body.Tools != nil || !strings.Contains(body.Messages[1].Content, "saved locally") {
					t.Error("missing evidence")
				}
				patrolReply(w, wireMessage{Role: "assistant", Content: "saved summary"})
				return
			case 4:
				if len(body.Messages) != 2 || !strings.Contains(body.Messages[1].Content, "saved summary") {
					t.Error("uncompacted retry")
				}
				if !again {
					patrolReply(w, wireMessage{Role: "assistant", Content: "done"})
					return
				}
			}
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":{"code":"context_length_exceeded","message":"private text"}}`)
		})
		_, err := m.Generate(t.Context(), Input{Simple: true, Role: "execute", Goal: "work", contextOverride: 65536,
			Tool:    func(context.Context, functionCall) (string, error) { writes.Add(1); return "saved locally", nil },
			Compact: func(s string) (string, error) { compactions.Add(1); return s, nil }})
		if again && !errors.Is(err, errContextLimit) || !again && err != nil || calls.Load() != 4 || writes.Load() != 1 || compactions.Load() != 1 {
			t.Fatal(err, calls.Load(), writes.Load(), compactions.Load())
		}
	}
}

func TestWindowUsesActualReceiptsAcrossLongTranscript(t *testing.T) {
	for _, manual := range []int{0, 65536} {
		t.Run(fmt.Sprint(manual), func(t *testing.T) {
			var calls, summaries, writes atomic.Int32
			model := patrolModel(t, func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Messages []wireMessage
					Tools    json.RawMessage
					Max      int `json:"max_tokens"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				if req.Tools == nil {
					if calls.Load() != 16 {
						t.Errorf("summary before quota at %d", calls.Load())
					}
					summaries.Add(1)
					patrolReply(w, wireMessage{Role: "assistant", Content: "checkpoint"})
					return
				}
				n := calls.Add(1)
				if req.Max != 16384 {
					t.Errorf("output limit %d", req.Max)
				}
				if n == 17 {
					if !strings.Contains(req.Messages[1].Content, "checkpoint") {
						t.Error("missing summary")
					}
					patrolReply(w, wireMessage{Role: "assistant", Content: "done"})
					return
				}
				if n > 17 {
					t.Error("extra call")
					w.WriteHeader(400)
					return
				}
				msg := patrolWrite()
				msg.Calls[0].ID = fmt.Sprint(n)
				total := 28000
				if n == 15 {
					total = 900000
					if manual > 0 {
						total = 43000
					}
				} // above the former 80% trigger
				if n == 16 {
					total = 1031500
					if manual > 0 {
						total = 48500
					}
				}
				json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}, "usage": map[string]int{"total_tokens": total, "prompt_tokens": total - 20, "prompt_cache_hit_tokens": total - 20}})
			})
			model.deep = true
			model.profiles = map[string]modelCapacity{"local": {Window: 1048576, Output: 393216}}
			var u Usage
			out, err := model.Generate(t.Context(), Input{Simple: true, Goal: "deliver", Role: "execute", Usage: &u, contextOverride: manual,
				Tool: func(context.Context, functionCall) (string, error) {
					writes.Add(1)
					return strings.Repeat("abc", 2600), nil
				},
				Compact: func(s string) (string, error) { return s, nil }})
			if err != nil || out != "done" || summaries.Load() != 1 || writes.Load() != 16 || u.Summaries != 1 {
				t.Fatal(out, err, writes.Load(), summaries.Load(), u)
			}
		})
	}
}
