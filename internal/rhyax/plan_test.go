package rhyax

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestProjectTurnOwnership(t *testing.T) {
	p := ProjectTurn{Own: ProjectFiles{}, upstream: ProjectFiles{"dep.js": "original"}}
	for _, tc := range []struct {
		op, path string
		ok       bool
	}{
		{"read_file", "dep.js", true}, {"write_file", "dep.js", false}, {"write_file", "DEP.js", false},
		{"remove_file", "dep.js", false}, {"write_file", "../tmp.js", false},
		{"write_file", "self.js", true}, {"read_file", "self.js", true}, {"remove_file", "self.js", true},
		{"read_file", "self.js", false}, {"run_command", "dep.js", false},
	} {
		b, _ := json.Marshal(map[string]string{"path": tc.path, "text": "replacement", "command": "node ../dep.js"})
		_, err := p.invoke(t.Context(), functionCall{Name: tc.op, Arguments: string(b)})
		if (err == nil) != tc.ok {
			t.Errorf("%v got %v", tc, err)
		}
	}
	if len(p.Own) != 0 || p.upstream["dep.js"] != "original" {
		t.Fatal("dependency was modified or temporary file was retained")
	}
}

type planWire struct {
	Input []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"input"`
	Key     string          `json:"prompt_cache_key"`
	Options json.RawMessage `json:"prompt_cache_options"`
	Tools   json.RawMessage `json:"tools"`
}

func syntheticPlanResponse(answer string) *http.Response {
	b, _ := json.Marshal(answer)
	raw := `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":` + string(b) + `}]}],"usage":{"input_tokens":160,"output_tokens":12,"input_tokens_details":{"cached_tokens":0}}}`
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}
}

func runPlanLane(t *testing.T, l *PlanLane, role, body string) PlanReply {
	t.Helper()
	ch, err := l.Start(t.Context(), role, "fixed local policy", body)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case reply := <-ch:
		if reply.Err != nil {
			t.Fatal(reply.Err)
		}
		return reply
	case <-time.After(8 * time.Second):
		t.Fatal("stalled plan")
	}
	return PlanReply{}
}

func TestPlanDeliveryCurrentEvidence(t *testing.T) {
	m, err := NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	var sent []planWire
	m.client.Transport = countFixture(func(req *http.Request) (*http.Response, error) {
		var p planWire
		if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
			return nil, err
		}
		sent = append(sent, p)
		return syntheticPlanResponse("old-draft"), nil
	})
	e, err := New("", m)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	lane := e.NewPlanLane()
	defer lane.Close()
	runPlanLane(t, lane, "navigator", `{"stage":"navigator","devices":["old-roster"]}`)
	for _, value := range []string{"earlier", "latest"} {
		body := `{"goal":"original","changes":["updated"],"results":{"A":"` + value + `"}}`
		ch, err := lane.StartDelivery(t.Context(), "fixed local policy", body)
		if err != nil {
			t.Fatal(err)
		}
		if r := <-ch; r.Err != nil {
			t.Fatal(r.Err)
		}
		items := sent[len(sent)-1].Input
		if len(items) != 2 || items[1].Content != body {
			t.Fatal("stale planning or review input", items)
		}
	}
	if len(sent) != 3 || len(lane.session.Axons) != 1 || len(e.pool.Runs(lane.session.ID)) != 3 {
		t.Fatal("delivery must use the same coordinator without another verification pass")
	}
}

