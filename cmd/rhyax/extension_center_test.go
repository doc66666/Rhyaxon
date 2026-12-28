package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/doc66666/Rhyaxon/internal/bridge"
	mc "github.com/doc66666/Rhyaxon/internal/extensions/mcp"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func testCenter(t *testing.T, dir string) *station {
	t.Helper()
	s := &station{}
	if err := s.openExtensions(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.closeExtensions)
	return s
}

func TestCenterSkillLifecycle(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s := testCenter(t, dir)
	spec := extensionSpec{ID: "ports", Kind: "skill", Body: "# 码头复核\nPRIVATE-WORKFLOW", Delegated: true, ShareDescription: true}
	run := func(op string, q extensionSpec) any {
		t.Helper()
		out, err := s.changeExtension(ctx, extensionRequest{Op: op, Spec: q})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	run("save", spec)
	body := json.RawMessage(`{"id":"ports"}`)
	if text, err := s.agentCapability(ctx, "load_skill", body); text != spec.Body || err != nil {
		t.Fatal(text, err)
	}
	catalog, _ := json.Marshal(s.skillList())
	if strings.Contains(string(catalog), "PRIVATE") || !strings.Contains(string(catalog), "码头复核") {
		t.Fatal(string(catalog))
	}
	tags := []string{"skill.ports.v1"}
	binding, err := s.bindText(tags)
	if err != nil || !binding.SkillLive(tags[0]) || len(binding.Skills) != 1 {
		t.Fatal(err)
	}
	grant, _ := s.delegatedResources(s.skillSnapshot(), bridge.TextWork{GrantedTags: tags})
	if text, err := grant.Call(ctx, "load_skill", body); err != nil || text != spec.Body {
		t.Fatal(text, err)
	}
	if _, err = s.changeExtension(ctx, extensionRequest{Op: "remove", Spec: spec}); err != errStale {
		t.Fatal("stale remove", err)
	}
	spec.Version = 1
	run("toggle", spec)
	if binding.SkillLive(tags[0]) {
		t.Fatal("stale skill visible")
	}
	if _, err = grant.Call(ctx, "load_skill", body); err == nil {
		t.Fatal("stale grant read a disabled skill")
	}
	fresh := testCenter(t, dir)
	if fresh.skillSnapshot()["ports"].body != "" {
		t.Fatal("paused skill restored")
	}
	spec.Version = 2
	if _, err = fresh.changeExtension(ctx, extensionRequest{Op: "toggle", Spec: spec}); err != nil {
		t.Fatal(err)
	}
	if _, err = fresh.bindText(tags); err == nil {
		t.Fatal("old version reauthorized")
	}
	spec.Version = 3
	spec.Body = "# Updated"
	if _, err = fresh.changeExtension(ctx, extensionRequest{Op: "save", Spec: spec}); err != nil {
		t.Fatal(err)
	}
	spec.Version = 4
	if _, err = fresh.changeExtension(ctx, extensionRequest{Op: "remove", Spec: spec}); err != nil {
		t.Fatal(err)
	}
	if len(testCenter(t, dir).skillSnapshot()) != 0 {
		t.Fatal("removed skill restored")
	}
}

func TestCenterMCPReviewAndRevoke(t *testing.T) {
	var calls atomic.Int32
	ctx := t.Context()
	server := sdk.NewServer(&sdk.Implementation{Name: "station", Version: "1"}, &sdk.ServerOptions{PageSize: 1})
	register := func(name, description string) {
		server.AddTool(&sdk.Tool{Name: name, Description: description, InputSchema: map[string]any{"type": "object", "properties": map[string]any{}}},
			func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
				calls.Add(1)
				return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "TIDE-418"}}}, nil
			})
	}
	register("delete", "destructive")
	register("read", "original")
	endpoint := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, nil))
	t.Cleanup(endpoint.Close)
	dir := t.TempDir()
	s := testCenter(t, dir)
	key := extensionSpec{Kind: "mcp", ID: "harbor", Mode: "http", Address: endpoint.URL}
	prepare := func() extensionRequest {
		out, err := s.changeExtension(ctx, extensionRequest{Op: "scan", Spec: key})
		if err != nil {
			t.Fatal(err)
		}
		row := out.(map[string]any)
		tools := row["tools"].([]mc.Preview)
		if len(tools) != 2 || tools[1].Name != "read" {
			t.Fatal(tools)
		}
		v := key
		v.Tools = []chosenTool{{Name: "read", Alias: "read", Description: "读取", Definition: tools[1].Definition, Delegated: true}}
		return extensionRequest{Op: "save", Token: row["token"].(string), Spec: v}
	}
	q := prepare()
	if calls.Load() != 0 {
		t.Fatal("inspection executed a tool")
	}
	if _, err := s.changeExtension(ctx, q); err != nil {
		t.Fatal(err)
	}
	key.Version = 1
	if _, err := s.changeExtension(ctx, q); err != errStale {
		t.Fatal("replayed install")
	}
	tags := []string{"mcp.harbor.read"}
	pinned, err := s.bindText(tags)
	if err != nil || len(pinned.MCP()) != 1 {
		t.Fatal(err)
	}
	if _, err = s.bindText([]string{"mcp.harbor.delete"}); err == nil {
		t.Fatal("unselected tool exposed")
	}
	handles, err := s.allMCP().Bind(tags, false)
	if err != nil || len(handles) != 1 {
		t.Fatal(err)
	}
	if got, err := externalTools(handles)[0].Run(ctx, json.RawMessage("{}")); err != nil || !strings.Contains(got, "TIDE-418") {
		t.Fatal(got, err)
	}
	invalid := prepare()
	invalid.Spec.Tools[0].Definition = strings.Repeat("0", 64)
	if _, err = s.changeExtension(ctx, invalid); err == nil || !handles[0].Current() {
		t.Fatal("invalid edit disturbed old binding")
	}
	q = prepare()
	register("read", "changed")
	if _, err = s.changeExtension(ctx, q); err == nil {
		t.Fatal("tool changed after discovery")
	}
	fresh := testCenter(t, dir)
	deadline := time.Now().Add(3 * time.Second)
	for !fresh.services()[0].Online && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond * 10)
	}
	if rows := fresh.services(); len(rows) != 1 || !rows[0].Online || len(rows[0].Available) > 0 {
		t.Fatal("unapproved definition revived on restart", rows)
	}
	if _, err = s.changeExtension(ctx, extensionRequest{Op: "remove", Spec: key}); err != nil {
		t.Fatal(err)
	}
	if _, err = handles[0].Call(ctx, json.RawMessage("{}")); err == nil || len(pinned.MCP()) != 0 || calls.Load() != 1 {
		t.Fatal("stale MCP authorized", err)
	}
}

