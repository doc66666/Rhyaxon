package rhyax

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Window includes generation. An independent input limit must not have the
// output allowance subtracted twice. Zero means the provider did not say.
type modelCapacity struct {
	ID     string `json:"id"`
	Window int    `json:"context_window"`
	Length int    `json:"context_length"`
	Input  int    `json:"max_input_tokens"`
	Output int    `json:"max_output_tokens"`
}

type contextWindow struct {
	Model       string `json:"model"`
	Source      string `json:"source"`
	Capacity    int    `json:"capacity"`
	Override    int    `json:"override"`
	InputBudget int    `json:"inputBudget"`
	output      int
}

func (m *ChatModel) baseURL() string { return strings.TrimSuffix(m.endpoint, "/chat/completions") }

// Use only the configured origin. Never guess a vendor from a gateway's
// model name or forward the key or transcript to a different host.
func (m *ChatModel) nativeAPI() string {
	switch m.baseURL() {
	case "https://api.openai.com/v1":
		return "openai"
	case "https://api.anthropic.com/v1":
		return "anthropic"
	case "https://generativelanguage.googleapis.com/v1beta/openai":
		return "gemini"
	}
	return ""
}

func (m *ChatModel) metadata(ctx context.Context, path string, body any, out any) bool {
	method := http.MethodGet
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil || len(data) > MaxUpload+1<<20 {
			return false
		}
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, path, bytes.NewReader(data))
	if err != nil {
		return false
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	switch m.nativeAPI() {
	case "anthropic":
		req.Header.Set("anthropic-version", "2023-06-01")
		req.Header.Set("x-api-key", m.key)
	case "gemini":
		req.Header.Set("x-goog-api-key", m.key)
	default:
		if m.key != "" {
			req.Header.Set("Authorization", "Bearer "+m.key)
		}
	}
	res, err := m.client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode == 200 && json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out) == nil
}

// Called at startup, before sharing the model with any request goroutine.
func (m *ChatModel) DiscoverContext(ctx context.Context) {
	if m.bundled {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	profiles := map[string]modelCapacity{}
	save := func(c modelCapacity) {
		if c.Window == 0 {
			c.Window = c.Length
		}
		if c.Window < 0 || c.Output < 0 || c.Input < 0 || c.Window > 0 && c.Window < 1024 || c.Input > 0 && c.Input < 1024 {
			return
		}
		if c.Window > 0 || c.Input > 0 || c.Output > 0 {
			profiles[c.ID] = c
		}
	}
	if api := m.nativeAPI(); api == "anthropic" || api == "gemini" {
		for _, name := range []string{m.worker, m.name} {
			if _, ok := profiles[name]; ok {
				continue
			}
			path := strings.TrimSuffix(m.baseURL(), "/openai") + "/models/" + url.PathEscape(strings.TrimPrefix(name, "models/"))
			var meta struct {
				Input       int `json:"max_input_tokens"`
				Output      int `json:"max_tokens"`
				InputLimit  int `json:"inputTokenLimit"`
				OutputLimit int `json:"outputTokenLimit"`
			}
			if m.metadata(ctx, path, nil, &meta) {
				if api == "gemini" {
					meta.Input, meta.Output = meta.InputLimit, meta.OutputLimit
				}
				save(modelCapacity{ID: name, Input: meta.Input, Output: meta.Output})
			}
		}
	} else {
		var list struct {
			Data []json.RawMessage `json:"data"`
		}
		if !m.metadata(ctx, m.baseURL()+"/models", nil, &list) {
			return
		}
		for _, raw := range list.Data {
			var c modelCapacity
			if json.Unmarshal(raw, &c) == nil && (c.ID == m.worker || c.ID == m.name || m.deep && c.ID == "deepseek-flash") {
				save(c)
			}
		}
	}
	m.profiles = profiles
}

func (m *ChatModel) windowKey() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(m.endpoint+"\x00"+m.worker)))
}

