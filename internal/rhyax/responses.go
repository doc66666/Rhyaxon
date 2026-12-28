package rhyax

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/doc66666/Rhyaxon/internal/redact"
)

// UseResponses selects stateless Responses before the model is shared.
// Full provider items stay in the live transcript only, just like reasoning
// in Chat Completions. Never store them in the pool, console or metrics.
func (m *ChatModel) UseResponses(enabled bool)      { m.responses = enabled }
func (m *ChatModel) sol(name string) bool           { return m.openAI && name == "gpt-6.2-sol" }
func (m *ChatModel) usesResponses(name string) bool { return m.responses || m.sol(name) }

type responseUsage struct {
	ServerUse    serverToolUse `json:"server_tool_use,omitzero"`
	Input        int           `json:"input_tokens"`
	Output       int           `json:"output_tokens"`
	Total        int           `json:"total_tokens"`
	InputDetails struct {
		Cached  *int `json:"cached_tokens"`
		Written *int `json:"cache_write_tokens"`
		Writes  *struct {
			Short int `json:"ttl_30m_tokens"`
			Long  int `json:"ttl_12h_tokens"`
		} `json:"cache_write_tokens_details,omitempty"`
	} `json:"input_tokens_details"`
	OutputDetails struct {
		Reasoning int `json:"reasoning_tokens"`
	} `json:"output_tokens_details"`
}

func (u responseUsage) normalize() providerUsage {
	v := providerUsage{Prompt: u.Input, Output: u.Output, Total: u.Total, ServerUse: u.ServerUse}
	if v.Total == 0 {
		v.Total = v.Prompt + v.Output
	}
	if c := u.InputDetails.Cached; c != nil && *c >= 0 && *c <= u.Input {
		v.Hit = *c
		v.Miss = u.Input - *c
		if w := u.InputDetails.Written; w != nil && *w >= 0 && *w <= v.Miss {
			v.CacheCreate = *w
		}
	}
	return v
}

type responseReceipt struct {
	At      time.Time     `json:"at"`
	Elapsed int64         `json:"elapsedMs"`
	Model   string        `json:"model"`
	HTTP    int           `json:"status"`
	Finish  string        `json:"finish"`
	Tools   []string      `json:"tools,omitempty"`
	Usage   responseUsage `json:"usage"`
	Tier    string        `json:"tier,omitempty"`
}

type responseEnvelope struct {
	Model      string                  `json:"model"`
	Status     string                  `json:"status"`
	Tier       string                  `json:"service_tier"`
	Usage      responseUsage           `json:"usage"`
	Output     []json.RawMessage       `json:"output"`
	Incomplete struct{ Reason string } `json:"incomplete_details"`
	Error      struct{ Code string }   `json:"error"`
}

// Filter once, before retaining the provider's output for stateless replay.
// Preserve IDs, phase and opaque encrypted reasoning. The local executor still
// receives the original call, just as it does for Chat Completions.
func responseReplayItem(raw json.RawMessage) (json.RawMessage, error) {
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	changed := false
	clean := func(m map[string]any, key string) {
		if s, ok := m[key].(string); ok {
			if safe := redact.Text(s); safe != s {
				m[key] = safe
				changed = true
			}
		}
	}
	clean(v, "arguments")
	for _, k := range []string{"content", "summary"} {
		clean(v, k)
		parts, _ := v[k].([]any)
		for _, part := range parts {
			p, _ := part.(map[string]any)
			clean(p, "text")
			clean(p, "refusal")
		}
	}
	if !changed {
		return raw, nil
	}
	return json.Marshal(v)
}

func responseInput(messages []wireMessage) []any {
	items := make([]any, 0, len(messages))
	for _, original := range messages {
		items = appendResponseMessage(items, original)
		if len(original.additionalTools) > 0 {
			items = append(items, original.additionalTools)
		}
	}
	return items
}

func appendResponseMessage(items []any, original wireMessage) []any {
	msg := redactWireMessage(original)
	if msg.Role == "assistant" && len(msg.responseItems) > 0 {
		for _, item := range msg.responseItems {
			items = append(items, item)
		}
		return items
	}
	if msg.Role == "tool" {
		items = append(items, countObject{"type": "function_call_output", "call_id": msg.ToolID, "output": msg.Content})
		return items
	}
	if msg.Content != "" || len(msg.Images) > 0 {
		item := countObject{"role": msg.Role, "content": msg.Content}
		if len(msg.Images) > 0 {
			parts := []countObject{{"type": "input_text", "text": msg.Content}}
			for _, src := range msg.Images {
				parts = append(parts, countObject{"type": "input_image", "image_url": src, "detail": "auto"})
			}
			item["content"] = parts
		}
		items = append(items, item)
	}
	for _, call := range msg.Calls {
		items = append(items, countObject{"type": "function_call", "call_id": call.ID, "name": call.Function.Name, "arguments": call.Function.Arguments})
	}
	return items
}

