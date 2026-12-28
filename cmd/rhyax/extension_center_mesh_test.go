//go:build mesh

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mc "github.com/doc66666/Rhyaxon/internal/extensions/mcp"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Install both extensions via the local client handler, then exercise the
// delegated worker. Only the two language models are deterministic fixtures.
func TestCenterDelegatedExtensions(t *testing.T) {
	var calls atomic.Int32
	service := sdk.NewServer(&sdk.Implementation{Name: "harbor", Version: "1"}, nil)
	service.AddTool(&sdk.Tool{Name: "read", Description: "Read tide", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			calls.Add(1)
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "3.76m"}}}, nil
		})
	endpoint := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return service }, nil))
	t.Cleanup(endpoint.Close)
	chat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Tools    json.RawMessage
			Messages []struct {
				Role, Content string
				ID            string `json:"tool_call_id"`
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !bytes.Contains(payload.Tools, []byte("load_skill")) || !bytes.Contains(payload.Tools, []byte("mcp__harbor__read")) {
			t.Error("missing delegated tool")
		}
		receipts := map[string]string{}
		for _, m := range payload.Messages {
			if m.Role == "tool" {
				receipts[m.ID] = m.Content
			}
		}
		switch len(receipts) {
		case 0:
			replyProjectTool(w, 1, "load_skill", map[string]string{"id": "audit"})
		case 1:
			replyProjectTool(w, 2, "mcp__harbor__read", map[string]string{})
		default:
			if !strings.Contains(receipts["tool_1"], "PRIVATE-D17") || !strings.Contains(receipts["tool_2"], "3.76m") {
				t.Error("worker did not receive both tool results", receipts)
			}
			fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"confirmed tide"}}]}`)
		}
	}))
	t.Cleanup(chat.Close)
	model, err := rhyax.NewChatModel(chat.URL, "local-test", "fixture")
	mustPlan(t, err)
	worker := planNode(t, "worker", model)
	mustPlan(t, worker.openExtensions(t.Context(), t.TempDir()))
	t.Cleanup(worker.closeExtensions)
	post := func(q extensionRequest) []byte {
		t.Helper()
		raw, err := json.Marshal(q)
		mustPlan(t, err)
		req := httptest.NewRequest("POST", "http://127.0.0.1/api/extensions", bytes.NewReader(raw))
		req.Header.Set("Origin", "http://127.0.0.1")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Rhyaxon-Settings", "extensions")
		w := httptest.NewRecorder()
		worker.extensionAPI(w, req)
		if w.Code != http.StatusOK {
			t.Fatal(q.Op, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	skill := extensionSpec{ID: "audit", Kind: "skill", Body: "# Tide rules\nPRIVATE-D17", Delegated: true}
	post(extensionRequest{Op: "save", Spec: skill})
	tool := extensionSpec{ID: "harbor", Kind: "mcp", Mode: "http", Address: endpoint.URL}
	var scan struct {
		Token string
		Tools []mc.Preview
	}
	mustPlan(t, json.Unmarshal(post(extensionRequest{Op: "scan", Spec: tool}), &scan))
	if len(scan.Tools) != 1 || scan.Tools[0].Name != "read" {
		t.Fatal(scan.Tools)
	}
	tool.Tools = []chosenTool{{Name: "read", Alias: "read", Description: "Read tide", Definition: scan.Tools[0].Definition, Delegated: true}}
	post(extensionRequest{Op: "save", Spec: tool, Token: scan.Token})
	leader := planNode(t, "entry", modelFunc(func(_ context.Context, in rhyax.Input) (string, error) {
		if strings.Contains(in.Goal, "PRIVATE-D17") || strings.Contains(in.Goal, endpoint.URL) {
			t.Error("private rules or service endpoint leaked")
		}
		if in.Role == "navigator" {
			return `{"steps":[{"id":"a","node":"lab/worker","check":"check","requires":{"tags":["skill.audit.v1","mcp.harbor.read"]}}]}`, nil
		}
		if !strings.Contains(in.Goal, "confirmed tide") {
			t.Error("missing result")
		}
		return `{"answer":"ok"}`, nil
	}))
	grantPlan(t, leader, worker, "skill.audit.v1", "mcp.harbor.read")
	v := swarmStart(t, leader, planInput{Goal: "核实港口潮位", Peers: []string{worker.host.Node}})
	defer v.cancel()
	select {
	case <-v.done:
	case <-time.After(25 * time.Second):
		t.Fatal("delegation stalled")
	}
	if p := v.snapshot(); p.Phase != "completed" || p.Answer != "ok" || calls.Load() != 1 {
		t.Fatal(p, calls.Load())
	}
}
