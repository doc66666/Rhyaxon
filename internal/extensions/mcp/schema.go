package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/doc66666/Rhyaxon/internal/redact"
	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

var ErrArguments = errors.New("MCP 参数与工具定义不符")
var ErrResult = errors.New("MCP 返回内容不可用或与定义不符")

type entry struct {
	permission    Permission
	version       [32]byte
	schema        json.RawMessage
	input, result *jsonschema.Resolved
}

func resolve(raw []byte) (*jsonschema.Resolved, error) {
	var schema jsonschema.Schema
	if len(raw) > 64<<10 || json.Unmarshal(raw, &schema) != nil {
		return nil, ErrConfig
	}
	// No external schema loader. External references cannot trigger network I/O.
	return schema.Resolve(nil)
}
func compile(tool *sdk.Tool, p Permission) (*entry, error) {
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		return nil, ErrConfig
	}
	var model map[string]any
	if json.Unmarshal(raw, &model) != nil || model["type"] != "object" {
		return nil, ErrConfig
	}
	e := &entry{permission: p}
	e.input, err = resolve(raw)
	if err != nil {
		return nil, err
	}
	if tool.OutputSchema != nil {
		raw, err = json.Marshal(tool.OutputSchema)
		if err != nil {
			return nil, err
		}
		e.result, err = resolve(raw)
		if err != nil {
			return nil, err
		}
	}
	props, _ := model["properties"].(map[string]any)
	for key := range p.Fixed {
		if _, ok := props[key]; !ok {
			return nil, ErrConfig
		}
		delete(props, key)
	}
	if fields, ok := model["required"].([]any); ok {
		keep := []any{}
		for _, field := range fields {
			name, ok := field.(string)
			if !ok {
				return nil, ErrConfig
			}
			if _, fixed := p.Fixed[name]; !fixed {
				keep = append(keep, name)
			}
		}
		model["required"] = keep
	}
	delete(model, "$schema")
	delete(model, "$id")
	e.schema, err = json.Marshal(model)
	if err != nil || redact.Text(string(e.schema)) != string(e.schema) {
		return nil, ErrConfig
	}
	return e, nil
}

// The SDK preserves JSON numbers. Validate a standard JSON representation,
// while forwarding the original numbers without a float64 round-trip.
func matches(schema *jsonschema.Resolved, value any) bool {
	b, err := json.Marshal(value)
	var v any
	return err == nil && json.Unmarshal(b, &v) == nil && schema.Validate(v) == nil
}

func (e *entry) arguments(raw json.RawMessage) (map[string]any, error) {
	var input map[string]any
	if len(raw) > 64<<10 || !json.Valid(raw) {
		return nil, ErrArguments
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&input) != nil || input == nil {
		return nil, ErrArguments
	}
	for k, v := range e.permission.Fixed {
		if _, supplied := input[k]; supplied {
			return nil, ErrDenied
		}
		input[k] = v
	}
	if !matches(e.input, input) {
		return nil, ErrArguments
	}
	return input, nil
}

func (e *entry) output(r *sdk.CallToolResult) (string, error) {
	if r == nil {
		return "", ErrResult
	}
	if r.IsError {
		return "", errors.New("MCP 工具返回执行错误，请核对参数和资源状态")
	}
	var text string
	if r.StructuredContent != nil {
		if e.result != nil && !matches(e.result, r.StructuredContent) {
			return "", ErrResult
		}
		b, err := json.Marshal(r.StructuredContent)
		if err != nil {
			return "", ErrResult
		}
		text = string(b)
	} else {
		if e.result != nil {
			return "", ErrResult
		}
		var parts []string
		for _, c := range r.Content {
			if t, ok := c.(*sdk.TextContent); ok {
				parts = append(parts, t.Text)
			}
		}
		if len(parts) == 0 {
			return "", ErrResult
		}
		text = strings.Join(parts, "\n")
	}
	for _, v := range e.permission.Fixed {
		if str, ok := v.(string); ok && str != "" {
			escaped, _ := json.Marshal(str)
			text = strings.ReplaceAll(text, string(escaped[1:len(escaped)-1]), "[本机参数]")
			text = strings.ReplaceAll(text, str, "[本机参数]")
		}
	}
	text = redact.Text(text)
	if len(text) > 16<<10 {
		if rs := []rune(text); len(rs) > 16384 {
			text = string(rs[:16384]) + "\n[已节选，请缩小查询范围]"
		}
	}
	return text, nil
}