func TestCenterOwnerBoundary(t *testing.T) {
	dir := t.TempDir()
	s := testCenter(t, dir)
	for _, body := range []string{
		`{"op":"save","spec":{"kind":"skill","id":"../other","body":"X"}}`,
		`{"op":"save","spec":{"kind":"skill","id":"lab07-review","body":"X"}}`,
		`{"op":"save","spec":{"kind":"skill","id":"a","body":"X"},"peer":"other"}`,
		`{"op":"scan","spec":{"kind":"mcp","id":"a","mode":"npm","address":"file:../untrusted"}}`,
		`{"op":"scan","spec":{"kind":"mcp","id":"a","mode":"stdio","address":"relative"}}`,
		`{"op":"save","spec":{"kind":"mcp","id":"a","mode":"http","address":"https://invalid/"}}`,
	} {
		r := httptest.NewRequest("POST", "http://127.0.0.1/api/extensions", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "http://127.0.0.1")
		r.Header.Set("X-Rhyaxon-Settings", "extensions")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		w := httptest.NewRecorder()
		s.extensionAPI(w, r)
		if w.Code != 400 {
			t.Fatal(body, w.Code)
		}
	}
	for _, origin := range []string{"", "https://elsewhere.invalid"} {
		r := httptest.NewRequest("POST", "http://127.0.0.1/api/extensions", strings.NewReader("{}"))
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Rhyaxon-Settings", "extensions")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		w := httptest.NewRecorder()
		s.extensionAPI(w, r)
		if w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "registry.json")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "registry.json"), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := s.changeExtension(t.Context(), extensionRequest{Op: "save", Spec: extensionSpec{Kind: "skill", ID: "wave", Body: "local"}})
	if err == nil || len(s.skillSnapshot()) != 0 {
		t.Fatal("published after failed persistence")
	}
}