// Private, runtime-generated draft envelopes put the shared requirements and
// module signatures before changing tests and diagnostics. Never move their
// contents into a privileged message, or reorder arbitrary end-user input.
func draftPrefix(raw string) (prefix, tail string) {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &fields) != nil {
		return "", raw
	}
	var header strings.Builder
	header.WriteByte('{')
	if req, ok := fields["requirements"]; ok {
		header.WriteString(`"requirements":`)
		header.Write(req)
		header.WriteByte(',')
		delete(fields, "requirements")
	}
	modules := fields["modules"]
	var design map[string]json.RawMessage
	if modules == nil && json.Unmarshal(fields["design"], &design) == nil {
		modules = design["modules"]
	} else {
		design = nil
	}
	if len(modules) == 0 || modules[0] != '[' {
		return "", raw
	}
	var rest strings.Builder
	if design != nil {
		header.WriteString(`"design":{`)
	}
	header.WriteString(`"modules":`)
	header.Write(modules)
	appendRest := func(values map[string]json.RawMessage) {
		if len(values) > 0 {
			b, _ := json.Marshal(values)
			rest.WriteByte(',')
			rest.Write(b[1:])
		} else {
			rest.WriteByte('}')
		}
	}
	if design != nil {
		delete(design, "modules")
		appendRest(design)
		delete(fields, "design")
	} else {
		delete(fields, "modules")
	}
	appendRest(fields)
	return header.String(), rest.String()
}

func (m *ChatModel) responseBody(payload map[string]any) (map[string]any, error) {
	name, _ := payload["model"].(string)
	msgs, ok := payload["messages"].([]wireMessage)
	if !ok || len(msgs) == 0 {
		return nil, errors.New("缺少模型输入")
	}
	items := responseInput(msgs)
	out := countObject{"model": name, "input": items, "store": false, "stream": true}
	if payload["draft_prefix"] == true && len(items) > 0 && (m.sol(name) || m.deep) {
		if item, ok := items[len(items)-1].(countObject); ok && item["role"] == "user" {
			if raw, ok := item["content"].(string); ok {
				if prefix, tail := draftPrefix(raw); prefix != "" {
					if m.sol(name) {
						item["content"] = []countObject{
							{"type": "input_text", "text": prefix, "prompt_cache_breakpoint": countObject{"mode": "explicit"}},
							{"type": "input_text", "text": tail},
						}
						out["prompt_cache_options"] = countObject{"mode": "explicit"}
					} else {
						item["content"] = prefix + tail
					}
				}
			}
		}
	}
	if limit, ok := payload["max_tokens"].(int); ok {
		out["max_output_tokens"] = limit
	}
	if key, ok := payload["prompt_cache_key"].(string); ok && m.openAI {
		out["prompt_cache_key"] = key
	}
	effort, _ := payload["reasoning_effort"].(string)
	if m.deep && effort == "" {
		effort = "none"
	}
	if m.sol(name) && (effort == "" || effort == "none") {
		effort = "low"
	}
	if effort != "" {
		out["reasoning"] = countObject{"effort": effort}
	}
	// On Sol the default cache writes also charge one-off inputs.
	// Explicit mode without breakpoints disables writes for these calls only.
	if m.sol(name) && payload["single_use"] == true && payload["tools"] == nil {
		out["prompt_cache_options"] = countObject{"mode": "explicit"}
		delete(out, "prompt_cache_key")
	}
	if m.openAI {
		out["include"] = []string{"reasoning.encrypted_content"}
	}
	if format, ok := payload["response_format"]; ok {
		out["text"] = countObject{"format": format}
	}
	if tools := payload["tools"]; tools != nil {
		var nested []struct{ Function countObject }
		b, err := json.Marshal(tools)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &nested); err != nil {
			return nil, err
		}
		funcs := make([]countObject, 0, len(nested))
		for _, s := range nested {
			f := s.Function
			if f == nil || f["name"] == nil {
				return nil, errors.New("缺少工具定义")
			}
			f["type"] = "function"
			// Preserve optional parameters; Responses defaults can make them required.
			if _, exists := f["strict"]; !exists {
				f["strict"] = false
			}
			funcs = append(funcs, f)
		}
		out["tools"] = funcs
	}
	return out, nil
}

