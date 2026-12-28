package rhyax

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
)

// Translate only for counting. Chat Completions cannot consume opaque
// Responses compaction items. Never mix these items with text or Git versions.
type countObject = map[string]any

func (m *ChatModel) countInput(ctx context.Context, name string, msgs []wireMessage, tools any) int {
	api := m.nativeAPI()
	if api == "" {
		return 0
	}
	if api == "openai" && m.usesResponses(name) {
		p, err := m.responseBody(countObject{"model": name, "messages": msgs, "tools": tools})
		if err != nil {
			return 0
		}
		for _, key := range []string{"store", "include", "stream", "reasoning"} {
			delete(p, key)
		}
		var result struct {
			Input int `json:"input_tokens"`
		}
		if !m.metadata(ctx, m.baseURL()+"/responses/input_tokens", p, &result) {
			return 0
		}
		return result.Input
	}
	var specs []struct {
		Function struct {
			Name, Description string
			Parameters        json.RawMessage
		}
	}
	if tools != nil {
		b, err := json.Marshal(tools)
		if err != nil || json.Unmarshal(b, &specs) != nil {
			return 0
		}
	}
	var functions, items []countObject
	for _, s := range specs {
		f := countObject{"name": s.Function.Name, "description": s.Function.Description}
		switch api {
		case "openai":
			f["type"] = "function"
			f["parameters"] = s.Function.Parameters
		case "anthropic":
			f["input_schema"] = s.Function.Parameters
		case "gemini":
			f["parametersJsonSchema"] = s.Function.Parameters
		}
		functions = append(functions, f)
	}
	var systems []string
	names := map[string]string{}
	for _, raw := range msgs {
		msg := redactWireMessage(raw)
		if msg.Reasoning != "" {
			return 0
		} // no matching public field on these count APIs
		if msg.Role == "system" && api != "openai" {
			systems = append(systems, msg.Content)
			continue
		}
		role := msg.Role
		if api == "openai" {
			if role == "tool" {
				items = append(items, countObject{"type": "function_call_output", "call_id": msg.ToolID, "output": msg.Content})
				continue
			}
			if msg.Content != "" || len(msg.Images) > 0 {
				item := countObject{"role": role, "content": msg.Content}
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
			continue
		}
		var parts []countObject
		if role == "tool" {
			role = "user"
			if api == "anthropic" {
				parts = append(parts, countObject{"type": "tool_result", "tool_use_id": msg.ToolID, "content": msg.Content})
			} else {
				parts = append(parts, countObject{"functionResponse": countObject{"name": names[msg.ToolID], "response": countObject{"output": msg.Content}}})
			}
		} else if msg.Content != "" {
			part := countObject{"text": msg.Content}
			if api == "anthropic" {
				part["type"] = "text"
			}
			parts = append(parts, part)
		}
		for _, src := range msg.Images {
			mime, b64, ok := strings.Cut(strings.TrimPrefix(src, "data:"), ";base64,")
			if !ok {
				return 0
			}
			if api == "anthropic" {
				parts = append(parts, countObject{"type": "image", "source": countObject{"type": "base64", "media_type": mime, "data": b64}})
			} else {
				parts = append(parts, countObject{"inlineData": countObject{"mimeType": mime, "data": b64}})
			}
		}
		for _, call := range msg.Calls {
			if !json.Valid([]byte(call.Function.Arguments)) {
				return 0
			}
			args := json.RawMessage(call.Function.Arguments)
			names[call.ID] = call.Function.Name
			if api == "anthropic" {
				parts = append(parts, countObject{"type": "tool_use", "id": call.ID, "name": call.Function.Name, "input": args})
			} else {
				parts = append(parts, countObject{"functionCall": countObject{"name": call.Function.Name, "args": args}})
			}
		}
		field := "content"
		if api == "gemini" {
			field = "parts"
			if role == "assistant" {
				role = "model"
			}
		}
		if n := len(items); n > 0 && items[n-1]["role"] == role {
			items[n-1][field] = append(items[n-1][field].([]countObject), parts...)
		} else {
			items = append(items, countObject{"role": role, field: parts})
		}
	}
	payload := countObject{"model": name}
	if len(functions) > 0 {
		payload["tools"] = functions
	}
	path := m.baseURL()
	switch api {
	case "openai":
		path += "/responses/input_tokens"
		payload["input"] = items
	case "anthropic":
		path += "/messages/count_tokens"
		if len(systems) > 0 {
			payload["system"] = strings.Join(systems, "\n\n")
		}
		payload["messages"] = items
	case "gemini":
		model := "models/" + url.PathEscape(strings.TrimPrefix(name, "models/"))
		path = strings.TrimSuffix(path, "/openai") + "/" + model + ":countTokens"
		payload["model"] = model
		payload["contents"] = items
		if len(systems) > 0 {
			payload["systemInstruction"] = countObject{"parts": []countObject{{"text": strings.Join(systems, "\n\n")}}}
		}
		if len(functions) > 0 {
			payload["tools"] = []countObject{{"functionDeclarations": functions}}
		}
		payload = countObject{"generateContentRequest": payload}
	}
	var result struct {
		Input int `json:"input_tokens"`
		Total int `json:"totalTokens"`
	}
	if !m.metadata(ctx, path, payload, &result) {
		return 0
	}
	if api == "gemini" {
		return result.Total
	}
	return result.Input
}
