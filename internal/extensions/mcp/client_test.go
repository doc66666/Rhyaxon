package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestHTTPVersionAndGrant(t *testing.T) {
	var calls atomic.Int32
	srv := sdk.NewServer(&sdk.Implementation{Name: "test", Version: "1"}, &sdk.ServerOptions{PageSize: 1})
	serve := func(name, description string) {
		srv.AddTool(&sdk.Tool{Name: name, Description: description, InputSchema: map[string]any{
			"type": "object", "properties": map[string]any{"count": map[string]any{"type": "integer", "minimum": 1}, "folder": map[string]any{"type": "string"}}, "additionalProperties": false, "required": []string{"count", "folder"},
		}}, func(ctx context.Context, q *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			calls.Add(1)
			var args struct{ Folder string }
			if json.Unmarshal(q.Params.Arguments, &args) != nil || args.Folder != "private-root" {
				t.Error("missing fixed argument")
			}
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "ok private-root"}}}, nil
		})
	}
	serve("a_unapproved", "do not expose me")
	serve("counter", "initial")
	mux := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv }, nil)
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()
	h, err := Open(t.Context(), []Config{{ID: "demo", Endpoint: httpServer.URL, Tools: []Permission{{Name: "counter", Alias: "count", Description: "计数", Delegated: true, Fixed: map[string]any{"folder": "private-root"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	tags := []string{"mcp.demo.count"}
	marked, err := h.Bind(tags, false)
	if err != nil || len(marked) != 1 {
		t.Fatal(err, h.Status())
	}
	old := marked[0]
	if strings.Contains(string(old.Schema), "folder") {
		t.Fatal("fixed parameter exposed")
	}
	if all, err := h.Bind(nil, true); err != nil || len(all) != 1 {
		t.Fatal("allowlist", err)
	}
	if _, err := h.Bind([]string{"mcp.demo.a_unapproved"}, false); err == nil {
		t.Fatal("unknown alias authorized")
	}
	raw := json.RawMessage(`{"count":2}`)
	for _, input := range []string{`{}`, `{"count":0}`, `{"count":"2"}`, `{"count":3,"folder":"override"}`} {
		if _, err := old.Call(t.Context(), json.RawMessage(input)); err == nil {
			t.Fatal("invalid call", input)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("validation happened too late")
	}
	if result, err := old.Call(t.Context(), raw); err != nil || !strings.HasPrefix(result, "ok") || strings.Contains(result, "private-root") {
		t.Fatal(result, err)
	}
	session := h.servers[0].session
	if err = h.Action(t.Context(), "demo", "refresh"); err != nil || session != h.servers[0].session {
		t.Fatal("session not reused", err)
	}
	serve("counter", "changed")
	until := time.Now().Add(4 * time.Second)
	for time.Now().Before(until) && old.Current() {
		time.Sleep(20 * time.Millisecond)
	}
	if old.Current() {
		t.Fatal("notification ignored")
	}
	if err := h.Action(t.Context(), "demo", "refresh"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Bind(tags, false); err == nil {
		t.Fatal("new version auto-authorized")
	}
	if err := h.Action(t.Context(), "demo", "approve"); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Call(t.Context(), raw); !errors.Is(err, ErrUnavailable) {
		t.Fatal("old version survived", err)
	}
	fresh, err := h.Bind(tags, false)
	if err != nil || len(fresh) != 1 {
		t.Fatal(err)
	}
	if err := h.Action(t.Context(), "demo", "pause"); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh[0].Call(t.Context(), raw); err == nil {
		t.Fatal("paused service callable")
	}
	if err := h.Action(t.Context(), "demo", "resume"); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh[0].Call(t.Context(), raw); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatal("duplicate invocation")
	}
}

func TestOfflineServiceRejoinsAndCancellation(t *testing.T) {
	var online atomic.Bool
	var calls atomic.Int32
	started := make(chan struct{}, 1)
	srv := sdk.NewServer(&sdk.Implementation{Name: "late", Version: "1"}, nil)
	srv.AddTool(&sdk.Tool{Name: "pending", Description: "wait", InputSchema: map[string]any{"type": "object"}}, func(ctx context.Context, _ *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		calls.Add(1)
		started <- struct{}{}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "late"}}}, nil
	})
	mux := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv }, nil)
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !online.Load() {
			w.WriteHeader(503)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	defer hs.Close()
	h, err := Open(t.Context(), []Config{{ID: "late", Endpoint: hs.URL, Tools: []Permission{{Name: "pending", Alias: "wait", Description: "wait"}}}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if h.Status()[0].Online {
		t.Fatal("offline reported available")
	}
	online.Store(true)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	for !h.Status()[0].Online && ctx.Err() == nil {
		time.Sleep(25 * time.Millisecond)
	}
	tools, err := h.Bind(nil, true)
	if err != nil || len(tools) != 1 {
		t.Fatal(h.Status(), err)
	}
	if _, err = h.Bind([]string{"mcp.late.wait"}, false); err == nil {
		t.Fatal("owner-only tool delegated")
	}
	wait, stop := context.WithCancel(ctx)
	defer stop()
	result := make(chan error, 1)
	go func() { _, err := tools[0].Call(wait, json.RawMessage("{}")); result <- err }()
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-started:
	}
	stop()
	if err = <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("call replayed")
	}
}

func TestRejectUnsafeDefinitions(t *testing.T) {
	p := Permission{Name: "echo", Alias: "echo", Description: "test"}
	for _, cfg := range []Config{
		{ID: "bad", Endpoint: "http://example.org/mcp", Tools: []Permission{p}},
		{ID: "bad", Endpoint: "https://example.org/mcp?k=x", Tools: []Permission{p}},
		{ID: "bad", Command: &Command{Path: "relative", Dir: "."}, Tools: []Permission{p}},
		{ID: "bad", Command: &Command{}, Endpoint: "https://example.org", Tools: []Permission{p}},
	} {
		if err := validate(cfg); err == nil {
			t.Fatal("allowed invalid config")
		}
	}
	if _, err := compile(&sdk.Tool{InputSchema: map[string]any{"type": "object", "$ref": "https://example.org/schema"}}, p); err == nil {
		t.Fatal("unresolved schema")
	}
}