func TestPlanWireContinuity(t *testing.T) {
	for _, tc := range []struct{ base, model string }{
		{"https://api.openai.com/v1", "gpt-6.2-sol"},
		{"https://api.deepseek.com", "deepseek-flash"},
	} {
		t.Run(tc.model, func(t *testing.T) {
			m, err := NewChatModel(tc.base, tc.model, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			m.UseResponses(true)
			var sent []planWire
			m.client.Transport = countFixture(func(req *http.Request) (*http.Response, error) {
				var p planWire
				if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
					return nil, err
				}
				sent = append(sent, p)
				return syntheticPlanResponse("output-" + string(rune('a'+len(sent)-1))), nil
			})
			e, err := New("", m)
			if err != nil {
				t.Fatal(err)
			}
			defer e.Close()
			lane := e.NewPlanLane()
			defer lane.Close()
			runPlanLane(t, lane, "navigator", `{"stage":"navigator","goal":"ORIGINAL-REQ"}`)
			review := runPlanLane(t, lane, "reconcile", `{"stage":"reconcile","goal":"ORIGINAL-REQ","results":{"east":"e1","west":"unchanged"}}`)
			redo := runPlanLane(t, lane, "reconcile", `{"stage":"reconcile","goal":"ORIGINAL-REQ","results":{"east":"e2","west":"unchanged"}}`)
			if len(sent) != 3 || len(sent[0].Input) != 2 || len(sent[1].Input) != 4 || len(sent[2].Input) != 6 || review.Usage.Reuse.Reworks != 1 || redo.Usage.Reuse.Reworks != 1 {
				t.Fatal("no reuse", sent)
			}
			for i, p := range sent {
				if len(p.Tools) != 0 || len(p.Options) != 0 || p.Key != sent[0].Key || (m.openAI && p.Key == "") || (m.deep && p.Key != "") {
					t.Fatal("inappropriate tools or cache controls", p)
				}
				for k, item := range p.Input {
					if item != sent[2].Input[k] {
						t.Fatal("prefix mismatch", i, k)
					}
				}
			}
			if sent[2].Input[2].Content != "output-a" || sent[2].Input[4].Content != "output-b" || strings.Contains(sent[1].Input[3].Content, "ORIGINAL-REQ") || strings.Contains(sent[2].Input[5].Content, "unchanged") || !strings.Contains(sent[2].Input[5].Content, "e2") {
				t.Fatal("lost assistant turn or repeated input", sent)
			}
			// Evict the hot prefix. The same executor must restore its last Git head.
			e.mu.Lock()
			clear(e.rounds)
			e.mu.Unlock()
			cold := runPlanLane(t, lane, "reconcile", `{"stage":"reconcile","goal":"final"}`)
			if cold.Usage.Reuse.Reworks != 0 || len(sent) != 4 || len(sent[3].Input) != 2 || !strings.Contains(sent[3].Input[1].Content, "output-c") || !strings.Contains(sent[3].Input[1].Content, "ORIGINAL-REQ") {
				t.Fatal("missing Git fallback", sent)
			}
			var snapshot struct {
				Usage Usage `json:"usage"`
			}
			if err := json.Unmarshal(e.Console(), &snapshot); err != nil || snapshot.Usage.Calls != 4 || snapshot.Usage.Tokens != lane.session.Usage.Tokens || snapshot.Usage.Tokens == 0 {
				t.Fatalf("local usage lost or double counted: %+v, %v", snapshot.Usage, err)
			}
			if len(lane.session.Axons) != 1 || len(e.pool.Runs(lane.session.ID)) != 4 {
				t.Fatal("expected one actor and four Git runs")
			}
			other := e.NewPlanLane()
			defer other.Close()
			runPlanLane(t, other, "delegate", `{"instruction":"other"}`)
			if len(sent[4].Input) != 2 || sent[4].Input[1].Content != `{"instruction":"other"}` || strings.Contains(string(e.Console()), "ORIGINAL-REQ") {
				t.Fatal("private work crossed scopes", sent[4])
			}
			other.Close()
			if _, err := other.Start(t.Context(), "delegate", "test", "after revoke"); err == nil {
				t.Fatal("closed lane accepted work")
			}
		})
	}
}

func TestPlanGuideThenRework(t *testing.T) {
	m, err := NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	var requests []planWire
	m.client.Transport = countFixture(func(req *http.Request) (*http.Response, error) {
		var p planWire
		if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
			return nil, err
		}
		requests = append(requests, p)
		if len(requests) == 1 {
			close(started)
			<-req.Context().Done()
			return nil, req.Context().Err()
		}
		return syntheticPlanResponse("revised"), nil
	})
	e, err := New("", m)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	l := e.NewPlanLane()
	defer l.Close()
	ch, err := l.Start(t.Context(), "delegate", "fixed local policy", `{"instruction":"store"}`)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no inference")
	}
	if err := l.Guide("amendment"); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-ch:
		if r.Err != nil {
			t.Fatal(r.Err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("guided request stalled")
	}
	r := runPlanLane(t, l, "delegate", `{"instruction":"store","feedback":"check-again","changes":["amendment"]}`)
	if len(requests) != 3 || len(requests[2].Input) != 5 || !strings.Contains(requests[2].Input[2].Content, "amendment") ||
		requests[2].Input[3].Content != "revised" || !strings.Contains(requests[2].Input[4].Content, "check-again") ||
		r.Usage.Reuse.Reworks != 1 || len(e.pool.Runs(l.session.ID)) != 2 {
		t.Fatal("guidance broke the next rework prefix", requests, r)
	}
}

func TestPlanContextRecovery(t *testing.T) {
	m, err := NewChatModel("https://api.deepseek.com", "deepseek-flash", "fake")
	if err != nil {
		t.Fatal(err)
	}
	m.UseResponses(true)
	var calls int
	var summarized, restored bool
	m.client.Transport = countFixture(func(req *http.Request) (*http.Response, error) {
		var p planWire
		if err := json.NewDecoder(req.Body).Decode(&p); err != nil {
			return nil, err
		}
		calls++
		switch calls {
		case 1:
			return syntheticPlanResponse("old-work" + strings.Repeat("abc", 500)), nil
		case 2:
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"failed","error":{"code":"context_length_exceeded"}}`))}, nil
		case 3:
			summarized = p.Input[0].Content == summaryInstruction && strings.Contains(p.Input[1].Content, "old-work")
			return syntheticPlanResponse("retained-summary"), nil
		default:
			restored = strings.Contains(p.Input[1].Content, "retained-summary") && strings.Contains(p.Input[1].Content, "latest-change")
			return syntheticPlanResponse("done"), nil
		}
	})
	e, err := New("", m)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	lane := e.NewPlanLane()
	defer lane.Close()
	runPlanLane(t, lane, "delegate", `{"instruction":"store"}`)
	r := runPlanLane(t, lane, "delegate", `{"instruction":"store","feedback":"latest-change"}`)
	if !summarized || !restored || r.Usage.Summaries != 1 || r.Usage.Reuse.LimitRecoveries != 1 || calls != 4 {
		t.Fatal("plan bypassed automatic recovery", calls, r, summarized, restored)
	}
}