// Treat all streamed calls and deltas as provisional. The complete output
// array is the only source of executable calls, even on reconnect.
func readResponseEnvelope(body io.Reader, events bool, emit func(string)) (responseEnvelope, error) {
	var out responseEnvelope
	if !events {
		err := json.NewDecoder(body).Decode(&out)
		return out, err
	}
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 8192), 16<<20)
	var fragments strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" && fragments.Len() > 0 {
			return out, errors.New("incomplete SSE frame")
		}
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimPrefix(data, " ")
		if len(data) == 0 {
			continue
		}
		if data == "[DONE]" {
			break
		}
		// SSE joins consecutive data lines with a newline. Never combine
		// partial JSON across an event boundary, or replay a malformed call.
		if fragments.Len() > 0 {
			if fragments.Len()+1+len(data) > 16<<20 {
				return out, errors.New("oversized SSE frame")
			}
			fragments.WriteByte('\n')
			fragments.WriteString(data)
			data = fragments.String()
		}
		var event struct {
			Type     string
			Delta    json.RawMessage
			Response json.RawMessage
			Code     json.RawMessage
		}
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			var syntax *json.SyntaxError
			if !errors.As(err, &syntax) || syntax.Offset < int64(len(data)) {
				return out, err
			}
			if fragments.Len() == 0 {
				fragments.WriteString(data)
			}
			continue
		}
		fragments.Reset()
		switch event.Type {
		case "response.output_text.delta":
			if emit != nil {
				var text string
				if json.Unmarshal(event.Delta, &text) == nil && text != "" {
					emit(text)
				}
			}
		case "response.completed", "response.incomplete", "response.failed":
			if err := json.Unmarshal(event.Response, &out); err != nil {
				return out, err
			}
			if event.Type != "response.completed" {
				out.Status = strings.TrimPrefix(event.Type, "response.")
			}
			return out, nil
		case "error":
			out.Status = "failed"
			_ = json.Unmarshal(event.Code, &out.Error.Code)
			return out, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return out, err
	}
	return out, io.ErrUnexpectedEOF
}

func (m *ChatModel) parseResponse(res *http.Response, emit func(string), usage *Usage, receipt *responseReceipt) (wireMessage, error) {
	var msg wireMessage
	if emit != nil {
		publish := emit
		var prefix strings.Builder
		emit = func(delta string) {
			if prefix.Len()+len(delta) <= 128<<10 {
				prefix.WriteString(delta)
				publish(prefix.String())
			}
		}
	}
	out, err := readResponseEnvelope(io.LimitReader(res.Body, 64<<20), strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream"), emit)
	if err != nil {
		if transientNetwork(err) {
			return msg, errModelOffline
		}
		receipt.Finish = fmt.Sprintf("decode.%T", err)
		return msg, errors.New("无法解析 Responses API 返回内容")
	}
	receipt.Model, receipt.Usage, receipt.Finish, receipt.Tier = out.Model, out.Usage, out.Status, out.Tier
	usage.record(out.Usage.normalize())
	if out.Error.Code == "context_length_exceeded" {
		return msg, errContextLimit
	}
	if out.Status == "incomplete" && out.Incomplete.Reason == "max_output_tokens" {
		if out.Usage.Output > 0 && out.Usage.OutputDetails.Reasoning == out.Usage.Output {
			return msg, errReasoningOverflow
		}
		return msg, errTruncated
	}
	if out.Status != "completed" || out.Error.Code != "" {
		return msg, errors.New("模型响应未完整结束，未执行操作")
	}
	msg.Role = "assistant"
	msg.promptTokens = out.Usage.Input
	ids := map[string]bool{}
	for _, raw := range out.Output {
		var item struct {
			Type, Name, Arguments, Status string
			Action                        struct{ Type string }
			CallID                        string `json:"call_id"`
			Content                       []struct {
				Type, Text, Refusal string
				Annotations         []webAnnotation `json:"annotations"`
			}
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return wireMessage{}, errors.New("模型返回了无效的输出项")
		}
		switch item.Type {
		case "reasoning":
			// Opaque reasoning is replayed only to this endpoint, never as text.
			msg.reasoningTokens = out.Usage.OutputDetails.Reasoning
		case "message":
			for _, p := range item.Content {
				if p.Type == "output_text" {
					msg.Content += citeWeb(p.Text, p.Annotations)
				}
				if p.Type == "refusal" {
					msg.Content += p.Refusal
				}
			}
		case "web_search_call":
			// Hosted operations already ran on the provider. Retain the original
			// item for within-turn replay, never dispatch it to a local handler.
			receipt.Tools = append(receipt.Tools, "web_search")
			if usage != nil && !m.deep && item.Status == "completed" {
				switch item.Action.Type {
				case "search":
					if out.Usage.ServerUse.Search == 0 {
						usage.WebSearches++
					}
				case "open_page", "find_in_page", "read_link":
					if out.Usage.ServerUse.Fetch == 0 {
						usage.WebReads++
					}
				}
			}
		case "function_call":
			if item.CallID == "" || ids[item.CallID] || item.Name == "" || !json.Valid([]byte(item.Arguments)) || item.Status != "" && item.Status != "completed" {
				return wireMessage{}, errBrokenCalls
			}
			ids[item.CallID] = true
			msg.Calls = append(msg.Calls, toolCall{ID: item.CallID, Type: "function", Function: functionCall{Name: item.Name, Arguments: item.Arguments}})
			receipt.Tools = append(receipt.Tools, item.Name)
		default:
			return wireMessage{}, errBrokenCalls
		}
		replay, err := responseReplayItem(raw)
		if err != nil {
			return wireMessage{}, errors.New("无法处理模型返回的输出项")
		}
		msg.responseItems = append(msg.responseItems, replay)
	}
	if len(msg.Calls) == 0 && strings.TrimSpace(msg.Content) == "" && slices.Contains(receipt.Tools, "web_search") {
		return wireMessage{}, errServerWeb
	}
	return msg, nil
}