// Only exact, direct-provider names. A deployment under an alias needs its
// own metadata or user setting. See docs/development.md for reference specs.
func (m *ChatModel) referenceCapacity(name string) modelCapacity {
	// cmd/rhyax launches three slots.
	if m.bundled {
		return modelCapacity{Window: 24576 / 3}
	}
	if m.deep {
		switch name {
		case "deepseek-flash", "deepseek-v4-pro", "deepseek-v4-flash", "deepseek-v4-flash-vision-exp":
			return modelCapacity{Window: 1048576, Output: 393216}
		}
	}
	if m.openAI {
		switch name {
		case "gpt-5.4-mini", "gpt-5.4-mini-2026-03-17":
			return modelCapacity{Window: 400000, Output: 128000}
		case "gpt-4o":
			return modelCapacity{Window: 128000, Output: 16384}
		case "gpt-4.1":
			return modelCapacity{Window: 1047576, Output: 32768}
		case "gpt-6.2-sol":
			return modelCapacity{Window: 1050000, Input: 922000, Output: 128000}
		case "gpt-5.4", "gpt-5.5", "gpt-6.3-astra":
			return modelCapacity{Window: 1050000, Output: 128000}
		}
	}
	return modelCapacity{}
}

func tighter(a, b int) int {
	if a <= 0 {
		return b
	}
	if b <= 0 {
		return a
	}
	return min(a, b)
}

func (m *ChatModel) windowFor(name string, override, output int) contextWindow {
	c := m.profiles[name]
	source := "api"
	ref := m.referenceCapacity(name)
	if c.Window == 0 && c.Input == 0 {
		c.Window = ref.Window
		c.Output = tighter(c.Output, ref.Output)
		source = "reference"
		if c.Window == 0 {
			source = "unknown"
		}
	}
	// A separate input ceiling still applies when only the total window
	// is advertised. The requested output allowance does not raise it.
	if c.Input == 0 {
		c.Input = ref.Input
	}
	if limit, ok := m.learned.Load(name); ok {
		c.Window = tighter(c.Window, limit.(int))
		source = "service"
	}
	w := contextWindow{Model: name, Source: source, Capacity: c.Window, output: tighter(output, c.Output), InputBudget: c.Input}
	size := w.Capacity
	if override >= 1024 && name == m.worker {
		w.Override = override
		size = tighter(size, override)
	}
	if size > 0 {
		w.output = min(w.output, size/4)
		w.InputBudget = tighter(w.InputBudget, size-w.output)
	}
	return w
}

func (e *Engine) contextSettings() *contextWindow {
	m, ok := e.currentModel().(*ChatModel)
	if !ok || m.bundled {
		return nil
	}
	w := m.windowFor(m.worker, e.state.ContextWindows[m.windowKey()], m.taskOutputLimit(true, false))
	return &w
}

func (m *ChatModel) taskOutputLimit(simple, multi bool) int {
	// Reasoning and the file-writing tool call share a single response.
	// Keep high-effort project work within the model's known output budget.
	if multi && m.deep && (m.effort == "high" || m.effort == "max") && m.referenceCapacity(m.worker).Output >= 32768 {
		return 32768
	}
	if multi || simple && (m.adjustableReasoning(m.worker) || m.sol(m.worker)) {
		return 16384
	}
	return 8192
}

var contextSize = regexp.MustCompile(`(?i)(?:maximum context length|context window(?: size)?)\s*(?:is|of|:|=)\s*([0-9][0-9,]*)\s*tokens?\b`)

// Only a stated capacity is learned. The size of a failed request is not a
// model limit. Never log the error envelope, which can contain user material.
func (m *ChatModel) contextLimitResponse(r io.Reader, name string) bool {
	var body struct {
		Error struct{ Code, Message string }
	}
	if json.NewDecoder(io.LimitReader(r, 16384)).Decode(&body) != nil {
		return false
	}
	msg := strings.ToLower(body.Error.Message)
	if body.Error.Code != "context_length_exceeded" && !strings.Contains(msg, "maximum context length") && !strings.Contains(msg, "context window exceeded") {
		return false
	}
	if match := contextSize.FindStringSubmatch(msg); len(match) > 1 && name != "" {
		if n, err := strconv.Atoi(strings.ReplaceAll(match[1], ",", "")); err == nil && n >= 1024 {
			m.learned.Store(name, n)
		}
	}
	return true
}
