package rhyax

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCoordinationPreferenceBoundary(t *testing.T) {
	seen := make(chan Input, 2)
	e, err := New("", contextModelFunc(func(_ context.Context, in Input) (string, error) { seen <- in; return "ok", nil }))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	e.mu.Lock()
	err = (preferenceAxon{}).store(e, "coordination", "local only")
	e.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	runPlanLane(t, e.NewPlanLane(), "navigator", "test")
	runPlanLane(t, e.NewPlanLane(), "delegate", "test")
	if (<-seen).Preference != "local only" || (<-seen).Preference != "" {
		t.Fatal("preference scope")
	}
}

func TestFrontDeskWire(t *testing.T) {
	m, err := NewChatModel("https://api.openai.com/v1", "gpt-6.2-sol", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	m.UseResponses(true)
	var count int
	m.client.Transport = countFixture(func(req *http.Request) (*http.Response, error) {
		count++
		raw, _ := io.ReadAll(req.Body)
		if !strings.Contains(string(raw), "guide_network_step") {
			t.Fatal("no scoped steering tool")
		}
		call := `{"type":"function_call","call_id":"one","name":"list_network_tasks","arguments":"{}"}`
		if count > 1 {
			if !strings.Contains(string(raw), "selection-key") || !strings.Contains(string(raw), "function_call_output") {
				t.Fatal("missing state")
			}
			call = `{"type":"function_call","call_id":"two","name":"guide_network_step","arguments":"{\"select\":\"selection-key\"}"}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + call + `]}`))}, nil
	})
	port := func(_ context.Context, name string, raw json.RawMessage) (string, error) {
		if name == "list_network_tasks" {
			return "selection-key", nil
		}
		if name != "guide_network_step" || !strings.Contains(string(raw), "selection-key") {
			t.Fatal(name)
		}
		return "accepted", nil
	}
	got, err := m.Generate(t.Context(), Input{Role: "chat", Goal: "补充跨设备任务，改用新版", desk: port, amending: true, Usage: &Usage{}})
	if err != nil || got != "accepted" || count != 2 {
		t.Fatal(got, err, count)
	}
}
