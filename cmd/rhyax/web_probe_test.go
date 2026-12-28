package main

import (
	"bytes"
	"encoding/json"
	"github.com/doc66666/Rhyaxon/internal/rhyax"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// Opt-in compatibility check only. Never send conversation, local paths, or device facts.
func TestWebCompatibilityProbe(t *testing.T) {
	path := os.Getenv("RHYAXON_OPT_IN_WEB_PROFILE")
	if path == "" {
		t.Skip("live check requires explicit opt-in")
	}
	p := localProvider{path: path}
	if _, err := p.restore(); err != nil {
		t.Fatal("profile unavailable")
	}
	q := p.active
	if q.Base != "https://api.deepseek.com" || q.Name != "deepseek-flash" || q.Protocol != "chat" {
		t.Skip("not official Flash Chat")
	}
	c := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, mixed := range []bool{true, false} {
		tools := []any{map[string]any{"type": "deepseek_web_search"}, map[string]any{"type": "deepseek_read_url"}}
		if mixed {
			tools = append(tools, map[string]any{"type": "function", "function": map[string]any{"name": "local_ping", "description": "optional", "parameters": map[string]any{"type": "object", "properties": map[string]any{}}}})
		}
		b, _ := json.Marshal(map[string]any{"model": q.Name, "messages": []any{map[string]string{"role": "user", "content": "Reply with OK only. No tool use needed."}}, "thinking": map[string]string{"type": "disabled"}, "tools": tools, "stream": true, "stream_options": map[string]bool{"include_usage": true}, "max_tokens": 12})
		req, err := http.NewRequestWithContext(t.Context(), "POST", q.Base+"/chat/completions", bytes.NewReader(b))
		if err != nil {
			t.Fatal("invalid request")
		}
		req.Header.Set("Authorization", "Bearer "+p.key)
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal("transport failed")
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, 32768))
		res.Body.Close()
		if err != nil {
			t.Fatal("read failed")
		}
		var v struct{ Error struct{ Message string } }
		_ = json.Unmarshal(body, &v)
		note := "unknown"
		for _, phrase := range []string{"other tools cannot be used together", "function", "Invalid type", "not supported", "unknown variant", "unknown field", "not allowed", "unsupported"} {
			if strings.Contains(strings.ToLower(v.Error.Message), strings.ToLower(phrase)) {
				note = phrase
				break
			}
		}
		t.Logf("mixed=%t HTTP=%d response=%t category=%s", mixed, res.StatusCode, bytes.Contains(body, []byte("OK")), note)
		if res.StatusCode == 200 {
			return
		}
		if res.StatusCode != 400 && res.StatusCode != 422 {
			t.Fatal("unexpected rejection")
		}
	}
	t.Error("hosted tools unavailable")
}

func TestFlashLiveOrdinaryAndSource(t *testing.T) {
	path := os.Getenv("RHYAXON_OPT_IN_WEB_PROFILE")
	if path == "" {
		t.Skip("requires explicit opt-in")
	}
	p := localProvider{path: path}
	m, err := p.restore()
	if err != nil || m == nil {
		t.Fatal("profile unavailable")
	}
	if p.active.Base != "https://api.deepseek.com" || p.active.Name != "deepseek-flash" || p.active.Protocol != "chat" {
		t.Skip("requires official Flash Chat")
	}
	for i, goal := range []string{"只回答 OK", "请阅读公开网页 https://api-docs.deepseek.com/zh-cn/guides/web_tools/ ，核实页面介绍的两个工具名。仅输出名称和来源链接。"} {
		u := &rhyax.Usage{}
		out, err := m.Generate(t.Context(), rhyax.Input{Role: "chat", Goal: goal, Usage: u, Stream: func(string) {}})
		source := strings.Contains(out, "https://api-docs.deepseek.com")
		t.Logf("case=%d calls=%d searches=%d reads=%d chars=%d source=%t", i, u.Calls, u.WebSearches, u.WebReads, len([]rune(out)), source)
		if err != nil {
			t.Fatalf("request failed: %T", err)
		}
		if i == 0 && (u.Calls != 1 || !strings.Contains(out, "OK")) || i == 1 && (u.Calls < 2 || !source || !strings.Contains(out, "deepseek_web_search") || !strings.Contains(out, "deepseek_read_url")) {
			t.Fatal("unexpected answer")
		}
	}
}
